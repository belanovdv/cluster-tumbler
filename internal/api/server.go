// Пакет api реализует HTTP API-сервер и SSE-поток состояния.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"cluster-tumbler/internal/auth"
	"cluster-tumbler/internal/config"
	"cluster-tumbler/internal/model"
	"cluster-tumbler/internal/store"
	"cluster-tumbler/internal/web"

	"go.uber.org/zap"
)

// zapErrorWriter перенаправляет сообщения встроенного http.Server.ErrorLog в zap.
type zapErrorWriter struct{ log *zap.Logger }

func (w *zapErrorWriter) Write(p []byte) (int, error) {
	w.log.Warn(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

// KVWriter абстрагирует запись и удаление ключей etcd.
type KVWriter interface {
	Put(ctx context.Context, key string, value []byte) error
	Delete(ctx context.Context, key string) error
}

// sessionInfo содержит данные аутентифицированного пользователя, хранимые в контексте запроса.
type sessionInfo struct {
	Username string
	Role     model.UserRole
	Token    string // непустой для сессионной аутентификации (cookie/Bearer)
}

type contextKey struct{}

type Server struct {
	addr      string
	clusterID string
	certFile  string
	keyFile   string
	store     *store.StateStore
	kvwriter  KVWriter
	log       *zap.Logger
	cfg       *config.Config
}

func New(addr string, clusterID string, certFile string, keyFile string, st *store.StateStore, kvwriter KVWriter, log *zap.Logger, cfg *config.Config) *Server {
	return &Server{
		addr:      addr,
		clusterID: clusterID,
		certFile:  certFile,
		keyFile:   keyFile,
		store:     st,
		kvwriter:  kvwriter,
		log:       log,
		cfg:       cfg,
	}
}

// requireWebAuth оборачивает обработчик проверкой сессии; при отсутствии перенаправляет на /login.
func (s *Server) requireWebAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, ok := s.authenticate(r)
		if !ok {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, info)))
	}
}

// requireAdminRole проверяет что аутентифицированный пользователь имеет роль administrator.
// Должен вызываться после requireAPIAuth или requireWebAuth.
func requireAdminRole(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, _ := r.Context().Value(contextKey{}).(sessionInfo)
		if info.Role != model.UserRoleAdministrator {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden: administrator role required"})
			return
		}
		next(w, r)
	}
}

// requireAdminWebRole проверяет роль administrator для web-запросов; при отказе редиректит на /.
func requireAdminWebRole(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, _ := r.Context().Value(contextKey{}).(sessionInfo)
		if info.Role != model.UserRoleAdministrator {
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		next(w, r)
	}
}

// requireAPIAuth оборачивает обработчик проверкой аутентификации; при отсутствии возвращает 401.
func (s *Server) requireAPIAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, ok := s.authenticate(r)
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="cluster-tumbler"`)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, info)))
	}
}

// authenticate пробует Bearer-токен, Basic Auth и cookie по порядку.
func (s *Server) authenticate(r *http.Request) (sessionInfo, bool) {
	authHeader := r.Header.Get("Authorization")

	// Bearer-токен
	if bearer, ok := strings.CutPrefix(authHeader, "Bearer "); ok {
		if session, ok := s.sessionFromToken(bearer); ok {
			s.renewAsync(session)
			return sessionInfo{Username: session.Username, Role: session.Role, Token: bearer}, true
		}
		return sessionInfo{}, false
	}

	// Basic Auth
	if username, password, ok := r.BasicAuth(); ok {
		if userDoc, ok := s.lookupUser(username); ok && auth.CheckPassword(userDoc.PasswordHash, password) {
			return sessionInfo{Username: userDoc.Username, Role: userDoc.Role}, true
		}
		return sessionInfo{}, false
	}

	// Cookie
	if cookie, err := r.Cookie("ct_session"); err == nil {
		if session, ok := s.sessionFromToken(cookie.Value); ok {
			s.renewAsync(session)
			return sessionInfo{Username: session.Username, Role: session.Role, Token: cookie.Value}, true
		}
	}

	return sessionInfo{}, false
}

// sessionFromToken читает сессию из StateStore и проверяет срок действия.
func (s *Server) sessionFromToken(token string) (model.WebSessionDocument, bool) {
	raw, ok := s.store.Get(model.WebSessionKey(s.clusterID, token))
	if !ok {
		return model.WebSessionDocument{}, false
	}
	var doc model.WebSessionDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return model.WebSessionDocument{}, false
	}
	if time.Now().UTC().After(doc.ExpiresAt) {
		return model.WebSessionDocument{}, false
	}
	return doc, true
}

// lookupUser читает документ пользователя из StateStore.
func (s *Server) lookupUser(username string) (model.UserDocument, bool) {
	raw, ok := s.store.Get(model.UserKey(s.clusterID, auth.UsernameKey(username)))
	if !ok {
		return model.UserDocument{}, false
	}
	var doc model.UserDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return model.UserDocument{}, false
	}
	return doc, true
}

// renewAsync продлевает сессию в фоне если с последней активности прошла половина TTL.
func (s *Server) renewAsync(session model.WebSessionDocument) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s.maybeRenewSession(ctx, session)
	}()
}

// maybeRenewSession обновляет ExpiresAt и LastActiveAt сессии в etcd при необходимости.
func (s *Server) maybeRenewSession(ctx context.Context, session model.WebSessionDocument) {
	now := time.Now().UTC()
	if now.Sub(session.LastActiveAt) < s.cfg.API.SessionTTL.Duration/2 {
		return
	}
	maxExpiry := session.CreatedAt.Add(s.cfg.API.SessionMaxTTL.Duration)
	if now.After(maxExpiry) {
		return
	}
	newExpiry := now.Add(s.cfg.API.SessionTTL.Duration)
	if newExpiry.After(maxExpiry) {
		newExpiry = maxExpiry
	}
	session.LastActiveAt = now
	session.ExpiresAt = newExpiry
	data, err := json.Marshal(session)
	if err != nil {
		return
	}
	if err := s.kvwriter.Put(ctx, model.WebSessionKey(s.clusterID, session.Token), data); err != nil {
		s.log.Warn("failed to renew session", zap.Error(err), zap.String("user", session.Username))
	}
}

func (s *Server) Run(ctx context.Context) error {
	mux := http.NewServeMux()

	mux.Handle("/assets/", web.AssetsHandler())
	mux.HandleFunc("/login", web.LoginHandler())
	mux.HandleFunc("/config", s.requireWebAuth(web.ConfigHandler()))
	mux.HandleFunc("/users", s.requireWebAuth(requireAdminWebRole(web.UsersHandler())))
	mux.HandleFunc("/", s.requireWebAuth(web.Handler()))
	mux.HandleFunc("/api/v1/login", s.handleLogin)
	mux.HandleFunc("/api/v1/logout", s.requireAPIAuth(s.handleLogout))
	mux.HandleFunc("/api/v1/state", s.requireAPIAuth(s.handleState))
	mux.HandleFunc("/api/v1/config", s.requireAPIAuth(s.handleConfig))
	mux.HandleFunc("/api/v1/stream", s.requireAPIAuth(s.handleStream))
	mux.HandleFunc("/api/v1/commands", s.requireAPIAuth(s.handleCommands))
	mux.HandleFunc("/api/v1/users", s.requireAPIAuth(requireAdminRole(s.handleListUsers)))

	server := &http.Server{
		Addr:     s.addr,
		Handler:  mux,
		ErrorLog: log.New(&zapErrorWriter{log: s.log}, "", 0),
	}

	go func() {
		<-ctx.Done()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		if err := server.Shutdown(shutdownCtx); err != nil {
			s.log.Warn("api server shutdown failed", zap.Error(err))
		}
	}()

	if s.certFile != "" && s.keyFile != "" {
		s.log.Info("starting api server (TLS)", zap.String("listen", s.addr))
		if err := server.ListenAndServeTLS(s.certFile, s.keyFile); err != nil && err != http.ErrServerClosed {
			return err
		}
	} else {
		s.log.Info("starting api server", zap.String("listen", s.addr))
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			return err
		}
	}

	return nil
}

// handleLogin обрабатывает POST /api/v1/login: проверяет учетные данные и создает сессию.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}

	if req.Username == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}

	userDoc, ok := s.lookupUser(req.Username)
	if !ok || !auth.CheckPassword(userDoc.PasswordHash, req.Password) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}

	token, err := auth.GenerateToken()
	if err != nil {
		s.log.Error("failed to generate session token", zap.Error(err))
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	now := time.Now().UTC()
	sessionDoc := model.WebSessionDocument{
		Token:        token,
		Username:     userDoc.Username,
		Role:         userDoc.Role,
		CreatedAt:    now,
		LastActiveAt: now,
		ExpiresAt:    now.Add(s.cfg.API.SessionTTL.Duration),
	}

	data, err := json.Marshal(sessionDoc)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	if err := s.kvwriter.Put(r.Context(), model.WebSessionKey(s.clusterID, token), data); err != nil {
		s.log.Error("failed to write session", zap.Error(err))
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	s.log.Info("user logged in",
		zap.String("username", userDoc.Username),
		zap.String("remote_addr", r.RemoteAddr),
	)

	http.SetCookie(w, &http.Cookie{
		Name:     "ct_session",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.certFile != "" && s.keyFile != "",
	})

	writeJSON(w, http.StatusOK, map[string]string{
		"username": userDoc.Username,
		"role":     string(userDoc.Role),
	})
}

// handleLogout обрабатывает POST /api/v1/logout: удаляет сессию и сбрасывает cookie.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	info, _ := r.Context().Value(contextKey{}).(sessionInfo)
	if info.Token != "" {
		if err := s.kvwriter.Delete(r.Context(), model.WebSessionKey(s.clusterID, info.Token)); err != nil {
			s.log.Warn("failed to delete session on logout", zap.Error(err), zap.String("user", info.Username))
		}
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "ct_session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})

	writeJSON(w, http.StatusOK, map[string]string{"status": "logged out"})
}

// handleStream - точка входа SSE; отправляет начальный снимок, затем одно событие на каждое изменение хранилища.
// Периодически продлевает сессию пока соединение открыто.
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	send := func() {
		view := BuildStateView(
			s.clusterID,
			s.store.Ready(),
			s.store.Revision(),
			s.store.Snapshot(),
		)
		if info, ok := r.Context().Value(contextKey{}).(sessionInfo); ok {
			view.CurrentUser = info.Username
			view.CurrentRole = info.Role
		}
		data, err := json.Marshal(view)
		if err != nil {
			s.log.Error("failed to marshal state for stream", zap.Error(err))
			return
		}
		fmt.Fprintf(w, "data: %s\n\n", data)
		flusher.Flush()
	}

	notify := s.store.Notify()
	defer s.store.Unsubscribe(notify)

	send()

	renewTicker := time.NewTicker(s.cfg.API.SessionTTL.Duration / 3)
	defer renewTicker.Stop()

	for {
		select {
		case <-notify:
			send()
		case <-renewTicker.C:
			if info, ok := r.Context().Value(contextKey{}).(sessionInfo); ok && info.Token != "" {
				if session, ok := s.sessionFromToken(info.Token); ok {
					s.renewAsync(session)
				}
			}
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Server) handleConfig(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	snap := s.store.Snapshot()
	clusterRoot := child(child(snap, s.clusterID), "cluster")
	configRoot := child(clusterRoot, "config")
	w.Write(buildConfigJSON(s.cfg, configRoot))
}

func (s *Server) handleState(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	view := BuildStateView(
		s.clusterID,
		s.store.Ready(),
		s.store.Revision(),
		s.store.Snapshot(),
	)

	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")

	if err := encoder.Encode(view); err != nil {
		s.log.Error("failed to encode state response", zap.Error(err))
	}
}

// handleCommands принимает управляющие команды и ставит их в очередь для потребителя на лидере.
func (s *Server) handleCommands(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Type            string `json:"type"`
		ClusterGroup    string `json:"cluster_group"`
		ManagementGroup string `json:"management_group"`
		NodeID          string `json:"node_id"`
		TargetUsername  string `json:"target_username"`
		NewPassword     string `json:"new_password"`
		NewRole         string `json:"new_role"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	logFields := []zap.Field{
		zap.String("type", req.Type),
		zap.String("cluster_group", req.ClusterGroup),
		zap.String("management_group", req.ManagementGroup),
		zap.String("user", requestUser(r)),
		zap.String("remote_addr", r.RemoteAddr),
	}
	if req.NodeID != "" {
		logFields = append(logFields, zap.String("node_id", req.NodeID))
	}
	s.log.Info("command request", logFields...)

	reject := func(code int, msg string) {
		s.log.Warn("command rejected",
			zap.String("type", req.Type),
			zap.String("cluster_group", req.ClusterGroup),
			zap.String("management_group", req.ManagementGroup),
			zap.Int("status", code),
			zap.String("reason", msg),
		)
		writeJSON(w, code, map[string]string{"error": msg})
	}

	cmdType := model.CommandType(req.Type)
	switch cmdType {
	case model.CommandTypePromote, model.CommandTypeDemote, model.CommandTypeDisable, model.CommandTypeEnable, model.CommandTypeForcePassive, model.CommandTypeRemoveNode,
		model.CommandTypeUpdateUser, model.CommandTypeDeleteUser:
	default:
		reject(http.StatusBadRequest, fmt.Sprintf("unknown command type %q; valid types: promote, demote, disable, enable, force_passive, remove_node, update_user, delete_user", req.Type))
		return
	}

	// Пользовательские команды — только administrator
	if cmdType == model.CommandTypeUpdateUser || cmdType == model.CommandTypeDeleteUser {
		info, _ := r.Context().Value(contextKey{}).(sessionInfo)
		if info.Role != model.UserRoleAdministrator {
			reject(http.StatusForbidden, "user management commands require administrator role")
			return
		}
	}

	if cmdType == model.CommandTypeRemoveNode {
		if code, msg := s.validateRemoveNode(req.NodeID); code != 0 {
			reject(code, msg)
			return
		}
	} else if cmdType == model.CommandTypeUpdateUser || cmdType == model.CommandTypeDeleteUser {
		if code, msg := s.validateUserCommand(r, cmdType, req.TargetUsername, req.NewPassword, req.NewRole); code != 0 {
			reject(code, msg)
			return
		}
	} else {
		if req.ClusterGroup == "" || req.ManagementGroup == "" {
			reject(http.StatusBadRequest, "cluster_group and management_group are required")
			return
		}
	}

	if cmdType == model.CommandTypePromote {
		if code, msg := s.validatePromote(req.ClusterGroup, req.ManagementGroup); code != 0 {
			reject(code, msg)
			return
		}
	}

	if cmdType == model.CommandTypeDemote {
		if code, msg := s.validateDemote(req.ClusterGroup, req.ManagementGroup); code != 0 {
			reject(code, msg)
			return
		}
	}

	if cmdType == model.CommandTypeDisable {
		if code, msg := s.validateDisable(req.ClusterGroup, req.ManagementGroup); code != 0 {
			reject(code, msg)
			return
		}
	}

	if cmdType == model.CommandTypeEnable {
		if code, msg := s.validateEnable(req.ClusterGroup, req.ManagementGroup); code != 0 {
			reject(code, msg)
			return
		}
	}

	if cmdType == model.CommandTypeForcePassive {
		if code, msg := s.validateForcePassive(req.ClusterGroup, req.ManagementGroup); code != 0 {
			reject(code, msg)
			return
		}
	}

	// Хэшируем пароль перед сохранением в команду
	var newPasswordHash string
	if cmdType == model.CommandTypeUpdateUser && req.NewPassword != "" {
		h, err := auth.HashPassword(req.NewPassword)
		if err != nil {
			s.log.Error("failed to hash password", zap.Error(err))
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		newPasswordHash = h
	}

	cmd := model.Command{
		ID:              time.Now().UTC().Format("20060102T150405.000000000"),
		Type:            cmdType,
		ClusterGroup:    req.ClusterGroup,
		ManagementGroup: req.ManagementGroup,
		NodeID:          req.NodeID,
		TargetUsername:  req.TargetUsername,
		NewPasswordHash: newPasswordHash,
		NewRole:         req.NewRole,
		RemoteAddr:      r.RemoteAddr,
		User:            requestUser(r),
		Status:          model.CommandPending,
		CreatedAt:       time.Now().UTC(),
	}

	data, err := json.Marshal(cmd)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	if err := s.kvwriter.Put(r.Context(), model.CommandKey(s.clusterID, cmd.ID), data); err != nil {
		s.log.Error("failed to write command", zap.Error(err))
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	s.log.Info("command accepted",
		zap.String("id", cmd.ID),
		zap.String("type", string(cmd.Type)),
		zap.String("cluster_group", cmd.ClusterGroup),
		zap.String("management_group", cmd.ManagementGroup),
	)

	// Если пользователь меняет свой пароль — завершаем текущую сессию
	selfPasswordChange := cmdType == model.CommandTypeUpdateUser &&
		strings.EqualFold(req.TargetUsername, requestUser(r)) &&
		req.NewPassword != ""

	if selfPasswordChange {
		callerInfo, _ := r.Context().Value(contextKey{}).(sessionInfo)
		if callerInfo.Token != "" {
			if err := s.kvwriter.Delete(r.Context(), model.WebSessionKey(s.clusterID, callerInfo.Token)); err != nil {
				s.log.Warn("failed to delete session on self password change", zap.Error(err))
			}
		}
		http.SetCookie(w, &http.Cookie{
			Name:     "ct_session",
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			MaxAge:   -1,
		})
	}

	resp := map[string]any{
		"id":     cmd.ID,
		"type":   cmd.Type,
		"status": cmd.Status,
	}
	if selfPasswordChange {
		resp["redirect"] = "/login"
	}
	writeJSON(w, http.StatusAccepted, resp)
}

// cgFailoverMode возвращает failover_mode для конкретной кластерной группы.
// CG-level значение из store имеет приоритет над cluster-level.
func (s *Server) cgFailoverMode(clusterGroup string) string {
	if raw, ok := s.store.Get(model.ConfigClusterGroupMeta(s.clusterID, clusterGroup)); ok {
		var doc model.ClusterGroupConfigDocument
		if json.Unmarshal(raw, &doc) == nil && doc.FailoverMode != "" {
			return doc.FailoverMode
		}
	}
	return s.failoverMode()
}

// failoverMode читает failover_mode кластера из хранилища. Возвращает "manual" по умолчанию если ключ отсутствует.
func (s *Server) failoverMode() string {
	raw, ok := s.store.Get(model.ConfigMeta(s.clusterID))
	if !ok {
		return "manual"
	}
	var doc model.ClusterConfigDocument
	if err := json.Unmarshal(raw, &doc); err != nil || doc.FailoverMode == "" {
		return "manual"
	}
	return doc.FailoverMode
}

// allRolesInMG возвращает множество ролей всех узлов, входящих в данную MG.
func (s *Server) allRolesInMG(managementGroup string) map[string]struct{} {
	roles := make(map[string]struct{})
	for _, raw := range s.store.Prefix(model.ConfigNodeRoot(s.clusterID)) {
		var node model.NodeConfigDocument
		if json.Unmarshal(raw, &node) != nil {
			continue
		}
		for _, mgID := range node.ManagementGroups {
			if mgID == managementGroup {
				for _, role := range node.Roles {
					roles[role] = struct{}{}
				}
				break
			}
		}
	}
	return roles
}

// isMGActiveActiveOnly возвращает true если все роли MG настроены как active_active.
func (s *Server) isMGActiveActiveOnly(clusterGroup, managementGroup string) bool {
	mgRaw, ok := s.store.Get(model.ManagementGroupConfig(s.clusterID, clusterGroup, managementGroup))
	if !ok {
		return false
	}
	var mgDoc model.ManagementGroupConfigDocument
	if err := json.Unmarshal(mgRaw, &mgDoc); err != nil {
		return false
	}

	roles := s.allRolesInMG(managementGroup)
	if len(roles) == 0 {
		return false
	}

	mgMode := mgDoc.Mode
	if mgMode == "" {
		mgMode = "active_passive"
	}
	for roleName := range roles {
		mode := mgMode
		if rs, ok := mgDoc.Defaults.Roles[roleName]; ok && rs.Mode != "" {
			mode = rs.Mode
		}
		if mode != "active_active" {
			return false
		}
	}
	return true
}

// validatePromote проверяет, что команда promote может безопасно выполниться.
// Возвращает (0, "") если допустима; (httpStatusCode, errorMessage) если заблокирована.
func (s *Server) validatePromote(clusterGroup, managementGroup string) (int, string) {
	groupPrefix := model.ClusterGroup(s.clusterID, clusterGroup)
	children := s.store.ListChildren(groupPrefix)

	if len(children) == 0 {
		return http.StatusBadRequest, fmt.Sprintf("cluster group %q not found or has no management groups", clusterGroup)
	}

	type mgInfo struct {
		managed  bool
		forced   bool
		desired  model.DesiredState
		actual   model.ActualState
		priority int
	}
	infos := make(map[string]mgInfo, len(children))
	targetFound := false

	for _, mg := range children {
		info := mgInfo{}

		if raw, ok := s.store.Get(model.Desired(s.clusterID, clusterGroup, mg)); ok {
			var doc model.DesiredDocument
			if json.Unmarshal(raw, &doc) == nil {
				info.managed = doc.Managed
				info.forced = doc.Forced
				info.desired = doc.State
			}
		}

		if raw, ok := s.store.Get(model.State(s.clusterID, clusterGroup, mg)); ok {
			var doc model.StateDocument
			if json.Unmarshal(raw, &doc) == nil {
				info.actual = doc.State
			}
		}

		if raw, ok := s.store.Get(model.ManagementGroupConfig(s.clusterID, clusterGroup, mg)); ok {
			var doc model.ManagementGroupConfigDocument
			if json.Unmarshal(raw, &doc) == nil {
				info.priority = doc.Priority
			}
		}

		infos[mg] = info
		if mg == managementGroup {
			targetFound = true
		}
	}

	if !targetFound {
		return http.StatusBadRequest, fmt.Sprintf("management group %q not found in cluster group %q", managementGroup, clusterGroup)
	}

	// active_active MG: порядок приоритетов не используется - блокируем только если уже не force-остановлена.
	if s.isMGActiveActiveOnly(clusterGroup, managementGroup) {
		ti := infos[managementGroup]
		if !ti.forced {
			return http.StatusConflict, fmt.Sprintf("cannot promote %q: AA group is already running (use force_passive to stop it)", managementGroup)
		}
		return 0, ""
	}

	// Блокируем promote если целевая группа уже имеет наивысший приоритет и desired=active -
	// вызов promote ошибочно понизил бы ее через activateTarget.
	targetInfo := infos[managementGroup]
	if targetInfo.desired == model.DesiredActive {
		isTop := true
		for mg, info := range infos {
			if mg != managementGroup && info.priority < targetInfo.priority {
				isTop = false
				break
			}
		}
		if isTop {
			return http.StatusConflict, fmt.Sprintf(
				"cannot promote %q: group already has the highest priority and is active",
				managementGroup,
			)
		}
	}

	// Блокируем promote если соседняя AP-группа находится в переходном состоянии.
	// AA-only соседи всегда active по дизайну и не участвуют в AP-переключениях.
	for mg, info := range infos {
		if mg == managementGroup {
			continue
		}
		if s.isMGActiveActiveOnly(clusterGroup, mg) {
			continue
		}
		// Unmanaged сосед с actual=active/promoting: контроллер не может его слить -> split-brain.
		if !info.managed && (info.actual == model.ActualActive || info.actual == model.ActualPromoting) {
			return http.StatusConflict, fmt.Sprintf(
				"cannot promote %q: management group %q is unmanaged (managed=false) with actual=%s - stop it manually or run force_passive first",
				managementGroup, mg, info.actual,
			)
		}
		// Managed сосед в переходном состоянии: кластер уже выполняет переключение.
		if info.managed && (info.actual == model.ActualPromoting || info.actual == model.ActualDemoting) {
			return http.StatusConflict, fmt.Sprintf(
				"cannot promote %q: management group %q is transitioning (actual=%s)",
				managementGroup, mg, info.actual,
			)
		}
	}

	return 0, ""
}

// validateDemote проверяет корректность команды demote.
// В ручном режиме (failover_mode=manual): блокирует только если группа уже passive или кластер в переходе.
// В автоматическом режиме: дополнительно требует наличие доступного пассивного кандидата с health=ok.
// Возвращает (0, "") если допустима; (httpStatusCode, errorMessage) если заблокирована.
func (s *Server) validateDemote(clusterGroup, managementGroup string) (int, string) {
	groupPrefix := model.ClusterGroup(s.clusterID, clusterGroup)
	children := s.store.ListChildren(groupPrefix)

	if len(children) == 0 {
		return http.StatusBadRequest, fmt.Sprintf("cluster group %q not found or has no management groups", clusterGroup)
	}

	targetFound := false
	var targetDesired model.DesiredState
	for _, mg := range children {
		if mg == managementGroup {
			targetFound = true
			if raw, ok := s.store.Get(model.Desired(s.clusterID, clusterGroup, mg)); ok {
				var doc model.DesiredDocument
				if json.Unmarshal(raw, &doc) == nil {
					targetDesired = doc.State
				}
			}
			break
		}
	}

	if !targetFound {
		return http.StatusBadRequest, fmt.Sprintf("management group %q not found in cluster group %q", managementGroup, clusterGroup)
	}

	if targetDesired == model.DesiredPassive {
		return http.StatusConflict, fmt.Sprintf("cannot demote %q: group is already passive", managementGroup)
	}

	// active_active MG: demote не используется - нет замены, нет switchover.
	// Для остановки AA MG используется force_passive.
	if s.isMGActiveActiveOnly(clusterGroup, managementGroup) {
		return http.StatusConflict, fmt.Sprintf(
			"cannot demote %q: active_active group does not participate in promote/demote - use force_passive to stop it",
			managementGroup,
		)
	}

	isManual := s.cgFailoverMode(clusterGroup) == "manual"
	hasCandidate := false

	for _, mg := range children {
		var actual model.ActualState
		var health model.HealthStatus
		if raw, ok := s.store.Get(model.State(s.clusterID, clusterGroup, mg)); ok {
			var st model.StateDocument
			if json.Unmarshal(raw, &st) == nil {
				actual = st.State
				health = st.Health
			}
		}

		if actual == model.ActualPromoting || actual == model.ActualDemoting {
			return http.StatusConflict, fmt.Sprintf(
				"cannot demote %q: management group %q has actual=%s (cluster is transitioning)",
				managementGroup, mg, actual,
			)
		}

		if mg == managementGroup {
			continue
		}

		desRaw, ok := s.store.Get(model.Desired(s.clusterID, clusterGroup, mg))
		if !ok || actual != model.ActualPassive {
			continue
		}
		var des model.DesiredDocument
		if json.Unmarshal(desRaw, &des) != nil || !des.Managed {
			continue
		}
		if health != model.HealthOK {
			continue
		}
		hasCandidate = true
	}

	// В ручном режиме замена не нужна - demote просто останавливает группу.
	if !isManual && !hasCandidate {
		return http.StatusConflict, fmt.Sprintf(
			"cannot demote %q: no available passive managed group with health=ok in cluster group %q",
			managementGroup, clusterGroup,
		)
	}

	return 0, ""
}

// validateDisable проверяет, что целевая группа имеет managed=true.
// Возвращает (0, "") если допустима; (httpStatusCode, errorMessage) если заблокирована.
func (s *Server) validateDisable(clusterGroup, managementGroup string) (int, string) {
	raw, ok := s.store.Get(model.Desired(s.clusterID, clusterGroup, managementGroup))
	if !ok {
		return http.StatusBadRequest, fmt.Sprintf("management group %q not found in cluster group %q", managementGroup, clusterGroup)
	}
	var doc model.DesiredDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return http.StatusInternalServerError, "failed to read desired state"
	}
	if !doc.Managed {
		return http.StatusConflict, fmt.Sprintf("group %q is already unmanaged (managed=false)", managementGroup)
	}
	return 0, ""
}

// validateEnable проверяет, что целевая группа имеет managed=false.
// Возвращает (0, "") если допустима; (httpStatusCode, errorMessage) если заблокирована.
func (s *Server) validateEnable(clusterGroup, managementGroup string) (int, string) {
	raw, ok := s.store.Get(model.Desired(s.clusterID, clusterGroup, managementGroup))
	if !ok {
		return http.StatusBadRequest, fmt.Sprintf("management group %q not found in cluster group %q", managementGroup, clusterGroup)
	}
	var doc model.DesiredDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return http.StatusInternalServerError, "failed to read desired state"
	}
	if doc.Managed {
		return http.StatusConflict, fmt.Sprintf("group %q is already under normal management (managed=true)", managementGroup)
	}
	return 0, ""
}

// validateForcePassive проверяет, что команда force_passive применима.
// Для AA-only MG: разрешается если группа не уже принудительно остановлена (forced=true).
// Для AP MG: требует managed=false и desired=active (исторический смысл команды).
// Возвращает (0, "") если допустима; (httpStatusCode, errorMessage) если заблокирована.
func (s *Server) validateForcePassive(clusterGroup, managementGroup string) (int, string) {
	raw, ok := s.store.Get(model.Desired(s.clusterID, clusterGroup, managementGroup))
	if !ok {
		return http.StatusBadRequest, fmt.Sprintf("management group %q not found in cluster group %q", managementGroup, clusterGroup)
	}
	var doc model.DesiredDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return http.StatusInternalServerError, "failed to read desired state"
	}
	if s.isMGActiveActiveOnly(clusterGroup, managementGroup) {
		if doc.Forced {
			return http.StatusConflict, fmt.Sprintf("group %q is already force-stopped (forced=true)", managementGroup)
		}
		return 0, ""
	}
	if doc.Managed {
		return http.StatusConflict, fmt.Sprintf("force_passive requires managed=false, group %q is under normal management", managementGroup)
	}
	if doc.State != model.DesiredActive {
		return http.StatusConflict, fmt.Sprintf("force_passive requires desired=active, got desired=%s", doc.State)
	}
	return 0, ""
}

// validateUserCommand проверяет параметры команд update_user и delete_user.
func (s *Server) validateUserCommand(r *http.Request, cmdType model.CommandType, targetUsername, newPassword, newRole string) (int, string) {
	if targetUsername == "" {
		return http.StatusBadRequest, "target_username is required"
	}
	callerInfo, _ := r.Context().Value(contextKey{}).(sessionInfo)

	switch cmdType {
	case model.CommandTypeUpdateUser:
		if newPassword == "" && newRole == "" {
			return http.StatusBadRequest, "at least one of new_password or new_role must be provided"
		}
		if newRole != "" {
			switch model.UserRole(newRole) {
			case model.UserRoleAdministrator, model.UserRoleOperator, model.UserRoleViewer:
			default:
				return http.StatusBadRequest, fmt.Sprintf("invalid role %q; valid roles: administrator, operator, viewer", newRole)
			}
			if existing, ok := s.lookupUser(targetUsername); ok {
				// Текущий пользователь не может изменить свою роль
				if strings.EqualFold(targetUsername, callerInfo.Username) && model.UserRole(newRole) != existing.Role {
					return http.StatusConflict, "cannot change your own role"
				}
			}
		}
	case model.CommandTypeDeleteUser:
		// Нельзя удалить себя
		if strings.EqualFold(targetUsername, callerInfo.Username) {
			return http.StatusConflict, "cannot delete yourself"
		}
		// Нельзя удалить последнего пользователя
		users := s.store.Prefix(model.UserKeyRoot(s.clusterID))
		if len(users) <= 1 {
			return http.StatusConflict, "cannot delete the last user"
		}
	}
	return 0, ""
}

func (s *Server) validateRemoveNode(nodeID string) (int, string) {
	if nodeID == "" {
		return http.StatusBadRequest, "node_id is required for remove_node command"
	}
	if _, ok := s.store.Get(model.ConfigNode(s.clusterID, nodeID)); !ok {
		return http.StatusNotFound, fmt.Sprintf("node %q is not registered", nodeID)
	}
	if _, ok := s.store.Get(model.Session(s.clusterID, nodeID)); ok {
		return http.StatusConflict, fmt.Sprintf("node %q is online, stop the agent before removing", nodeID)
	}
	return 0, ""
}

// handleListUsers возвращает список пользователей без хэшей паролей (только administrator).
func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	type userItem struct {
		Username string         `json:"username"`
		Role     model.UserRole `json:"role"`
	}
	raws := s.store.Prefix(model.UserKeyRoot(s.clusterID))
	items := make([]userItem, 0, len(raws))
	for _, raw := range raws {
		var doc model.UserDocument
		if err := json.Unmarshal(raw, &doc); err != nil {
			continue
		}
		items = append(items, userItem{Username: doc.Username, Role: doc.Role})
	}
	sort.Slice(items, func(i, j int) bool {
		return strings.ToLower(items[i].Username) < strings.ToLower(items[j].Username)
	})
	writeJSON(w, http.StatusOK, items)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// requestUser возвращает имя пользователя из контекста запроса.
func requestUser(r *http.Request) string {
	if info, ok := r.Context().Value(contextKey{}).(sessionInfo); ok && info.Username != "" {
		return info.Username
	}
	return "undefined"
}
