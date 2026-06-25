// Пакет agent запускает воркеры выполнения для каждой пары (management_group, роль).
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"cluster-tumbler/internal/config"
	"cluster-tumbler/internal/etcd"
	"cluster-tumbler/internal/model"
	"cluster-tumbler/internal/store"

	"go.uber.org/zap"
)

// ErrExecFatal возвращается Manager.Run когда воркер роли обнаруживает exec_error.
// Означает конфигурационную ошибку (скрипт не найден / нет прав), требует перезапуска с исправлением.
var ErrExecFatal = fmt.Errorf("actor script cannot be executed: fix config and restart")

// Manager запускает по одному RoleWorker на каждую пару (management_group, роль).
type Manager struct {
	cfg     *config.Config
	store   *store.StateStore
	etcd    *etcd.Client
	log     *zap.Logger
	workers []*RoleWorker
}

func New(
	cfg *config.Config,
	st *store.StateStore,
	etcdClient *etcd.Client,
	log *zap.Logger,
) *Manager {
	m := &Manager{
		cfg:   cfg,
		store: st,
		etcd:  etcdClient,
		log:   log,
	}

	for _, mgID := range cfg.Node.ManagementGroups {
		mgCfg := cfg.ManagementGroups[mgID]
		for _, roleID := range cfg.Node.Roles {
			m.workers = append(m.workers, &RoleWorker{
				cfg:             cfg,
				clusterGroup:    mgCfg.ClusterGroup,
				managementGroup: mgID,
				roleID:          roleID,
				store:           st,
				etcd:            etcdClient,
				fatalCh:         make(chan error, 1),
				log: log.With(
					zap.String("cluster_group", mgCfg.ClusterGroup),
					zap.String("management_group", mgID),
					zap.String("role", roleID),
				),
			})
		}
	}

	return m
}

func (m *Manager) Run(ctx context.Context) error {
	m.log.Info("starting role manager", zap.Int("workers", len(m.workers)))

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		fatal error
	)

	for _, w := range m.workers {
		wg.Add(1)
		go func(w *RoleWorker) {
			defer wg.Done()
			if err := w.Run(ctx); err != nil && err != context.Canceled {
				mu.Lock()
				if fatal == nil {
					fatal = err
				}
				mu.Unlock()
				cancel()
			}
		}(w)
	}

	wg.Wait()
	m.log.Info("role manager stopped")

	if fatal != nil {
		return fatal
	}
	return ctx.Err()
}

// RoleWorker управляет сходимостью одной роли на данном узле в рамках одной management group.
// Читает desired из per-role ключа (выставляется контроллером при упорядоченном переключении),
// при его отсутствии - из MG-уровневого desired.
type RoleWorker struct {
	cfg             *config.Config
	clusterGroup    string
	managementGroup string
	roleID          string
	store           *store.StateStore
	etcd            *etcd.Client
	log             *zap.Logger
	fatalCh         chan error // буферизован (1); execute() пишет при fatal, Run() читает и завершается

	lastActual  model.ActualState
	lastDesired model.DesiredState
	lastManaged bool
	lastForced  bool
	lastCheckAt time.Time

	mu                sync.Mutex
	execCancel        context.CancelFunc
	execDone          chan struct{}
	convergeFailedFor model.DesiredState // под mu: retry запрещен до смены desired
}

func (w *RoleWorker) Run(ctx context.Context) error {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			if err := w.tick(ctx); err != nil {
				return err
			}
		case err := <-w.fatalCh:
			w.cancelCurrent()
			return err
		case <-ctx.Done():
			w.cancelCurrent()
			return ctx.Err()
		}
	}
}

func (w *RoleWorker) tick(ctx context.Context) error {
	desired, managed, forced, ok := w.readDesired()
	if !ok {
		return nil
	}

	now := time.Now()
	checkInterval := w.checkInterval()

	if desired != w.lastDesired || managed != w.lastManaged || forced != w.lastForced {
		w.log.Info("desired changed",
			zap.String("desired", string(desired)),
			zap.String("previous", string(w.lastDesired)),
			zap.Bool("managed", managed),
			zap.Bool("forced", forced),
		)
		w.lastDesired = desired
		w.lastManaged = managed
		w.lastForced = forced
		w.lastCheckAt = now
		w.mu.Lock()
		w.convergeFailedFor = ""
		w.mu.Unlock()
		w.startExecution(ctx, desired, managed, forced)
		return nil
	}

	if w.lastCheckAt.IsZero() || now.Sub(w.lastCheckAt) >= checkInterval {
		w.mu.Lock()
		running := w.execDone != nil && !isChanClosed(w.execDone)
		convergeFailed := w.convergeFailedFor == desired
		w.mu.Unlock()
		if !running && !convergeFailed {
			w.lastCheckAt = now
			w.startExecution(ctx, desired, managed, forced)
		}
	}

	return nil
}

func (w *RoleWorker) startExecution(parent context.Context, desired model.DesiredState, managed bool, forced bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.execCancel != nil {
		w.execCancel()
		w.execCancel = nil
	}

	ctx, cancel := context.WithCancel(parent)
	w.execCancel = cancel
	done := make(chan struct{})
	w.execDone = done

	go func() {
		defer func() {
			cancel()
			close(done)
		}()
		w.execute(ctx, desired, managed, forced)
	}()
}

func (w *RoleWorker) cancelCurrent() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.execCancel != nil {
		w.execCancel()
		w.execCancel = nil
	}
}

func (w *RoleWorker) execute(ctx context.Context, desired model.DesiredState, managed bool, forced bool) {
	if w.etcd.SessionLeaseID() == 0 {
		if err := w.waitForSessionLease(ctx); err != nil {
			return
		}
	}

	roleCfg, ok := w.cfg.Roles[w.roleID]
	if !ok {
		status := RoleStatus{
			State:  string(model.ActualFailed),
			Health: string(model.HealthFailed),
			Details: map[string]any{
				"message": fmt.Sprintf("role %q is not defined in config", w.roleID),
			},
		}
		w.writeRoleStatus(ctx, status, managed)
		return
	}

	executor := &RoleExecutor{
		Runner: &RoleExecActorRunner{
			Timeout:        roleCfg.Timeouts.Exec.Duration,
			DetailsMaxSize: roleCfg.Timeouts.DetailsMaxSize,
			Log:            w.log,
		},
		Actors:        toExecutorActors(roleCfg.Actors, w.cfg, w.roleID),
		Converge:      roleCfg.Timeouts.Converge.Duration,
		RetryInterval: roleCfg.Timeouts.RetryInterval.Duration,
	}

	req := RoleRequest{
		ClusterGroup:    w.clusterGroup,
		ManagementGroup: w.managementGroup,
		NodeID:          w.cfg.Node.NodeID,
		Role:            w.roleID,
		Desired:         string(desired),
	}

	isActiveActive := w.roleMode() == "active_active"

	onTransition := func(s RoleStatus) {
		writeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		w.writeRoleStatus(writeCtx, s, true)
	}

	var status RoleStatus
	if !managed {
		if isActiveActive {
			// active_active роль всегда работает в active независимо от desired.
			// Зондируем active чтобы корректно отражать реальное состояние сервиса.
			activeReq := req
			activeReq.Desired = string(model.DesiredActive)
			status = executor.ReconcileDisabled(ctx, activeReq)
		} else {
			status = executor.ReconcileDisabled(ctx, req)
		}
	} else if isActiveActive && !forced {
		status = executor.ReconcileStayActive(ctx, req, onTransition)
	} else {
		status = executor.Reconcile(ctx, req, onTransition)
	}

	if status.Fatal {
		errDetail := ""
		if e, ok := status.Details["error"]; ok {
			errDetail = fmt.Sprintf("%v", e)
		}
		w.log.Error("actor script cannot be executed - shutting down",
			zap.String("error", errDetail),
		)
		writeCtx, writeCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer writeCancel()
		w.writeRoleStatus(writeCtx, status, managed)
		select {
		case w.fatalCh <- ErrExecFatal:
		default: // уже есть ожидающая ошибка
		}
		return
	}

	if ctx.Err() != nil {
		return
	}

	w.mu.Lock()
	if status.ConvergeFailed {
		w.convergeFailedFor = desired
	} else if w.convergeFailedFor == desired {
		w.convergeFailedFor = ""
	}
	w.mu.Unlock()

	if model.ActualState(status.State) != w.lastActual {
		w.log.Info("role actual state changed",
			zap.String("desired", string(desired)),
			zap.Bool("managed", managed),
			zap.String("actual", status.State),
			zap.String("health", status.Health),
		)
		w.lastActual = model.ActualState(status.State)
	}

	// При managed=false для non-active_active ролей не пишем failed: наблюдательное зондирование,
	// а не сбой перехода. Запись failed может ввести контроллер в заблуждение.
	// Для active_active ролей пишем всегда: зондируем active, поэтому failed означает реальный сбой.
	if managed || isActiveActive || model.ActualState(status.State) != model.ActualFailed {
		w.writeRoleStatus(ctx, status, managed)
	}
}

// readDesired читает desired для данной роли: сначала per-role ключ (выставляется контроллером
// при упорядоченном переключении), при отсутствии - MG-уровневый ключ.
func (w *RoleWorker) readDesired() (state model.DesiredState, managed bool, forced bool, ok bool) {
	// per-role desired (приоритет: контроллер управляет конкретной ролью при switchover)
	perRoleKey := model.RoleDesired(
		w.cfg.Cluster.ID,
		w.clusterGroup,
		w.managementGroup,
		w.cfg.Node.NodeID,
		w.roleID,
	)
	if raw, exists := w.store.Get(perRoleKey); exists {
		var doc model.DesiredDocument
		if json.Unmarshal(raw, &doc) == nil {
			return doc.State, doc.Managed, doc.Forced, true
		}
	}

	// fallback: MG-уровневый desired
	mgKey := model.Desired(w.cfg.Cluster.ID, w.clusterGroup, w.managementGroup)
	raw, exists := w.store.Get(mgKey)
	if !exists {
		return "", false, false, false
	}
	var doc model.DesiredDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		w.log.Warn("failed to decode mg desired", zap.String("key", mgKey), zap.Error(err))
		return "", false, false, false
	}
	return doc.State, doc.Managed, doc.Forced, true
}

// roleMode возвращает режим роли (active_active / active_passive) из конфига MG в store.
func (w *RoleWorker) roleMode() string {
	raw, ok := w.store.Get(model.ManagementGroupConfig(w.cfg.Cluster.ID, w.clusterGroup, w.managementGroup))
	if !ok {
		return "active_passive"
	}
	var doc model.ManagementGroupConfigDocument
	if json.Unmarshal(raw, &doc) != nil {
		return "active_passive"
	}
	if rs, ok := doc.Defaults.Roles[w.roleID]; ok && rs.Mode != "" {
		return rs.Mode
	}
	if doc.Mode != "" {
		return doc.Mode
	}
	return "active_passive"
}

func (w *RoleWorker) writeRoleStatus(ctx context.Context, status RoleStatus, managed bool) {
	leaseID := w.etcd.SessionLeaseID()
	if leaseID == 0 {
		w.log.Warn("cannot write role state without session lease")
		return
	}

	stateKey := model.RoleState(
		w.cfg.Cluster.ID,
		w.clusterGroup,
		w.managementGroup,
		w.cfg.Node.NodeID,
		w.roleID,
	)

	actualState := toActualState(status.State)
	healthStatus := toHealthStatus(status.Health)
	details := detailsToString(status.Details)

	if !hasStateChanged(w.store, stateKey, actualState, healthStatus, details, managed) {
		return
	}

	doc := model.StateDocument{
		State:     actualState,
		Health:    healthStatus,
		UpdatedAt: time.Now().UTC(),
		Details:   details,
	}

	data, err := json.Marshal(doc)
	if err != nil {
		w.log.Error("failed to marshal role state", zap.Error(err))
		return
	}

	w.log.Debug("writing role state",
		zap.String("state", string(doc.State)),
		zap.String("health", string(doc.Health)),
		zap.Int64("lease_id", int64(leaseID)),
	)

	if err := w.etcd.PutWithLease(ctx, stateKey, data, leaseID); err != nil {
		logEtcdWriteError(w.log, "failed to write role state", stateKey, err)
	}
}

func (w *RoleWorker) waitForSessionLease(ctx context.Context) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if w.etcd.SessionLeaseID() != 0 {
				return nil
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (w *RoleWorker) checkInterval() time.Duration {
	if rc, ok := w.cfg.Roles[w.roleID]; ok && rc.Timeouts.CheckInterval.Duration > 0 {
		return rc.Timeouts.CheckInterval.Duration
	}
	return 5 * time.Second
}

// toExecutorActors преобразует config.RoleActors в карту исполнителя, разрешая путь исполняемого файла.
func toExecutorActors(src config.RoleActors, cfg *config.Config, role string) map[ActorName][]string {
	out := make(map[ActorName][]string, len(src))
	for name, command := range src {
		cmd := []string(command)
		if len(cmd) > 0 {
			cmd[0] = cfg.ResolveActorPathForRole(role, cmd[0])
		}
		out[ActorName(name)] = cmd
	}
	return out
}

func toActualState(state string) model.ActualState {
	switch state {
	case string(model.ActualActive):
		return model.ActualActive
	case string(model.ActualPassive):
		return model.ActualPassive
	case string(model.ActualPromoting):
		return model.ActualPromoting
	case string(model.ActualDemoting):
		return model.ActualDemoting
	case string(model.ActualFailed):
		return model.ActualFailed
	default:
		return model.ActualFailed
	}
}

func toHealthStatus(status string) model.HealthStatus {
	switch status {
	case string(model.HealthOK):
		return model.HealthOK
	case string(model.HealthWarning):
		return model.HealthWarning
	case string(model.HealthFailed):
		return model.HealthFailed
	default:
		return model.HealthFailed
	}
}

func logEtcdWriteError(log *zap.Logger, msg, key string, err error) {
	if err == context.Canceled {
		log.Debug(msg, zap.String("key", key), zap.Error(err))
		return
	}
	log.Error(msg, zap.String("key", key), zap.Error(err))
}

// isChanClosed возвращает true если канал ch закрыт, не блокируясь.
func isChanClosed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func detailsToString(details map[string]any) string {
	if len(details) == 0 {
		return ""
	}
	data, err := json.Marshal(details)
	if err != nil {
		return fmt.Sprintf(`{"error":"failed to marshal details","marshal_error":%q}`, err.Error())
	}
	return string(data)
}

// hasStateChanged проверяет нужно ли записывать новое состояние, избегая лишних записей в etcd.
func hasStateChanged(st *store.StateStore, key string, state model.ActualState, health model.HealthStatus, details string, managed bool) bool {
	raw, ok := st.Get(key)
	if !ok {
		return true
	}
	var current model.StateDocument
	if err := json.Unmarshal(raw, &current); err != nil {
		return true
	}
	if current.State != state || current.Health != health {
		return true
	}
	if current.Details == details {
		return false
	}
	return managed && (state == model.ActualPromoting || state == model.ActualDemoting)
}
