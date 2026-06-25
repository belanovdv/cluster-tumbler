// Пакет bootstrap заполняет начальные ключи etcd при запуске агента.
package bootstrap

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"cluster-tumbler/internal/auth"
	"cluster-tumbler/internal/config"
	"cluster-tumbler/internal/etcd"
	"cluster-tumbler/internal/model"

	"go.uber.org/zap"
)

type nodeIdentity struct {
	MachineID string
	IPv4      string
	Hostname  string
}

type Bootstrapper struct {
	cfg      *config.Config
	etcd     *etcd.Client
	log      *zap.Logger
	version  string
	identity *nodeIdentity
}

func New(cfg *config.Config, etcdClient *etcd.Client, log *zap.Logger, version string) *Bootstrapper {
	return &Bootstrapper{
		cfg:     cfg,
		etcd:    etcdClient,
		log:     log,
		version: version,
	}
}

// Init - точка входа для однократной инициализации etcd; запускает все шаги init* по порядку.
func (b *Bootstrapper) Init(ctx context.Context) error {
	b.log.Info("starting bootstrap init")

	if err := b.checkNodeIdentity(ctx); err != nil {
		return err
	}

	if err := b.initClusterConfig(ctx); err != nil {
		return err
	}

	for groupID, groupCfg := range b.cfg.ClusterGroups {
		if err := b.initClusterGroup(ctx, groupID, groupCfg); err != nil {
			return err
		}
	}

	for roleID, roleCfg := range b.cfg.Roles {
		if err := b.initRole(ctx, roleID, roleCfg); err != nil {
			return err
		}
	}

	if err := b.initNode(ctx); err != nil {
		return err
	}

	for _, mgID := range b.cfg.Node.ManagementGroups {
		mgCfg := b.cfg.ManagementGroups[mgID]
		if err := b.initManagementGroup(ctx, mgID, mgCfg); err != nil {
			return err
		}
	}

	if err := b.initConfigUsers(ctx); err != nil {
		return err
	}

	if err := b.initDefaultUser(ctx); err != nil {
		return err
	}

	b.log.Info("bootstrap init completed")

	return nil
}

// initConfigUsers создает пользователей из секции api.users локального конфига.
// Использует TryPutIfAbsent: если пользователь уже есть в etcd — не перезаписывает.
func (b *Bootstrapper) initConfigUsers(ctx context.Context) error {
	for rawUsername, userCfg := range b.cfg.API.Users {
		if rawUsername == "" {
			continue
		}

		role := model.UserRole(userCfg.Role)
		if role != model.UserRoleAdministrator && role != model.UserRoleOperator && role != model.UserRoleViewer {
			return fmt.Errorf("api.users.%s: invalid role %q (valid: administrator, operator, viewer)", rawUsername, userCfg.Role)
		}

		hash, err := auth.HashPassword(userCfg.Password)
		if err != nil {
			return fmt.Errorf("failed to hash password for user %q: %w", rawUsername, err)
		}

		now := time.Now().UTC()
		doc := model.UserDocument{
			Username:     rawUsername,
			PasswordHash: hash,
			Role:         role,
			CreatedAt:    now,
			UpdatedAt:    now,
		}

		data, err := json.Marshal(doc)
		if err != nil {
			return err
		}

		key := model.UserKey(b.cfg.Cluster.ID, auth.UsernameKey(rawUsername))
		created, err := b.etcd.TryPutIfAbsent(ctx, key, data)
		if err != nil {
			return err
		}

		if created {
			b.log.Info("created user from config", zap.String("username", rawUsername), zap.String("role", string(role)))
		}
	}

	return nil
}

// initDefaultUser создает пользователя admin с паролем по умолчанию если его нет в etcd.
// Использует TryPutIfAbsent: если пароль уже был изменен — не перезаписывает.
func (b *Bootstrapper) initDefaultUser(ctx context.Context) error {
	const username = "Admin"
	key := model.UserKey(b.cfg.Cluster.ID, auth.UsernameKey(username))

	hash, err := auth.HashPassword("P@ssw0rd")
	if err != nil {
		return fmt.Errorf("failed to hash default password: %w", err)
	}

	now := time.Now().UTC()
	doc := model.UserDocument{
		Username:     username,
		PasswordHash: hash,
		Role:         model.UserRoleAdministrator,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}

	created, err := b.etcd.TryPutIfAbsent(ctx, key, data)
	if err != nil {
		return err
	}

	if created {
		b.log.Info("created default admin user")
	}

	return nil
}

// checkNodeIdentity определяет идентичность текущего узла и проверяет,
// не занята ли node_id другим физическим узлом.
// При конфликте возвращает ошибку - никаких записей в etcd не производится.
func (b *Bootstrapper) checkNodeIdentity(ctx context.Context) error {
	identity, err := resolveNodeIdentity()
	if err != nil {
		return fmt.Errorf("failed to resolve node identity: %w", err)
	}
	b.identity = identity

	key := model.ConfigNode(b.cfg.Cluster.ID, b.cfg.Node.NodeID)

	items, _, err := b.etcd.GetPrefix(ctx, key)
	if err != nil {
		return fmt.Errorf("failed to read node registration from etcd: %w", err)
	}

	raw, exists := items[key]
	if !exists {
		b.log.Info("node not yet registered, proceeding with init",
			zap.String("node_id", b.cfg.Node.NodeID),
			zap.String("machine_id", identity.MachineID),
			zap.String("ipv4", identity.IPv4),
			zap.String("hostname", identity.Hostname),
		)
		return nil
	}

	var existing model.NodeConfigDocument
	if err := json.Unmarshal(raw, &existing); err != nil {
		return fmt.Errorf("failed to parse existing node registration: %w", err)
	}

	if existing.MachineID != identity.MachineID || existing.Hostname != identity.Hostname {
		return fmt.Errorf(
			"node registration conflict: node_id=%q is already registered by a different machine\n"+
				"  registered: machine_id=%q hostname=%q ipv4=%q\n"+
				"  current:    machine_id=%q hostname=%q ipv4=%q",
			b.cfg.Node.NodeID,
			existing.MachineID, existing.Hostname, existing.IPv4,
			identity.MachineID, identity.Hostname, identity.IPv4,
		)
	}

	b.log.Info("node identity verified, proceeding with init",
		zap.String("node_id", b.cfg.Node.NodeID),
		zap.String("machine_id", identity.MachineID),
		zap.String("ipv4", identity.IPv4),
		zap.String("hostname", identity.Hostname),
	)
	return nil
}

// resolveNodeIdentity определяет machine_id, внешний IPv4 и hostname текущего узла.
func resolveNodeIdentity() (*nodeIdentity, error) {
	raw, err := os.ReadFile("/etc/machine-id")
	if err != nil {
		return nil, fmt.Errorf("read /etc/machine-id: %w", err)
	}
	machineID := strings.TrimSpace(string(raw))
	if machineID == "" {
		return nil, fmt.Errorf("/etc/machine-id is empty")
	}

	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return nil, fmt.Errorf("determine outbound ipv4: %w", err)
	}
	ipv4 := conn.LocalAddr().(*net.UDPAddr).IP.String()
	conn.Close()

	hostname, err := os.Hostname()
	if err != nil {
		return nil, fmt.Errorf("get hostname: %w", err)
	}

	return &nodeIdentity{
		MachineID: machineID,
		IPv4:      ipv4,
		Hostname:  hostname,
	}, nil
}

// initClusterConfig записывает общекластерные параметры в config/_meta.
// Использует TryPutIfAbsent, чтобы значение записал только первый запущенный узел;
// последующие изменения выполняет лидер через API.
func (b *Bootstrapper) initClusterConfig(ctx context.Context) error {
	key := model.ConfigMeta(b.cfg.Cluster.ID)

	doc := model.ClusterConfigDocument{
		ID:                  b.cfg.Cluster.ID,
		Name:                b.cfg.Cluster.Name,
		Version:             b.version,
		FailoverMode:        b.cfg.Cluster.FailoverMode,
		LeaderTTL:           b.cfg.Cluster.LeaderTTL.Duration.String(),
		LeaderRenewInterval: b.cfg.Cluster.LeaderRenewInterval.Duration.String(),
		SessionTTL:          b.cfg.Cluster.SessionTTL.Duration.String(),
		UpdatedAt:           time.Now().UTC(),
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}

	created, err := b.etcd.TryPutIfAbsent(ctx, key, data)
	if err != nil {
		return err
	}

	if created {
		b.log.Info("seeded cluster config", zap.String("key", key))
	}

	return nil
}

// initClusterGroup записывает конфиг отображения для группы кластера.
// Использует Put (не TryPutIfAbsent): имя может меняться при перезапуске.
func (b *Bootstrapper) initClusterGroup(ctx context.Context, groupID string, groupCfg config.ClusterGroupConfig) error {
	key := model.ConfigClusterGroupMeta(b.cfg.Cluster.ID, groupID)

	doc := model.ClusterGroupConfigDocument{
		ID:           groupID,
		Name:         groupCfg.Name,
		FailoverMode: groupCfg.FailoverMode,
		Defaults: model.CGDocumentDefaults{
			ManagementGroups: model.MGDocumentDefaults{
				Mode: groupCfg.Defaults.ManagementGroups.Mode,
			},
		},
		UpdatedAt: time.Now().UTC(),
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}

	if err := b.etcd.Put(ctx, key, data); err != nil {
		return err
	}

	b.log.Info("wrote cluster group config", zap.String("key", key))

	return nil
}

// initRole записывает полное определение роли (акторы + таймауты) в config/roles/{id}.
// Использует TryPutIfAbsent - побеждает первый узел; лидер может переопределить через API.
func (b *Bootstrapper) initRole(ctx context.Context, roleID string, roleCfg config.RoleConfig) error {
	key := model.ConfigRole(b.cfg.Cluster.ID, roleID)

	actors := make(map[string][]string, len(roleCfg.Actors))
	for name, cmd := range roleCfg.Actors {
		actors[name] = []string(cmd)
	}

	doc := model.RoleConfigDocument{
		ID:     roleID,
		Name:   roleCfg.Name,
		Order:  roleCfg.Order,
		Actors: actors,
		Timeouts: model.RoleTimeoutsDocument{
			Exec:           roleCfg.Timeouts.Exec.Duration.String(),
			Converge:       roleCfg.Timeouts.Converge.Duration.String(),
			RetryInterval:  roleCfg.Timeouts.RetryInterval.Duration.String(),
			CheckInterval:  roleCfg.Timeouts.CheckInterval.Duration.String(),
			DetailsMaxSize: roleCfg.Timeouts.DetailsMaxSize,
		},
		UpdatedAt: time.Now().UTC(),
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}

	created, err := b.etcd.TryPutIfAbsent(ctx, key, data)
	if err != nil {
		return err
	}

	if created {
		b.log.Info("seeded role config", zap.String("key", key))
	}

	return nil
}

// initNode записывает конфиг данного узла в config/nodes/{node_id}.
// Использует Put (не TryPutIfAbsent), чтобы изменения имени/членства в
// локальном файле конфига отражались при перезапуске.
func (b *Bootstrapper) initNode(ctx context.Context) error {
	key := model.ConfigNode(b.cfg.Cluster.ID, b.cfg.Node.NodeID)

	var roleSettings map[string]model.NodeRoleSettings
	if len(b.cfg.Node.RoleSettings) > 0 {
		roleSettings = make(map[string]model.NodeRoleSettings, len(b.cfg.Node.RoleSettings))
		for role, rs := range b.cfg.Node.RoleSettings {
			roleSettings[role] = model.NodeRoleSettings{ActorsBaseDir: rs.ActorsBaseDir}
		}
	}

	doc := model.NodeConfigDocument{
		ID:               b.cfg.Node.NodeID,
		Name:             b.cfg.Node.Name,
		Version:          b.version,
		MachineID:        b.identity.MachineID,
		IPv4:             b.identity.IPv4,
		Hostname:         b.identity.Hostname,
		ManagementGroups: b.cfg.Node.ManagementGroups,
		Roles:            b.cfg.Node.Roles,
		RoleSettings:     roleSettings,
		UpdatedAt:        time.Now().UTC(),
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}

	if err := b.etcd.Put(ctx, key, data); err != nil {
		return err
	}

	b.log.Info("wrote node config", zap.String("key", key))

	return nil
}

// initManagementGroup записывает конфиг группы управления и начальное желаемое состояние.
// CG берется из поля ClusterGroup самой MG-конфигурации.
func (b *Bootstrapper) initManagementGroup(ctx context.Context, mgID string, mgCfg config.ManagementGroupConfig) error {
	now := time.Now().UTC()

	configKey := model.ManagementGroupConfig(
		b.cfg.Cluster.ID,
		mgCfg.ClusterGroup,
		mgID,
	)

	configDoc := model.ManagementGroupConfigDocument{
		Name:         mgCfg.Name,
		ClusterGroup: mgCfg.ClusterGroup,
		Mode:         mgCfg.Mode,
		Priority:     mgCfg.Priority,
		UpdatedAt:    now,
	}

	if len(mgCfg.Defaults.Roles) > 0 {
		configDoc.Defaults.Roles = make(map[string]model.RoleModeSetting, len(mgCfg.Defaults.Roles))
		for role, rs := range mgCfg.Defaults.Roles {
			configDoc.Defaults.Roles[role] = model.RoleModeSetting{Mode: rs.Mode}
		}
	}

	if err := b.mergeMGConfig(ctx, configKey, configDoc); err != nil {
		return err
	}

	desired := model.DesiredDocument{
		State:     model.DesiredPassive,
		Managed:   false,
		UpdatedAt: now,
	}

	desiredData, err := json.Marshal(desired)
	if err != nil {
		return err
	}

	desiredKey := model.Desired(
		b.cfg.Cluster.ID,
		mgCfg.ClusterGroup,
		mgID,
	)

	if _, err := b.etcd.TryPutIfAbsent(ctx, desiredKey, desiredData); err != nil {
		return err
	}

	return nil
}

// mergeMGConfig выполняет read-modify-write для ключа конфига MG:
// объединяет defaults.roles из локального конфига и уже записанного в etcd,
// чтобы разные узлы одной MG не затирали active_active роли друг друга.
func (b *Bootstrapper) mergeMGConfig(ctx context.Context, key string, local model.ManagementGroupConfigDocument) error {
	for {
		existing, modRev, exists, err := b.etcd.GetOne(ctx, key)
		if err != nil {
			return err
		}

		merged := local

		if exists {
			var current model.ManagementGroupConfigDocument
			if json.Unmarshal(existing, &current) == nil {
				// Добавляем роли из etcd, которых нет в локальном конфиге.
				for role, setting := range current.Defaults.Roles {
					if _, ok := merged.Defaults.Roles[role]; !ok {
						if merged.Defaults.Roles == nil {
							merged.Defaults.Roles = make(map[string]model.RoleModeSetting)
						}
						merged.Defaults.Roles[role] = setting
					}
				}
			}
		}

		data, err := json.Marshal(merged)
		if err != nil {
			return err
		}

		if !exists {
			created, err := b.etcd.TryPutIfAbsent(ctx, key, data)
			if err != nil {
				return err
			}
			if created {
				b.log.Info("wrote management group config", zap.String("key", key))
				return nil
			}
			// Конкурентная запись другим узлом - перечитываем и мерджим.
			continue
		}

		swapped, err := b.etcd.CompareAndSwap(ctx, key, modRev, data)
		if err != nil {
			return err
		}
		if swapped {
			b.log.Info("merged management group config", zap.String("key", key))
			return nil
		}
		// Конкурентная запись другим узлом - перечитываем и мерджим.
	}
}
