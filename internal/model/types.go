// Пакет model содержит доменные типы и функции построения путей ключей etcd.
package model

import "time"

type DesiredState string

const (
	DesiredActive  DesiredState = "active"
	DesiredPassive DesiredState = "passive"
)

type ActualState string

const (
	ActualActive   ActualState = "active"
	ActualPassive  ActualState = "passive"
	ActualPromoting ActualState = "promoting"
	ActualDemoting  ActualState = "demoting"
	ActualFailed   ActualState = "failed"
)

type HealthStatus string

const (
	HealthOK      HealthStatus = "ok"
	HealthWarning HealthStatus = "warning"
	HealthFailed  HealthStatus = "failed"
)

type DesiredDocument struct {
	State     DesiredState `json:"state"`
	Managed   bool         `json:"managed,omitempty"`
	Forced    bool         `json:"forced,omitempty"`
	UpdatedAt time.Time    `json:"updated_at"`
}

type StateDocument struct {
	State     ActualState  `json:"state"`
	Health    HealthStatus `json:"health"`
	UpdatedAt time.Time    `json:"updated_at"`
	Details   string       `json:"details,omitempty"`
}

// MGConfigDocDefaults хранит настройки по умолчанию для дочерних элементов группы управления.
type MGConfigDocDefaults struct {
	Roles map[string]RoleModeSetting `json:"roles,omitempty"`
}

type ManagementGroupConfigDocument struct {
	Name         string              `json:"name,omitempty"`
	ClusterGroup string              `json:"cluster_group,omitempty"`
	Mode         string              `json:"mode,omitempty"`
	Priority     int                 `json:"priority"`
	Defaults     MGConfigDocDefaults `json:"defaults,omitempty"`
	UpdatedAt    time.Time           `json:"updated_at"`
}

// NodeRoleSettings хранит локальные настройки роли для конкретного узла.
type NodeRoleSettings struct {
	ActorsBaseDir string `json:"actors_base_dir,omitempty"`
}

type SessionDocument struct {
	NodeID    string    `json:"node_id"`
	UpdatedAt time.Time `json:"updated_at"`
}

type LeadershipDocument struct {
	OwnerNodeID string    `json:"owner_node_id"`
	LeaseID     int64     `json:"lease_id"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// CommandType определяет тип управляющей команды, передаваемой через POST /api/v1/commands.
type CommandType string

const (
	CommandTypePromote      CommandType = "promote"       // меняет приоритеты, чтобы целевая группа стала наиболее приоритетной; контроллер выполняет двухфазное переключение
	CommandTypeDemote       CommandType = "demote"        // снимает приоритет у активной группы; автоматически выбирает лучшую пассивную замену; ошибка если группа уже пассивна
	CommandTypeDisable      CommandType = "disable"       // устанавливает managed=false, сохраняя текущее желаемое состояние
	CommandTypeEnable       CommandType = "enable"        // устанавливает managed=true, сохраняя текущее желаемое состояние
	CommandTypeForcePassive CommandType = "force_passive" // принудительно останавливает сервисы в группе с managed=false
	CommandTypeRemoveNode   CommandType = "remove_node"   // удаляет регистрацию узла; запрещено если узел онлайн (сессия активна)
	CommandTypeUpdateUser   CommandType = "update_user"   // создает или обновляет пользователя; требует роль administrator
	CommandTypeDeleteUser   CommandType = "delete_user"   // удаляет пользователя; запрещено если пользователь единственный
)

// CommandStatus отслеживает стадии жизненного цикла поставленной в очередь команды.
type CommandStatus string

const (
	CommandPending   CommandStatus = "pending"
	CommandRunning   CommandStatus = "running"
	CommandCompleted CommandStatus = "completed"
	CommandFailed    CommandStatus = "failed"
)

// Command записывается в commands/{id} через POST /api/v1/commands и обрабатывается лидером-потребителем.
type Command struct {
	ID              string        `json:"id"`
	Type            CommandType   `json:"type"`
	ClusterGroup    string        `json:"cluster_group,omitempty"`
	ManagementGroup string        `json:"management_group,omitempty"`
	NodeID          string        `json:"node_id,omitempty"`
	RemoteAddr      string        `json:"remote_addr,omitempty"`
	User            string        `json:"user,omitempty"`
	TargetUsername  string        `json:"target_username,omitempty"`
	NewPasswordHash string        `json:"new_password_hash,omitempty"`
	NewRole         string        `json:"new_role,omitempty"`
	Status          CommandStatus `json:"status"`
	Error           string        `json:"error,omitempty"`
	CreatedAt       time.Time     `json:"created_at"`
	StartedAt       *time.Time    `json:"started_at,omitempty"`
	FinishedAt      *time.Time    `json:"finished_at,omitempty"`
}

// UserRole определяет уровень доступа пользователя.
type UserRole string

const (
	UserRoleAdministrator UserRole = "administrator"
	UserRoleOperator      UserRole = "operator"
	UserRoleViewer        UserRole = "viewer"
)

// UserDocument хранится по пути users/{username}.
type UserDocument struct {
	Username     string    `json:"username"`
	PasswordHash string    `json:"password_hash"`
	Role         UserRole  `json:"role"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// WebSessionDocument хранится по пути web_sessions/{token}.
type WebSessionDocument struct {
	Token        string    `json:"token"`
	Username     string    `json:"username"`
	Role         UserRole  `json:"role"`
	CreatedAt    time.Time `json:"created_at"`
	LastActiveAt time.Time `json:"last_active_at"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// ClusterConfigDocument хранится по пути config/_meta.
type ClusterConfigDocument struct {
	ID                  string    `json:"id"`
	Name                string    `json:"name"`
	Version             string    `json:"version,omitempty"`
	FailoverMode        string    `json:"failover_mode,omitempty"`
	LeaderTTL           string    `json:"leader_ttl,omitempty"`
	LeaderRenewInterval string    `json:"leader_renew_interval,omitempty"`
	SessionTTL          string    `json:"session_ttl,omitempty"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// RoleModeSetting описывает режим конкретной роли в кластерной группе.
type RoleModeSetting struct {
	Mode string `json:"mode"`
}

// CGDocumentDefaults хранит настройки по умолчанию для дочерних элементов кластерной группы.
type CGDocumentDefaults struct {
	ManagementGroups MGDocumentDefaults `json:"management_groups,omitempty"`
}

// MGDocumentDefaults хранит настройки по умолчанию для групп управления.
type MGDocumentDefaults struct {
	Mode string `json:"mode,omitempty"`
}

// ClusterGroupConfigDocument хранится по пути config/cluster_groups/{group_id}/_meta.
type ClusterGroupConfigDocument struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	FailoverMode string             `json:"failover_mode,omitempty"`
	Defaults     CGDocumentDefaults `json:"defaults,omitempty"`
	UpdatedAt    time.Time          `json:"updated_at"`
}

type RoleTimeoutsDocument struct {
	Exec           string `json:"exec,omitempty"`
	Converge       string `json:"converge,omitempty"`
	RetryInterval  string `json:"retry_interval,omitempty"`
	CheckInterval  string `json:"check_interval,omitempty"`
	DetailsMaxSize int    `json:"details_max_size,omitempty"`
}

// RoleConfigDocument хранится по пути config/roles/{role_id}.
type RoleConfigDocument struct {
	ID        string               `json:"id"`
	Name      string               `json:"name"`
	Order     int                  `json:"order,omitempty"`
	Actors    map[string][]string  `json:"actors,omitempty"`
	Timeouts  RoleTimeoutsDocument `json:"timeouts"`
	UpdatedAt time.Time            `json:"updated_at"`
}

// SwitchoverPhase - текущая фаза процедуры переключения активной группы.
type SwitchoverPhase string

const (
	SwitchoverPhaseDemoting  SwitchoverPhase = "demoting"
	SwitchoverPhasePromoting SwitchoverPhase = "promoting"
)

// SwitchoverDocument хранится по пути registry/group/{cluster_group}/switchover на время переключения.
// Удаляется по завершении или отмене процедуры.
// GroupOrder - текущая выполняемая очередь ролей по order; 0 означает что упорядоченное выполнение завершено.
type SwitchoverDocument struct {
	Phase      SwitchoverPhase `json:"phase"`
	FromMG     string          `json:"from_mg"`
	ToMG       string          `json:"to_mg"`
	GroupOrder int             `json:"group_order,omitempty"`
	StartedAt  time.Time       `json:"started_at"`
	Deadline   time.Time       `json:"deadline"`
}

// NodeConfigDocument хранится по пути config/nodes/{node_id}.
type NodeConfigDocument struct {
	ID               string                      `json:"id"`
	Name             string                      `json:"name"`
	Version          string                      `json:"version,omitempty"`
	MachineID        string                      `json:"machine_id,omitempty"`
	IPv4             string                      `json:"ipv4,omitempty"`
	Hostname         string                      `json:"hostname,omitempty"`
	ManagementGroups []string                    `json:"management_groups,omitempty"`
	Roles            []string                    `json:"roles,omitempty"`
	RoleSettings     map[string]NodeRoleSettings `json:"role_settings,omitempty"`
	UpdatedAt        time.Time                   `json:"updated_at"`
}
