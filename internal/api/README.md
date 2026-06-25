# internal/api

HTTP API сервер и точка подключения Web UI.

## Аутентификация

Все эндпоинты кроме `/login`, `/assets/*` и `POST /api/v1/login` требуют аутентификации.

Поддерживаются три механизма (проверяются по порядку):
1. **Bearer-токен** — `Authorization: Bearer <token>` (токен сессии)
2. **Basic Auth** — `Authorization: Basic <base64(user:pass)>` (без создания сессии)
3. **Cookie** — `ct_session=<token>` (устанавливается при логине через Web UI)

Сессии хранятся в etcd (`web_sessions/{token}`) и реплицируются в `StateStore`. Скользящее окно: `session_ttl` (умолчание 30 м) с абсолютным потолком `session_max_ttl` (умолчание 12 ч). Продление выполняется асинхронно при каждом запросе; SSE-соединение продлевает сессию тикером `session_ttl/3`.

## Роли доступа

| Роль | Доступно |
|---|---|
| `viewer` | Мониторинг состояния кластера; управляющие кнопки скрыты |
| `operator` | Все команды управления кластером (`/`, `/config`) |
| `administrator` | Всё, включая страницу управления пользователями (`/users`) |

## Эндпоинты

### Web UI
- `GET /` — дашборд состояния кластера (требует auth; redirect на `/login` иначе)
- `GET /config` — страница конфигурации (требует auth; operator+)
- `GET /users` — страница управления пользователями (требует auth; только administrator)
- `GET /login` — страница входа (без auth)
- `GET /assets/*` — статические ресурсы (без auth)

### API
- `POST /api/v1/login` — вход; принимает `{username, password}`; устанавливает cookie `ct_session`; возвращает `{username, role}`
- `POST /api/v1/logout` — выход; удаляет сессию из etcd; сбрасывает cookie
- `GET /api/v1/state` — полное состояние кластера в виде форматированного JSON
- `GET /api/v1/stream` — SSE-поток; отправляет новый JSON состояния при каждом изменении хранилища; включает `current_user` и `current_role`
- `POST /api/v1/commands` — постановка команды управления в очередь; возвращает `202 Accepted` с ID команды
- `GET /api/v1/config` — агрегат конфигурации кластера из etcd
- `GET /api/v1/users` — список пользователей без хэшей паролей (только administrator)

## SSE-поток (`/api/v1/stream`)

`state_view.go` содержит `BuildStateView`, который преобразует дерево `store.TreeNode` из памяти в типизированную JSON-иерархию `StateView` (кластер -> группа -> группа управления -> узел -> роль). Детальное описание модели: [state_model.md](state_model.md).

Поля верхнего уровня `StateView`:
- `current_user` — имя аутентифицированного пользователя (используется Web UI для заголовка)
- `current_role` — роль пользователя (используется Web UI для управления видимостью иконок навигации и кнопок управления)

Каждый `ClusterGroupView` содержит объект `switchover` с информацией о текущей фазе переключения. При `phase: "none"` переключение не идет; при `phase: "demoting"` или `phase: "promoting"` присутствуют поля `from`, `to`, `started`, `timeout`.

Каждый `ManagementGroupView` содержит объект `controls` с двумя предвычисленными дескрипторами управляющих элементов для Web UI:

```json
"controls": {
  "state":      { "action": "demote",   "available": true },
  "management": { "action": "disable",  "available": true }
}
```

`state` соответствует кнопке promote/demote/force_passive; `management` - кнопке enable/disable. Когда `available: false`, выставляется код причины `reason`:

| Значение | Применимость | Описание |
|---|---|---|
| `"no_nodes"` | state, management | В группе управления нет зарегистрированных узлов; обе кнопки заблокированы до появления агента. |
| `"unmanaged"` | state | Группа имеет `managed=false` и `desired=passive`; promote недоступен пока не включено управление. |
| `"switchover"` | state, management | Идет процедура переключения активной группы. |
| `"demoting"` | state | Одна из групп останавливается в ручном режиме; promote временно заблокирован. |
| `"unknown"` | state, management | Не удалось прочитать desired-документ группы. |

UI отправляет значение `action` напрямую в `POST /api/v1/commands`. Кнопки управления не рендерятся для роли `viewer`.

## HTTPS

Если в конфигурации заданы `api.cert_file` и `api.key_file`, запускается `ListenAndServeTLS`. Клиентские сертификаты не требуются (без mTLS). При отсутствии TLS-параметров сервер работает по HTTP.

## Валидация команд (`POST /api/v1/commands`)

Обработчик проверяет поле `type` и обязательные поля. Типы команд:
- Кластерные команды (`promote`, `demote`, `disable`, `enable`, `force_passive`, `remove_node`) — требуют `cluster_group` + `management_group` (кроме `remove_node`, который требует `node_id`).
- Пользовательские команды (`update_user`, `delete_user`) — требуют роль `administrator`; принимают `target_username`, `new_password` (открытый текст; хэшируется до записи в команду), `new_role`.

Ограничения пользовательских команд:
- `update_user`: хотя бы одно из `new_password` / `new_role` обязательно; нельзя изменить свою роль; нельзя изменить роль пользователя с ролью `administrator`; роль `administrator` несменяема
- `delete_user`: нельзя удалить себя; нельзя удалить последнего пользователя
- При смене своего пароля сервер немедленно удаляет текущую сессию и возвращает `"redirect": "/login"` в ответе

Для `disable` выполняется `validateDisable`:
- целевая группа уже имеет `managed=false` -> `409`

Для `enable` выполняется `validateEnable`:
- целевая группа уже имеет `managed=true` -> `409`

Для `promote` дополнительно выполняется `validatePromote`:
- любые две группы имеют одинаковый приоритет -> `409` (конфликт приоритетов делает swap небезопасным)
- любая смежная группа имеет `managed=false` и `actual=active` или `actual=promoting` -> `409` (неуправляемую активную группу контроллер не может остановить; сначала выполните `force_passive`)

Для `demote` выполняется `validateDemote`:
- целевая группа не найдена -> `400`
- целевая группа имеет `desired=passive` -> `409` (группа уже пассивна)
- любая группа в кластерной группе имеет `actual=promoting` или `actual=demoting` -> `409` (кластер в процессе перехода)
- только в `automatic` режиме: нет доступного пассивного управляемого кандидата с `health=ok` -> `409`

Для `force_passive` выполняется `validateForcePassive`:
- целевая группа имеет `managed=true` -> `409`
- целевая группа не имеет `desired=active` -> `409`
