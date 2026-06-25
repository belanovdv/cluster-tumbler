// leadership.go реализует выборы лидера через CAS-транзакцию TTL-lease в etcd.
package lease

import (
	"context"
	"encoding/json"
	"time"

	"cluster-tumbler/internal/config"
	"cluster-tumbler/internal/etcd"
	"cluster-tumbler/internal/model"

	"go.uber.org/zap"
)

type Event struct {
	Kind string
}

type LeadershipManager struct {
	cfg    *config.Config
	etcd   *etcd.Client
	log    *zap.Logger
	events chan Event
}

func NewLeadership(cfg *config.Config, etcdClient *etcd.Client, log *zap.Logger) *LeadershipManager {
	return &LeadershipManager{
		cfg:    cfg,
		etcd:   etcdClient,
		log:    log,
		events: make(chan Event, 8),
	}
}

func (m *LeadershipManager) Events() <-chan Event {
	return m.events
}

func (m *LeadershipManager) Run(ctx context.Context) error {
	m.log.Info("starting leadership manager")

	for {
		if err := m.tryLeadership(ctx); err != nil {
			m.log.Warn("leadership attempt failed", zap.Error(err))
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.cfg.Cluster.LeaderRenewInterval.Duration):
		}
	}
}

// tryLeadership получает lease, выполняет попытку CAS-захвата и запускает KeepAlive до потери lease.
func (m *LeadershipManager) tryLeadership(ctx context.Context) error {
	ttl := int64(m.cfg.Cluster.LeaderTTL.Duration.Seconds())
	if ttl <= 0 {
		ttl = 2
	}

	leaseID, err := m.etcd.GrantLease(ctx, ttl)
	if err != nil {
		return err
	}

	doc := model.LeadershipDocument{
		OwnerNodeID: m.cfg.Node.NodeID,
		LeaseID:     int64(leaseID),
		UpdatedAt:   time.Now().UTC(),
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}

	key := model.Leadership(m.cfg.Cluster.ID)

	acquired, err := m.etcd.TryAcquireLeaseKey(ctx, key, data, leaseID)
	if err != nil {
		return err
	}

	if !acquired {
		return nil
	}

	m.log.Info("leadership acquired", zap.String("key", key), zap.Int64("lease_id", int64(leaseID)))
	m.emit(Event{Kind: "acquired"})

	// Отзываем lease при выходе из любой ветки - не ждем истечения TTL.
	defer func() {
		revokeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := m.etcd.RevokeLease(revokeCtx, leaseID); err != nil {
			m.log.Debug("leadership lease revoke", zap.Error(err))
		} else {
			m.log.Info("leadership lease revoked")
		}
	}()

	keepAliveCh, err := m.etcd.KeepAlive(ctx, leaseID)
	if err != nil {
		return err
	}

	for {
		select {
		case _, ok := <-keepAliveCh:
			if !ok {
				m.log.Warn("leadership keepalive channel closed")
				m.emit(Event{Kind: "lost"})
				return nil
			}

		case <-ctx.Done():
			m.log.Info("leadership manager stopped")
			m.emit(Event{Kind: "lost"})
			return ctx.Err()
		}
	}
}

// emit отправляет Event в канал событий без блокировки; отбрасывает с предупреждением если буфер переполнен.
func (m *LeadershipManager) emit(event Event) {
	select {
	case m.events <- event:
	default:
		m.log.Warn("leadership event dropped", zap.String("kind", event.Kind))
	}
}
