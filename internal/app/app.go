// Пакет app связывает все пакеты агента и управляет жизненным циклом агента.
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"cluster-tumbler/internal/agent"
	"cluster-tumbler/internal/api"
	"cluster-tumbler/internal/bootstrap"
	"cluster-tumbler/internal/config"
	"cluster-tumbler/internal/controller"
	"cluster-tumbler/internal/etcd"
	"cluster-tumbler/internal/lease"
	"cluster-tumbler/internal/logging"
	"cluster-tumbler/internal/model"
	"cluster-tumbler/internal/store"
	"cluster-tumbler/internal/version"

	"github.com/coreos/go-semver/semver"

	"go.uber.org/zap"
)

type App struct {
	cfg *config.Config
	log *zap.Logger

	store      *store.StateStore
	etcdClient *etcd.Client

	api        *api.Server
	bootstrap  *bootstrap.Bootstrapper
	cfgwatch   *config.Watcher
	session    *lease.SessionManager
	leader     *lease.LeadershipManager
	controller *controller.Controller
	consumer   *controller.CommandConsumer
	agent      *agent.Manager
}

func New(cfg *config.Config) (*App, error) {
	baseLogger, err := logging.New(cfg.Logger)
	if err != nil {
		return nil, err
	}

	baseLogger = baseLogger.With(
		zap.String("node", cfg.Node.NodeID),
	)

	log := logging.WithComponent(baseLogger, "app")

	etcdClient, err := etcd.New(
		cfg.Etcd.Endpoints,
		cfg.Etcd.DialTimeout.Duration,
		logging.WithComponent(baseLogger, "etcd"),
	)
	if err != nil {
		return nil, err
	}

	st := store.New(logging.WithComponent(baseLogger, "store"))

	return &App{
		cfg:        cfg,
		log:        log,
		store:      st,
		etcdClient: etcdClient,
		api: api.New(
			cfg.API.Listen,
			cfg.Cluster.ID,
			cfg.API.CertFile,
			cfg.API.KeyFile,
			st,
			apiPutter{client: etcdClient},
			logging.WithComponent(baseLogger, "api"),
			cfg,
		),
		bootstrap: bootstrap.New(
			cfg,
			etcdClient,
			logging.WithComponent(baseLogger, "bootstrap"),
			version.Version,
		),
		cfgwatch: config.NewWatcher(
			cfg,
			etcdClient,
			logging.WithComponent(baseLogger, "cfgwatch"),
		),
		session: lease.NewSession(
			cfg,
			etcdClient,
			logging.WithComponent(baseLogger, "session"),
		),
		leader: lease.NewLeadership(
			cfg,
			etcdClient,
			logging.WithComponent(baseLogger, "leadership"),
		),
		controller: controller.New(
			cfg,
			st,
			etcdClient,
			logging.WithComponent(baseLogger, "controller"),
		),
		consumer: controller.NewCommandConsumer(
			cfg,
			st,
			etcdClient,
			logging.WithComponent(baseLogger, "commands"),
		),
		agent: agent.New(
			cfg,
			st,
			etcdClient,
			logging.WithComponent(baseLogger, "roles"),
		),
	}, nil
}

func (r *App) Run(ctx context.Context) error {
	r.log.Info("starting cluster-agent")

	if !r.cfg.Node.DisableAPI {
		go func() {
			if err := r.api.Run(ctx); err != nil {
				r.log.Error("api server failed", zap.Error(err))
			}
		}()
	} else {
		r.log.Info("api server disabled")
	}

	go r.heartbeatLogPeriodic(ctx)

	if err := r.connectETCD(ctx); err != nil {
		return err
	}
	defer r.etcdClient.Close()

	etcdCfgSnap, err := r.cfgwatch.LoadSnapshot(ctx)
	if err != nil {
		return fmt.Errorf("failed to load config snapshot from etcd: %w", err)
	}
	mergedCfg, err := config.MergeAndValidate(r.cfg, etcdCfgSnap)
	if err != nil {
		return fmt.Errorf("etcd config contradicts local config, refusing to start: %w", err)
	}
	*r.cfg = *mergedCfg

	root := model.Root(r.cfg.Cluster.ID)

	items, revision, err := r.etcdClient.GetPrefix(ctx, root)
	if err != nil {
		return err
	}

	if err := r.store.LoadSnapshot(items, revision); err != nil {
		return err
	}

	if err := r.bootstrap.Init(ctx); err != nil {
		return err
	}

	go r.watchLoop(ctx, root, revision+1)

	go func() {
		if err := r.cfgwatch.Run(ctx); err != nil && err != context.Canceled {
			r.log.Error("config watcher failed", zap.Error(err))
		}
	}()

	go func() {
		if err := r.session.Run(ctx); err != nil && err != context.Canceled {
			r.log.Error("session manager failed", zap.Error(err))
		}
	}()

	roleFatalCh := make(chan error, 1)
	go func() {
		if err := r.agent.Run(ctx); err != nil && err != context.Canceled {
			r.log.Error("role manager failed", zap.Error(err))
			roleFatalCh <- err
		}
	}()

	leaderDone := make(chan struct{})
	if !r.cfg.Node.DisableController {
		go func() {
			defer close(leaderDone)
			if err := r.leader.Run(ctx); err != nil && err != context.Canceled {
				r.log.Error("leadership manager failed", zap.Error(err))
			}
		}()
		go r.controllerWhenLeader(ctx)
	} else {
		r.log.Info("controller disabled, node will not participate in leader election")
		close(leaderDone)
	}

	select {
	case <-ctx.Done():
		r.log.Info("cluster-agent stopped")
		select {
		case <-leaderDone:
		case <-time.After(r.cfg.Cluster.LeaderTTL.Duration + 500*time.Millisecond):
			r.log.Warn("leadership revoke timed out")
		}
		return ctx.Err()
	case err := <-roleFatalCh:
		r.log.Error("fatal error in role executor, shutting down", zap.Error(err))
		return err
	}
}

// connectETCD повторяет попытку подключения к etcd с заданным интервалом до успеха или отмены ctx.
func (r *App) connectETCD(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		r.log.Debug("checking etcd connectivity")

		checkCtx, cancel := context.WithTimeout(ctx, r.cfg.Etcd.DialTimeout.Duration)
		_, _, err := r.etcdClient.GetPrefix(checkCtx, model.Root(r.cfg.Cluster.ID))
		cancel()

		if err == nil {
			r.log.Info("etcd connectivity established")
			return nil
		}

		r.log.Warn("etcd unavailable, retrying", zap.Error(err))

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(r.cfg.Etcd.RetryInterval.Duration):
		}
	}
}

// watchLoop направляет события etcd watch в хранилище состояния.
// При закрытии канала (разрыв связи, компакция истории) выполняет ресинхронизацию снимка и возобновляет watch.
func (r *App) watchLoop(ctx context.Context, prefix string, fromRevision int64) {
	for {
		if closed := r.consumeWatch(ctx, prefix, fromRevision); !closed {
			r.log.Debug("watch loop stopped")
			return
		}

		lastRevision := r.store.Revision()
		r.log.Warn("etcd watch channel closed, resyncing store",
			zap.Int64("last_revision", lastRevision))

		rev, ok := r.resyncStore(ctx, prefix, lastRevision)
		if !ok {
			return
		}

		fromRevision = rev + 1
	}
}

// consumeWatch читает события watch и применяет их к store до закрытия канала или отмены ctx.
// Возвращает true если канал закрылся (нужен ресинк); false если ctx отменен.
func (r *App) consumeWatch(ctx context.Context, prefix string, fromRevision int64) (channelClosed bool) {
	events := r.etcdClient.WatchPrefix(ctx, prefix, fromRevision)
	for {
		select {
		case event, ok := <-events:
			if !ok {
				return true
			}
			if err := r.store.Apply(event); err != nil {
				r.log.Error("failed to apply watch event", zap.Error(err))
			}
		case <-ctx.Done():
			return false
		}
	}
}

// resyncStore перезагружает снимок состояния etcd в store с повторными попытками.
// prevRevision используется только для логирования gap. Возвращает ревизию снимка и true при успехе; false если ctx отменен.
func (r *App) resyncStore(ctx context.Context, prefix string, prevRevision int64) (revision int64, ok bool) {
	for {
		select {
		case <-time.After(r.cfg.Etcd.RetryInterval.Duration):
		case <-ctx.Done():
			return 0, false
		}

		items, rev, err := r.etcdClient.GetPrefix(ctx, prefix)
		if err != nil {
			r.log.Error("snapshot reload failed, retrying", zap.Error(err))
			continue
		}

		if err := r.store.LoadSnapshot(items, rev); err != nil {
			r.log.Error("failed to load resynced snapshot", zap.Error(err))
			continue
		}

		r.log.Info("store resynced after watch reconnect",
			zap.Int64("prev_revision", prevRevision),
			zap.Int64("new_revision", rev),
			zap.Int64("missed_revisions", rev-prevRevision),
		)
		return rev, true
	}
}

// heartbeatLogPeriodic периодически пишет в журнал состояние узла и его групп управления.
func (r *App) heartbeatLogPeriodic(ctx context.Context) {
	ticker := time.NewTicker(r.cfg.Logger.HeartbeatLogPeriod.Duration)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			r.log.Info("alive",
				zap.String("leader", r.heartbeatLeader()),
				zap.String("memberships", r.heartbeatMemberships()),
			)
		case <-ctx.Done():
			return
		}
	}
}

// reconcileClusterVersion вызывается при получении лидерства.
// Создает версию кластера если ее нет, обновляет если версия лидера выше,
// логирует предупреждение если версия кластера выше версии лидера.
func (r *App) reconcileClusterVersion(ctx context.Context) {
	myVer := version.Version
	key := model.ConfigMeta(r.cfg.Cluster.ID)

	raw, ok := r.store.Get(key)
	if !ok {
		r.log.Warn("cluster config not found in store, skipping version reconcile")
		return
	}

	var doc model.ClusterConfigDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		r.log.Warn("failed to decode cluster config for version reconcile", zap.Error(err))
		return
	}

	clusterVer := doc.Version

	// Версии нет - лидер записывает свою.
	if clusterVer == "" {
		doc.Version = myVer
		doc.UpdatedAt = time.Now().UTC()
		data, err := json.Marshal(doc)
		if err != nil {
			r.log.Error("failed to marshal cluster config", zap.Error(err))
			return
		}
		if err := r.etcdClient.Put(ctx, key, data); err != nil {
			r.log.Error("failed to write cluster version", zap.Error(err))
			return
		}
		r.log.Info("cluster version initialized by leader", zap.String("version", myVer))
		return
	}

	// Сравниваем semver (strips leading "v").
	mySV, myErr := semver.NewVersion(myVer)
	clusterSV, clErr := semver.NewVersion(clusterVer)
	if myErr != nil || clErr != nil {
		if clusterVer == myVer {
			r.log.Debug("cluster version matches leader", zap.String("version", myVer))
		} else {
			r.log.Warn("cluster version: cannot compare non-semver versions, skipping reconcile",
				zap.String("cluster", clusterVer),
				zap.String("leader", myVer),
			)
		}
		return
	}

	switch {
	case clusterSV.LessThan(*mySV):
		doc.Version = myVer
		doc.UpdatedAt = time.Now().UTC()
		data, err := json.Marshal(doc)
		if err != nil {
			r.log.Error("failed to marshal cluster config", zap.Error(err))
			return
		}
		if err := r.etcdClient.Put(ctx, key, data); err != nil {
			r.log.Error("failed to update cluster version", zap.Error(err))
			return
		}
		r.log.Info("cluster version updated by leader",
			zap.String("from", clusterVer),
			zap.String("to", myVer),
		)
	case mySV.LessThan(*clusterSV):
		r.log.Warn("leader version is behind cluster version - agent upgrade required",
			zap.String("cluster", clusterVer),
			zap.String("leader", myVer),
		)
	default:
		r.log.Info("cluster version matches leader", zap.String("version", myVer))
	}
}

func (r *App) heartbeatLeader() string {
	raw, ok := r.store.Get(model.Leadership(r.cfg.Cluster.ID))
	if !ok {
		return "none"
	}
	var doc model.LeadershipDocument
	if err := json.Unmarshal(raw, &doc); err != nil || doc.OwnerNodeID == "" {
		return "none"
	}
	return doc.OwnerNodeID
}

func (r *App) heartbeatMemberships() string {
	parts := make([]string, 0, len(r.cfg.Node.ManagementGroups))
	for _, mgID := range r.cfg.Node.ManagementGroups {
		mgCfg := r.cfg.ManagementGroups[mgID]
		health := "unknown"

		if raw, ok := r.store.Get(model.State(r.cfg.Cluster.ID, mgCfg.ClusterGroup, mgID)); ok {
			var doc model.StateDocument
			if json.Unmarshal(raw, &doc) == nil {
				health = string(doc.Health)
			}
		}

		parts = append(parts, fmt.Sprintf("%s/%s health=%s",
			mgCfg.ClusterGroup, mgID, health))
	}
	return strings.Join(parts, "; ")
}

// controllerWhenLeader запускает горутину контроллера каждый раз при получении события "acquired" о лидерстве.
func (r *App) controllerWhenLeader(ctx context.Context) {
	for {
		select {
		case event := <-r.leader.Events():
			r.log.Info("leadership event received", zap.String("kind", event.Kind))

			if event.Kind == "acquired" {
				r.reconcileClusterVersion(ctx)
				go func() {
					if err := r.controller.Run(ctx); err != nil && err != context.Canceled {
						r.log.Error("controller failed", zap.Error(err))
					}
				}()
				go func() {
					if err := r.consumer.Run(ctx); err != nil && err != context.Canceled {
						r.log.Error("command consumer failed", zap.Error(err))
					}
				}()
			}

		case <-ctx.Done():
			return
		}
	}
}
