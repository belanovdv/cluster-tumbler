// commands.go реализует потребителя команд на стороне лидера: читает очередь commands/ и выполняет promote, demote, disable, enable и force_passive.
package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"cluster-tumbler/internal/auth"
	"cluster-tumbler/internal/config"
	"cluster-tumbler/internal/etcd"
	"cluster-tumbler/internal/model"
	"cluster-tumbler/internal/store"

	"go.uber.org/zap"
)

// CommandConsumer читает ожидающие команды из очереди etcd commands/ и выполняет их.
// Запускается только на узле-лидере.
type CommandConsumer struct {
	clusterID string
	cfg       *config.Config
	store     *store.StateStore
	etcd      *etcd.Client
	log       *zap.Logger
}

func NewCommandConsumer(cfg *config.Config, st *store.StateStore, etcdClient *etcd.Client, log *zap.Logger) *CommandConsumer {
	return &CommandConsumer{
		clusterID: cfg.Cluster.ID,
		cfg:       cfg,
		store:     st,
		etcd:      etcdClient,
		log:       log,
	}
}

// Run сначала обрабатывает все ожидающие команды, имеющиеся при запуске, затем следит за новыми.
func (cc *CommandConsumer) Run(ctx context.Context) error {
	cc.log.Info("starting command consumer")

	cc.drainPending(ctx)

	watchCh := cc.etcd.WatchPrefix(ctx, model.CommandsKey(cc.clusterID), cc.store.Revision()+1)

	for {
		select {
		case event, ok := <-watchCh:
			if !ok {
				return nil
			}
			if event.Type != store.EventPut {
				continue
			}
			var cmd model.Command
			if err := json.Unmarshal(event.Value, &cmd); err != nil {
				cc.log.Error("failed to decode command event", zap.Error(err))
				continue
			}
			if cmd.Status == model.CommandPending {
				cc.processCommand(ctx, cmd)
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// drainPending обрабатывает все ожидающие команды, присутствующие в хранилище при запуске.
func (cc *CommandConsumer) drainPending(ctx context.Context) {
	items := cc.store.Prefix(model.CommandsKey(cc.clusterID))
	for _, raw := range items {
		var cmd model.Command
		if err := json.Unmarshal(raw, &cmd); err != nil {
			continue
		}
		if cmd.Status == model.CommandPending {
			cc.processCommand(ctx, cmd)
		}
	}
}

// processCommand помечает команду как выполняемую, выполняет ее, обновляет статус и архивирует.
func (cc *CommandConsumer) processCommand(ctx context.Context, cmd model.Command) {
	cc.log.Info("processing command",
		zap.String("id", cmd.ID),
		zap.String("type", string(cmd.Type)),
		zap.String("cluster_group", cmd.ClusterGroup),
		zap.String("management_group", cmd.ManagementGroup),
		zap.String("user", cmd.User),
		zap.String("remote_addr", cmd.RemoteAddr),
	)

	now := time.Now().UTC()
	cmd.Status = model.CommandRunning
	cmd.StartedAt = &now
	cc.writeCommand(ctx, cmd)

	var execErr error
	switch cmd.Type {
	case model.CommandTypePromote:
		execErr = cc.execPromote(ctx, cmd)
	case model.CommandTypeDemote:
		execErr = cc.execDemote(ctx, cmd)
	case model.CommandTypeDisable:
		execErr = cc.execDisable(ctx, cmd)
	case model.CommandTypeEnable:
		execErr = cc.execEnable(ctx, cmd)
	case model.CommandTypeForcePassive:
		execErr = cc.execForcePassive(ctx, cmd)
	case model.CommandTypeRemoveNode:
		execErr = cc.execRemoveNode(ctx, cmd)
	case model.CommandTypeUpdateUser:
		execErr = cc.execUpdateUser(ctx, cmd)
	case model.CommandTypeDeleteUser:
		execErr = cc.execDeleteUser(ctx, cmd)
	default:
		execErr = fmt.Errorf("unknown command type: %s", cmd.Type)
	}

	finished := time.Now().UTC()
	cmd.FinishedAt = &finished

	if execErr != nil {
		cc.log.Error("command failed", zap.String("id", cmd.ID), zap.Error(execErr))
		cmd.Status = model.CommandFailed
		cmd.Error = execErr.Error()
	} else {
		cc.log.Info("command completed", zap.String("id", cmd.ID))
		cmd.Status = model.CommandCompleted
	}

	cc.writeCommand(ctx, cmd)
	cc.archiveCommand(ctx, cmd)
}

// allRolesInMG возвращает множество ролей всех узлов, входящих в данную MG.
func (cc *CommandConsumer) allRolesInMG(managementGroup string) map[string]struct{} {
	roles := make(map[string]struct{})
	for _, raw := range cc.store.Prefix(model.ConfigNodeRoot(cc.clusterID)) {
		var node model.NodeConfigDocument
		if json.Unmarshal(raw, &node) != nil {
			continue
		}
		for _, mgID := range node.ManagementGroups {
			if mgID == managementGroup {
				for _, role := range node.Roles {
					roles[role] = struct{}{}
				}
				break
			}
		}
	}
	return roles
}

// isMGActiveActiveOnly возвращает true если все роли MG настроены как active_active.
// Роли берутся из node-документов; Mode и defaults.roles - из MG-конфига в store.
func (cc *CommandConsumer) isMGActiveActiveOnly(clusterGroup, managementGroup string) bool {
	roles := cc.allRolesInMG(managementGroup)
	if len(roles) == 0 {
		return false
	}

	mgRaw, ok := cc.store.Get(model.ManagementGroupConfig(cc.clusterID, clusterGroup, managementGroup))
	if !ok {
		return false
	}
	var mgDoc model.ManagementGroupConfigDocument
	if err := json.Unmarshal(mgRaw, &mgDoc); err != nil {
		return false
	}

	mgMode := mgDoc.Mode
	if mgMode == "" {
		mgMode = "active_passive"
	}
	for roleName := range roles {
		mode := mgMode
		if rs, ok := mgDoc.Defaults.Roles[roleName]; ok && rs.Mode != "" {
			mode = rs.Mode
		}
		if mode != "active_active" {
			return false
		}
	}
	return true
}

// cgFailoverMode возвращает failover_mode для конкретной кластерной группы.
// CG-level значение из store имеет приоритет над cluster-level значением из локального конфига.
func (cc *CommandConsumer) cgFailoverMode(clusterGroup string) string {
	if raw, ok := cc.store.Get(model.ConfigClusterGroupMeta(cc.clusterID, clusterGroup)); ok {
		var doc model.ClusterGroupConfigDocument
		if json.Unmarshal(raw, &doc) == nil && doc.FailoverMode != "" {
			return doc.FailoverMode
		}
	}
	return cc.cfg.Cluster.FailoverMode
}

// execPromote меняет приоритеты, чтобы целевая группа управления стала наиболее приоритетной.
// Контроллер обнаружит обновленные приоритеты на следующем цикле сверки и автоматически
// применит двухфазное переключение.
func (cc *CommandConsumer) execPromote(ctx context.Context, cmd model.Command) error {
	// active_active MG: смена приоритетов не нужна - просто включаем управление и active.
	if cc.isMGActiveActiveOnly(cmd.ClusterGroup, cmd.ManagementGroup) {
		cc.log.Info("promote (active_active): writing desired=active",
			zap.String("management_group", cmd.ManagementGroup),
		)
		return cc.writeDesired(ctx, cmd.ClusterGroup, cmd.ManagementGroup, model.DesiredActive, true, false)
	}

	children := cc.store.ListChildren(model.ClusterGroup(cc.clusterID, cmd.ClusterGroup))

	type entry struct {
		mg       string
		priority int
	}
	var entries []entry
	for _, mg := range children {
		raw, ok := cc.store.Get(model.ManagementGroupConfig(cc.clusterID, cmd.ClusterGroup, mg))
		if !ok {
			continue
		}
		var doc model.ManagementGroupConfigDocument
		if err := json.Unmarshal(raw, &doc); err != nil {
			continue
		}
		entries = append(entries, entry{mg: mg, priority: doc.Priority})
	}

	// Находим текущий приоритет целевой группы.
	targetPri := -1
	for _, e := range entries {
		if e.mg == cmd.ManagementGroup {
			targetPri = e.priority
			break
		}
	}
	if targetPri < 0 {
		return fmt.Errorf("management group %q not found in cluster group %q", cmd.ManagementGroup, cmd.ClusterGroup)
	}

	// Находим текущую группу с наивысшим приоритетом (минимальное значение приоритета).
	minPri := targetPri
	minGroup := cmd.ManagementGroup
	for _, e := range entries {
		if e.priority < minPri {
			minPri = e.priority
			minGroup = e.mg
		}
	}

	if minGroup == cmd.ManagementGroup {
		// Целевая группа уже имеет наивысший приоритет.
		// Если уже desired=active - без изменений: activateTarget при наличии живой активной группы
		// записал бы desired=passive и ошибочно перевел бы группу обратно.
		raw, ok := cc.store.Get(model.Desired(cc.clusterID, cmd.ClusterGroup, cmd.ManagementGroup))
		if ok {
			var des model.DesiredDocument
			if json.Unmarshal(raw, &des) == nil && des.State == model.DesiredActive {
				cc.log.Debug("promote: group already has highest priority and is active - no-op",
					zap.String("management_group", cmd.ManagementGroup),
				)
				return nil
			}
		}
		// Наивысший приоритет, но не активна. Используем activateTarget: если есть живая активная
		// группа - она запишет desired=passive и контроллер выполнит двухфазный switchover;
		// если активной группы нет - прямая активация без switchover.
		cc.log.Debug("promote: group already has highest priority, initiating activation",
			zap.String("management_group", cmd.ManagementGroup),
		)
		if err := cc.activateTarget(ctx, cmd.ClusterGroup, cmd.ManagementGroup); err != nil {
			return fmt.Errorf("activating target %s: %w", cmd.ManagementGroup, err)
		}
		cc.log.Info("promote: activated target with highest priority",
			zap.String("promoted", cmd.ManagementGroup), zap.Int("priority", minPri),
		)
		return nil
	}

	// Обмен: цель получает minPri, текущий лидер получает targetPri.
	if err := cc.writePriority(ctx, cmd.ClusterGroup, cmd.ManagementGroup, minPri); err != nil {
		return fmt.Errorf("writing priority for %s: %w", cmd.ManagementGroup, err)
	}
	if err := cc.writePriority(ctx, cmd.ClusterGroup, minGroup, targetPri); err != nil {
		return fmt.Errorf("writing priority for %s: %w", minGroup, err)
	}

	if err := cc.activateTarget(ctx, cmd.ClusterGroup, cmd.ManagementGroup); err != nil {
		return fmt.Errorf("activating target %s: %w", cmd.ManagementGroup, err)
	}

	cc.log.Info("promote: priorities swapped",
		zap.String("promoted", cmd.ManagementGroup), zap.Int("new_priority", minPri),
		zap.String("demoted", minGroup), zap.Int("new_priority", targetPri),
	)
	return nil
}

// execDisable устанавливает managed=false для группы управления, сохраняя текущее желаемое состояние.
// Контроллер прекращает управление группой; воркеры ролей переключаются в режим только-зондирования.
func (cc *CommandConsumer) execDisable(ctx context.Context, cmd model.Command) error {
	raw, ok := cc.store.Get(model.Desired(cc.clusterID, cmd.ClusterGroup, cmd.ManagementGroup))
	if !ok {
		return fmt.Errorf("desired state not found for %s/%s", cmd.ClusterGroup, cmd.ManagementGroup)
	}
	var doc model.DesiredDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("failed to decode desired state: %w", err)
	}
	if !doc.Managed {
		cc.log.Debug("disable: group is already unmanaged - no-op",
			zap.String("management_group", cmd.ManagementGroup),
		)
		return nil
	}
	return cc.writeDesired(ctx, cmd.ClusterGroup, cmd.ManagementGroup, doc.State, false, doc.Forced)
}

// execEnable устанавливает managed=true, возвращая группу под нормальное управление, сохраняя текущее желаемое состояние.
func (cc *CommandConsumer) execEnable(ctx context.Context, cmd model.Command) error {
	raw, ok := cc.store.Get(model.Desired(cc.clusterID, cmd.ClusterGroup, cmd.ManagementGroup))
	if !ok {
		return fmt.Errorf("desired state not found for %s/%s", cmd.ClusterGroup, cmd.ManagementGroup)
	}
	var doc model.DesiredDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("failed to decode desired state: %w", err)
	}
	if doc.Managed {
		cc.log.Debug("enable: group is already under normal management - no-op",
			zap.String("management_group", cmd.ManagementGroup),
		)
		return nil
	}
	return cc.writeDesired(ctx, cmd.ClusterGroup, cmd.ManagementGroup, doc.State, true, doc.Forced)
}

// execDemote останавливает группу управления.
// Для active_active MG: замена и смена приоритетов не нужны - только passive desired.
// В ручном режиме (failover_mode=manual): только переводит группу в passive, замена не активируется.
// В автоматическом режиме: находит пассивную замену, меняет приоритеты и инициирует двухфазное переключение.
// Возвращает ошибку если группа уже passive.
func (cc *CommandConsumer) execDemote(ctx context.Context, cmd model.Command) error {
	raw, ok := cc.store.Get(model.Desired(cc.clusterID, cmd.ClusterGroup, cmd.ManagementGroup))
	if !ok {
		return fmt.Errorf("desired state not found for %s/%s", cmd.ClusterGroup, cmd.ManagementGroup)
	}
	var desiredDoc model.DesiredDocument
	if err := json.Unmarshal(raw, &desiredDoc); err != nil {
		return fmt.Errorf("failed to decode desired state: %w", err)
	}
	if desiredDoc.State == model.DesiredPassive {
		return fmt.Errorf("management group %q is already passive", cmd.ManagementGroup)
	}

	// active_active MG: замена и смена приоритетов не нужны - только passive desired.
	if cc.isMGActiveActiveOnly(cmd.ClusterGroup, cmd.ManagementGroup) {
		cc.log.Info("demote (active_active): writing desired=passive",
			zap.String("management_group", cmd.ManagementGroup),
		)
		return cc.writeDesired(ctx, cmd.ClusterGroup, cmd.ManagementGroup, model.DesiredPassive, true, false)
	}

	// Ручной режим: только останавливаем группу. Замену не выбираем и не активируем -
	// оператор сам решит когда и что запускать командой promote.
	if cc.cgFailoverMode(cmd.ClusterGroup) == "manual" {
		cc.log.Info("demote (manual): writing desired=passive, no replacement",
			zap.String("management_group", cmd.ManagementGroup),
		)
		return cc.writeDesired(ctx, cmd.ClusterGroup, cmd.ManagementGroup, model.DesiredPassive, true, false)
	}

	// Автоматический режим: ищем лучшую замену: managed=true, actual=passive, health=ok, наименьший приоритет.
	type candidate struct {
		mg       string
		priority int
	}
	var best *candidate

	for _, mg := range cc.store.ListChildren(model.ClusterGroup(cc.clusterID, cmd.ClusterGroup)) {
		if mg == cmd.ManagementGroup {
			continue
		}
		desRaw, ok := cc.store.Get(model.Desired(cc.clusterID, cmd.ClusterGroup, mg))
		if !ok {
			continue
		}
		var des model.DesiredDocument
		if err := json.Unmarshal(desRaw, &des); err != nil || !des.Managed {
			continue
		}
		stRaw, ok := cc.store.Get(model.State(cc.clusterID, cmd.ClusterGroup, mg))
		if !ok {
			continue
		}
		var st model.StateDocument
		if err := json.Unmarshal(stRaw, &st); err != nil || st.State != model.ActualPassive || st.Health != model.HealthOK {
			continue
		}
		cfgRaw, ok := cc.store.Get(model.ManagementGroupConfig(cc.clusterID, cmd.ClusterGroup, mg))
		if !ok {
			continue
		}
		var cfg model.ManagementGroupConfigDocument
		if err := json.Unmarshal(cfgRaw, &cfg); err != nil {
			continue
		}
		if best == nil || cfg.Priority < best.priority {
			best = &candidate{mg: mg, priority: cfg.Priority}
		}
	}

	if best == nil {
		return fmt.Errorf("no available passive managed group with health=ok in cluster group %q", cmd.ClusterGroup)
	}

	demotedCfgRaw, ok := cc.store.Get(model.ManagementGroupConfig(cc.clusterID, cmd.ClusterGroup, cmd.ManagementGroup))
	if !ok {
		return fmt.Errorf("config not found for %s", cmd.ManagementGroup)
	}
	var demotedCfg model.ManagementGroupConfigDocument
	if err := json.Unmarshal(demotedCfgRaw, &demotedCfg); err != nil {
		return fmt.Errorf("failed to decode config for %s: %w", cmd.ManagementGroup, err)
	}

	if err := cc.writePriority(ctx, cmd.ClusterGroup, best.mg, demotedCfg.Priority); err != nil {
		return fmt.Errorf("writing priority for %s: %w", best.mg, err)
	}
	if err := cc.writePriority(ctx, cmd.ClusterGroup, cmd.ManagementGroup, best.priority); err != nil {
		return fmt.Errorf("writing priority for %s: %w", cmd.ManagementGroup, err)
	}
	// Только меняем приоритеты - контроллер обнаружит расхождение target/current и запустит
	// двухфазный switchover (demoting -> promoting) с корректным from_mg.

	cc.log.Info("demote (auto): switchover initiated",
		zap.String("demoted", cmd.ManagementGroup), zap.Int("new_priority", best.priority),
		zap.String("replacement", best.mg), zap.Int("new_priority", demotedCfg.Priority),
	)
	return nil
}

// execForcePassive принудительно останавливает группу.
// Для AA-only MG: устанавливает forced=true (managed=true чтобы set_passive выполнился).
// Для AP MG: требует managed=false; переводит в desired=passive+managed=true для остановки сервисов.
func (cc *CommandConsumer) execForcePassive(ctx context.Context, cmd model.Command) error {
	raw, ok := cc.store.Get(model.Desired(cc.clusterID, cmd.ClusterGroup, cmd.ManagementGroup))
	if !ok {
		return fmt.Errorf("desired state not found for %s/%s", cmd.ClusterGroup, cmd.ManagementGroup)
	}
	var doc model.DesiredDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("failed to decode desired state: %w", err)
	}
	if cc.isMGActiveActiveOnly(cmd.ClusterGroup, cmd.ManagementGroup) {
		cc.log.Info("force_passive (active_active): setting forced=true, managed=true",
			zap.String("management_group", cmd.ManagementGroup),
		)
		return cc.writeDesired(ctx, cmd.ClusterGroup, cmd.ManagementGroup, model.DesiredPassive, true, true)
	}
	if doc.Managed {
		return fmt.Errorf("force_passive requires managed=false, group is under normal management")
	}
	// forced=true: принудительно останавливает active_active роли, которые иначе игнорируют desired=passive.
	return cc.writeDesired(ctx, cmd.ClusterGroup, cmd.ManagementGroup, model.DesiredPassive, true, true)
}

// execRemoveNode удаляет постоянную регистрацию узла и связанные per-role desired ключи из etcd.
// Отклоняет команду если сессия узла еще активна (узел онлайн).
func (cc *CommandConsumer) execRemoveNode(ctx context.Context, cmd model.Command) error {
	if cmd.NodeID == "" {
		return fmt.Errorf("remove_node: node_id is empty")
	}
	if _, ok := cc.store.Get(model.Session(cc.clusterID, cmd.NodeID)); ok {
		return fmt.Errorf("node %q is online, stop the agent before removing", cmd.NodeID)
	}

	// Удаляем per-role desired ключи узла — могут остаться от прерванного switchover.
	// Ключи под session lease (role/state) удалены etcd автоматически при дисконнекте агента.
	nodeSegment := "/" + cmd.NodeID + "/"
	for key := range cc.store.Prefix(model.RegistryGroupRoot(cc.clusterID)) {
		if strings.Contains(key, nodeSegment) && strings.HasSuffix(key, "/desired") {
			if err := cc.etcd.Delete(ctx, key); err != nil {
				cc.log.Warn("failed to delete per-role desired key on node removal",
					zap.String("node_id", cmd.NodeID),
					zap.String("key", key),
					zap.Error(err),
				)
			} else {
				cc.log.Info("deleted per-role desired key on node removal",
					zap.String("node_id", cmd.NodeID),
					zap.String("key", key),
				)
			}
		}
	}

	key := model.ConfigNode(cc.clusterID, cmd.NodeID)
	if err := cc.etcd.Delete(ctx, key); err != nil {
		return fmt.Errorf("failed to delete node registration: %w", err)
	}
	cc.log.Info("node registration removed", zap.String("node_id", cmd.NodeID), zap.String("key", key))
	return nil
}

// activateTarget записывает desired=active если нет функционально активной управляемой группы,
// иначе записывает desired=passive, managed=true чтобы контроллер выполнил двухфазное переключение.
// Группа с desired=active но state=failed считается нефункциональной и не блокирует прямую активацию.
func (cc *CommandConsumer) activateTarget(ctx context.Context, clusterGroup, managementGroup string) error {
	if cc.hasNoFunctionalActiveGroup(clusterGroup) {
		if err := cc.writeDesired(ctx, clusterGroup, managementGroup, model.DesiredActive, true, false); err != nil {
			return err
		}
		return cc.demoteCompetingActivePassiveMGs(ctx, clusterGroup, managementGroup)
	}
	return cc.writeDesired(ctx, clusterGroup, managementGroup, model.DesiredPassive, true, false)
}

// hasNoFunctionalActiveGroup возвращает true если ни одна managed active_passive группа с desired=active
// не является функционально активной. Группа с desired=active но state=failed считается отсутствующей -
// двухфазный switchover для нее не имеет смысла.
// active_active-only MG (например арбитры) исключаются: они не участвуют в политике приоритетов
// и не должны блокировать прямую активацию active_passive MG.
func (cc *CommandConsumer) hasNoFunctionalActiveGroup(clusterGroup string) bool {
	for _, mg := range cc.store.ListChildren(model.ClusterGroup(cc.clusterID, clusterGroup)) {
		// active_active MG всегда активны и не участвуют в switchover - пропускаем.
		if cc.isMGActiveActiveOnly(clusterGroup, mg) {
			continue
		}
		desRaw, ok := cc.store.Get(model.Desired(cc.clusterID, clusterGroup, mg))
		if !ok {
			continue
		}
		var des model.DesiredDocument
		if err := json.Unmarshal(desRaw, &des); err != nil || !des.Managed || des.State != model.DesiredActive {
			continue
		}
		stRaw, ok := cc.store.Get(model.State(cc.clusterID, clusterGroup, mg))
		if !ok {
			return false // состояние неизвестно - считаем группу активной
		}
		var st model.StateDocument
		if err := json.Unmarshal(stRaw, &st); err != nil {
			return false
		}
		if st.State != model.ActualFailed && st.Health != model.HealthFailed {
			return false // функциональная активная группа существует
		}
	}
	return true
}

// demoteCompetingActivePassiveMGs переводит все managed active_passive MG в clusterGroup в desired=passive,
// кроме targetMG и active_active MG. Вызывается при прямой активации без двухфазного switchover.
func (cc *CommandConsumer) demoteCompetingActivePassiveMGs(ctx context.Context, clusterGroup, targetMG string) error {
	for _, mg := range cc.store.ListChildren(model.ClusterGroup(cc.clusterID, clusterGroup)) {
		if mg == targetMG {
			continue
		}
		if cc.isMGActiveActiveOnly(clusterGroup, mg) {
			continue
		}
		desRaw, ok := cc.store.Get(model.Desired(cc.clusterID, clusterGroup, mg))
		if !ok {
			continue
		}
		var des model.DesiredDocument
		if err := json.Unmarshal(desRaw, &des); err != nil || !des.Managed {
			continue
		}
		cc.log.Info("promote: demoting competing active_passive group",
			zap.String("cluster_group", clusterGroup),
			zap.String("management_group", mg),
		)
		if err := cc.writeDesired(ctx, clusterGroup, mg, model.DesiredPassive, true, false); err != nil {
			return fmt.Errorf("demoting competing group %s: %w", mg, err)
		}
	}
	return nil
}

func (cc *CommandConsumer) writeDesired(ctx context.Context, clusterGroup, managementGroup string, state model.DesiredState, managed bool, forced bool) error {
	doc := model.DesiredDocument{
		State:     state,
		Managed:   managed,
		Forced:    forced,
		UpdatedAt: time.Now().UTC(),
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	return cc.etcd.Put(ctx, model.Desired(cc.clusterID, clusterGroup, managementGroup), data)
}

func (cc *CommandConsumer) writePriority(ctx context.Context, clusterGroup, managementGroup string, priority int) error {
	key := model.ManagementGroupConfig(cc.clusterID, clusterGroup, managementGroup)
	raw, ok := cc.store.Get(key)
	if !ok {
		return fmt.Errorf("management group config not found: %s/%s", clusterGroup, managementGroup)
	}

	var doc model.ManagementGroupConfigDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}

	doc.Priority = priority
	doc.UpdatedAt = time.Now().UTC()

	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	return cc.etcd.Put(ctx, key, data)
}

// execUpdateUser создает или обновляет пользователя в etcd.
func (cc *CommandConsumer) execUpdateUser(ctx context.Context, cmd model.Command) error {
	if cmd.TargetUsername == "" {
		return fmt.Errorf("update_user: target_username is empty")
	}
	key := model.UserKey(cc.clusterID, auth.UsernameKey(cmd.TargetUsername))
	now := time.Now().UTC()

	var doc model.UserDocument
	if raw, ok := cc.store.Get(key); ok {
		if err := json.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("failed to decode user document: %w", err)
		}
	} else {
		doc = model.UserDocument{
			Username:  cmd.TargetUsername,
			CreatedAt: now,
		}
	}

	passwordChanged := cmd.NewPasswordHash != ""
	if passwordChanged {
		doc.PasswordHash = cmd.NewPasswordHash
	}
	if cmd.NewRole != "" {
		doc.Role = model.UserRole(cmd.NewRole)
	}
	doc.UpdatedAt = now

	data, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("failed to marshal user document: %w", err)
	}
	if err := cc.etcd.Put(ctx, key, data); err != nil {
		return fmt.Errorf("failed to write user document: %w", err)
	}
	cc.log.Info("user saved", zap.String("username", cmd.TargetUsername))

	if passwordChanged {
		cc.invalidateUserSessions(ctx, cmd.TargetUsername)
	}
	return nil
}

// invalidateUserSessions удаляет все активные сессии пользователя.
// Вызывается после смены пароля, чтобы принудить к повторной авторизации.
func (cc *CommandConsumer) invalidateUserSessions(ctx context.Context, username string) {
	sessions := cc.store.Prefix(model.WebSessionsRoot(cc.clusterID))
	for key, raw := range sessions {
		var doc model.WebSessionDocument
		if json.Unmarshal(raw, &doc) != nil {
			continue
		}
		if !strings.EqualFold(doc.Username, username) {
			continue
		}
		if err := cc.etcd.Delete(ctx, key); err != nil {
			cc.log.Warn("failed to invalidate user session",
				zap.String("username", username),
				zap.String("key", key),
				zap.Error(err),
			)
		} else {
			cc.log.Info("user session invalidated", zap.String("username", username))
		}
	}
}

// execDeleteUser удаляет пользователя из etcd.
// Отклоняет команду если пользователь является единственным.
func (cc *CommandConsumer) execDeleteUser(ctx context.Context, cmd model.Command) error {
	if cmd.TargetUsername == "" {
		return fmt.Errorf("delete_user: target_username is empty")
	}
	users := cc.store.Prefix(model.UserKeyRoot(cc.clusterID))
	if len(users) <= 1 {
		return fmt.Errorf("cannot delete the last user")
	}
	key := model.UserKey(cc.clusterID, auth.UsernameKey(cmd.TargetUsername))
	if err := cc.etcd.Delete(ctx, key); err != nil {
		return fmt.Errorf("failed to delete user: %w", err)
	}
	cc.log.Info("user deleted", zap.String("username", cmd.TargetUsername))
	return nil
}

func (cc *CommandConsumer) writeCommand(ctx context.Context, cmd model.Command) {
	data, err := json.Marshal(cmd)
	if err != nil {
		cc.log.Error("failed to marshal command", zap.Error(err))
		return
	}
	if err := cc.etcd.Put(ctx, model.CommandKey(cc.clusterID, cmd.ID), data); err != nil {
		cc.log.Error("failed to write command status", zap.Error(err))
	}
}

func (cc *CommandConsumer) archiveCommand(ctx context.Context, cmd model.Command) {
	data, err := json.Marshal(cmd)
	if err != nil {
		cc.log.Error("failed to marshal command for archive", zap.Error(err))
		return
	}
	if err := cc.etcd.Put(ctx, model.CommandHistoryKey(cc.clusterID, cmd.ID), data); err != nil {
		cc.log.Error("failed to archive command", zap.Error(err))
		return
	}
	if err := cc.etcd.Delete(ctx, model.CommandKey(cc.clusterID, cmd.ID)); err != nil {
		cc.log.Error("failed to delete command from queue", zap.String("id", cmd.ID), zap.Error(err))
	}
}
