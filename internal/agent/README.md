# internal/agent

Движок выполнения ролей на уровне узла. Работает независимо от лидерства.

`agent.go` - `Manager` запускает по одному `RoleWorker` на каждую пару (management_group, роль) в членстве узла. Каждый воркер опрашивает состояние по тикеру 500 мс и вызывает `startDesiredExecution` при выполнении любого из условий:
- изменился `desired`, флаг `managed` или флаг `forced`
- истек `check_interval` (`roles.<id>.timeouts.check_interval`, по умолчанию 5 с)

`startDesiredExecution` отменяет текущее выполнение и запускает новую горутину `applyDesired`. При `exec_error` (файл актора не найден / нет прав) воркер отправляет ошибку в `fatalCh` - `Manager` прерывает все воркеры и возвращает ошибку наверх, завершая процесс.

`applyDesired` выбирает режим исполнения по следующему приоритету:

| Условие | Метод | Поведение |
|---|---|---|
| `active_active` роль && `forced=false` | `ReconcileStayActive` | Зондирует активность; при несоответствии конвергирует к active независимо от `desired` |
| `managed=false` | `ReconcileDisabled` | Только зондирование без конвергенции (режим наблюдения) |
| иначе | `Reconcile` | Полная конвергенция к `desired` (active или passive) |

`executor.go` - три независимых метода `RoleExecutor`:

**`Reconcile`** - конвергенция к `desired`: вызывает `apply(ProbeActive, SetActive)` или `apply(ProbePassive, SetPassive)`.

**`ReconcileStayActive`** - для `active_active` ролей: зондирует `probe_active`; при неудаче запускает `apply` к active. Флаг `forced=true` переключает роль в обычный `Reconcile`, позволяя принудительно остановить ее через `desired=passive`.

**`ReconcileDisabled`** - режим только наблюдения (`managed=false`): запускает `probe_active` при `desired=active`, `probe_passive` при `desired=passive`, без вызова `set_*` и `force_stop`.
- Probe успешен -> `actual=desired`, `health=ok`
- Probe неуспешен -> `actual=failed`, `health=failed`

`converge.go` - `apply` реализует цикл probe->set в рамках converge timeout (`roles.<id>.timeouts.converge`):
- Probe успешен -> завершено
- `exec_error` -> немедленный fatal (без retry)
- Ненулевой exit-code -> retry после `retry_interval`
- Истек converge timeout -> вызывает `forceStop` для passive-переходов

`actors.go` - `RoleExecActorRunner.Run` выполняет субпроцесс в рамках exec timeout (`roles.<id>.timeouts.exec`), внедряет переменные окружения `CT_*`, захватывает stdout/stderr, классифицирует ошибки как `exec` / `exit-code` / `timeout`.
