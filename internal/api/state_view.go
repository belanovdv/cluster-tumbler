// view.go строит иерархию StateView JSON из дерева хранилища в памяти.
package api

import (
	"encoding/json"
	"sort"
	"time"

	"cluster-tumbler/internal/model"
	"cluster-tumbler/internal/store"
)

// expectedNodeEntry описывает ожидаемый узел и его роли согласно конфигу.
type expectedNodeEntry struct {
	nodeID string
	roles  []string
}

type StateView struct {
	Ready       bool           `json:"ready"`
	Revision    int64          `json:"revision"`
	CurrentUser string         `json:"current_user,omitempty"`
	CurrentRole model.UserRole `json:"current_role,omitempty"`
	Cluster     *ClusterView   `json:"cluster"`
}

type ClusterView struct {
	ID           string                                `json:"id"`
	Name         string                                `json:"name"`
	Version      string                                `json:"version,omitempty"`
	FailoverMode string                                `json:"failover_mode,omitempty"`
	Leadership   json.RawMessage                       `json:"leadership,omitempty"`
	Config       map[string]map[string]json.RawMessage `json:"config,omitempty"`
	Registry     map[string]json.RawMessage            `json:"registry,omitempty"`
	Session      map[string]json.RawMessage            `json:"session,omitempty"`
	Groups       map[string]*ClusterGroupView          `json:"groups"`
}

type SwitchoverView struct {
	Phase    string `json:"phase"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Started  string `json:"started,omitempty"`
	Deadline string `json:"deadline,omitempty"`
}

type ClusterGroupView struct {
	ID               string                          `json:"id"`
	Name             string                          `json:"name"`
	FailoverMode     string                          `json:"failover_mode,omitempty"`
	Switchover       SwitchoverView                  `json:"switchover"`
	ManagementGroups map[string]*ManagementGroupView `json:"management_groups"`
}

type ManagementGroupView struct {
	ID       string                   `json:"id"`
	Name     string                   `json:"name"`
	Mode     string                   `json:"mode,omitempty"`
	Config   json.RawMessage          `json:"config,omitempty"`
	Desired  json.RawMessage          `json:"desired,omitempty"`
	State    json.RawMessage          `json:"state,omitempty"`
	Controls *ManagementGroupControls `json:"controls,omitempty"`
	Nodes    map[string]*NodeView     `json:"nodes,omitempty"`
}

type ManagementGroupControls struct {
	State      ControlAction `json:"state"`
	Management ControlAction `json:"management"`
}

type ControlAction struct {
	Action    string `json:"action"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

type NodeView struct {
	ID    string               `json:"id"`
	Name  string               `json:"name"`
	Roles map[string]*RoleView `json:"roles,omitempty"`
}

type RoleView struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Order int             `json:"order,omitempty"`
	Mode  string          `json:"mode,omitempty"`
	State json.RawMessage `json:"state,omitempty"`
}

// BuildStateView - точка входа для преобразования дерева хранилища в StateView для ответов API.
func BuildStateView(clusterID string, ready bool, revision int64, root *store.TreeNode) StateView {
	view := StateView{
		Ready:    ready,
		Revision: revision,
		Cluster: &ClusterView{
			ID:     clusterID,
			Name:   clusterID,
			Groups: make(map[string]*ClusterGroupView),
		},
	}

	clusterRoot := child(root, clusterID)
	clusterNode := child(clusterRoot, "cluster")
	if clusterNode == nil {
		return view
	}

	configRoot := child(clusterNode, "config")
	meta := buildViewMeta(configRoot)

	view.Cluster.Name = nameOrID(meta.clusterName, clusterID)
	view.Cluster.Version = meta.clusterVersion
	view.Cluster.FailoverMode = meta.clusterFailoverMode

	if leadership := child(clusterNode, "leadership"); leadership != nil {
		view.Cluster.Leadership = valueOf(leadership)
	}

	view.Cluster.Config = buildConfig(configRoot)
	registryNode := child(clusterNode, "registry")
	view.Cluster.Registry = buildFlatValueMap(child(child(clusterNode, "config"), "nodes"))
	view.Cluster.Session = buildFlatValueMap(child(clusterNode, "session"))

	groupsNode := child(registryNode, "group")
	for _, clusterGroupID := range sortedChildNames(groupsNode) {
		clusterGroupNode := child(groupsNode, clusterGroupID)
		if clusterGroupNode == nil {
			continue
		}

		view.Cluster.Groups[clusterGroupID] = buildClusterGroup(
			clusterGroupID,
			clusterGroupNode,
			view.Cluster.Config[clusterGroupID],
			meta,
		)
	}

	return view
}

// viewMeta агрегирует отображаемые имена, режимы групп и настройки ролей из конфига.
type viewMeta struct {
	clusterName         string
	clusterVersion      string
	clusterFailoverMode string
	groupNames          map[string]string
	cgFailoverMode      map[string]string // cgID -> CG-level failover_mode override
	cgMGDefaultMode     map[string]string // cgID -> default MG mode from CG defaults
	mgNames             map[string]string
	mgMode              map[string]string                            // mgID -> default mode
	mgRoleSettings      map[string]map[string]model.RoleModeSetting // mgID -> defaults.roles
	mgRoles             map[string][]string                          // mgID -> []roleName
	mgExpectedNodes     map[string][]expectedNodeEntry               // mgID -> ожидаемые узлы из конфига
	nodeNames           map[string]string
	roleNames           map[string]string
	roleOrders          map[string]int
}

// buildViewMeta читает отображаемые имена (кластер, группы, узлы, роли) из поддерева конфига.
func buildViewMeta(configRoot *store.TreeNode) viewMeta {
	m := viewMeta{
		groupNames:      make(map[string]string),
		cgFailoverMode:  make(map[string]string),
		cgMGDefaultMode: make(map[string]string),
		mgNames:         make(map[string]string),
		mgMode:          make(map[string]string),
		mgRoleSettings:  make(map[string]map[string]model.RoleModeSetting),
		mgRoles:         make(map[string][]string),
		mgExpectedNodes: make(map[string][]expectedNodeEntry),
		nodeNames:       make(map[string]string),
		roleNames:       make(map[string]string),
		roleOrders:      make(map[string]int),
	}

	if configRoot == nil {
		return m
	}

	// Имя кластера, версия и failover_mode из config/_meta
	if raw := valueOf(child(configRoot, "_meta")); raw != nil {
		var doc model.ClusterConfigDocument
		if err := json.Unmarshal(raw, &doc); err == nil {
			m.clusterName = doc.Name
			m.clusterVersion = doc.Version
			m.clusterFailoverMode = doc.FailoverMode
		}
	}

	// Имена и режимы групп из config/cluster_groups/{id}/_meta;
	// имена групп управления из config/cluster_groups/{id}/{mg_id}.
	if groupsNode := child(configRoot, "cluster_groups"); groupsNode != nil {
		for _, id := range sortedChildNames(groupsNode) {
			cgNode := child(groupsNode, id)
			if raw := valueOf(child(cgNode, "_meta")); raw != nil {
				var doc model.ClusterGroupConfigDocument
				if err := json.Unmarshal(raw, &doc); err == nil {
					if doc.Name != "" {
						m.groupNames[id] = doc.Name
					}
					if doc.FailoverMode != "" {
						m.cgFailoverMode[id] = doc.FailoverMode
					}
					if doc.Defaults.ManagementGroups.Mode != "" {
						m.cgMGDefaultMode[id] = doc.Defaults.ManagementGroups.Mode
					}
				}
			}
			for _, mgID := range sortedChildNames(cgNode) {
				if mgID == "_meta" {
					continue
				}
				if raw := valueOf(child(cgNode, mgID)); raw != nil {
					var doc model.ManagementGroupConfigDocument
					if err := json.Unmarshal(raw, &doc); err == nil {
						if doc.Name != "" {
							m.mgNames[mgID] = doc.Name
						}
						if doc.Mode != "" {
							m.mgMode[mgID] = doc.Mode
						}
						if len(doc.Defaults.Roles) > 0 {
							m.mgRoleSettings[mgID] = doc.Defaults.Roles
						}
					}
				}
			}
		}
	}

	// Имена узлов из config/nodes/{id}; mgRoles строим из node.management_groups + node.roles
	if nodesNode := child(configRoot, "nodes"); nodesNode != nil {
		for _, id := range sortedChildNames(nodesNode) {
			if raw := valueOf(child(nodesNode, id)); raw != nil {
				var doc model.NodeConfigDocument
				if err := json.Unmarshal(raw, &doc); err == nil {
					if doc.Name != "" {
						m.nodeNames[id] = doc.Name
					}
					for _, mgID := range doc.ManagementGroups {
						existing := m.mgRoles[mgID]
						for _, role := range doc.Roles {
							found := false
							for _, r := range existing {
								if r == role {
									found = true
									break
								}
							}
							if !found {
								existing = append(existing, role)
							}
						}
						m.mgRoles[mgID] = existing
						m.mgExpectedNodes[mgID] = append(m.mgExpectedNodes[mgID], expectedNodeEntry{nodeID: id, roles: doc.Roles})
					}
				}
			}
		}
	}

	// Имена и порядок ролей из config/roles/{id}
	if rolesNode := child(configRoot, "roles"); rolesNode != nil {
		for _, id := range sortedChildNames(rolesNode) {
			if raw := valueOf(child(rolesNode, id)); raw != nil {
				var doc model.RoleConfigDocument
				if err := json.Unmarshal(raw, &doc); err == nil {
					if doc.Name != "" {
						m.roleNames[id] = doc.Name
					}
					if doc.Order > 0 {
						m.roleOrders[id] = doc.Order
					}
				}
			}
		}
	}

	return m
}

func buildConfig(configRoot *store.TreeNode) map[string]map[string]json.RawMessage {
	groupsNode := child(configRoot, "cluster_groups")
	if groupsNode == nil {
		return nil
	}

	out := make(map[string]map[string]json.RawMessage)

	for _, cgID := range sortedChildNames(groupsNode) {
		cgNode := child(groupsNode, cgID)
		if cgNode == nil {
			continue
		}

		mgMap := make(map[string]json.RawMessage)
		for _, mgID := range sortedChildNames(cgNode) {
			if mgID == "_meta" {
				continue
			}
			mgMap[mgID] = valueOf(child(cgNode, mgID))
		}

		if len(mgMap) > 0 {
			out[cgID] = mgMap
		}
	}

	if len(out) == 0 {
		return nil
	}

	return out
}

func buildFlatValueMap(root *store.TreeNode) map[string]json.RawMessage {
	if root == nil {
		return nil
	}

	out := make(map[string]json.RawMessage)

	for _, name := range sortedChildNames(root) {
		value := valueOf(child(root, name))
		if value != nil {
			out[name] = value
		}
	}

	if len(out) == 0 {
		return nil
	}

	return out
}

func buildClusterGroup(
	clusterGroupID string,
	clusterGroupNode *store.TreeNode,
	config map[string]json.RawMessage,
	meta viewMeta,
) *ClusterGroupView {
	cgFM := meta.clusterFailoverMode
	if fm, ok := meta.cgFailoverMode[clusterGroupID]; ok {
		cgFM = fm
	}
	out := &ClusterGroupView{
		ID:               clusterGroupID,
		Name:             nameOrID(meta.groupNames[clusterGroupID], clusterGroupID),
		FailoverMode:     cgFM,
		ManagementGroups: make(map[string]*ManagementGroupView),
	}

	for _, managementGroupID := range sortedChildNames(clusterGroupNode) {
		if isManagementSystemKey(managementGroupID) {
			continue
		}

		managementGroupNode := child(clusterGroupNode, managementGroupID)
		if managementGroupNode == nil {
			continue
		}

		out.ManagementGroups[managementGroupID] = buildManagementGroup(
			managementGroupID,
			managementGroupNode,
			config[managementGroupID],
			meta,
			clusterGroupID,
		)
	}

	sw := readSwitchoverView(child(clusterGroupNode, "switchover"))
	out.Switchover = sw
	inSwitchover := sw.Phase != "none"

	// Если switchover-документа нет, проверяем наличие AP-группы в состоянии demoting или promoting.
	// AA-only группы исключаются: их переходы не должны блокировать promote AP-групп.
	anyTransitioning := false
	// AP-группа с managed=false и actual=active/promoting: контроллер не может ее слить -> split-brain.
	anyUnmanagedActive := false
	if !inSwitchover {
		for mgID, mg := range out.ManagementGroups {
			if isMGActiveActiveOnly(clusterGroupID, mgID, meta) {
				continue
			}
			var st model.StateDocument
			if mg.State != nil && json.Unmarshal(mg.State, &st) == nil {
				if st.State == model.ActualDemoting || st.State == model.ActualPromoting {
					anyTransitioning = true
				}
			}
			var des model.DesiredDocument
			if mg.Desired != nil && json.Unmarshal(mg.Desired, &des) == nil {
				if !des.Managed && (st.State == model.ActualActive || st.State == model.ActualPromoting) {
					anyUnmanagedActive = true
				}
			}
		}
	}

	for mgID, mg := range out.ManagementGroups {
		isAA := isMGActiveActiveOnly(clusterGroupID, mgID, meta)
		if isAA {
			mg.Mode = "active_active"
		}
		var selfTransitioning bool
		var selfSt model.StateDocument
		if mg.State != nil && json.Unmarshal(mg.State, &selfSt) == nil {
			selfTransitioning = selfSt.State == model.ActualPromoting || selfSt.State == model.ActualDemoting
		}
		controls := computeGroupControls(mg.Desired, inSwitchover, anyTransitioning, anyUnmanagedActive, selfTransitioning, len(mg.Nodes) > 0, isAA)
		mg.Controls = &controls
	}

	return out
}

// buildManagementGroup собирает ManagementGroupView; также обнаруживает контейнеры узлов внутри группы.
func buildManagementGroup(
	managementGroupID string,
	managementGroupNode *store.TreeNode,
	config json.RawMessage,
	meta viewMeta,
	cgID string,
) *ManagementGroupView {
	group := &ManagementGroupView{
		ID:      managementGroupID,
		Name:    nameOrID(meta.mgNames[managementGroupID], managementGroupID),
		Config:  config,
		Desired: valueOf(child(managementGroupNode, "desired")),
		State:   applyDetails(valueOf(child(managementGroupNode, "state"))),
	}

	nodes := make(map[string]*NodeView)

	for _, nodeID := range sortedChildNames(managementGroupNode) {
		if isManagementSystemKey(nodeID) {
			continue
		}

		node := child(managementGroupNode, nodeID)
		if node == nil {
			continue
		}

		nodes[nodeID] = buildNode(nodeID, node, meta, cgID, managementGroupID)
	}

	// Синтетические записи "agent lost" для ожидаемых пар (node, role), у которых нет state-ключа в etcd.
	for _, expected := range meta.mgExpectedNodes[managementGroupID] {
		for _, roleID := range expected.roles {
			if nv := nodes[expected.nodeID]; nv != nil && nv.Roles[roleID] != nil {
				continue
			}
			if nodes[expected.nodeID] == nil {
				nodes[expected.nodeID] = &NodeView{
					ID:    expected.nodeID,
					Name:  nameOrID(meta.nodeNames[expected.nodeID], expected.nodeID),
					Roles: make(map[string]*RoleView),
				}
			}
			nv := nodes[expected.nodeID]
			if nv.Roles == nil {
				nv.Roles = make(map[string]*RoleView)
			}
			mode := "active_passive"
			if def, ok := meta.cgMGDefaultMode[cgID]; ok && def != "" {
				mode = def
			}
			if m, ok := meta.mgMode[managementGroupID]; ok && m != "" {
				mode = m
			}
			if settings, ok := meta.mgRoleSettings[managementGroupID]; ok {
				if rs, ok := settings[roleID]; ok && rs.Mode != "" {
					mode = rs.Mode
				}
			}
			nv.Roles[roleID] = &RoleView{
				ID:    roleID,
				Name:  nameOrID(meta.roleNames[roleID], roleID),
				Order: roleOrderOrDefault(meta.roleOrders[roleID]),
				Mode:  mode,
				State: syntheticAgentLostState(),
			}
		}
	}

	if len(nodes) > 0 {
		group.Nodes = nodes
	}

	return group
}

// syntheticAgentLostState возвращает JSON state-документ для роли, агент которой недоступен.
// roleOrderOrDefault returns the role order as stored, or 999 when not set (0).
func roleOrderOrDefault(order int) int {
	if order == 0 {
		return 999
	}
	return order
}

func syntheticAgentLostState() json.RawMessage {
	detailsJSON, _ := json.Marshal(map[string]any{"message": "agent lost"})
	raw, _ := json.Marshal(model.StateDocument{
		State:   model.ActualFailed,
		Health:  model.HealthFailed,
		Details: string(detailsJSON),
	})
	return raw
}

func buildNode(nodeID string, node *store.TreeNode, meta viewMeta, cgID, mgID string) *NodeView {
	out := &NodeView{
		ID:   nodeID,
		Name: nameOrID(meta.nodeNames[nodeID], nodeID),
	}

	roles := make(map[string]*RoleView)

	for _, roleID := range sortedChildNames(node) {
		if isManagementSystemKey(roleID) {
			continue
		}

		role := child(node, roleID)
		if role == nil {
			continue
		}

		mode := "active_passive"
		if def, ok := meta.cgMGDefaultMode[cgID]; ok && def != "" {
			mode = def
		}
		if m, ok := meta.mgMode[mgID]; ok && m != "" {
			mode = m
		}
		if settings, ok := meta.mgRoleSettings[mgID]; ok {
			if rs, ok := settings[roleID]; ok && rs.Mode != "" {
				mode = rs.Mode
			}
		}
		roleView := &RoleView{
			ID:    roleID,
			Name:  nameOrID(meta.roleNames[roleID], roleID),
			Order: roleOrderOrDefault(meta.roleOrders[roleID]),
			Mode:  mode,
			State: applyDetails(valueOf(child(role, "state"))),
		}

		if roleView.State != nil {
			roles[roleID] = roleView
		}
	}

	if len(roles) > 0 {
		out.Roles = roles
	}

	return out
}

// readSwitchoverView строит SwitchoverView из узла дерева etcd "switchover" уровня cluster-group.
// Если ключ отсутствует или поврежден - возвращает phase="none".
func readSwitchoverView(node *store.TreeNode) SwitchoverView {
	raw := valueOf(node)
	if raw == nil {
		return SwitchoverView{Phase: "none"}
	}

	var doc model.SwitchoverDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return SwitchoverView{Phase: "none"}
	}

	return SwitchoverView{
		Phase:    string(doc.Phase),
		From:     doc.FromMG,
		To:       doc.ToMG,
		Started:  doc.StartedAt.UTC().Format(time.RFC3339),
		Deadline: doc.Deadline.UTC().Format(time.RFC3339),
	}
}

// isMGActiveActiveOnly возвращает true если все роли MG настроены как active_active.
func isMGActiveActiveOnly(cgID, mgID string, meta viewMeta) bool {
	roles, ok := meta.mgRoles[mgID]
	if !ok || len(roles) == 0 {
		return false
	}
	mgMode := meta.mgMode[mgID]
	if mgMode == "" {
		if def, ok := meta.cgMGDefaultMode[cgID]; ok {
			mgMode = def
		}
	}
	if mgMode == "" {
		mgMode = "active_passive"
	}
	settings := meta.mgRoleSettings[mgID]
	for _, roleName := range roles {
		mode := mgMode
		if settings != nil {
			if rs, ok := settings[roleName]; ok && rs.Mode != "" {
				mode = rs.Mode
			}
		}
		if mode != "active_active" {
			return false
		}
	}
	return true
}

func computeGroupControls(desiredRaw json.RawMessage, inSwitchover bool, anyTransitioning bool, anyUnmanagedActive bool, selfTransitioning bool, hasNodes bool, isAAMG bool) ManagementGroupControls {
	var des model.DesiredDocument
	if desiredRaw == nil || json.Unmarshal(desiredRaw, &des) != nil {
		return ManagementGroupControls{
			State:      ControlAction{Action: "promote", Available: false, Reason: "unknown"},
			Management: ControlAction{Action: "enable", Available: false, Reason: "unknown"},
		}
	}

	if !hasNodes {
		stateAction := "promote"
		if isAAMG {
			if des.Forced {
				stateAction = "promote"
			} else {
				stateAction = "force_passive"
			}
		} else if des.State == model.DesiredActive {
			stateAction = "demote"
		}
		mgmtAction := "enable"
		if des.Managed {
			mgmtAction = "disable"
		}
		return ManagementGroupControls{
			State:      ControlAction{Action: stateAction, Available: false, Reason: "no_nodes"},
			Management: ControlAction{Action: mgmtAction, Available: false, Reason: "no_nodes"},
		}
	}

	if isAAMG {
		var stateCtrl ControlAction
		if des.Forced {
			// AA роль принудительно остановлена; promote сбрасывает forced и возобновляет ReconcileStayActive.
			if inSwitchover {
				stateCtrl = ControlAction{Action: "promote", Available: false, Reason: "switchover"}
			} else {
				stateCtrl = ControlAction{Action: "promote", Available: true}
			}
		} else {
			// AA роль работает в штатном режиме; force_passive ее принудительно останавливает.
			if inSwitchover {
				stateCtrl = ControlAction{Action: "force_passive", Available: false, Reason: "switchover"}
			} else {
				stateCtrl = ControlAction{Action: "force_passive", Available: true}
			}
		}
		var mgmtCtrl ControlAction
		if des.Managed {
			if inSwitchover {
				mgmtCtrl = ControlAction{Action: "disable", Available: false, Reason: "switchover"}
			} else {
				mgmtCtrl = ControlAction{Action: "disable", Available: true}
			}
		} else {
			if inSwitchover {
				mgmtCtrl = ControlAction{Action: "enable", Available: false, Reason: "switchover"}
			} else {
				mgmtCtrl = ControlAction{Action: "enable", Available: true}
			}
		}
		return ManagementGroupControls{State: stateCtrl, Management: mgmtCtrl}
	}

	// promote блокируется при switchover, переходном состоянии или неуправляемой активной AP-группе.
	promoteBlocked := inSwitchover || anyTransitioning || anyUnmanagedActive
	promoteBlockReason := ""
	if inSwitchover {
		promoteBlockReason = "switchover"
	} else if anyTransitioning {
		promoteBlockReason = "transitioning"
	} else if anyUnmanagedActive {
		promoteBlockReason = "unmanaged_active"
	}

	var stateCtrl ControlAction
	switch {
	case des.State == model.DesiredPassive && !des.Managed:
		stateCtrl = ControlAction{Action: "promote", Available: false, Reason: "unmanaged"}
	case des.State == model.DesiredPassive:
		if promoteBlocked {
			stateCtrl = ControlAction{Action: "promote", Available: false, Reason: promoteBlockReason}
		} else {
			stateCtrl = ControlAction{Action: "promote", Available: true}
		}
	case des.State == model.DesiredActive && !des.Managed:
		stateCtrl = ControlAction{Action: "force_passive", Available: true}
	default: // desired=active, managed=true
		if inSwitchover {
			stateCtrl = ControlAction{Action: "demote", Available: false, Reason: "switchover"}
		} else if selfTransitioning {
			stateCtrl = ControlAction{Action: "demote", Available: false, Reason: "transitioning"}
		} else {
			stateCtrl = ControlAction{Action: "demote", Available: true}
		}
	}

	var mgmtCtrl ControlAction
	if des.Managed {
		if inSwitchover {
			mgmtCtrl = ControlAction{Action: "disable", Available: false, Reason: "switchover"}
		} else {
			mgmtCtrl = ControlAction{Action: "disable", Available: true}
		}
	} else {
		if inSwitchover {
			mgmtCtrl = ControlAction{Action: "enable", Available: false, Reason: "switchover"}
		} else {
			mgmtCtrl = ControlAction{Action: "enable", Available: true}
		}
	}

	return ManagementGroupControls{State: stateCtrl, Management: mgmtCtrl}
}

// applyDetails нормализует JSON-объект actual/health, гарантируя наличие поля "details".
func applyDetails(raw json.RawMessage) json.RawMessage {
	if raw == nil {
		return nil
	}

	var obj map[string]interface{}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return raw
	}

	if _, ok := obj["details"]; !ok {
		obj["details"] = ""
	}

	out, err := json.Marshal(obj)
	if err != nil {
		return raw
	}

	return out
}

func valueOf(node *store.TreeNode) json.RawMessage {
	if node == nil || len(node.Value) == 0 {
		return nil
	}

	out := make(json.RawMessage, len(node.Value))
	copy(out, node.Value)

	return out
}

func child(node *store.TreeNode, name string) *store.TreeNode {
	if node == nil || node.Children == nil {
		return nil
	}

	return node.Children[name]
}

func sortedChildNames(node *store.TreeNode) []string {
	if node == nil || node.Children == nil {
		return nil
	}

	names := make([]string, 0, len(node.Children))
	for name := range node.Children {
		names = append(names, name)
	}

	sort.Strings(names)

	return names
}

func nameOrID(name string, id string) string {
	if name != "" {
		return name
	}

	return id
}

func isManagementSystemKey(name string) bool {
	switch name {
	case "desired", "state", "switchover":
		return true
	default:
		return false
	}
}

