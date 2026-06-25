// Пакет store - кэш состояния etcd в памяти, представленный в виде дерева с индексацией по путям.
package store

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"

	"go.uber.org/zap"
)

type EventType string

const (
	EventPut    EventType = "put"
	EventDelete EventType = "delete"
)

type Event struct {
	Type     EventType
	Key      string
	Value    []byte
	Revision int64
}

type TreeNode struct {
	Name     string               `json:"name"`
	Value    json.RawMessage      `json:"value,omitempty"`
	Children map[string]*TreeNode `json:"children,omitempty"`
}

type StateStore struct {
	mu          sync.RWMutex
	root        *TreeNode
	revision    int64
	ready       bool
	log         *zap.Logger
	subsMu      sync.Mutex
	subscribers []chan struct{}
}

func New(log *zap.Logger) *StateStore {
	return &StateStore{
		root: &TreeNode{
			Name:     "",
			Children: make(map[string]*TreeNode),
		},
		log: log,
	}
}

// Notify возвращает канал, в который придет сигнал при каждом изменении store.
// Каждый вызов Notify создает независимый канал - все подписчики получают уведомление.
// Вызывающий должен отписаться через Unsubscribe когда канал больше не нужен.
func (s *StateStore) Notify() <-chan struct{} {
	ch := make(chan struct{}, 1)
	s.subsMu.Lock()
	s.subscribers = append(s.subscribers, ch)
	s.subsMu.Unlock()
	return ch
}

// Unsubscribe удаляет канал из списка подписчиков и закрывает его.
func (s *StateStore) Unsubscribe(ch <-chan struct{}) {
	s.subsMu.Lock()
	defer s.subsMu.Unlock()
	for i, sub := range s.subscribers {
		if sub == ch {
			s.subscribers = append(s.subscribers[:i], s.subscribers[i+1:]...)
			close(sub)
			return
		}
	}
}

func (s *StateStore) sendNotify() {
	s.subsMu.Lock()
	defer s.subsMu.Unlock()
	for _, ch := range s.subscribers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// LoadSnapshot заменяет все дерево массово прочитанным снимком etcd и отмечает хранилище как готовое.
func (s *StateStore) LoadSnapshot(items map[string][]byte, revision int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.log.Debug("loading snapshot", zap.Int("items", len(items)), zap.Int64("revision", revision))

	s.root = &TreeNode{
		Name:     "",
		Children: make(map[string]*TreeNode),
	}

	for key, value := range items {
		s.insertLocked(key, value)
	}

	s.revision = revision
	s.ready = true

	s.log.Debug("snapshot loaded", zap.Int64("revision", revision))
	s.sendNotify()
	return nil
}

// Apply применяет одно событие put или delete из потока watch etcd к дереву в памяти.
func (s *StateStore) Apply(event Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	switch event.Type {
	case EventPut:
		s.insertLocked(event.Key, event.Value)
	case EventDelete:
		s.deleteLocked(event.Key)
	}

	s.revision = event.Revision
	s.sendNotify()

	s.log.Debug(
		"store event applied",
		zap.String("type", string(event.Type)),
		zap.String("key", event.Key),
		zap.Int64("revision", event.Revision),
	)

	return nil
}

// Snapshot возвращает глубокую копию текущего дерева; безопасен для конкурентного чтения во время выполнения Apply.
func (s *StateStore) Snapshot() *TreeNode {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return cloneNode(s.root)
}

func (s *StateStore) Get(key string) ([]byte, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	node := s.findLocked(key)
	if node == nil || len(node.Value) == 0 {
		return nil, false
	}

	out := make([]byte, len(node.Value))
	copy(out, node.Value)
	return out, true
}

func (s *StateStore) ListChildren(prefix string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	node := s.findLocked(prefix)
	if node == nil {
		return nil
	}

	children := make([]string, 0, len(node.Children))
	for name := range node.Children {
		children = append(children, name)
	}
	sort.Strings(children)

	return children
}

func (s *StateStore) Prefix(prefix string) map[string][]byte {
	s.mu.RLock()
	defer s.mu.RUnlock()

	node := s.findLocked(prefix)
	if node == nil {
		return nil
	}

	out := make(map[string][]byte)
	walk(prefix, node, out)
	return out
}

func (s *StateStore) Ready() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.ready
}

func (s *StateStore) Revision() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.revision
}

func (s *StateStore) insertLocked(key string, value []byte) {
	node := s.root
	for _, part := range split(key) {
		child := node.Children[part]
		if child == nil {
			child = &TreeNode{
				Name:     part,
				Children: make(map[string]*TreeNode),
			}
			node.Children[part] = child
		}
		node = child
	}

	node.Value = normalizeJSON(value)
}

func (s *StateStore) deleteLocked(key string) {
	parts := split(key)
	if len(parts) == 0 {
		return
	}

	node := s.root
	for _, part := range parts[:len(parts)-1] {
		node = node.Children[part]
		if node == nil {
			return
		}
	}

	delete(node.Children, parts[len(parts)-1])
}

func (s *StateStore) findLocked(key string) *TreeNode {
	node := s.root
	for _, part := range split(key) {
		node = node.Children[part]
		if node == nil {
			return nil
		}
	}

	return node
}

func split(key string) []string {
	key = strings.Trim(key, "/")
	if key == "" {
		return nil
	}

	return strings.Split(key, "/")
}

func normalizeJSON(value []byte) json.RawMessage {
	if json.Valid(value) {
		out := make([]byte, len(value))
		copy(out, value)
		return out
	}

	encoded, _ := json.Marshal(string(value))
	return encoded
}

func cloneNode(node *TreeNode) *TreeNode {
	if node == nil {
		return nil
	}

	out := &TreeNode{
		Name:     node.Name,
		Children: make(map[string]*TreeNode, len(node.Children)),
	}

	if len(node.Value) > 0 {
		out.Value = append(json.RawMessage(nil), node.Value...)
	}

	for name, child := range node.Children {
		out.Children[name] = cloneNode(child)
	}

	if len(out.Children) == 0 {
		out.Children = nil
	}

	return out
}

func walk(prefix string, node *TreeNode, out map[string][]byte) {
	if len(node.Value) > 0 {
		out[prefix] = append([]byte(nil), node.Value...)
	}

	for name, child := range node.Children {
		childPrefix := strings.TrimRight(prefix, "/") + "/" + name
		walk(childPrefix, child, out)
	}
}
