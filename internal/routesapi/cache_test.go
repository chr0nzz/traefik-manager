package routesapi

import "testing"

func TestConfigScansShareOneCache(t *testing.T) {
	a := &API{}
	if e1, e2 := a.paths(), a.paths(); e1.Cache == nil || e1.Cache != e2.Cache {
		t.Fatal("config scans are not cached across requests")
	}
}
