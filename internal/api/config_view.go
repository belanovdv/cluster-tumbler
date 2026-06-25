package api

import (
	"encoding/json"

	"cluster-tumbler/internal/config"
	"cluster-tumbler/internal/model"
	"cluster-tumbler/internal/store"
)

type configResponse struct {
	Etcd             cfgEtcd                       `json:"etcd"`
	Cluster          cfgCluster                    `json:"cluster"`
	ClusterGroups    map[string]cfgClusterGroup    `json:"cluster_groups,omitempty"`
	Nodes            map[string]cfgNodeView        `json:"nodes,omitempty"`
	ManagementGroups map[string]cfgManagementGroup `json:"management_groups,omitempty"`
	Roles            map[string]cfgRole            `json:"roles,omitempty"`
}

type cfgEtcd struct {
	Endpoints     []string `json:"endpoints"`
	DialTimeout   string   `json:"dial_timeout,omitempty"`
	RetryInterval string   `json:"retry_interval,omitempty"`
}

type cfgCluster struct {
	ID                  string             `json:"id"`
	Name                string             `json:"name,omitempty"`
	Defaults            cfgClusterDefaults `json:"defaults,omitempty"`
	LeaderTTL           string             `json:"leader_ttl,omitempty"`
	LeaderRenewInterval string             `json:"leader_renew_interval,omitempty"`
	SessionTTL          string             `json:"session_ttl,omitempty"`
}

type cfgClusterDefaults struct {
	ClusterGroups cfgCGDefaultSettings `json:"cluster_groups,omitempty"`
}

type cfgCGDefaultSettings struct {
	FailoverMode string `json:"failover_mode,omitempty"`
}

type cfgClusterGroup struct {
	Name         string              `json:"name,omitempty"`
	FailoverMode string              `json:"failover_mode,omitempty"`
	Defaults     *cfgCGDocDefaults   `json:"defaults,omitempty"`
}

type cfgCGDocDefaults struct {
	ManagementGroups cfgMGDocDefaults `json:"management_groups,omitempty"`
}

type cfgMGDocDefaults struct {
	Mode string `json:"mode,omitempty"`
}

type cfgNodeView struct {
	Name             string   `json:"name,omitempty"`
	Hostname         string   `json:"hostname,omitempty"`
	IPv4             string   `json:"ipv4,omitempty"`
	ManagementGroups []string `json:"management_groups,omitempty"`
	Roles            []string `json:"roles,omitempty"`
}

type cfgManagementGroup struct {
	Name         string         `json:"name,omitempty"`
	ClusterGroup string         `json:"cluster_group,omitempty"`
	Mode         string         `json:"mode,omitempty"`
	Priority     int            `json:"priority"`
	Defaults     *cfgMGDefaults `json:"defaults,omitempty"`
}

type cfgMGDefaults struct {
	Roles map[string]cfgRoleMode `json:"roles,omitempty"`
}

type cfgRoleMode struct {
	Mode string `json:"mode"`
}

type cfgRole struct {
	Name     string              `json:"name,omitempty"`
	Actors   map[string][]string `json:"actors,omitempty"`
	Timeouts cfgRoleTimeouts     `json:"timeouts"`
}

type cfgRoleTimeouts struct {
	Exec           string `json:"exec,omitempty"`
	Converge       string `json:"converge,omitempty"`
	RetryInterval  string `json:"retry_interval,omitempty"`
	CheckInterval  string `json:"check_interval,omitempty"`
	DetailsMaxSize int    `json:"details_max_size,omitempty"`
}

func buildConfigJSON(cfg *config.Config, configRoot *store.TreeNode) []byte {
	r := configResponse{
		Etcd: cfgEtcd{
			Endpoints:     cfg.Etcd.Endpoints,
			DialTimeout:   cfg.Etcd.DialTimeout.Duration.String(),
			RetryInterval: cfg.Etcd.RetryInterval.Duration.String(),
		},
		Cluster: cfgCluster{
			ID:   cfg.Cluster.ID,
			Name: cfg.Cluster.Name,
			Defaults: cfgClusterDefaults{
				ClusterGroups: cfgCGDefaultSettings{
					FailoverMode: cfg.Cluster.Defaults.ClusterGroups.FailoverMode,
				},
			},
			LeaderTTL:           cfg.Cluster.LeaderTTL.Duration.String(),
			LeaderRenewInterval: cfg.Cluster.LeaderRenewInterval.Duration.String(),
			SessionTTL:          cfg.Cluster.SessionTTL.Duration.String(),
		},
	}

	// cluster_groups - из store: обходим config/cluster_groups/*/`_meta`
	if cgRoot := child(configRoot, "cluster_groups"); cgRoot != nil {
		r.ClusterGroups = make(map[string]cfgClusterGroup)
		for _, cgID := range sortedChildNames(cgRoot) {
			cgNode := child(cgRoot, cgID)
			cgv := cfgClusterGroup{Name: cgID}
			if raw := valueOf(child(cgNode, "_meta")); raw != nil {
				var doc model.ClusterGroupConfigDocument
				if json.Unmarshal(raw, &doc) == nil {
					if doc.Name != "" {
						cgv.Name = doc.Name
					}
					cgv.FailoverMode = doc.FailoverMode
					if doc.Defaults.ManagementGroups.Mode != "" {
						cgv.Defaults = &cfgCGDocDefaults{
							ManagementGroups: cfgMGDocDefaults{Mode: doc.Defaults.ManagementGroups.Mode},
						}
					}
				}
			} else if g, ok := cfg.ClusterGroups[cgID]; ok {
				if g.Name != "" {
					cgv.Name = g.Name
				}
				cgv.FailoverMode = g.FailoverMode
				if g.Defaults.ManagementGroups.Mode != "" {
					cgv.Defaults = &cfgCGDocDefaults{
						ManagementGroups: cfgMGDocDefaults{Mode: g.Defaults.ManagementGroups.Mode},
					}
				}
			}
			r.ClusterGroups[cgID] = cgv
		}
	} else if len(cfg.ClusterGroups) > 0 {
		r.ClusterGroups = make(map[string]cfgClusterGroup, len(cfg.ClusterGroups))
		for id, g := range cfg.ClusterGroups {
			cgv := cfgClusterGroup{Name: g.Name, FailoverMode: g.FailoverMode}
			if g.Defaults.ManagementGroups.Mode != "" {
				cgv.Defaults = &cfgCGDocDefaults{
					ManagementGroups: cfgMGDocDefaults{Mode: g.Defaults.ManagementGroups.Mode},
				}
			}
			r.ClusterGroups[id] = cgv
		}
	}

	// nodes - все зарегистрированные узлы из store
	if nodesNode := child(configRoot, "nodes"); nodesNode != nil {
		r.Nodes = make(map[string]cfgNodeView)
		for _, nodeID := range sortedChildNames(nodesNode) {
			raw := valueOf(child(nodesNode, nodeID))
			if raw == nil {
				continue
			}
			var doc model.NodeConfigDocument
			if err := json.Unmarshal(raw, &doc); err != nil {
				continue
			}
			r.Nodes[nodeID] = cfgNodeView{
				Name:             doc.Name,
				Hostname:         doc.Hostname,
				IPv4:             doc.IPv4,
				ManagementGroups: doc.ManagementGroups,
				Roles:            doc.Roles,
			}
		}
	}

	// management_groups - из store: обходим все CG и все MG внутри
	if cgRoot := child(configRoot, "cluster_groups"); cgRoot != nil {
		r.ManagementGroups = make(map[string]cfgManagementGroup)
		for _, cgID := range sortedChildNames(cgRoot) {
			cgNode := child(cgRoot, cgID)
			for _, mgID := range sortedChildNames(cgNode) {
				if mgID == "_meta" {
					continue
				}
				raw := valueOf(child(cgNode, mgID))
				if raw == nil {
					continue
				}
				var doc model.ManagementGroupConfigDocument
				if err := json.Unmarshal(raw, &doc); err != nil {
					continue
				}
				mgv := cfgManagementGroup{
					Name:         doc.Name,
					ClusterGroup: doc.ClusterGroup,
					Mode:         doc.Mode,
					Priority:     doc.Priority,
				}
				if len(doc.Defaults.Roles) > 0 {
					mgv.Defaults = &cfgMGDefaults{
						Roles: make(map[string]cfgRoleMode, len(doc.Defaults.Roles)),
					}
					for role, rs := range doc.Defaults.Roles {
						mgv.Defaults.Roles[role] = cfgRoleMode{Mode: rs.Mode}
					}
				}
				r.ManagementGroups[mgID] = mgv
			}
		}
	}

	// roles - из локального конфига (определены в roles.yaml)
	if len(cfg.Roles) > 0 {
		r.Roles = make(map[string]cfgRole, len(cfg.Roles))
		for id, role := range cfg.Roles {
			rv := cfgRole{
				Name: role.Name,
				Timeouts: cfgRoleTimeouts{
					Exec:           role.Timeouts.Exec.Duration.String(),
					Converge:       role.Timeouts.Converge.Duration.String(),
					RetryInterval:  role.Timeouts.RetryInterval.Duration.String(),
					CheckInterval:  role.Timeouts.CheckInterval.Duration.String(),
					DetailsMaxSize: role.Timeouts.DetailsMaxSize,
				},
			}
			if len(role.Actors) > 0 {
				rv.Actors = make(map[string][]string, len(role.Actors))
				for name, cmd := range role.Actors {
					rv.Actors[name] = []string(cmd)
				}
			}
			r.Roles[id] = rv
		}
	}

	data, _ := json.MarshalIndent(r, "", "  ")
	return data
}
