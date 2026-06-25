// keys.go содержит функции построения путей etcd для всех доменных сущностей.
package model

import "path"

func Root(clusterID string) string {
	return path.Join("/", clusterID, "cluster")
}

func Leadership(clusterID string) string {
	return path.Join(Root(clusterID), "leadership")
}

func registryRoot(clusterID string) string {
	return path.Join(Root(clusterID), "registry")
}

func RegistryGroupRoot(clusterID string) string {
	return path.Join(registryRoot(clusterID), "group")
}

func sessionRoot(clusterID string) string {
	return path.Join(Root(clusterID), "session")
}

func Session(clusterID, nodeID string) string {
	return path.Join(sessionRoot(clusterID), nodeID)
}

func ConfigRoot(clusterID string) string {
	return path.Join(Root(clusterID), "config")
}

func ConfigMeta(clusterID string) string {
	return path.Join(ConfigRoot(clusterID), "_meta")
}

func ConfigNodeRoot(clusterID string) string {
	return path.Join(ConfigRoot(clusterID), "nodes")
}

func ConfigNode(clusterID, nodeID string) string {
	return path.Join(ConfigNodeRoot(clusterID), nodeID)
}

func ConfigRoleRoot(clusterID string) string {
	return path.Join(ConfigRoot(clusterID), "roles")
}

func ConfigRole(clusterID, roleID string) string {
	return path.Join(ConfigRoleRoot(clusterID), roleID)
}

func ConfigClusterGroupRoot(clusterID string) string {
	return path.Join(ConfigRoot(clusterID), "cluster_groups")
}

func ConfigClusterGroupMeta(clusterID, groupID string) string {
	return path.Join(ConfigClusterGroupRoot(clusterID), groupID, "_meta")
}

func ManagementGroupConfig(clusterID, clusterGroup, managementGroup string) string {
	return path.Join(ConfigClusterGroupRoot(clusterID), clusterGroup, managementGroup)
}

func ClusterGroup(clusterID, clusterGroup string) string {
	return path.Join(RegistryGroupRoot(clusterID), clusterGroup)
}

func ManagementGroup(clusterID, clusterGroup, managementGroup string) string {
	return path.Join(ClusterGroup(clusterID, clusterGroup), managementGroup)
}

func Desired(clusterID, clusterGroup, managementGroup string) string {
	return path.Join(ManagementGroup(clusterID, clusterGroup, managementGroup), "desired")
}

func State(clusterID, clusterGroup, managementGroup string) string {
	return path.Join(ManagementGroup(clusterID, clusterGroup, managementGroup), "state")
}

func Node(clusterID, clusterGroup, managementGroup, nodeID string) string {
	return path.Join(ManagementGroup(clusterID, clusterGroup, managementGroup), nodeID)
}

func Role(clusterID, clusterGroup, managementGroup, nodeID, role string) string {
	return path.Join(Node(clusterID, clusterGroup, managementGroup, nodeID), role)
}

func RoleState(clusterID, clusterGroup, managementGroup, nodeID, role string) string {
	return path.Join(Role(clusterID, clusterGroup, managementGroup, nodeID, role), "state")
}

func RoleDesired(clusterID, clusterGroup, managementGroup, nodeID, role string) string {
	return path.Join(Role(clusterID, clusterGroup, managementGroup, nodeID, role), "desired")
}

func Switchover(clusterID, clusterGroup string) string {
	return path.Join(ClusterGroup(clusterID, clusterGroup), "switchover")
}

func CommandsKey(clusterID string) string {
	return path.Join(Root(clusterID), "commands")
}

func CommandKey(clusterID, commandID string) string {
	return path.Join(CommandsKey(clusterID), commandID)
}

func CommandHistoryKey(clusterID, commandID string) string {
	return path.Join(Root(clusterID), "commands_history", commandID)
}

func usersRoot(clusterID string) string {
	return path.Join(Root(clusterID), "users")
}

func UserKeyRoot(clusterID string) string {
	return usersRoot(clusterID)
}

func UserKey(clusterID, username string) string {
	return path.Join(usersRoot(clusterID), username)
}

func WebSessionsRoot(clusterID string) string {
	return path.Join(Root(clusterID), "web_sessions")
}

func WebSessionKey(clusterID, token string) string {
	return path.Join(WebSessionsRoot(clusterID), token)
}
