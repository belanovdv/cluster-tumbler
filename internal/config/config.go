// Пакет config загружает и валидирует YAML-конфиг агента и применяет переопределения из etcd.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cluster-tumbler/internal/logging"
	"cluster-tumbler/internal/model"

	"gopkg.in/yaml.v3"
)

type Duration struct {
	time.Duration
}

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var raw string
	if err := value.Decode(&raw); err != nil {
		return err
	}

	parsed, err := time.ParseDuration(raw)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", raw, err)
	}

	d.Duration = parsed
	return nil
}

type Config struct {
	Etcd             EtcdConfig                       `yaml:"etcd"`
	Logger           logging.Config                   `yaml:"logger"`
	API              APIConfig                        `yaml:"api"`
	Cluster          ClusterConfig                    `yaml:"cluster"`
	ClusterGroups    map[string]ClusterGroupConfig    `yaml:"cluster_groups"`
	Node             NodeConfig                       `yaml:"node"`
	ManagementGroups map[string]ManagementGroupConfig `yaml:"management_groups"`
	Roles            RolesMap                         `yaml:"roles"`
}

type EtcdConfig struct {
	Endpoints     []string `yaml:"endpoints"`
	DialTimeout   Duration `yaml:"dial_timeout"`
	RetryInterval Duration `yaml:"retry_interval"`
}

type APIConfig struct {
	Listen        string                `yaml:"listen"`
	CertFile      string                `yaml:"cert_file"`
	KeyFile       string                `yaml:"key_file"`
	CAFile        string                `yaml:"ca_file"`
	SessionTTL    Duration              `yaml:"session_ttl"`
	SessionMaxTTL Duration              `yaml:"session_max_ttl"`
	Users         map[string]UserConfig `yaml:"users"`
}

// UserConfig описывает пользователя, созданного из локального конфига при первом запуске.
type UserConfig struct {
	Password string `yaml:"password"`
	Role     string `yaml:"role"`
}

type ClusterConfig struct {
	ID                  string         `yaml:"id"`
	Name                string         `yaml:"name"`
	FailoverMode        string         `yaml:"-"` // computed from Defaults.ClusterGroups.FailoverMode
	Defaults            ClusterDefaults `yaml:"defaults"`
	LeaderTTL           Duration        `yaml:"leader_ttl"`
	LeaderRenewInterval Duration        `yaml:"leader_renew_interval"`
	SessionTTL          Duration        `yaml:"session_ttl"`
}

// ClusterDefaults содержит настройки по умолчанию для дочерних элементов кластера.
type ClusterDefaults struct {
	ClusterGroups CGDefaultSettings `yaml:"cluster_groups"`
}

// CGDefaultSettings содержит настройки по умолчанию для кластерных групп.
type CGDefaultSettings struct {
	FailoverMode string `yaml:"failover_mode"`
}

type ClusterGroupConfig struct {
	Name         string               `yaml:"name"`
	FailoverMode string               `yaml:"failover_mode"`
	Defaults     ClusterGroupDefaults `yaml:"defaults"`
}

// ClusterGroupDefaults содержит настройки по умолчанию для дочерних элементов кластерной группы.
type ClusterGroupDefaults struct {
	ManagementGroups MGDefaultSettings `yaml:"management_groups"`
}

// MGDefaultSettings содержит настройки по умолчанию для групп управления.
type MGDefaultSettings struct {
	Mode string `yaml:"mode"`
}

type RoleGroupSetting struct {
	Mode string `yaml:"mode"` // "active_passive" или "active_active"
}

type NodeConfig struct {
	NodeID            string                      `yaml:"node_id"`
	Name              string                      `yaml:"name"`
	ActorsBaseDir     string                      `yaml:"actors_base_dir"`
	DisableAPI        bool                        `yaml:"disable_api"`
	DisableController bool                        `yaml:"disable_controller"`
	ManagementGroups  []string                    `yaml:"management_groups"`
	Roles             []string                    `yaml:"roles"`
	RoleSettings      map[string]NodeRoleSettings `yaml:"role_settings"`
}

// NodeRoleSettings хранит локальные настройки роли для конкретного узла (только путь к акторам).
type NodeRoleSettings struct {
	ActorsBaseDir string `yaml:"actors_base_dir"`
}

// MGConfigDefaults хранит настройки по умолчанию для дочерних элементов группы управления.
type MGConfigDefaults struct {
	Roles map[string]RoleGroupSetting `yaml:"roles"`
}

type ManagementGroupConfig struct {
	Name         string           `yaml:"name"`
	ClusterGroup string           `yaml:"cluster_group"`
	Mode         string           `yaml:"mode"`
	Priority     int              `yaml:"priority"`
	Defaults     MGConfigDefaults `yaml:"defaults"`
}

// RoleMode возвращает режим роли в данной группе управления.
// Проверяет defaults.roles для роли, затем Mode группы, затем возвращает "active_passive".
func (m ManagementGroupConfig) RoleMode(role string) string {
	if rs, ok := m.Defaults.Roles[role]; ok && rs.Mode != "" {
		return rs.Mode
	}
	if m.Mode != "" {
		return m.Mode
	}
	return "active_passive"
}

type RoleConfig struct {
	Name     string       `yaml:"name"`
	Order    int          `yaml:"order"`
	Actors   RoleActors   `yaml:"actors"`
	Timeouts RoleTimeouts `yaml:"timeouts"`
}

// RoleGroupTimeout returns the maximum combined timeout (check_interval + converge + exec)
// for the given role IDs. Returns 30s if no matching roles are found.
func RoleGroupTimeout(roleIDs []string, roles RolesMap) time.Duration {
	var maxT time.Duration
	for _, id := range roleIDs {
		rc, ok := roles[id]
		if !ok {
			continue
		}
		t := rc.Timeouts.CheckInterval.Duration +
			rc.Timeouts.Converge.Duration +
			rc.Timeouts.Exec.Duration
		if t > maxT {
			maxT = t
		}
	}
	if maxT == 0 {
		return 30 * time.Second
	}
	return maxT
}

// ActorCommand - список argv для исполняемого файла актора. Принимает как строку YAML ("./script.sh arg"),
// так и последовательность YAML (["./script.sh", "arg"]).
type ActorCommand []string

func (a *ActorCommand) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		var raw string
		if err := value.Decode(&raw); err != nil {
			return err
		}
		*a = strings.Fields(raw)
		return nil
	case yaml.SequenceNode:
		var list []string
		if err := value.Decode(&list); err != nil {
			return err
		}
		*a = list
		return nil
	}
	return fmt.Errorf("actor command must be a string or a list")
}

// RoleActors отображает имя актора на список argv команды.
type RoleActors map[string]ActorCommand

// RolesMap - карта конфигураций ролей, поддерживающая зарезервированный ключ "defaults" в YAML.
// Если "defaults" присутствует, он применяется как база для каждой роли, а значения
// конкретной роли имеют приоритет над defaults (нулевое значение = наследование).
type RolesMap map[string]RoleConfig

// UnmarshalYAML извлекает опциональный ключ "defaults" и применяет его как базу для каждой записи роли.
func (m *RolesMap) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.MappingNode {
		return fmt.Errorf("roles must be a YAML mapping")
	}

	raw := make(map[string]*yaml.Node, len(value.Content)/2)
	for i := 0; i+1 < len(value.Content); i += 2 {
		raw[value.Content[i].Value] = value.Content[i+1]
	}

	var defaults RoleConfig
	if node, ok := raw["defaults"]; ok {
		if err := node.Decode(&defaults); err != nil {
			return fmt.Errorf("roles.defaults: %w", err)
		}
	}

	result := make(RolesMap, len(raw))
	for key, node := range raw {
		if key == "defaults" {
			continue
		}
		var role RoleConfig
		if err := node.Decode(&role); err != nil {
			return fmt.Errorf("roles.%s: %w", key, err)
		}
		result[key] = applyRoleDefaults(role, defaults)
	}

	*m = result
	return nil
}

// applyRoleDefaults заполняет нулевые поля role из def (карта акторов и каждый таймаут по отдельности).
func applyRoleDefaults(role, def RoleConfig) RoleConfig {
	if role.Order == 0 {
		role.Order = def.Order
	}
	if role.Order == 0 {
		role.Order = 999
	}
	if len(role.Actors) == 0 && len(def.Actors) > 0 {
		actors := make(RoleActors, len(def.Actors))
		for k, v := range def.Actors {
			cmd := make(ActorCommand, len(v))
			copy(cmd, v)
			actors[k] = cmd
		}
		role.Actors = actors
	}
	if role.Timeouts.Exec.Duration == 0 {
		role.Timeouts.Exec = def.Timeouts.Exec
	}
	if role.Timeouts.Converge.Duration == 0 {
		role.Timeouts.Converge = def.Timeouts.Converge
	}
	if role.Timeouts.RetryInterval.Duration == 0 {
		role.Timeouts.RetryInterval = def.Timeouts.RetryInterval
	}
	if role.Timeouts.CheckInterval.Duration == 0 {
		role.Timeouts.CheckInterval = def.Timeouts.CheckInterval
	}
	if role.Timeouts.DetailsMaxSize == 0 {
		role.Timeouts.DetailsMaxSize = def.Timeouts.DetailsMaxSize
	}
	return role
}

type RoleTimeouts struct {
	Exec           Duration `yaml:"exec"`
	Converge       Duration `yaml:"converge"`
	RetryInterval  Duration `yaml:"retry_interval"`
	CheckInterval  Duration `yaml:"check_interval"`
	DetailsMaxSize int      `yaml:"details_max_size"`
}

// EtcdSnapshot содержит документы конфигурации, загруженные из etcd, для использования в Merge.
type EtcdSnapshot struct {
	Cluster          *model.ClusterConfigDocument
	ClusterGroups    map[string]*model.ClusterGroupConfigDocument
	Roles            map[string]*model.RoleConfigDocument
	ManagementGroups map[string]*model.ManagementGroupConfigDocument
	Node             *model.NodeConfigDocument
}

// Merge возвращает новый *Config, в котором непустые значения из etcd переопределяют локальные.
// Поля, специфичные для узла (etcd endpoints, api listen, logger, node_id, actors_base_dir),
// всегда берутся из локального конфига.
func Merge(local *Config, snap *EtcdSnapshot) *Config {
	if snap == nil {
		return local
	}

	merged := *local

	// Глубокое копирование ClusterGroups
	merged.ClusterGroups = make(map[string]ClusterGroupConfig, len(local.ClusterGroups))
	for k, v := range local.ClusterGroups {
		merged.ClusterGroups[k] = v
	}

	// Глубокое копирование Roles
	merged.Roles = make(RolesMap, len(local.Roles))
	for k, v := range local.Roles {
		actors := make(RoleActors, len(v.Actors))
		for ak, av := range v.Actors {
			cmd := make(ActorCommand, len(av))
			copy(cmd, av)
			actors[ak] = cmd
		}
		v.Actors = actors
		merged.Roles[k] = v
	}

	// Глубокое копирование ManagementGroups
	merged.ManagementGroups = make(map[string]ManagementGroupConfig, len(local.ManagementGroups))
	for mg, mgCfg := range local.ManagementGroups {
		merged.ManagementGroups[mg] = mgCfg
	}

	// Глубокое копирование Node.ManagementGroups и Roles
	merged.Node.ManagementGroups = make([]string, len(local.Node.ManagementGroups))
	copy(merged.Node.ManagementGroups, local.Node.ManagementGroups)
	merged.Node.Roles = make([]string, len(local.Node.Roles))
	copy(merged.Node.Roles, local.Node.Roles)

	// Применение конфига кластера из etcd
	if c := snap.Cluster; c != nil {
		if c.Name != "" {
			merged.Cluster.Name = c.Name
		}
		if c.FailoverMode != "" {
			merged.Cluster.FailoverMode = c.FailoverMode
		}
		if d, err := time.ParseDuration(c.LeaderTTL); err == nil && d > 0 {
			merged.Cluster.LeaderTTL = Duration{Duration: d}
		}
		if d, err := time.ParseDuration(c.LeaderRenewInterval); err == nil && d > 0 {
			merged.Cluster.LeaderRenewInterval = Duration{Duration: d}
		}
		if d, err := time.ParseDuration(c.SessionTTL); err == nil && d > 0 {
			merged.Cluster.SessionTTL = Duration{Duration: d}
		}
	}

	// Применение групп кластера из etcd
	for id, groupDoc := range snap.ClusterGroups {
		g := merged.ClusterGroups[id]
		if groupDoc.Name != "" {
			g.Name = groupDoc.Name
		}
		if groupDoc.FailoverMode != "" {
			g.FailoverMode = groupDoc.FailoverMode
		}
		if groupDoc.Defaults.ManagementGroups.Mode != "" {
			g.Defaults.ManagementGroups.Mode = groupDoc.Defaults.ManagementGroups.Mode
		}
		merged.ClusterGroups[id] = g
	}

	// Применение ролей из etcd
	for id, roleDoc := range snap.Roles {
		role := merged.Roles[id]
		if roleDoc.Name != "" {
			role.Name = roleDoc.Name
		}
		if len(roleDoc.Actors) > 0 {
			role.Actors = make(RoleActors, len(roleDoc.Actors))
			for k, v := range roleDoc.Actors {
				role.Actors[k] = ActorCommand(v)
			}
		}
		t := roleDoc.Timeouts
		if d, err := time.ParseDuration(t.Exec); err == nil && d > 0 {
			role.Timeouts.Exec = Duration{Duration: d}
		}
		if d, err := time.ParseDuration(t.Converge); err == nil && d > 0 {
			role.Timeouts.Converge = Duration{Duration: d}
		}
		if d, err := time.ParseDuration(t.RetryInterval); err == nil && d > 0 {
			role.Timeouts.RetryInterval = Duration{Duration: d}
		}
		if d, err := time.ParseDuration(t.CheckInterval); err == nil && d > 0 {
			role.Timeouts.CheckInterval = Duration{Duration: d}
		}
		if t.DetailsMaxSize > 0 {
			role.Timeouts.DetailsMaxSize = t.DetailsMaxSize
		}
		// Order: принимаем из etcd если там записано значение; иначе применяем дефолт 999.
		// Узлы без config.roles.yaml получают роли только из etcd со значением order=0 (старые данные).
		if roleDoc.Order > 0 {
			role.Order = roleDoc.Order
		}
		if role.Order == 0 {
			role.Order = 999
		}
		merged.Roles[id] = role
	}

	// Применение групп управления из etcd: обновляем только Priority.
	// Roles всегда берутся из локального конфига: в многоузловой MG разные узлы
	// управляют разными подмножествами ролей и не должны перезаписывать роли друг друга.
	for mg, mgDoc := range snap.ManagementGroups {
		mgCfg := merged.ManagementGroups[mg]
		if mgDoc.Priority > 0 {
			mgCfg.Priority = mgDoc.Priority
		}
		merged.ManagementGroups[mg] = mgCfg
	}

	// Применение конфига узла из etcd: только имя узла (ManagementGroups и Roles всегда из локального конфига)
	if n := snap.Node; n != nil {
		if n.Name != "" {
			merged.Node.Name = n.Name
		}
	}

	return &merged
}

// MergeAndValidate объединяет локальный конфиг со снимком etcd и валидирует результат.
// При конфликте возвращает ошибку - вызывающий код должен завершить работу.
func MergeAndValidate(local *Config, snap *EtcdSnapshot) (*Config, error) {
	merged := Merge(local, snap)
	if err := validate(merged); err != nil {
		return nil, err
	}
	if err := validateReferences(merged); err != nil {
		return nil, err
	}
	return merged, nil
}

// ResolveActorPath разрешает путь исполняемого файла актора относительно Node.ActorsBaseDir.
// Абсолютные пути возвращаются без изменений. Относительные пути объединяются с базовым.
// Если ActorsBaseDir пустой, путь возвращается без изменений (относительно CWD).
func (cfg *Config) ResolveActorPath(execPath string) string {
	if cfg.Node.ActorsBaseDir == "" || filepath.IsAbs(execPath) {
		return execPath
	}
	return filepath.Join(cfg.Node.ActorsBaseDir, execPath)
}

// ResolveActorPathForRole разрешает путь актора с учетом переопределения базовой директории для конкретной роли.
// Проверяет Node.RoleSettings[role].ActorsBaseDir, затем Node.ActorsBaseDir.
func (cfg *Config) ResolveActorPathForRole(role, execPath string) string {
	if filepath.IsAbs(execPath) {
		return execPath
	}
	if cfg.Node.RoleSettings != nil {
		if rs, ok := cfg.Node.RoleSettings[role]; ok && rs.ActorsBaseDir != "" {
			return filepath.Join(rs.ActorsBaseDir, execPath)
		}
	}
	if cfg.Node.ActorsBaseDir != "" {
		return filepath.Join(cfg.Node.ActorsBaseDir, execPath)
	}
	return execPath
}

// LoadMultiple загружает и сливает несколько YAML-файлов конфигурации.
// Правила слияния:
//   - Секции node, api, logger: только один файл может их объявлять.
//   - Карты cluster_groups, roles, management_groups: объединение; конфликт если один ключ в двух файлах.
//   - etcd.endpoints: объединение списков; dial_timeout/retry_interval - конфликт если оба ненулевые.
//   - Скалярные поля cluster: конфликт если оба ненулевые.
func LoadMultiple(paths []string) (*Config, error) {
	if len(paths) == 0 {
		return nil, errors.New("at least one config file is required")
	}

	acc := &Config{}
	ownership := make(map[string]string) // ключ поля -> файл, первым его задавший

	for _, p := range paths {
		cfg, sections, err := loadRaw(p)
		if err != nil {
			return nil, err
		}
		if err := mergeRaw(acc, ownership, cfg, sections, p); err != nil {
			return nil, err
		}
	}

	applyDefaults(acc)

	if err := resolveTLSPaths(acc); err != nil {
		return nil, err
	}

	if err := validate(acc); err != nil {
		return nil, err
	}

	return acc, nil
}

// loadRaw читает YAML-файл в Config без применения defaults.
// Возвращает Config и множество ключей верхнего уровня, присутствующих в файле.
func loadRaw(path string) (*Config, map[string]bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}

	sections := make(map[string]bool)
	if doc.Kind == yaml.DocumentNode && len(doc.Content) > 0 {
		mapping := doc.Content[0]
		for i := 0; i+1 < len(mapping.Content); i += 2 {
			sections[mapping.Content[i].Value] = true
		}
	}

	var cfg Config
	if err := doc.Decode(&cfg); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}

	return &cfg, sections, nil
}

// mergeRaw вливает поля из next в acc согласно правилам слияния.
// ownership отслеживает какой файл первым задал каждое поле.
func mergeRaw(acc *Config, ownership map[string]string, next *Config, sections map[string]bool, nextPath string) error {

	// Эксклюзивные секции: только один файл может их объявить целиком
	for _, sec := range []string{"node", "api", "logger"} {
		if !sections[sec] {
			continue
		}
		if prev := ownership[sec]; prev != "" {
			return fmt.Errorf("section %q already declared in %q, cannot redeclare in %q", sec, prev, nextPath)
		}
		ownership[sec] = nextPath
		switch sec {
		case "node":
			acc.Node = next.Node
		case "api":
			acc.API = next.API
		case "logger":
			acc.Logger = next.Logger
		}
	}

	// etcd: endpoints объединяются, скалярные поля конфликтуют
	if sections["etcd"] {
		acc.Etcd.Endpoints = append(acc.Etcd.Endpoints, next.Etcd.Endpoints...)
		if err := mergeScalarDuration("etcd.dial_timeout", &acc.Etcd.DialTimeout, next.Etcd.DialTimeout, ownership, nextPath); err != nil {
			return err
		}
		if err := mergeScalarDuration("etcd.retry_interval", &acc.Etcd.RetryInterval, next.Etcd.RetryInterval, ownership, nextPath); err != nil {
			return err
		}
	}

	// cluster: скалярные поля конфликтуют
	if sections["cluster"] {
		if err := mergeScalarString("cluster.id", &acc.Cluster.ID, next.Cluster.ID, ownership, nextPath); err != nil {
			return err
		}
		if err := mergeScalarString("cluster.name", &acc.Cluster.Name, next.Cluster.Name, ownership, nextPath); err != nil {
			return err
		}
		if err := mergeScalarString("cluster.defaults.cluster_groups.failover_mode", &acc.Cluster.Defaults.ClusterGroups.FailoverMode, next.Cluster.Defaults.ClusterGroups.FailoverMode, ownership, nextPath); err != nil {
			return err
		}
		if err := mergeScalarDuration("cluster.leader_ttl", &acc.Cluster.LeaderTTL, next.Cluster.LeaderTTL, ownership, nextPath); err != nil {
			return err
		}
		if err := mergeScalarDuration("cluster.leader_renew_interval", &acc.Cluster.LeaderRenewInterval, next.Cluster.LeaderRenewInterval, ownership, nextPath); err != nil {
			return err
		}
		if err := mergeScalarDuration("cluster.session_ttl", &acc.Cluster.SessionTTL, next.Cluster.SessionTTL, ownership, nextPath); err != nil {
			return err
		}
	}

	// cluster_groups: объединение карты групп кластера
	if sections["cluster_groups"] {
		if acc.ClusterGroups == nil {
			acc.ClusterGroups = make(map[string]ClusterGroupConfig)
		}
		for id, g := range next.ClusterGroups {
			key := "cluster_groups." + id
			if prev := ownership[key]; prev != "" {
				return fmt.Errorf("conflict: cluster_groups[%q] defined in %q and %q", id, prev, nextPath)
			}
			acc.ClusterGroups[id] = g
			ownership[key] = nextPath
		}
	}

	// management_groups: объединение карты групп управления
	if sections["management_groups"] {
		if acc.ManagementGroups == nil {
			acc.ManagementGroups = make(map[string]ManagementGroupConfig)
		}
		for mg, mgCfg := range next.ManagementGroups {
			key := "management_groups." + mg
			if prev := ownership[key]; prev != "" {
				return fmt.Errorf("conflict: management_groups[%q] defined in %q and %q", mg, prev, nextPath)
			}
			acc.ManagementGroups[mg] = mgCfg
			ownership[key] = nextPath
		}
	}

	// roles: объединение карты ролей
	if sections["roles"] {
		if acc.Roles == nil {
			acc.Roles = make(RolesMap)
		}
		for id, role := range next.Roles {
			key := "roles." + id
			if prev := ownership[key]; prev != "" {
				return fmt.Errorf("conflict: roles[%q] defined in %q and %q", id, prev, nextPath)
			}
			acc.Roles[id] = role
			ownership[key] = nextPath
		}
	}

	return nil
}

// mergeScalarString копирует ненулевую строку в acc с проверкой конфликта.
func mergeScalarString(field string, acc *string, next string, ownership map[string]string, nextPath string) error {
	if next == "" {
		return nil
	}
	if *acc != "" {
		return fmt.Errorf("conflict: %s defined in %q and %q", field, ownership[field], nextPath)
	}
	*acc = next
	ownership[field] = nextPath
	return nil
}

// mergeScalarDuration копирует ненулевой Duration в acc с проверкой конфликта.
func mergeScalarDuration(field string, acc *Duration, next Duration, ownership map[string]string, nextPath string) error {
	if next.Duration == 0 {
		return nil
	}
	if acc.Duration != 0 {
		return fmt.Errorf("conflict: %s defined in %q and %q", field, ownership[field], nextPath)
	}
	*acc = next
	ownership[field] = nextPath
	return nil
}

// applyDefaults заполняет нулевые поля конфига значениями по умолчанию перед валидацией.
func applyDefaults(cfg *Config) {
	if cfg.Logger.Level == "" {
		cfg.Logger.Level = "debug"
	}

	if cfg.Logger.Format == "" {
		cfg.Logger.Format = "plain"
	}

	if cfg.Logger.HeartbeatLogPeriod.Duration == 0 {
		cfg.Logger.HeartbeatLogPeriod.Duration = 30 * time.Second
	}

	if cfg.API.Listen == "" {
		cfg.API.Listen = ":5080"
	}

	if cfg.API.SessionTTL.Duration == 0 {
		cfg.API.SessionTTL.Duration = 30 * time.Minute
	}

	if cfg.API.SessionMaxTTL.Duration == 0 {
		cfg.API.SessionMaxTTL.Duration = 12 * time.Hour
	}

	if cfg.Etcd.DialTimeout.Duration == 0 {
		cfg.Etcd.DialTimeout.Duration = 3 * time.Second
	}

	if cfg.Etcd.RetryInterval.Duration == 0 {
		cfg.Etcd.RetryInterval.Duration = time.Second
	}

	if cfg.Cluster.Name == "" {
		cfg.Cluster.Name = cfg.Cluster.ID
	}

	for groupID, group := range cfg.ClusterGroups {
		if group.Name == "" {
			group.Name = groupID
		}
		cfg.ClusterGroups[groupID] = group
	}

	if cfg.Node.Name == "" {
		cfg.Node.Name = cfg.Node.NodeID
	}

	if cfg.Cluster.Defaults.ClusterGroups.FailoverMode == "" {
		cfg.Cluster.Defaults.ClusterGroups.FailoverMode = "manual"
	}
	cfg.Cluster.FailoverMode = cfg.Cluster.Defaults.ClusterGroups.FailoverMode
	for cgID, cg := range cfg.ClusterGroups {
		if cg.FailoverMode == "" {
			cg.FailoverMode = cfg.Cluster.Defaults.ClusterGroups.FailoverMode
		}
		cfg.ClusterGroups[cgID] = cg
	}
	for _, mgID := range cfg.Node.ManagementGroups {
		mgCfg, ok := cfg.ManagementGroups[mgID]
		if !ok || mgCfg.Mode != "" {
			continue
		}
		if cg, ok := cfg.ClusterGroups[mgCfg.ClusterGroup]; ok && cg.Defaults.ManagementGroups.Mode != "" {
			mgCfg.Mode = cg.Defaults.ManagementGroups.Mode
			cfg.ManagementGroups[mgID] = mgCfg
		}
	}

	if cfg.Cluster.LeaderTTL.Duration == 0 {
		cfg.Cluster.LeaderTTL.Duration = 2 * time.Second
	}

	if cfg.Cluster.LeaderRenewInterval.Duration == 0 {
		cfg.Cluster.LeaderRenewInterval.Duration = 500 * time.Millisecond
	}

	if cfg.Cluster.SessionTTL.Duration == 0 {
		cfg.Cluster.SessionTTL.Duration = 30 * time.Second
	}

	for roleName, role := range cfg.Roles {
		if role.Name == "" {
			role.Name = roleName
		}

		if role.Order == 0 {
			role.Order = 999
		}

		if role.Timeouts.Exec.Duration == 0 {
			role.Timeouts.Exec.Duration = 5 * time.Second
		}

		if role.Timeouts.Converge.Duration == 0 {
			role.Timeouts.Converge.Duration = 10 * time.Second
		}

		if role.Timeouts.RetryInterval.Duration == 0 {
			role.Timeouts.RetryInterval.Duration = time.Second
		}

		if role.Timeouts.CheckInterval.Duration == 0 {
			role.Timeouts.CheckInterval.Duration = 5 * time.Second
		}

		if role.Timeouts.DetailsMaxSize == 0 {
			role.Timeouts.DetailsMaxSize = 4096
		}

		cfg.Roles[roleName] = role
	}
}

// validate проверяет структурную корректность конфига: обязательные поля и ключи.
// Не проверяет перекрестные ссылки на роли - они могут прийти из etcd.
func validate(cfg *Config) error {
	if cfg.Cluster.ID == "" {
		return errors.New("cluster.id is required")
	}

	if len(cfg.ClusterGroups) == 0 {
		return errors.New("cluster_groups must contain at least one group")
	}

	if len(cfg.Etcd.Endpoints) == 0 {
		return errors.New("etcd.endpoints must contain at least one endpoint")
	}

	if cfg.Node.NodeID == "" {
		return errors.New("node.node_id is required")
	}

	if len(cfg.Node.ManagementGroups) == 0 {
		return errors.New("node.management_groups must contain at least one management group")
	}

	if len(cfg.Node.Roles) == 0 {
		return errors.New("node.roles must contain at least one role")
	}

	groupSet := make(map[string]struct{}, len(cfg.ClusterGroups))
	for groupID := range cfg.ClusterGroups {
		if groupID == "" {
			return errors.New("cluster_groups contains empty group id")
		}
		groupSet[groupID] = struct{}{}
	}

	// Валидируем только MG, в которых участвует данный узел:
	// после Merge в карте могут быть MG из etcd (других узлов) без ClusterGroup.
	nodeMGs := make(map[string]struct{}, len(cfg.Node.ManagementGroups))
	for _, id := range cfg.Node.ManagementGroups {
		nodeMGs[id] = struct{}{}
	}
	for mgID, mgCfg := range cfg.ManagementGroups {
		if _, inNode := nodeMGs[mgID]; !inNode {
			continue
		}
		if mgCfg.ClusterGroup == "" {
			return fmt.Errorf("management_groups.%s.cluster_group is required", mgID)
		}
		if _, ok := groupSet[mgCfg.ClusterGroup]; !ok {
			return fmt.Errorf(
				"management_groups.%s.cluster_group %q is not declared in cluster_groups",
				mgID, mgCfg.ClusterGroup,
			)
		}
	}

	if err := validateTLSFiles(cfg); err != nil {
		return err
	}

	return nil
}

// validateTLSFiles проверяет что cert_file и key_file заданы вместе и файлы существуют.
func validateTLSFiles(cfg *Config) error {
	cert, key := cfg.API.CertFile, cfg.API.KeyFile
	if cert == "" && key == "" {
		return nil
	}
	if cert == "" || key == "" {
		return errors.New("api.cert_file and api.key_file must be set together")
	}
	for _, f := range []struct{ name, path string }{
		{"api.cert_file", cert},
		{"api.key_file", key},
		{"api.ca_file", cfg.API.CAFile},
	} {
		if f.path == "" {
			continue
		}
		if _, err := os.Stat(f.path); err != nil {
			return fmt.Errorf("%s: file not found: %s", f.name, f.path)
		}
	}
	return nil
}

// resolveTLSPaths преобразует относительные пути TLS-файлов в абсолютные
// относительно текущей рабочей директории (cwd на момент запуска агента).
func resolveTLSPaths(cfg *Config) error {
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("cannot determine working directory: %w", err)
	}
	resolve := func(p string) string {
		if p == "" || filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(cwd, p)
	}
	cfg.API.CertFile = resolve(cfg.API.CertFile)
	cfg.API.KeyFile = resolve(cfg.API.KeyFile)
	cfg.API.CAFile = resolve(cfg.API.CAFile)
	return nil
}

// validateReferences проверяет перекрестные ссылки после merge с etcd:
// приоритеты, списки ролей и конфигурации акторов.
func validateReferences(cfg *Config) error {
	requiredActors := []string{"probe_active", "set_active", "probe_passive", "set_passive"}

	for _, mgID := range cfg.Node.ManagementGroups {
		mgCfg, ok := cfg.ManagementGroups[mgID]
		if !ok {
			return fmt.Errorf(
				"node.management_groups[%q] is not declared in management_groups",
				mgID,
			)
		}

		if mgCfg.Priority <= 0 {
			return fmt.Errorf(
				"management_groups.%s.priority must be greater than zero",
				mgID,
			)
		}
	}

	for roleName, role := range cfg.Roles {
		if role.Order < 1 || role.Order > 999 {
			return fmt.Errorf("role %q: order must be in range 1-999, got %d", roleName, role.Order)
		}

		for actorName, command := range role.Actors {
			if actorName == "" {
				return fmt.Errorf("role %q has empty actor name", roleName)
			}

			if len(command) == 0 {
				return fmt.Errorf(
					"role %q actor %q command must not be empty",
					roleName,
					actorName,
				)
			}

			if command[0] == "" {
				return fmt.Errorf(
					"role %q actor %q executable path must not be empty",
					roleName,
					actorName,
				)
			}
		}

		for _, required := range requiredActors {
			if _, ok := role.Actors[required]; !ok {
				return fmt.Errorf("role %q is missing required actor %q", roleName, required)
			}
		}
	}

	return nil
}
