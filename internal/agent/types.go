// types.go определяет имена акторов, типы ошибок и структуры запроса/результата/статуса для выполнения роли.
package agent

import "time"

type ActorName string

const (
	ProbeActive  ActorName = "probe_active"
	SetActive    ActorName = "set_active"
	ProbePassive ActorName = "probe_passive"
	SetPassive   ActorName = "set_passive"
	ForceStop    ActorName = "force_stop"
)

type ErrorType string

const (
	ErrorExec     ErrorType = "exec_error" // файл не найден, отказано в доступе, не удалось запустить
	ErrorExitCode ErrorType = "exit_code"  // скрипт запущен, но завершился с ошибкой
	ErrorTimeout  ErrorType = "timeout"    // таймаут выполнения
)

type ActorRequest struct {
	Name            ActorName
	Command         []string
	ClusterGroup    string
	ManagementGroup string
	NodeID          string
	Role            string
	Desired         string
}

type ActorResult struct {
	OK        bool
	Warn      bool // exit 2: роль в корректном состоянии, но требует внимания администратора
	ErrorType ErrorType
	ExitCode  int

	Stdout string
	Stderr string
	Error  string

	Attempt int

	StartedAt time.Time
	EndedAt   time.Time
	Duration  time.Duration
}
