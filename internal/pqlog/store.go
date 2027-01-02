package pqlog

import (
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

const (
	StoreName = "pq_counts.json"
	mostStore = 64 << 20
)

type Store struct {
	Path string
	Info *log.Logger

	mu      sync.Mutex
	read    bool
	servers map[string]*Daily
	old     map[string]bool
	whole   map[string]bool
}

func (s *Store) Whole(server string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.whole[server]
}

func (s *Store) SetOld(server string, old bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.old == nil {
		s.old = map[string]bool{}
	}
	s.old[server] = old
}

func (s *Store) Old(server string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.old[server]
}

type stored struct {
	Version int               `json:"version"`
	Servers map[string]*Daily `json:"servers"`
}

func (s *Store) load() {
	if s.read {
		return
	}
	s.read, s.servers = true, map[string]*Daily{}
	raw, err := fileio.ReadRegular(s.Path, mostStore)
	var all stored
	if err != nil || json.Unmarshal(raw, &all) != nil || all.Version != 1 {
		return
	}
	for id, d := range all.Servers {
		if d != nil {
			own := NewDaily()
			own.Add(d)
			own.Filling = false
			own.before()
			s.servers[id] = own
		}
	}
}

func (d *Daily) before() {
	for day, n := range d.Bots {
		if _, noted := d.Was[day]; noted {
			continue
		}
		for _, r := range d.Days[day] {
			n += r.PQ + r.Classic + r.Other
		}
		d.Was[day] = n
	}
}

func (d *Daily) replaced(by *Daily) {
	for day, was := range d.Was {
		if n, old := by.Bots[day]; old && by.All[day] == 0 {
			for _, r := range by.Days[day] {
				n += r.PQ + r.Classic + r.Other
			}
			d.Was[day] = max(was, n)
		} else if by.All[day] >= was {
			delete(d.Was, day)
			delete(d.Bots, day)
		}
	}
}

func (s *Store) Of(server string) (*Daily, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	d, known := s.servers[server]
	if !known {
		return NewDaily(), false
	}
	out := NewDaily()
	out.Add(d)
	out.Filling = d.Filling
	return out, true
}

func (s *Store) Put(server string, d *Daily, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	before, _ := json.Marshal(s.servers)
	mine := s.servers[server]
	if mine == nil {
		mine = NewDaily()
		s.servers[server] = mine
	}
	mine.before()
	mine.Keep(d)
	mine.replaced(d)
	mine.Filling = d.Filling
	mine.Trim(now)
	if s.whole == nil {
		s.whole = map[string]bool{}
	}
	s.whole[server] = !d.Filling
	return s.save(before)
}

func (s *Store) Only(servers map[string]bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	before, _ := json.Marshal(s.servers)
	for id := range s.servers {
		if !servers[id] {
			delete(s.servers, id)
		}
	}
	return s.save(before)
}

func (s *Store) save(before []byte) error {
	if after, _ := json.Marshal(s.servers); string(after) == string(before) {
		return nil
	}
	raw, err := json.Marshal(stored{1, s.servers})
	if err != nil {
		return err
	}
	return fileio.WriteAtomic(s.Path, raw, fileio.Options{Private: true, Logger: s.Info})
}
