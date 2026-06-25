# internal/model

Доменные типы и схема ключей etcd. Без бизнес-логики.

`types.go` - JSON-сериализуемые документы, хранимые в etcd: состояния desired/actual/health, регистрация узла, сессия, лидерство, конфигурационные документы, `Command`, `SwitchoverDocument`, `UserDocument` и `WebSessionDocument`.

`DesiredDocument` содержит два поля, вместе определяющих намерение управления:
- `state` - целевое состояние: `active` или `passive`
- `managed` - когда `true`, группа находится под нормальным управлением контроллера; когда `false` (умолчание при bootstrap), контроллер пропускает группу, а воркеры ролей работают в режиме только наблюдения (без конвергенции)

`StateDocument` объединяет в одном ключе `actual` (`active` / `passive` / `promoting` / `demoting` / `failed`) и `health` (`ok` / `warning` / `failed`). Используется как для уровня management group, так и для уровня роли.

`NodeConfigDocument` хранится по ключу `config/nodes/{node_id}` и содержит постоянную регистрацию узла: `id`, `name`, `machine_id`, `ipv4`, `hostname`, `memberships`. Поля `machine_id` и `hostname` используются bootstrap-ом для проверки идентичности при повторном запуске.

`SwitchoverDocument` хранится по ключу `registry/group/{cg}/switchover` на время двухфазного переключения активной группы. Содержит текущую фазу (`demoting` / `promoting`), группы `from_mg`/`to_mg`, время начала фазы `started_at` и дедлайн `deadline`. Удаляется контроллером по завершении или отмене процедуры.

`UserRole` определяет уровень доступа: `administrator` / `operator` / `viewer`.

`UserDocument` хранится по ключу `users/{username}` (username в нижнем регистре через `auth.UsernameKey`). Содержит оригинальное имя (`username`), хэш пароля (`password_hash` — HMAC-SHA512, 100 000 итераций, формат `salt_hex:hash_hex`), роль и метки времени. Ключ всегда lowercase; `UserDocument.Username` хранит оригинальный регистр.

`WebSessionDocument` хранится по ключу `web_sessions/{token}`. Содержит токен (hex, 32 байта), имя и роль пользователя, `created_at`, `last_active_at`, `expires_at`. Скользящее окно: при каждом запросе `expires_at` продлевается на `session_ttl`, но не позже `created_at + session_max_ttl`.

`Command` / `CommandStatus` - документы очереди команд. Любой узел может записать `Command` в `commands/{id}` через API; `CommandConsumer` на лидере читает очередь, выполняет команду и архивирует ее в `commands_history/{id}`. Поддерживаемые типы:

| Тип | Поля | Описание |
|---|---|---|
| `promote` | `cluster_group`, `management_group` | Обмен приоритетами + двухфазное переключение |
| `demote` | `cluster_group`, `management_group` | Снятие активной группы |
| `disable` | `cluster_group`, `management_group` | Установка `managed=false` |
| `enable` | `cluster_group`, `management_group` | Установка `managed=true` |
| `force_passive` | `cluster_group`, `management_group` | Принудительная остановка при `managed=false` |
| `remove_node` | `node_id` | Удаление постоянной регистрации узла; запрещено если сессия активна |
| `update_user` | `target_username`, `new_password_hash`, `new_role` | Создание или обновление пользователя; требует роль `administrator` |
| `delete_user` | `target_username` | Удаление пользователя; запрещено если единственный; требует роль `administrator` |

`keys.go` - чистые функции для построения путей ключей etcd. Иерархия ключей:
```
/{cluster_id}/cluster/
  leadership
  session/{node_id}                              # liveness агента (session lease)
  config/_meta                                   # метаданные кластера
  config/nodes/{node_id}                         # регистрация узла (machine_id, hostname, ipv4)
  config/roles/{role_id}
  config/cluster_groups/{cg_id}/_meta
  config/cluster_groups/{cg_id}/{mg_id}          # конфиг MG: priority, roles
  commands/{command_id}
  commands_history/{command_id}
  registry/group/{cg_id}/switchover              # фаза switchover (присутствует только во время переключения)
  registry/group/{cg_id}/{mg_id}/desired         # desired: state + managed
  registry/group/{cg_id}/{mg_id}/state           # actual + health (объединены в один документ)
  registry/group/{cg_id}/{mg_id}/{node_id}/{role}/state  # actual + health роли
  users/{username}                               # UserDocument (ключ в нижнем регистре)
  web_sessions/{token}                           # WebSessionDocument (скользящая сессия)
```
