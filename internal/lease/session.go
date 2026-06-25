// Пакет lease управляет etcd-лизами для поддержания сессии узла и выборов лидера кластера.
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

type SessionManager struct {
	cfg  *config.Config
	etcd *etcd.Client
	log  *zap.Logger
}

func NewSession(cfg *config.Config, etcdClient *etcd.Client, log *zap.Logger) *SessionManager {
	return &SessionManager{
		cfg:  cfg,
		etcd: etcdClient,
		log:  log,
	}
}

func (m *SessionManager) Run(ctx context.Context) error {
	m.log.Info("starting session manager")

	ttl := int64(m.cfg.Cluster.SessionTTL.Duration.Seconds())
	if ttl <= 0 {
		ttl = 30
	}

	for {
		err := m.runOnce(ctx, ttl)
		if ctx.Err() != nil {
			m.log.Info("session manager stopped")
			return ctx.Err()
		}
		if err != nil {
			m.log.Warn("session error, retrying", zap.Error(err))
		}
		// err == nil: keepalive channel closed - лиз истек, переустанавливаем сессию
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.cfg.Etcd.RetryInterval.Duration):
		}
	}
}

// runOnce выполняет один жизненный цикл сессии: grant -> write -> keepalive.
// Возвращает nil если keepalive channel закрылся (лиз истек); error при сбое grant/write.
func (m *SessionManager) runOnce(ctx context.Context, ttl int64) error {
	leaseID, err := m.etcd.GrantLease(ctx, ttl)
	if err != nil {
		return err
	}
	defer m.etcd.ClearSessionLeaseID(leaseID)

	m.etcd.SetSessionLeaseID(leaseID)

	sessionDoc := model.SessionDocument{
		NodeID:    m.cfg.Node.NodeID,
		UpdatedAt: time.Now().UTC(),
	}

	sessionData, err := json.Marshal(sessionDoc)
	if err != nil {
		return err
	}

	sessionKey := model.Session(m.cfg.Cluster.ID, m.cfg.Node.NodeID)

	m.log.Debug("writing global session",
		zap.String("key", sessionKey),
		zap.Int64("lease_id", int64(leaseID)),
	)

	if err := m.etcd.PutWithLease(ctx, sessionKey, sessionData, leaseID); err != nil {
		return err
	}

	keepAliveCh, err := m.etcd.KeepAlive(ctx, leaseID)
	if err != nil {
		return err
	}

	for {
		select {
		case _, ok := <-keepAliveCh:
			if !ok {
				m.log.Warn("session keepalive channel closed, lease lost")
				return nil
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
