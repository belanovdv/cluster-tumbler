// Пакет etcd оборачивает клиент etcd v3 предметно-ориентированными вспомогательными методами.
package etcd

import (
	"context"
	"strings"
	"sync"
	"time"

	"cluster-tumbler/internal/store"

	clientv3 "go.etcd.io/etcd/client/v3"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

type Client struct {
	cli *clientv3.Client
	log *zap.Logger

	mu             sync.RWMutex
	sessionLeaseID clientv3.LeaseID
}

// canceledWarnFilter подавляет шумные записи etcd-клиента о штатной отмене in-flight запросов.
// "retrying of unary invoker" (debug) - штатный лог retry-интерцептора при каждом RPC, спамит при пересоздании keepalive-потока.
// "retrying of unary invoker failed" (warn) - итоговая запись об ошибке при контекст-cancel, не требует внимания оператора.
// Реальные предупреждения (недоступный endpoint, таймаут) пропускаются без изменений.
type canceledWarnFilter struct{ zapcore.Core }

func (f canceledWarnFilter) Check(ent zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if strings.Contains(ent.Message, "retrying of unary invoker") {
		return ce
	}
	return f.Core.Check(ent, ce)
}

func (f canceledWarnFilter) With(fields []zapcore.Field) zapcore.Core {
	return canceledWarnFilter{f.Core.With(fields)}
}

func etcdLogger(log *zap.Logger) *zap.Logger {
	return zap.New(canceledWarnFilter{log.Core()}, zap.WithCaller(false))
}

func New(endpoints []string, dialTimeout time.Duration, log *zap.Logger) (*Client, error) {
	log.Debug(
		"initializing etcd client",
		zap.Strings("endpoints", endpoints),
		zap.Duration("dial_timeout", dialTimeout),
	)

	cli, err := clientv3.New(clientv3.Config{
		Endpoints:   endpoints,
		DialTimeout: dialTimeout,
		Logger:      etcdLogger(log),
	})
	if err != nil {
		return nil, err
	}

	return &Client{
		cli: cli,
		log: log,
	}, nil
}

func (c *Client) Close() error {
	c.log.Debug("closing etcd client")
	return c.cli.Close()
}

func (c *Client) SetSessionLeaseID(leaseID clientv3.LeaseID) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.sessionLeaseID = leaseID
}

func (c *Client) ClearSessionLeaseID(leaseID clientv3.LeaseID) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.sessionLeaseID == leaseID {
		c.sessionLeaseID = 0
	}
}

func (c *Client) SessionLeaseID() clientv3.LeaseID {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.sessionLeaseID
}

// GetPrefix загружает все ключи по префиксу и возвращает карту ключей и текущую ревизию etcd.
func (c *Client) GetPrefix(ctx context.Context, prefix string) (map[string][]byte, int64, error) {
	c.log.Debug("loading etcd prefix", zap.String("prefix", prefix))

	resp, err := c.cli.Get(ctx, prefix, clientv3.WithPrefix())
	if err != nil {
		return nil, 0, err
	}

	items := make(map[string][]byte, len(resp.Kvs))
	for _, kv := range resp.Kvs {
		items[string(kv.Key)] = append([]byte(nil), kv.Value...)
	}

	c.log.Debug(
		"loaded etcd prefix",
		zap.String("prefix", prefix),
		zap.Int("items", len(items)),
		zap.Int64("revision", resp.Header.Revision),
	)

	return items, resp.Header.Revision, nil
}

// WatchPrefix возвращает канал store.Event для всех изменений по префиксу начиная с fromRevision.
func (c *Client) WatchPrefix(ctx context.Context, prefix string, fromRevision int64) <-chan store.Event {
	out := make(chan store.Event, 128)

	c.log.Debug(
		"starting etcd watch",
		zap.String("prefix", prefix),
		zap.Int64("from_revision", fromRevision),
	)

	go func() {
		defer close(out)

		opts := []clientv3.OpOption{
			clientv3.WithPrefix(),
			clientv3.WithProgressNotify(), // сервер присылает периодические heartbeat даже при отсутствии событий
		}
		if fromRevision > 0 {
			opts = append(opts, clientv3.WithRev(fromRevision))
		}

		watchCh := c.cli.Watch(ctx, prefix, opts...)
		for resp := range watchCh {
			if err := resp.Err(); err != nil {
				c.log.Error("etcd watch error", zap.Error(err))
				return
			}

			if resp.IsProgressNotify() {
				c.log.Debug("etcd watch heartbeat", zap.Int64("revision", resp.Header.Revision))
				continue
			}

			for _, ev := range resp.Events {
				eventType := store.EventPut
				if ev.Type == clientv3.EventTypeDelete {
					eventType = store.EventDelete
				}

				event := store.Event{
					Type:     eventType,
					Key:      string(ev.Kv.Key),
					Revision: ev.Kv.ModRevision,
				}

				if ev.Kv.Value != nil {
					event.Value = append([]byte(nil), ev.Kv.Value...)
				}

				c.log.Debug(
					"etcd watch event",
					zap.String("type", string(event.Type)),
					zap.String("key", event.Key),
					zap.Int64("revision", event.Revision),
				)

				select {
				case out <- event:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	return out
}

func (c *Client) Put(ctx context.Context, key string, value []byte, opts ...clientv3.OpOption) error {
	c.log.Debug("etcd put", zap.String("key", key))

	_, err := c.cli.Put(ctx, key, string(value), opts...)
	return err
}

func (c *Client) PutWithLease(ctx context.Context, key string, value []byte, leaseID clientv3.LeaseID) error {
	return c.Put(ctx, key, value, clientv3.WithLease(leaseID))
}

func (c *Client) Delete(ctx context.Context, key string) error {
	c.log.Debug("etcd delete", zap.String("key", key))

	_, err := c.cli.Delete(ctx, key)
	return err
}

func (c *Client) GrantLease(ctx context.Context, ttlSeconds int64) (clientv3.LeaseID, error) {
	resp, err := c.cli.Grant(ctx, ttlSeconds)
	if err != nil {
		return 0, err
	}

	return resp.ID, nil
}

// RevokeLease немедленно отзывает lease и удаляет все связанные ключи из etcd.
func (c *Client) RevokeLease(ctx context.Context, leaseID clientv3.LeaseID) error {
	_, err := c.cli.Revoke(ctx, leaseID)
	return err
}

func (c *Client) KeepAlive(ctx context.Context, leaseID clientv3.LeaseID) (<-chan *clientv3.LeaseKeepAliveResponse, error) {
	c.log.Debug("starting lease keepalive", zap.Int64("lease_id", int64(leaseID)))

	return c.cli.KeepAlive(ctx, leaseID)
}

// GetOne возвращает значение и mod-ревизию одного ключа. exists=false если ключ не найден.
func (c *Client) GetOne(ctx context.Context, key string) (value []byte, modRevision int64, exists bool, err error) {
	resp, err := c.cli.Get(ctx, key)
	if err != nil {
		return nil, 0, false, err
	}
	if len(resp.Kvs) == 0 {
		return nil, 0, false, nil
	}
	kv := resp.Kvs[0]
	return kv.Value, kv.ModRevision, true, nil
}

// CompareAndSwap записывает value если mod-ревизия ключа совпадает с ожидаемой.
// Возвращает true если запись прошла, false при конкурентном изменении.
func (c *Client) CompareAndSwap(ctx context.Context, key string, modRevision int64, value []byte) (bool, error) {
	txnResp, err := c.cli.Txn(ctx).
		If(clientv3.Compare(clientv3.ModRevision(key), "=", modRevision)).
		Then(clientv3.OpPut(key, string(value))).
		Commit()
	if err != nil {
		return false, err
	}
	return txnResp.Succeeded, nil
}

// TryPutIfAbsent записывает ключ только если он не существует (транзакция create-revision == 0); возвращает признак создания.
func (c *Client) TryPutIfAbsent(ctx context.Context, key string, value []byte) (bool, error) {
	c.log.Debug("etcd put-if-absent", zap.String("key", key))

	txnResp, err := c.cli.Txn(ctx).
		If(clientv3.Compare(clientv3.CreateRevision(key), "=", 0)).
		Then(clientv3.OpPut(key, string(value))).
		Commit()
	if err != nil {
		return false, err
	}

	c.log.Debug(
		"etcd put-if-absent result",
		zap.String("key", key),
		zap.Bool("created", txnResp.Succeeded),
	)

	return txnResp.Succeeded, nil
}

// TryAcquireLeaseKey атомарно записывает ключ с указанным lease только если ключ не существует; используется для выборов лидера.
func (c *Client) TryAcquireLeaseKey(
	ctx context.Context,
	key string,
	value []byte,
	leaseID clientv3.LeaseID,
) (bool, error) {
	txnResp, err := c.cli.Txn(ctx).
		If(clientv3.Compare(clientv3.CreateRevision(key), "=", 0)).
		Then(clientv3.OpPut(key, string(value), clientv3.WithLease(leaseID))).
		Commit()
	if err != nil {
		return false, err
	}
	return txnResp.Succeeded, nil
}
