package crowdsec

import (
	"maps"
	"sync"
	"sync/atomic"
)

type Memory struct {
	owner atomic.Int64
	locks sync.Map
	mu    sync.Mutex
	docs  map[string]*Doc
}

func NewMemory() *Memory { return &Memory{docs: map[string]*Doc{}} }

func (m *Memory) lock(name string) *sync.Mutex {
	l, _ := m.locks.LoadOrStore(name, &sync.Mutex{})
	return l.(*sync.Mutex)
}

func (m *Memory) Lock(name string) func() {
	l := m.lock(name)
	l.Lock()
	return l.Unlock
}

func (m *Memory) TryLock(name string) (func(), bool) {
	l := m.lock(name)
	if !l.TryLock() {
		return nil, false
	}
	return l.Unlock, true
}

func (d *Doc) clone() *Doc {
	c := *d
	c.Items, c.Expires = d.Items.Clone(), maps.Clone(d.Expires)
	if c.Expires == nil {
		c.Expires = map[string]float64{}
	}
	return &c
}

func (m *Memory) Read(name string) *Doc {
	m.mu.Lock()
	d := m.docs[name]
	m.mu.Unlock()
	if d == nil {
		return nil
	}
	return d.clone()
}

func (m *Memory) Write(name string, d *Doc) error {
	c := d.clone()
	m.mu.Lock()
	m.docs[name] = c
	m.mu.Unlock()
	return nil
}

func (m *Memory) Drop(name string) {
	m.mu.Lock()
	delete(m.docs, name)
	m.mu.Unlock()
}

func (m *Memory) Stamp(string) string { return "" }

func (m *Memory) Owner() int64 { return m.owner.Add(1) }
