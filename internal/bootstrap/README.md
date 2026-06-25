# internal/bootstrap

Однократная инициализация etcd при запуске агента.

`Bootstrapper.Init` - точка входа. Выполняет шаги в следующем порядке:

1. **checkNodeIdentity** - определяет идентичность текущего узла (`machine_id` из `/etc/machine-id`, внешний IPv4, hostname) и сверяет с уже записанной регистрацией `config/nodes/{node_id}`. Если узел ранее не регистрировался - продолжает. Если регистрация существует и `machine_id` совпадает и `hostname` совпадает - легитимный рестарт, продолжает. Любое расхождение - hard fail с выводом обеих сторон конфликта.

2. **initClusterConfig** - записывает общекластерные параметры в `config/_meta` через `TryPutIfAbsent` - побеждает первый запущенный узел.

3. **initClusterGroup** - записывает конфигурацию каждой кластерной группы в `config/cluster_groups/{cg}/_meta` через `TryPutIfAbsent`.

4. **initRole** - записывает определение роли (акторы, таймауты) в `config/roles/{role_id}` через `TryPutIfAbsent`.

5. **initNode** - записывает конфигурацию узла в `config/nodes/{node_id}` через обычный `Put` (не `TryPutIfAbsent`), чтобы изменения имени, членства и идентичности (`machine_id`, `ipv4`, `hostname`) из локального конфига применялись при каждом перезапуске.

6. **initMembership** - записывает конфигурацию management group и начальный `desired` документ через `TryPutIfAbsent`.

Начальный `desired` документ для каждой management group: `state=passive, managed=false`. Свежеподключенный узел пассивен и находится вне зоны управления контроллера до явного включения оператором.

Bootstrap не создает ключи actual/health ролей - они являются runtime-ключами, привязанными к сессионному lease, и не должны существовать в etcd между перезапусками агента.
