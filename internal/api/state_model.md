# API State View - описание JSON-модели

Эндпоинты `GET /api/v1/state` и `GET /api/v1/stream` (SSE) возвращают один и тот же объект `StateView`.

---

## Верхний уровень

```json
{
  "ready": true,
  "revision": 42,
  "cluster": { ... }
}
```

| Поле | Тип | Описание |
|---|---|---|
| `ready` | bool | `false` пока хранилище не синхронизировано с etcd при старте - в это время данные неполны |
| `revision` | int64 | Ревизия etcd, соответствующая этому снимку |
| `cluster` | object | Полная иерархия состояния кластера |

---

## cluster

```json
{
  "id": "my_cluster",
  "name": "My Cluster",
  "failover_mode": "manual",
  "leadership": { "owner_node_id": "node1", "lease_id": 123, "updated_at": "..." },
  "config": { "geo_dc": { "DC1": { ... }, "DC2": { ... } } },
  "registry": { "node1": { ... }, "node2": { ... } },
  "session":  { "node1": { ... } },
  "groups": { "geo_dc": { ... } }
}
```

| Поле | Тип | Описание |
|---|---|---|
| `id` | string | Идентификатор кластера |
| `name` | string | Отображаемое имя |
| `failover_mode` | string | `"manual"` или `"automatic"` |
| `leadership` | object | Текущий лидер: `owner_node_id`, `lease_id`, `updated_at` |
| `config` | map\<cg -> map\<mg -> object\>\> | Сырые конфиг-документы management groups из etcd (приоритет, режим работы ролей) |
| `registry` | map\<node_id -> object\> | Регистрация узлов: членства, роли |
| `session` | map\<node_id -> object\> | Liveness-сессии; ключ присутствует -> узел онлайн |
| `groups` | map\<group_id -> ClusterGroupView\> | Основная рабочая иерархия |

---

## ClusterGroupView

```json
{
  "id": "geo_dc",
  "name": "GEO DC",
  "mode": "active_passive",
  "switchover": {
    "phase": "none"
  },
  "management_groups": { ... }
}
```

| Поле | Тип | Описание |
|---|---|---|
| `id` | string | Идентификатор группы |
| `name` | string | Отображаемое имя |
| `mode` | string | `"active_passive"` или `"active_active"` |
| `switchover` | SwitchoverView | Состояние процедуры переключения (см. ниже) |
| `management_groups` | map\<mg_id -> ManagementGroupView\> | Группы управления внутри кластерной группы |

### SwitchoverView

Объект **всегда присутствует**. Когда переключение не идет - `phase` равен `"none"` и остальные поля отсутствуют.

```jsonc
// Нет активного переключения
{ "phase": "none" }

// Идет фаза 1 - остановка текущей активной группы
{
  "phase":   "demoting",
  "from":    "DC1",
  "to":      "DC2",
  "started":  "2026-05-15T14:30:00Z",
  "deadline": "2026-05-15T14:30:45Z"
}

// Идет фаза 2 - запуск целевой группы
{
  "phase":    "promoting",
  "from":     "DC1",
  "to":       "DC2",
  "started":  "2026-05-15T14:30:28Z",
  "deadline": "2026-05-15T14:31:10Z"
}
```

| Поле | Присутствует | Описание |
|---|---|---|
| `phase` | всегда | `"none"` / `"demoting"` / `"promoting"` |
| `from` | при активном switchover | Группа, которую останавливают (может быть пустой при прямом promoting без предыдущей активной) |
| `to` | при активном switchover | Группа, которую активируют |
| `started` | при активном switchover | Когда началась текущая фаза (RFC 3339, UTC) |
| `deadline` | при активном switchover | Абсолютный дедлайн фазы (RFC 3339, UTC); клиент вычисляет остаток сам: `new Date(sw.deadline) - Date.now()` |

**Поведение при таймауте (abort):** если фаза не завершается за отведенное время, контроллер отменяет переключение не меняя конечное состояние. Управляющие кнопки при `phase != "none"` заблокированы.

---

## ManagementGroupView

```json
{
  "id": "DC1",
  "name": "DC1",
  "mode":    "active_passive",
  "config":  { "priority": 2, "mode": "active_passive", "cluster_group": "geo_dc" },
  "desired": { "state": "active", "managed": true, "updated_at": "..." },
  "state":   { "state": "active", "health": "ok", "details": "", "updated_at": "..." },
  "controls": { ... },
  "nodes": { "node1": { ... } }
}
```

| Поле | Тип | Описание |
|---|---|---|
| `id` | string | Идентификатор группы управления |
| `name` | string | Отображаемое имя |
| `mode` | string | `"active_active"` если MG является AA-only; иначе отсутствует |
| `config` | object | Сырой конфиг-документ MG из etcd: `priority` (int), `mode` (string), `cluster_group` (string), `role_settings` (опционально) |
| `desired` | object | Предписанное состояние: `state`, `managed`, `updated_at` |
| `state` | object | Агрегированное состояние: `state`, `health`, `details`, `updated_at` |
| `controls` | ManagementGroupControls | Предвычисленные дескрипторы кнопок UI |
| `nodes` | map\<node_id -> NodeView\> | Узлы с ролями; может отсутствовать если нет данных |

### desired.state

| Значение | Смысл |
|---|---|
| `"active"` | Группа должна быть активна |
| `"passive"` | Группа должна быть пассивна |

### desired.managed

`true` - группа под нормальным управлением (контроллер применяет политику, воркеры выполняют сходимость).  
`false` - группа выведена из управления (`disable`); состояние наблюдается, но не изменяется.

### state.state (actual)

| Значение | Смысл |
|---|---|
| `"active"` | Все роли активны |
| `"passive"` | Все роли пассивны |
| `"promoting"` | Роли переходят в активное состояние |
| `"demoting"` | Роли переходят в пассивное состояние |
| `"failed"` | Ошибка: роль упала, или ожидаемые ключи состояния ролей отсутствуют (агент потерян) |

### state.health

| Значение | Смысл |
|---|---|
| `"ok"` | Нет проблем |
| `"warning"` | Переходное состояние (promoting / demoting) |
| `"failed"` | Ошибка |

### state.details

Строка с диагностическим сообщением. Пустая строка в норме. Поле **всегда присутствует** (API нормализует отсутствующее поле в `""`).

---

## ManagementGroupControls

Предвычислены сервером - UI не должен самостоятельно вычислять доступность кнопок.

```json
{
  "state": {
    "action":    "demote",
    "available": true,
    "reason":    ""
  },
  "management": {
    "action":    "disable",
    "available": true
  }
}
```

| Поле | Тип | Описание |
|---|---|---|
| `state` | ControlAction | Кнопка управления состоянием группы |
| `management` | ControlAction | Кнопка управления/managed-флагом |

### ControlAction

| Поле | Тип | Описание |
|---|---|---|
| `action` | string | Команда для отправки в `POST /api/v1/commands` |
| `available` | bool | `true` - кнопка активна, `false` - заблокирована |
| `reason` | string | Причина блокировки (только если `available: false`) |

### Значения `action`

**state:**

| Значение | Условие появления | Смысл |
|---|---|---|
| `"promote"` | `desired=passive` | Сделать группу активной |
| `"demote"` | `desired=active, managed=true` | Сделать группу пассивной |
| `"force_passive"` | `desired=active, managed=false` | Принудительно остановить неуправляемую группу |

**management:**

| Значение | Условие появления | Смысл |
|---|---|---|
| `"disable"` | `managed=true` | Вывести группу из управления |
| `"enable"` | `managed=false` | Вернуть группу под управление |

### Значения `reason` (при `available: false`)

| Значение | Описание |
|---|---|
| `"unmanaged"` | Группа не управляется (`managed=false`) - promote недоступен, используйте `force_passive` |
| `"switchover"` | Идет процедура переключения - все кнопки кроме `force_passive` заблокированы |
| `"demoting"` | Одна из групп останавливается (`actual=demoting`, ручной режим) - promote заблокирован до завершения остановки |
| `"unknown"` | Desired-документ отсутствует или поврежден |

### Отправка команды

Значение `action` передается напрямую в тело запроса без дополнительной логики на клиенте:

```js
fetch('/api/v1/commands', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({
    type:             controls.state.action,   // "promote" | "demote" | "force_passive"
    cluster_group:    groupId,
    management_group: mgId
  })
});
```

Коды ответа: `202 Accepted` - принято; `409 Conflict` - заблокировано текущим состоянием; `400 Bad Request` - некорректные параметры.

---

## NodeView

```json
{
  "id": "node1",
  "name": "Server 1",
  "roles": {
    "core": { ... },
    "mc":   { ... }
  }
}
```

| Поле | Тип | Описание |
|---|---|---|
| `id` | string | Идентификатор узла |
| `name` | string | Отображаемое имя |
| `roles` | map\<role_id -> RoleView\> | Роли на этом узле |

## RoleView

```json
{
  "id": "core",
  "name": "Core Service",
  "mode": "active_passive",
  "state": {
    "state":      "active",
    "health":     "ok",
    "details":    "",
    "updated_at": "2026-05-15T14:30:00Z"
  }
}
```

| Поле | Тип | Описание |
|---|---|---|
| `id` | string | Идентификатор роли |
| `name` | string | Отображаемое имя |
| `mode` | string | Эффективный режим роли: `"active_passive"` или `"active_active"` |
| `state` | object | Состояние роли: `state`, `health`, `details`, `updated_at` |

`state.details` - вывод stdout/stderr последнего запуска актора (обрезан до `details_max_size` байт из конфига роли). Содержит JSON с полями `attempt`, `duration_ms`, `error_type`, `exit_code`, `error`, `stdout`, `stderr`.

---

## Полная структура (схема)

```
StateView
└── cluster: ClusterView
    ├── id, name, failover_mode
    ├── leadership: { owner_node_id, lease_id, updated_at }
    ├── config: map<cg_id -> map<mg_id -> RawConfig>>
    ├── registry: map<node_id -> NodeRegistration>
    ├── session: map<node_id -> SessionInfo>
    └── groups: map<cg_id -> ClusterGroupView>
        ├── id, name, mode
        ├── switchover: SwitchoverView { phase, from?, to?, started?, timeout? }
        └── management_groups: map<mg_id -> ManagementGroupView>
            ├── id, name, mode?
            ├── config: { priority, mode, cluster_group, role_settings? }
            ├── desired: { state, managed, updated_at }
            ├── state:   { state, health, details, updated_at }
            ├── controls: ManagementGroupControls
            │   ├── state:      { action, available, reason? }
            │   └── management: { action, available, reason? }
            └── nodes: map<node_id -> NodeView>
                ├── id, name
                └── roles: map<role_id -> RoleView>
                    ├── id, name, mode
                    └── state: { state, health, details, updated_at }
```
