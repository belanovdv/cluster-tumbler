// Пакет controller реализует цикл сверки состояния кластера, выполняемый только на лидере.
package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"cluster-tumbler/internal/config"
	"cluster-tumbler/internal/etcd"
	"cluster-tumbler/internal/model"
	"cluster-tumbler/internal/store"

	"go.uber.org/zap"
)

type Controller struct {
	cfg   *config.Config
	store *store.StateStore
	etcd  *etcd.Client
	log   *zap.Logger

	lastManagementGroups map[string][]string
	lastMissing          map[string][]string // ключ: "clusterGroup/mgName" -> последние зарегистрированные отсутствующие ключи роли
}

type groupRuntime struct {
	ClusterGroup    string
	ManagementGroup string
	Priority        int
	Desired         model.DesiredState
	Managed         bool
	Actual          model.ActualState
	Health          model.HealthStatus
	Available       bool
}

type expectedRoleState struct {
	NodeID string
	Role   string
}

func New(cfg *config.Config, st *store.StateStore, etcdClient *etcd.Client, log *zap.Logger) *Controller {
	return &Controller{
		cfg:                  cfg,
		store:                st,
		etcd:                 etcdClient,
		log:                  log,
		lastManagementGroups: make(map[string][]string),
		lastMissing:          make(map[string][]string),
	}
}

func (c *Controller) Run(ctx context.Context) error {
	c.log.Info("starting controller loop")

	notify := c.store.Notify()
	defer c.store.Unsubscribe(notify)

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	if err := c.Reconcile(ctx); err != nil {
		c.log.Error("initial controller reconcile failed", zap.Error(err))
	}

	reconcile := func() {
		if err := c.Reconcile(ctx); err != nil {
			c.log.Error("controller reconcile failed", zap.Error(err))
		}
	}

	for {
		select {
		case <-notify:
			reconcile()

		case <-ticker.C:
			reconcile()

		case <-ctx.Done():
			c.log.Info("controller stopped")
			return ctx.Err()
		}
	}
}

// Reconcile - точка входа для одного цикла сверки: обходит все группы управления и применяет политику.
func (c *Controller) Reconcile(ctx context.Context) error {
	if !c.store.Ready() {
		c.log.Debug("state store is not ready, skip reconcile")
		return nil
	}

	for _, clusterGroup := range c.store.ListChildren(model.RegistryGroupRoot(c.cfg.Cluster.ID)) {
		groupPrefix := model.ClusterGroup(c.cfg.Cluster.ID, clusterGroup)
		managementGroups := c.store.ListChildren(groupPrefix)

		if !reflect.DeepEqual(c.lastManagementGroups[clusterGroup], managementGroups) {
			c.log.Info(
				"discovered management groups changed",
				zap.String("cluster_group", clusterGroup),
				zap.Strings("management_groups", managementGroups),
			)

			c.lastManagementGroups[clusterGroup] = append([]string(nil), managementGroups...)
		}

		runtimes := make([]groupRuntime, 0, len(managementGroups))

		for _, managementGroup := range managementGroups {
			if isSystemKey(managementGroup) {
				continue
			}

			runtime, err := c.reconcileManagementGroup(ctx, clusterGroup, managementGroup)
			if err != nil {
				c.log.Error(
					"management group reconcile failed",
					zap.String("cluster_group", clusterGroup),
					zap.String("management_group", managementGroup),
					zap.Error(err),
				)
				continue
			}

			// Группы из только active_active ролей исключаются из политики приоритетов:
			// они не участвуют в switchover и управляются только командами пользователя.
			if !c.isMGActiveActiveOnly(clusterGroup, managementGroup) {
				runtimes = append(runtimes, runtime)
			}
		}

		if err := c.applyPriorityPolicy(ctx, clusterGroup, runtimes); err != nil {
			c.log.Error(
				"priority policy failed",
				zap.String("cluster_group", clusterGroup),
				zap.Error(err),
			)
		}
	}

	return nil
}

// reconcileManagementGroup агрегирует фактическое состояние/здоровье каждой роли в состояние группы и записывает при изменении.
func (c *Controller) reconcileManagementGroup(
	ctx context.Context,
	clusterGroup string,
	managementGroup string,
) (groupRuntime, error) {
	prefix := model.ManagementGroup(c.cfg.Cluster.ID, clusterGroup, managementGroup)
	items := c.store.Prefix(prefix)
	now := time.Now().UTC()

	desired, managed := c.readDesired(clusterGroup, managementGroup)

	var (
		seenRoles    bool
		seenActive   bool // только active_passive роли
		seenAAActive bool // только active_active роли в active состоянии
		seenPassive  bool
		seenStarting bool
		seenStopping bool

		latestStartingAt time.Time
		latestStoppingAt time.Time
	)

	actualState := model.ActualPassive
	healthStatus := model.HealthOK
	details := ""

	// Вычисляем пропавшие ключи до блока managed: результат нужен как для принятия
	// решений (write managed=false, auto-failover), так и для трансляции health=failed
	// в последующих циклах, когда managed уже false, но агент еще не вернулся.
	missing := c.missingExpectedRoleStates(clusterGroup, managementGroup)
	missingKey := clusterGroup + "/" + managementGroup

	if managed {
		if len(missing) > 0 {
			if c.cgFailoverMode(clusterGroup) == "manual" {
				// Ручной режим: агент потерян — снимаем управление однократно при любом desired.
				// AP и AA роли обрабатываются одинаково: потеря агента всегда требует внимания
				// администратора вне зависимости от того, active или passive группа.
				// Защита force_passive обеспечена механизмом lastMissing: пока набор пропавших
				// ключей не изменился, managed=false не перезаписывается повторно.
				if !reflect.DeepEqual(c.lastMissing[missingKey], missing) {
					c.log.Info(
						"agent lost: disabling management (manual failover mode)",
						zap.String("cluster_group", clusterGroup),
						zap.String("management_group", managementGroup),
						zap.Strings("missing", missing),
					)
					c.lastMissing[missingKey] = append([]string(nil), missing...)
					if err := c.writeDesiredManagedFalse(ctx, clusterGroup, managementGroup, desired, "agent lost"); err != nil {
						return groupRuntime{}, err
					}
					managed = false
				}
				// Транслируем health=failed на уровень MG без изменения actual:
				// оператор должен видеть точку отказа, но автоматический failover не запускается.
				healthStatus = model.HealthFailed
				details = formatMissingRoleStates(missing)
			} else {
				// Автоматический режим: группа переходит в failed → контроллер инициирует failover.
				actualState = model.ActualFailed
				healthStatus = model.HealthFailed
				details = formatMissingRoleStates(missing)

				if !reflect.DeepEqual(c.lastMissing[missingKey], missing) {
					c.log.Info(
						"agent lost: marking group failed (automatic failover mode)",
						zap.String("cluster_group", clusterGroup),
						zap.String("management_group", managementGroup),
						zap.Strings("missing", missing),
					)
					c.lastMissing[missingKey] = append([]string(nil), missing...)
				}
			}
		} else {
			delete(c.lastMissing, missingKey)

			// Нет зарегистрированных узлов - нечем управлять, снимаем флаг managed.
			if len(c.expectedRoleStates(clusterGroup, managementGroup)) == 0 {
				if err := c.writeDesiredManagedFalse(ctx, clusterGroup, managementGroup, desired, "no nodes registered"); err != nil {
					return groupRuntime{}, err
				}
				managed = false
			}
		}
	} else if len(missing) > 0 {
		// managed=false был записан в предыдущем цикле; агент все еще недоступен.
		// Транслируем health=failed чтобы оператор видел состояние в UI.
		healthStatus = model.HealthFailed
		details = formatMissingRoleStates(missing)
	}

	// Читаем mode и defaults.roles MG из store (merged при bootstrap всеми узлами MG).
	var mgDocMode string
	var mgDefaultRoles map[string]model.RoleModeSetting
	if mgRaw, ok := c.store.Get(model.ManagementGroupConfig(c.cfg.Cluster.ID, clusterGroup, managementGroup)); ok {
		var mgDoc model.ManagementGroupConfigDocument
		if json.Unmarshal(mgRaw, &mgDoc) == nil {
			mgDocMode = mgDoc.Mode
			mgDefaultRoles = mgDoc.Defaults.Roles
		}
	}
	mgRoleMode := func(role string) string {
		if rs, ok := mgDefaultRoles[role]; ok && rs.Mode != "" {
			return rs.Mode
		}
		if mgDocMode != "" {
			return mgDocMode
		}
		return "active_passive"
	}

	if actualState != model.ActualFailed {
		for key, value := range items {
			if !strings.HasSuffix(key, "/state") {
				continue
			}

			if key == model.State(c.cfg.Cluster.ID, clusterGroup, managementGroup) {
				continue
			}

			var st model.StateDocument
			if err := json.Unmarshal(value, &st); err != nil {
				c.log.Debug("failed to decode role state", zap.String("key", key), zap.Error(err))
				continue
			}

			seenRoles = true

			// Извлекаем имя роли из ключа: prefix/{nodeID}/{role}/state
			roleName := roleNameFromStateKey(key, prefix)
			isAA := roleName != "" && mgRoleMode(roleName) == "active_active"

			switch st.State {
			case model.ActualFailed:
				actualState = model.ActualFailed
				healthStatus = model.HealthFailed
				details = "one or more roles are failed"

			case model.ActualActive:
				if isAA {
					seenAAActive = true
				} else {
					seenActive = true
				}

			case model.ActualPassive:
				seenPassive = true

			case model.ActualPromoting:
				seenStarting = true
				if st.UpdatedAt.After(latestStartingAt) {
					latestStartingAt = st.UpdatedAt
				}

			case model.ActualDemoting:
				seenStopping = true
				if st.UpdatedAt.After(latestStoppingAt) {
					latestStoppingAt = st.UpdatedAt
				}
			}

			if actualState == model.ActualFailed {
				break
			}
		}
	}

	if actualState != model.ActualFailed {
		switch {
		case !seenRoles:
			// Нет опубликованных состояний ролей. Если есть активные AA-роли - группа активна.
			if seenAAActive {
				actualState = model.ActualActive
			} else {
				actualState = model.ActualPassive
			}
			// Не перезаписываем health если он уже установлен в failed выше (потеря агента).
			if healthStatus != model.HealthFailed {
				healthStatus = model.HealthOK
				details = ""
			}

		case seenStarting || seenStopping:
			healthStatus = model.HealthWarning
			if seenStarting && seenStopping {
				if latestStartingAt.After(latestStoppingAt) {
					actualState = model.ActualPromoting
					details = "one or more roles are promoting"
				} else {
					actualState = model.ActualDemoting
					details = "one or more roles are demoting"
				}
			} else if seenStarting {
				actualState = model.ActualPromoting
				details = "one or more roles are promoting"
			} else {
				actualState = model.ActualDemoting
				details = "one or more roles are demoting"
			}

		case seenAAActive && !seenActive && !seenPassive:
			// Только active_active роли, все активны.
			actualState = model.ActualActive
			healthStatus = model.HealthOK
			details = ""

		case seenActive && !seenPassive:
			actualState = model.ActualActive
			healthStatus = model.HealthOK
			details = ""

		case seenPassive && !seenActive:
			// active_passive роли пассивны; active_active роли могут быть активны - это ожидаемо.
			actualState = model.ActualPassive
			healthStatus = model.HealthOK
			details = ""

		case seenActive && seenPassive:
			// Смешанное состояние: одна группа order завершила переход, следующая ещё нет.
			// Направление определяем по switchover-документу: при promote показываем promoting,
			// при demote (или без документа) - demoting.
			sw, _ := c.readSwitchoverDoc(clusterGroup)
			if sw != nil && sw.Phase == model.SwitchoverPhasePromoting && sw.ToMG == managementGroup {
				actualState = model.ActualPromoting
				healthStatus = model.HealthWarning
				details = "one or more roles are promoting"
			} else {
				actualState = model.ActualDemoting
				healthStatus = model.HealthWarning
				details = "inconsistent role states: mixed active and passive"
			}
		}
	}

	// AA-only MG: если managed=true и desired=active, но actual все еще passive -
	// агент на удаленном узле уже запускает роли, но еще не опубликовал их состояние.
	// Показываем "promoting" чтобы администратор видел, что группа стартует.
	if actualState == model.ActualPassive && desired == model.DesiredActive && managed &&
		c.isMGActiveActiveOnly(clusterGroup, managementGroup) {
		actualState = model.ActualPromoting
		healthStatus = model.HealthWarning
		details = "active_active roles are starting"
	}

	stateKey := model.State(c.cfg.Cluster.ID, clusterGroup, managementGroup)

	stateChanged, stateData, err := c.buildStateIfChanged(stateKey, actualState, healthStatus, details, now)
	if err != nil {
		return groupRuntime{}, err
	}

	if stateChanged {
		c.log.Info(
			"writing management group state",
			zap.String("cluster_group", clusterGroup),
			zap.String("management_group", managementGroup),
			zap.String("state", string(actualState)),
			zap.String("health", string(healthStatus)),
			zap.String("details", details),
		)

		if err := c.etcd.Put(ctx, stateKey, stateData); err != nil {
			return groupRuntime{}, err
		}
	}

	priority := c.readPriority(clusterGroup, managementGroup)

	return groupRuntime{
		ClusterGroup:    clusterGroup,
		ManagementGroup: managementGroup,
		Priority:        priority,
		Desired:         desired,
		Managed:         managed,
		Actual:          actualState,
		Health:          healthStatus,
		Available:       healthStatus != model.HealthFailed && actualState != model.ActualFailed,
	}, nil
}

// readDesired возвращает желаемое состояние и флаг managed для группы управления.
// При отсутствии записи (начальная инициализация / новый узел) возвращает (DesiredPassive, false) - пассивный и неуправляемый по умолчанию.
func (c *Controller) readDesired(clusterGroup, managementGroup string) (model.DesiredState, bool) {
	key := model.Desired(c.cfg.Cluster.ID, clusterGroup, managementGroup)

	raw, ok := c.store.Get(key)
	if !ok {
		return model.DesiredPassive, false
	}

	var doc model.DesiredDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return model.DesiredPassive, false
	}

	return doc.State, doc.Managed
}

// missingExpectedRoleStates возвращает ключи ролей, у которых должен существовать state-ключ, но его нет (агент потерян).
func (c *Controller) missingExpectedRoleStates(
	clusterGroup string,
	managementGroup string,
) []string {
	expected := c.expectedRoleStates(clusterGroup, managementGroup)
	if len(expected) == 0 {
		return nil
	}

	missing := make([]string, 0)

	for _, item := range expected {
		stateKey := model.RoleState(
			c.cfg.Cluster.ID,
			clusterGroup,
			managementGroup,
			item.NodeID,
			item.Role,
		)

		if _, ok := c.store.Get(stateKey); !ok {
			missing = append(missing, item.NodeID+"/"+item.Role+"/state")
		}
	}

	sort.Strings(missing)

	return missing
}

// expectedRoleStates строит список пар (узел, роль), ожидаемых в группе, на основе config/nodes.
func (c *Controller) expectedRoleStates(
	_ string,
	managementGroup string,
) []expectedRoleState {
	nodeItems := c.store.Prefix(model.ConfigNodeRoot(c.cfg.Cluster.ID))
	if len(nodeItems) == 0 {
		return nil
	}

	out := make([]expectedRoleState, 0)

	for _, raw := range nodeItems {
		var node model.NodeConfigDocument
		if err := json.Unmarshal(raw, &node); err != nil {
			continue
		}

		belongs := false
		for _, mgID := range node.ManagementGroups {
			if mgID == managementGroup {
				belongs = true
				break
			}
		}
		if !belongs {
			continue
		}

		for _, role := range node.Roles {
			out = append(out, expectedRoleState{NodeID: node.ID, Role: role})
		}
	}

	return out
}

// allRolesInMG возвращает множество ролей всех узлов, входящих в данную MG.
func (c *Controller) allRolesInMG(managementGroup string) map[string]struct{} {
	roles := make(map[string]struct{})
	for _, raw := range c.store.Prefix(model.ConfigNodeRoot(c.cfg.Cluster.ID)) {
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

// cgFailoverMode возвращает failover_mode для конкретной кластерной группы.
// CG-level значение из store имеет приоритет над cluster-level значением из локального конфига.
func (c *Controller) cgFailoverMode(clusterGroup string) string {
	if raw, ok := c.store.Get(model.ConfigClusterGroupMeta(c.cfg.Cluster.ID, clusterGroup)); ok {
		var doc model.ClusterGroupConfigDocument
		if json.Unmarshal(raw, &doc) == nil && doc.FailoverMode != "" {
			return doc.FailoverMode
		}
	}
	return c.cfg.Cluster.FailoverMode
}

// applyPriorityPolicy применяет желаемые состояния для всех групп управления в кластерной группе.
// В ручном режиме (failover_mode=manual) только обеспечивает что при наличии активной группы остальные
// passive - оператор сам выдает команду promote. В автоматическом режиме самостоятельно выбирает цель
// по приоритету и обрабатывает смену приоритетов при отказе. Переключение двухфазное (demoting -> promoting),
// состояние switchover персистируется в etcd и переживает перезапуск контроллера.
func (c *Controller) applyPriorityPolicy(
	ctx context.Context,
	clusterGroup string,
	groups []groupRuntime,
) error {
	if len(groups) == 0 {
		return nil
	}

	// Автоматический режим: если группа с наивысшим приоритетом отказала, меняем приоритеты со следующей лучшей.
	if c.cgFailoverMode(clusterGroup) == "automatic" {
		if c.handleAutoFailover(ctx, clusterGroup, groups) {
			return nil // priorities written; next reconcile applies them
		}
	}

	// Если switchover уже идет - продолжаем его вне зависимости от текущей цели.
	sw, err := c.readSwitchoverDoc(clusterGroup)
	if err != nil {
		return err
	}
	if sw != nil {
		return c.continueSwitchover(ctx, sw, clusterGroup, groups)
	}

	// Определяем, какая группа в данный момент является активной.
	// Основной сигнал: desired=active (только managed). Дополнительный: desired=passive, но actual все еще
	// active/demoting - группа в процессе слива (Фаза 1 уже записала desired=passive).
	// Группы с managed=false исключаются: контроллер ими не управляет.
	currentActive := currentActiveGroup(groups)

	// Находим доступную управляемую группу с наивысшим приоритетом (одинаково для обоих режимов).
	target := c.findTarget(clusterGroup, groups)
	if target == nil {
		c.log.Debug("applyPriorityPolicy: no suitable target found, skip",
			zap.String("cluster_group", clusterGroup),
		)
		return nil
	}

	c.log.Debug("applyPriorityPolicy: evaluating",
		zap.String("cluster_group", clusterGroup),
		zap.String("current_active", currentActive),
		zap.String("target", target.ManagementGroup),
		zap.String("target_desired", string(target.Desired)),
		zap.String("target_actual", string(target.Actual)),
		zap.String("failover_mode", c.cgFailoverMode(clusterGroup)),
	)

	// currentActive == target: текущая активная группа совпадает с наилучшей целью.
	if currentActive == target.ManagementGroup {
		if target.Desired == model.DesiredPassive {
			// Команда demote: оператор перевел группу в passive. Запускаем упорядоченный demote
			// без фазы promoting (toMG=""). Если порядка ролей нет — агенты читают MG-level desired
			// и демотируются самостоятельно, switchover не нужен.
			firstGroup := c.firstGroupOrderForPhase(currentActive, model.SwitchoverPhaseDemoting)
			if firstGroup > 0 {
				demoteNow := time.Now().UTC()
				timeout := c.switchoverTimeout(clusterGroup, currentActive)
				sw := &model.SwitchoverDocument{
					Phase:      model.SwitchoverPhaseDemoting,
					FromMG:     currentActive,
					ToMG:       "",
					GroupOrder: firstGroup,
					StartedAt:  demoteNow,
					Deadline:   demoteNow.Add(timeout),
				}
				if err := c.writeSwitchoverDoc(ctx, clusterGroup, sw); err != nil {
					return err
				}
				for _, order := range c.allGroupOrdersForMG(currentActive) {
					if order < firstGroup {
						if err := c.writeGroupRoleDesired(ctx, clusterGroup, currentActive, order, model.DesiredActive); err != nil {
							return err
						}
					}
				}
				return nil
			}
		}
		// Целевая группа уже является активной. Обеспечиваем passive для остальных.
		for _, g := range groups {
			if g.ManagementGroup == target.ManagementGroup || !g.Managed {
				continue
			}
			if err := c.writeDesiredIfChanged(ctx, g.ClusterGroup, g.ManagementGroup, model.DesiredPassive); err != nil {
				return err
			}
		}
		return nil
	}

	// currentActive != target: требуется изменение активной группы.
	//
	// Ручной режим: контроллер НЕ принимает автономных решений об активации.
	// Switchover разрешен только если его инициировала команда оператора (promote/demote),
	// которая меняет приоритеты при живой активной группе.
	// Признак команды: currentActive available (не упал) + target != currentActive (приоритеты поменялись).
	// Блокируем автономное поведение:
	//   1. Нет активной группы -> ждем команды promote.
	//   2. Активная группа упала -> ждем действия администратора (нет auto-failover).
	if c.cgFailoverMode(clusterGroup) == "manual" {
		if currentActive == "" {
			// Нет физически активной группы. Продолжаем только если оператор явно выдал команду promote
			// (target.Desired == active). Иначе ждем команды - auto-failover в ручном режиме запрещен.
			if target.Desired != model.DesiredActive {
				return nil
			}
			// promote выдан оператором -> создаем упорядоченный promoting switchover, продолжаем.
		} else {
			for _, g := range groups {
				if g.ManagementGroup == currentActive && !g.Available {
					return nil
				}
			}
			// currentActive available, target != currentActive -> команда оператора -> продолжаем.
		}
	}

	now := time.Now().UTC()

	// Требуется двухфазное переключение - начинаем Фазу 1 (demoting).
	if currentActive != "" {
		timeout := c.switchoverTimeout(clusterGroup, currentActive)
		firstGroup := c.firstGroupOrderForPhase(currentActive, model.SwitchoverPhaseDemoting)
		c.log.Debug("starting switchover phase 1 (demoting)",
			zap.String("cluster_group", clusterGroup),
			zap.String("from_mg", currentActive),
			zap.String("to_mg", target.ManagementGroup),
			zap.Int("first_group_order", firstGroup),
		)
		sw := &model.SwitchoverDocument{
			Phase:      model.SwitchoverPhaseDemoting,
			FromMG:     currentActive,
			ToMG:       target.ManagementGroup,
			GroupOrder: firstGroup,
			StartedAt:  now,
			Deadline:   now.Add(timeout),
		}
		if err := c.writeSwitchoverDoc(ctx, clusterGroup, sw); err != nil {
			return err
		}
		if firstGroup > 0 {
			// Упорядоченный demote: группы с order < firstGroup получают per-role desired=active,
			// чтобы не начали демоут раньше очереди (managed=true, не "серые" в UI).
			// Группа firstGroup per-role desired не получает -> читает MG-level=passive -> демотируется.
			for _, order := range c.allGroupOrdersForMG(currentActive) {
				if order < firstGroup {
					if err := c.writeGroupRoleDesired(ctx, clusterGroup, currentActive, order, model.DesiredActive); err != nil {
						return err
					}
				}
			}
		}
		return c.writeDesiredIfChanged(ctx, clusterGroup, currentActive, model.DesiredPassive)
	}

	// currentActive == "": нет текущей активной группы (только auto-режим доходит сюда,
	// т.к. manual возвращает nil выше при currentActive == "").
	// Если есть неуправляемая группа с desired=active - администратор намеренно вывел ее из управления,
	// контроллер не должен самостоятельно активировать другую группу.
	for _, g := range groups {
		if !g.Managed && g.Desired == model.DesiredActive {
			return nil
		}
	}

	// Нет текущей активной группы -> сразу Фаза 2 (promoting), без фазы demoting.
	timeout := c.switchoverTimeout(clusterGroup, target.ManagementGroup)
	firstGroup := c.firstGroupOrderForPhase(target.ManagementGroup, model.SwitchoverPhasePromoting)
	c.log.Debug("starting switchover phase 2 only (promoting, no active to demote)",
		zap.String("cluster_group", clusterGroup),
		zap.String("to_mg", target.ManagementGroup),
		zap.Int("first_group_order", firstGroup),
	)
	swDoc := &model.SwitchoverDocument{
		Phase:      model.SwitchoverPhasePromoting,
		FromMG:     "",
		ToMG:       target.ManagementGroup,
		GroupOrder: firstGroup,
		StartedAt:  now,
		Deadline:   now.Add(timeout),
	}
	if err := c.writeSwitchoverDoc(ctx, clusterGroup, swDoc); err != nil {
		return err
	}
	if firstGroup > 0 {
		// per-role=passive для групп с order > firstGroup пишем ДО MG=active:
		// агенты проверяют per-role ключ первым, поэтому блокировка должна быть уже в store
		// до того как они увидят MG=active (иначе начнут промот без очередности).
		for _, order := range c.allGroupOrdersForMG(target.ManagementGroup) {
			if order > firstGroup {
				if err := c.writeGroupRoleDesired(ctx, clusterGroup, target.ManagementGroup, order, model.DesiredPassive); err != nil {
					return err
				}
			}
		}
	}
	if err := c.writeDesiredIfChanged(ctx, target.ClusterGroup, target.ManagementGroup, model.DesiredActive); err != nil {
		return err
	}
	for _, g := range groups {
		if g.ManagementGroup == target.ManagementGroup || !g.Managed {
			continue
		}
		if err := c.writeDesiredIfChanged(ctx, g.ClusterGroup, g.ManagementGroup, model.DesiredPassive); err != nil {
			return err
		}
	}
	return nil
}

// continueSwitchover продолжает уже запущенный switchover, читая его состояние из etcd.
// При sw.GroupOrder > 0 применяет упорядоченную обработку ролей по group order.
// Таймаут-аборт (Вариант B): при истечении дедлайна процедура отменяется без активации цели.
func (c *Controller) continueSwitchover(
	ctx context.Context,
	sw *model.SwitchoverDocument,
	clusterGroup string,
	groups []groupRuntime,
) error {
	now := time.Now().UTC()

	switch sw.Phase {
	case model.SwitchoverPhaseDemoting:
		if now.After(sw.Deadline) {
			c.log.Warn("switchover phase 1 timeout: abort",
				zap.String("cluster_group", clusterGroup),
				zap.String("from_mg", sw.FromMG),
				zap.String("to_mg", sw.ToMG),
			)
			if sw.GroupOrder > 0 {
				// Снимаем все per-role desired=active, чтобы оставшиеся группы корректно демотировались.
				c.deleteAllRoleDesired(ctx, clusterGroup, sw.FromMG)
			}
			c.deleteSwitchoverDoc(ctx, clusterGroup)
			return nil
		}

		if sw.GroupOrder > 0 {
			// ensureOrderedDemote: удаляет per-role для текущей группы (-> читает MG-level=passive),
			// гарантирует per-role=active для групп с меньшим order (не начинают раньше очереди).
			if err := c.ensureOrderedDemote(ctx, clusterGroup, sw.FromMG, sw.GroupOrder); err != nil {
				return err
			}
			if !c.isGroupComplete(clusterGroup, sw.FromMG, sw.GroupOrder, model.SwitchoverPhaseDemoting) {
				c.log.Debug("switchover demote: waiting for group to complete",
					zap.String("cluster_group", clusterGroup),
					zap.String("from_mg", sw.FromMG),
					zap.Int("group_order", sw.GroupOrder),
				)
				return nil
			}
			// Группа завершена - переходим к следующей.
			nextOrder := c.nextGroupOrderForPhase(sw.FromMG, sw.GroupOrder, model.SwitchoverPhaseDemoting)
			if nextOrder > 0 {
				c.log.Debug("switchover demote: group complete, advancing to next",
					zap.String("cluster_group", clusterGroup),
					zap.String("from_mg", sw.FromMG),
					zap.Int("completed_order", sw.GroupOrder),
					zap.Int("next_order", nextOrder),
				)
				// Снимаем защиту со следующей группы: удаляем ее per-role=active -> читает MG-level=passive.
				c.deleteGroupRoleDesired(ctx, clusterGroup, sw.FromMG, nextOrder)
				sw.GroupOrder = nextOrder
				return c.writeSwitchoverDoc(ctx, clusterGroup, sw)
			}
			c.log.Debug("switchover demote: all groups complete, clearing per-role desired",
				zap.String("cluster_group", clusterGroup),
				zap.String("from_mg", sw.FromMG),
			)
			// Все группы обработаны.
			c.deleteAllRoleDesired(ctx, clusterGroup, sw.FromMG)
			sw.GroupOrder = 0
			if err := c.writeSwitchoverDoc(ctx, clusterGroup, sw); err != nil {
				return err
			}
			// Все роли уже passive в store -> fromActual = passive, падаем в проверку ниже.
		}

		fromActual := actualOf(groups, sw.FromMG)
		if fromActual == model.ActualPassive || fromActual == model.ActualFailed {
			if sw.ToMG == "" {
				// Demote-only: фаза promoting не нужна — удаляем switchover document.
				c.log.Info("switchover demote-only complete",
					zap.String("cluster_group", clusterGroup),
					zap.String("from_mg", sw.FromMG),
				)
				c.deleteSwitchoverDoc(ctx, clusterGroup)
				return nil
			}
			// Фаза 1 завершена - переходим к Фазе 2 (promoting).
			timeout := c.switchoverTimeout(clusterGroup, sw.ToMG)
			firstGroup := c.firstGroupOrderForPhase(sw.ToMG, model.SwitchoverPhasePromoting)
			sw.Phase = model.SwitchoverPhasePromoting
			sw.GroupOrder = firstGroup
			sw.StartedAt = now
			sw.Deadline = now.Add(timeout)
			if err := c.writeSwitchoverDoc(ctx, clusterGroup, sw); err != nil {
				return err
			}
			if firstGroup > 0 {
				// Группы с order > firstGroup получают per-role desired=passive ДО записи MG=active,
				// иначе агенты увидят active и начнут промот без учета очередности.
				for _, order := range c.allGroupOrdersForMG(sw.ToMG) {
					if order > firstGroup {
						if err := c.writeGroupRoleDesired(ctx, clusterGroup, sw.ToMG, order, model.DesiredPassive); err != nil {
							return err
						}
					}
				}
			}
			if err := c.writeDesiredIfChanged(ctx, clusterGroup, sw.ToMG, model.DesiredActive); err != nil {
				return err
			}
			return nil
		}

		// Фаза 1 еще идет - гарантируем desired=passive на fromMG.
		return c.writeDesiredIfChanged(ctx, clusterGroup, sw.FromMG, model.DesiredPassive)

	case model.SwitchoverPhasePromoting:
		if now.After(sw.Deadline) {
			c.log.Warn("switchover phase 2 timeout: abort",
				zap.String("cluster_group", clusterGroup),
				zap.String("to_mg", sw.ToMG),
			)
			if sw.GroupOrder > 0 {
				c.deleteAllRoleDesired(ctx, clusterGroup, sw.ToMG)
			}
			c.deleteSwitchoverDoc(ctx, clusterGroup)
			return c.writeDesiredIfChanged(ctx, clusterGroup, sw.ToMG, model.DesiredPassive)
		}

		toActual := actualOf(groups, sw.ToMG)
		if toActual == model.ActualFailed {
			c.log.Warn("switchover phase 2 abort: target failed",
				zap.String("cluster_group", clusterGroup),
				zap.String("to_mg", sw.ToMG),
			)
			if sw.GroupOrder > 0 {
				c.deleteAllRoleDesired(ctx, clusterGroup, sw.ToMG)
			}
			c.deleteSwitchoverDoc(ctx, clusterGroup)
			return c.writeDesiredIfChanged(ctx, clusterGroup, sw.ToMG, model.DesiredPassive)
		}

		if sw.GroupOrder > 0 {
			// ensureOrderedPromote: удаляет per-role для текущей группы (-> читает MG-level=active),
			// гарантирует per-role=passive для групп с большим order (ждут очереди).
			if err := c.ensureOrderedPromote(ctx, clusterGroup, sw.ToMG, sw.GroupOrder); err != nil {
				return err
			}
			if !c.isGroupComplete(clusterGroup, sw.ToMG, sw.GroupOrder, model.SwitchoverPhasePromoting) {
				c.log.Debug("switchover promote: waiting for group to complete",
					zap.String("cluster_group", clusterGroup),
					zap.String("to_mg", sw.ToMG),
					zap.Int("group_order", sw.GroupOrder),
				)
				return nil
			}
			nextOrder := c.nextGroupOrderForPhase(sw.ToMG, sw.GroupOrder, model.SwitchoverPhasePromoting)
			if nextOrder > 0 {
				c.log.Debug("switchover promote: group complete, advancing to next",
					zap.String("cluster_group", clusterGroup),
					zap.String("to_mg", sw.ToMG),
					zap.Int("completed_order", sw.GroupOrder),
					zap.Int("next_order", nextOrder),
				)
				// Снимаем защиту со следующей группы: удаляем per-role=passive -> читает MG-level=active.
				c.deleteGroupRoleDesired(ctx, clusterGroup, sw.ToMG, nextOrder)
				sw.GroupOrder = nextOrder
				return c.writeSwitchoverDoc(ctx, clusterGroup, sw)
			}
			c.log.Debug("switchover promote: all groups complete, clearing per-role desired",
				zap.String("cluster_group", clusterGroup),
				zap.String("to_mg", sw.ToMG),
			)
			// Все группы запущены.
			c.deleteAllRoleDesired(ctx, clusterGroup, sw.ToMG)
			sw.GroupOrder = 0
			if err := c.writeSwitchoverDoc(ctx, clusterGroup, sw); err != nil {
				return err
			}
			// Все роли уже active в store -> toActual = active, падаем в проверку ниже.
		}

		if toActual == model.ActualActive {
			c.deleteSwitchoverDoc(ctx, clusterGroup)
			for _, g := range groups {
				if g.ManagementGroup == sw.ToMG || !g.Managed {
					continue
				}
				if err := c.writeDesiredIfChanged(ctx, g.ClusterGroup, g.ManagementGroup, model.DesiredPassive); err != nil {
					return err
				}
			}
			return nil
		}

		// Фаза 2 еще идет - гарантируем desired=active на toMG.
		return c.writeDesiredIfChanged(ctx, clusterGroup, sw.ToMG, model.DesiredActive)

	default:
		c.log.Warn("unknown switchover phase, aborting", zap.String("phase", string(sw.Phase)))
		c.deleteSwitchoverDoc(ctx, clusterGroup)
		return nil
	}
}

// readSwitchoverDoc читает документ switchover из in-memory store (реплика etcd).
func (c *Controller) readSwitchoverDoc(clusterGroup string) (*model.SwitchoverDocument, error) {
	key := model.Switchover(c.cfg.Cluster.ID, clusterGroup)
	raw, ok := c.store.Get(key)
	if !ok {
		return nil, nil
	}
	var doc model.SwitchoverDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		c.log.Warn("failed to decode switchover document, ignoring",
			zap.String("key", key), zap.Error(err))
		return nil, nil
	}
	return &doc, nil
}

// writeSwitchoverDoc записывает документ switchover в etcd.
func (c *Controller) writeSwitchoverDoc(ctx context.Context, clusterGroup string, doc *model.SwitchoverDocument) error {
	key := model.Switchover(c.cfg.Cluster.ID, clusterGroup)
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	c.log.Info("writing switchover document",
		zap.String("cluster_group", clusterGroup),
		zap.String("phase", string(doc.Phase)),
		zap.String("from_mg", doc.FromMG),
		zap.String("to_mg", doc.ToMG),
		zap.Time("deadline", doc.Deadline),
	)
	return c.etcd.Put(ctx, key, data)
}

// deleteSwitchoverDoc удаляет документ switchover из etcd.
func (c *Controller) deleteSwitchoverDoc(ctx context.Context, clusterGroup string) {
	key := model.Switchover(c.cfg.Cluster.ID, clusterGroup)
	c.log.Info("deleting switchover document", zap.String("cluster_group", clusterGroup))
	if err := c.etcd.Delete(ctx, key); err != nil {
		c.log.Error("failed to delete switchover document", zap.String("key", key), zap.Error(err))
	}
}

// currentActiveGroup возвращает имя управляемой группы, которую считаем «текущей активной».
// Два сигнала (в порядке приоритета):
//  1. desired=active И actual=active/promoting - явно назначена и реально активна.
//  2. desired=passive, но actual=active/demoting - команда смены уже выдана (desired изменен),
//     но физически группа еще работает; нужно сначала ее слить, до промота следующей.
func currentActiveGroup(groups []groupRuntime) string {
	for _, g := range groups {
		if g.Managed && g.Desired == model.DesiredActive &&
			(g.Actual == model.ActualActive || g.Actual == model.ActualPromoting) {
			return g.ManagementGroup
		}
	}
	for _, g := range groups {
		if g.Managed && g.Desired == model.DesiredPassive &&
			(g.Actual == model.ActualActive || g.Actual == model.ActualDemoting) {
			return g.ManagementGroup
		}
	}
	return ""
}

// actualOf возвращает actual-состояние группы по имени, или пустую строку если не найдена.
func actualOf(groups []groupRuntime, mgName string) model.ActualState {
	for _, g := range groups {
		if g.ManagementGroup == mgName {
			return g.Actual
		}
	}
	return ""
}

// isMGActiveActiveOnly возвращает true если все роли группы управления настроены как active_active.
// Роли берутся из node-документов; Mode и defaults.roles - из MG-конфига в store.
func (c *Controller) isMGActiveActiveOnly(clusterGroup, managementGroup string) bool {
	roles := c.allRolesInMG(managementGroup)
	if len(roles) == 0 {
		return false
	}

	mgRaw, ok := c.store.Get(model.ManagementGroupConfig(c.cfg.Cluster.ID, clusterGroup, managementGroup))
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

// mgRoleModeFunc читает конфиг MG из store один раз и возвращает функцию определения режима роли.
// Возвращаемая функция возвращает "active_active" или "active_passive" (по умолчанию).
func (c *Controller) mgRoleModeFunc(clusterGroup, managementGroup string) func(role string) string {
	raw, ok := c.store.Get(model.ManagementGroupConfig(c.cfg.Cluster.ID, clusterGroup, managementGroup))
	if !ok {
		return func(string) string { return "active_passive" }
	}
	var mgDoc model.ManagementGroupConfigDocument
	if json.Unmarshal(raw, &mgDoc) != nil {
		return func(string) string { return "active_passive" }
	}
	mgMode := mgDoc.Mode
	if mgMode == "" {
		mgMode = "active_passive"
	}
	return func(role string) string {
		if rs, ok := mgDoc.Defaults.Roles[role]; ok && rs.Mode != "" {
			return rs.Mode
		}
		return mgMode
	}
}

// findTarget возвращает доступную управляемую группу с наивысшим приоритетом (минимальным значением Priority).
// Группы с managed=false исключаются из кандидатов.
func (c *Controller) findTarget(_ string, groups []groupRuntime) *groupRuntime {
	var result *groupRuntime
	for i := range groups {
		g := &groups[i]
		if !g.Managed {
			continue
		}
		if !g.Available {
			continue
		}
		if result == nil || g.Priority < result.Priority {
			result = g
		}
	}
	return result
}

// switchoverTimeout вычисляет максимальное время перехода группы управления в passive/failed
// на основе таймаутов check_interval + converge + exec ее ролей. Возвращает 30s если неизвестно.
func (c *Controller) switchoverTimeout(_, managementGroup string) time.Duration {
	rolesSet := c.allRolesInMG(managementGroup)
	ids := make([]string, 0, len(rolesSet))
	for id := range rolesSet {
		ids = append(ids, id)
	}
	return config.RoleGroupTimeout(ids, c.cfg.Roles)
}

// writePriority обновляет поле Priority в конфиг-документе группы управления в etcd.
func (c *Controller) writePriority(ctx context.Context, clusterGroup, managementGroup string, priority int) {
	key := model.ManagementGroupConfig(c.cfg.Cluster.ID, clusterGroup, managementGroup)

	raw, ok := c.store.Get(key)
	if !ok {
		c.log.Warn("management group config not found for priority update",
			zap.String("cluster_group", clusterGroup),
			zap.String("management_group", managementGroup),
		)
		return
	}

	var doc model.ManagementGroupConfigDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		c.log.Error("failed to decode management group config for priority update", zap.Error(err))
		return
	}

	if doc.Priority == priority {
		return
	}

	doc.Priority = priority
	doc.UpdatedAt = time.Now().UTC()

	data, err := json.Marshal(doc)
	if err != nil {
		c.log.Error("failed to marshal management group config", zap.Error(err))
		return
	}

	c.log.Info("writing management group priority",
		zap.String("cluster_group", clusterGroup),
		zap.String("management_group", managementGroup),
		zap.Int("priority", priority),
	)

	if err := c.etcd.Put(ctx, key, data); err != nil {
		c.log.Error("failed to write management group priority", zap.Error(err))
	}
}

// handleAutoFailover обнаруживает отказ группы с наивысшим приоритетом и меняет ее приоритет со
// следующей лучшей доступной группой. Возвращает true если приоритеты изменены (вызывающий должен
// пропустить дальнейшее применение политики и ждать следующего цикла сверки).
func (c *Controller) handleAutoFailover(ctx context.Context, clusterGroup string, groups []groupRuntime) bool {
	// Находим минимальное значение приоритета.
	minPri := -1
	for _, g := range groups {
		if minPri < 0 || g.Priority < minPri {
			minPri = g.Priority
		}
	}
	if minPri < 0 {
		return false
	}

	// Проверяем, есть ли недоступные (failed) группы с наивысшим приоритетом из-за непреднамеренного отказа.
	// Группы с managed=false исключаются - намеренные административные действия не запускают auto-failover.
	topFailed := false
	for _, g := range groups {
		if g.Priority == minPri && !g.Available && g.Managed {
			topFailed = true
			break
		}
	}
	if !topFailed {
		return false
	}

	// Находим следующий лучший приоритет среди доступных групп.
	nextPri := -1
	for _, g := range groups {
		if !g.Available {
			continue
		}
		if nextPri < 0 || g.Priority < nextPri {
			nextPri = g.Priority
		}
	}
	if nextPri < 0 {
		c.log.Warn("auto failover: no available groups to promote", zap.String("cluster_group", clusterGroup))
		return false
	}

	// Обмен: отказавшие группы с наивысшим приоритетом получают nextPri; следующие лучшие доступные группы получают minPri.
	for _, g := range groups {
		if g.Priority == minPri && !g.Available {
			c.writePriority(ctx, clusterGroup, g.ManagementGroup, nextPri)
			c.log.Info("auto failover: demoted failed group",
				zap.String("cluster_group", clusterGroup),
				zap.String("management_group", g.ManagementGroup),
				zap.Int("old_priority", minPri),
				zap.Int("new_priority", nextPri),
			)
		} else if g.Priority == nextPri && g.Available {
			c.writePriority(ctx, clusterGroup, g.ManagementGroup, minPri)
			c.log.Info("auto failover: promoted group",
				zap.String("cluster_group", clusterGroup),
				zap.String("management_group", g.ManagementGroup),
				zap.Int("old_priority", nextPri),
				zap.Int("new_priority", minPri),
			)
		}
	}

	return true
}

func (c *Controller) writeDesiredIfChanged(
	ctx context.Context,
	clusterGroup string,
	managementGroup string,
	target model.DesiredState,
) error {
	key := model.Desired(c.cfg.Cluster.ID, clusterGroup, managementGroup)

	raw, exists := c.store.Get(key)
	if exists {
		var current model.DesiredDocument
		if err := json.Unmarshal(raw, &current); err == nil {
			if current.State == target && current.Managed {
				return nil
			}
		}
	}

	doc := model.DesiredDocument{
		State:     target,
		Managed:   true,
		UpdatedAt: time.Now().UTC(),
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}

	c.log.Info(
		"writing desired from priority policy",
		zap.String("cluster_group", clusterGroup),
		zap.String("management_group", managementGroup),
		zap.String("desired", string(target)),
	)

	return c.etcd.Put(ctx, key, data)
}

func (c *Controller) readPriority(clusterGroup string, managementGroup string) int {
	key := model.ManagementGroupConfig(c.cfg.Cluster.ID, clusterGroup, managementGroup)

	raw, ok := c.store.Get(key)
	if !ok {
		return 1000
	}

	var doc model.ManagementGroupConfigDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return 1000
	}

	if doc.Priority <= 0 {
		return 1000
	}

	return doc.Priority
}

// writeDesiredManagedFalse записывает desired-документ с managed=false, сохраняя текущее desired state.
// reason — короткая причина для лога (например "no nodes registered", "agent lost").
func (c *Controller) writeDesiredManagedFalse(
	ctx context.Context,
	clusterGroup, managementGroup string,
	currentState model.DesiredState,
	reason string,
) error {
	key := model.Desired(c.cfg.Cluster.ID, clusterGroup, managementGroup)

	if raw, ok := c.store.Get(key); ok {
		var cur model.DesiredDocument
		if json.Unmarshal(raw, &cur) == nil && !cur.Managed {
			return nil
		}
	}

	doc := model.DesiredDocument{
		State:     currentState,
		Managed:   false,
		UpdatedAt: time.Now().UTC(),
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}

	c.log.Info("auto-disabling management: "+reason,
		zap.String("cluster_group", clusterGroup),
		zap.String("management_group", managementGroup),
	)

	return c.etcd.Put(ctx, key, data)
}

// buildStateIfChanged сериализует новый StateDocument только если state, health или details отличаются от сохраненного значения.
func (c *Controller) buildStateIfChanged(
	key string,
	state model.ActualState,
	health model.HealthStatus,
	details string,
	updatedAt time.Time,
) (bool, []byte, error) {
	next := model.StateDocument{
		State:     state,
		Health:    health,
		UpdatedAt: updatedAt,
		Details:   details,
	}

	if currentRaw, exists := c.store.Get(key); exists {
		var current model.StateDocument
		if err := json.Unmarshal(currentRaw, &current); err == nil {
			if current.State == next.State && current.Health == next.Health && current.Details == next.Details {
				return false, nil, nil
			}
		}
	}

	data, err := json.Marshal(next)
	if err != nil {
		return false, nil, err
	}

	return true, data, nil
}

func isSystemKey(name string) bool {
	switch name {
	case "leadership", "commands", "commands_history", "registry", "session", "config", "switchover":
		return true
	default:
		return false
	}
}

// roleNameFromStateKey извлекает имя роли из ключа состояния роли.
// Формат ключа: {prefix}/{nodeID}/{role}/state -> возвращает {role}.
func roleNameFromStateKey(key, prefix string) string {
	rel := strings.TrimPrefix(key, prefix)
	parts := strings.FieldsFunc(rel, func(r rune) bool { return r == '/' })
	// parts: [nodeID, role, "state"]
	if len(parts) < 2 {
		return ""
	}
	return parts[len(parts)-2]
}

func formatMissingRoleStates(missing []string) string {
	if len(missing) == 0 {
		return ""
	}

	return fmt.Sprintf("agent lost: %s", strings.Join(missing, ","))
}

// --- Управление упорядоченным switchover по полю Order ролей ---

// roleOrderFromStore читает значение Order для роли из config/roles/{roleID}.
func (c *Controller) roleOrderFromStore(roleID string) int {
	raw, ok := c.store.Get(model.ConfigRole(c.cfg.Cluster.ID, roleID))
	if !ok {
		return 0
	}
	var doc model.RoleConfigDocument
	if json.Unmarshal(raw, &doc) != nil {
		return 0
	}
	return doc.Order
}

// allGroupOrdersForMG возвращает отсортированные уникальные значения order всех ролей MG.
// Роли с order=0 (не задан явно, в UI отображается как 999) исключаются:
// они не участвуют в упорядоченном переключении и всегда читают MG-level desired.
// Это исключает коллизию: 0 используется как sentinel «больше групп нет».
func (c *Controller) allGroupOrdersForMG(managementGroup string) []int {
	roles := c.allRolesInMG(managementGroup)
	seen := make(map[int]struct{})
	for roleID := range roles {
		if o := c.roleOrderFromStore(roleID); o > 0 {
			seen[o] = struct{}{}
		}
	}
	orders := make([]int, 0, len(seen))
	for o := range seen {
		orders = append(orders, o)
	}
	sort.Ints(orders)
	return orders
}

// rolesInOrderGroup возвращает роли MG с заданным значением order.
func (c *Controller) rolesInOrderGroup(managementGroup string, orderValue int) []string {
	roles := c.allRolesInMG(managementGroup)
	out := make([]string, 0)
	for roleID := range roles {
		if c.roleOrderFromStore(roleID) == orderValue {
			out = append(out, roleID)
		}
	}
	sort.Strings(out)
	return out
}

// firstGroupOrderForPhase возвращает первое значение order для начала switchover:
// demote - максимальное (останавливаем с конца), promote - минимальное (запускаем с начала).
// Возвращает 0 если в MG нет зарегистрированных ролей (порядок не нужен).
func (c *Controller) firstGroupOrderForPhase(managementGroup string, phase model.SwitchoverPhase) int {
	orders := c.allGroupOrdersForMG(managementGroup)
	if len(orders) <= 1 {
		// Ноль или одна группа: упорядочивание не имеет смысла.
		return 0
	}
	if phase == model.SwitchoverPhaseDemoting {
		return orders[len(orders)-1]
	}
	return orders[0]
}

// nextGroupOrderForPhase возвращает следующее значение order после current.
// Возвращает 0 если обработка групп завершена.
func (c *Controller) nextGroupOrderForPhase(managementGroup string, currentOrder int, phase model.SwitchoverPhase) int {
	orders := c.allGroupOrdersForMG(managementGroup)
	if phase == model.SwitchoverPhaseDemoting {
		// убываем: ищем наибольшее значение меньше текущего
		best, found := 0, false
		for _, o := range orders {
			if o < currentOrder && (!found || o > best) {
				best = o
				found = true
			}
		}
		return best
	}
	// promote: возрастаем
	for _, o := range orders {
		if o > currentOrder {
			return o
		}
	}
	return 0
}

// isGroupComplete проверяет, завершила ли текущая группа ролей переход.
// demote: все active_passive роли группы имеют state=passive или failed.
// promote: все active_passive роли группы имеют state=active или failed.
// active_active роли не участвуют в promote/demote - они всегда запущены и пропускаются.
func (c *Controller) isGroupComplete(clusterGroup, managementGroup string, orderValue int, phase model.SwitchoverPhase) bool {
	groupRoles := c.rolesInOrderGroup(managementGroup, orderValue)
	if len(groupRoles) == 0 {
		return true
	}
	roleSet := make(map[string]struct{}, len(groupRoles))
	for _, r := range groupRoles {
		roleSet[r] = struct{}{}
	}

	roleMode := c.mgRoleModeFunc(clusterGroup, managementGroup)

	for _, nr := range c.expectedRoleStates(clusterGroup, managementGroup) {
		if _, inGroup := roleSet[nr.Role]; !inGroup {
			continue
		}
		// active_active роли всегда запущены; promote/demote их не затрагивает
		if roleMode(nr.Role) == "active_active" {
			continue
		}
		stateKey := model.RoleState(c.cfg.Cluster.ID, clusterGroup, managementGroup, nr.NodeID, nr.Role)
		raw, ok := c.store.Get(stateKey)
		if !ok {
			return false
		}
		var st model.StateDocument
		if json.Unmarshal(raw, &st) != nil {
			return false
		}
		if phase == model.SwitchoverPhaseDemoting {
			if st.State != model.ActualPassive && st.State != model.ActualFailed {
				return false
			}
		} else {
			if st.State != model.ActualActive && st.State != model.ActualFailed {
				return false
			}
		}
	}
	return true
}

// writeGroupRoleDesired записывает per-role desired для всех узлов, чьи роли входят в orderValue.
func (c *Controller) writeGroupRoleDesired(
	ctx context.Context,
	clusterGroup, managementGroup string,
	orderValue int,
	state model.DesiredState,
) error {
	groupRoles := c.rolesInOrderGroup(managementGroup, orderValue)
	if len(groupRoles) == 0 {
		return nil
	}
	roleSet := make(map[string]struct{}, len(groupRoles))
	for _, r := range groupRoles {
		roleSet[r] = struct{}{}
	}

	doc := model.DesiredDocument{
		State:     state,
		Managed:   true,
		UpdatedAt: time.Now().UTC(),
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}

	roleMode := c.mgRoleModeFunc(clusterGroup, managementGroup)

	for _, nr := range c.expectedRoleStates(clusterGroup, managementGroup) {
		if _, inGroup := roleSet[nr.Role]; !inGroup {
			continue
		}
		// active_active роли не получают per-role desired: они всегда active вне зависимости от switchover
		if roleMode(nr.Role) == "active_active" {
			continue
		}
		key := model.RoleDesired(c.cfg.Cluster.ID, clusterGroup, managementGroup, nr.NodeID, nr.Role)
		if existing, ok := c.store.Get(key); ok {
			var cur model.DesiredDocument
			if json.Unmarshal(existing, &cur) == nil && cur.State == state && cur.Managed {
				continue
			}
		}
		c.log.Info("writing per-role desired for order group",
			zap.String("cluster_group", clusterGroup),
			zap.String("management_group", managementGroup),
			zap.String("node", nr.NodeID),
			zap.String("role", nr.Role),
			zap.Int("order", orderValue),
			zap.String("desired", string(state)),
		)
		if err := c.etcd.Put(ctx, key, data); err != nil {
			return err
		}
	}
	return nil
}

// deleteGroupRoleDesired удаляет per-role desired ключи для ролей в группе.
// Не проверяет store перед удалением: store может не отражать свежезаписанный ключ
// (watch-событие еще в пути), etcd молча игнорирует Delete несуществующего ключа.
func (c *Controller) deleteGroupRoleDesired(ctx context.Context, clusterGroup, managementGroup string, orderValue int) {
	groupRoles := c.rolesInOrderGroup(managementGroup, orderValue)
	roleSet := make(map[string]struct{}, len(groupRoles))
	for _, r := range groupRoles {
		roleSet[r] = struct{}{}
	}
	for _, nr := range c.expectedRoleStates(clusterGroup, managementGroup) {
		if _, inGroup := roleSet[nr.Role]; !inGroup {
			continue
		}
		key := model.RoleDesired(c.cfg.Cluster.ID, clusterGroup, managementGroup, nr.NodeID, nr.Role)
		if err := c.etcd.Delete(ctx, key); err != nil {
			c.log.Error("failed to delete per-role desired", zap.String("key", key), zap.Error(err))
		}
	}
}

// deleteAllRoleDesired удаляет все per-role desired ключи в MG (cleanup при аборте/завершении).
// Не проверяет store: ключ мог быть записан в etcd но еще не пришел по watch; Delete - идемпотентна.
func (c *Controller) deleteAllRoleDesired(ctx context.Context, clusterGroup, managementGroup string) {
	for _, nr := range c.expectedRoleStates(clusterGroup, managementGroup) {
		key := model.RoleDesired(c.cfg.Cluster.ID, clusterGroup, managementGroup, nr.NodeID, nr.Role)
		if err := c.etcd.Delete(ctx, key); err != nil {
			c.log.Error("failed to delete per-role desired", zap.String("key", key), zap.Error(err))
		}
	}
}

// ensureOrderedDemote гарантирует корректное per-role desired состояние при упорядоченном demote:
// текущая группа (groupOrder) не имеет per-role desired -> читает MG-level=passive и демотируется,
// группы с меньшим order защищены per-role desired=active (остаются активными до своей очереди).
func (c *Controller) ensureOrderedDemote(ctx context.Context, clusterGroup, mgID string, groupOrder int) error {
	// Снимаем per-role для текущей группы если вдруг есть (idempotency при рестарте после частичного advance).
	c.deleteGroupRoleDesired(ctx, clusterGroup, mgID, groupOrder)
	// Защищаем все группы с меньшим order.
	for _, order := range c.allGroupOrdersForMG(mgID) {
		if order < groupOrder {
			if err := c.writeGroupRoleDesired(ctx, clusterGroup, mgID, order, model.DesiredActive); err != nil {
				return err
			}
		}
	}
	return nil
}

// ensureOrderedPromote аналогично для фазы promote:
// текущая группа не имеет per-role desired -> читает MG-level=active и промотируется,
// группы с большим order защищены per-role desired=passive (ждут своей очереди).
func (c *Controller) ensureOrderedPromote(ctx context.Context, clusterGroup, mgID string, groupOrder int) error {
	c.deleteGroupRoleDesired(ctx, clusterGroup, mgID, groupOrder)
	for _, order := range c.allGroupOrdersForMG(mgID) {
		if order > groupOrder {
			if err := c.writeGroupRoleDesired(ctx, clusterGroup, mgID, order, model.DesiredPassive); err != nil {
				return err
			}
		}
	}
	return nil
}
