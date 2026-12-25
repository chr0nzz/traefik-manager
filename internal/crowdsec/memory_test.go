package crowdsec

import (
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestMemoryKeepsItsOwnCopy(t *testing.T) {
	m := NewMemory()
	if m.Read("a") != nil {
		t.Fatal("a list out of nothing")
	}
	d := &Doc{Print: "p", Items: NewTable(1), Expires: map[string]float64{"1": 5}, Ready: true}
	d.Items.Set("1", yamlrt.Map{})
	m.Write("a", d)
	d.Items.Set("2", yamlrt.Map{})
	d.Expires["2"] = 6
	got := m.Read("a")
	if got.Items.Len() != 1 || len(got.Expires) != 1 {
		t.Errorf("a later change reached the store: %d %v", got.Items.Len(), got.Expires)
	}
	got.Items.Delete("1")
	delete(got.Expires, "1")
	if again := m.Read("a"); again.Items.Len() != 1 || len(again.Expires) != 1 {
		t.Error("a reader changed the store")
	}
	m.Drop("a")
	if m.Read("a") != nil {
		t.Error("still there")
	}
}

func TestMemoryLocks(t *testing.T) {
	m := NewMemory()
	unlock := m.Lock("a")
	if _, ok := m.TryLock("a"); ok {
		t.Error("locked twice")
	}
	other, ok := m.TryLock("b")
	if !ok {
		t.Fatal("another list is locked too")
	}
	other()
	unlock()
	if again, ok := m.TryLock("a"); !ok {
		t.Error("still locked")
	} else {
		again()
	}
}
