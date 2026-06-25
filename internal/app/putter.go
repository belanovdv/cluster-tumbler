// putter.go адаптирует etcd.Client к интерфейсу api.KVWriter в корне компоновки.
package app

import (
	"context"

	"cluster-tumbler/internal/etcd"
)

type apiPutter struct {
	client *etcd.Client
}

func (p apiPutter) Put(ctx context.Context, key string, value []byte) error {
	return p.client.Put(ctx, key, value)
}

func (p apiPutter) Delete(ctx context.Context, key string) error {
	return p.client.Delete(ctx, key)
}
