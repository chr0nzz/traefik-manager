package routesapi

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestRoutesSavedAtTheSameTimeAllStay(t *testing.T) {
	h := newHelpGate(t, "", nil)
	const n = 12
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			form := url.Values{"serviceName": {fmt.Sprintf("race%d", i)}, "subdomain": {fmt.Sprintf("race%d.example.test", i)}, "protocol": {"http"}, "scheme": {"http"},
				"targetIp": {"10.0.0.1"}, "targetPort": {"8080"}, "certResolver": {"le"}}
			codes[i] = h.do("POST", "/save", form.Encode(), map[string]string{"Content-Type": "application/x-www-form-urlencoded", "X-Requested-With": "fetch"}).Code
		})
	}
	wg.Wait()
	text, _ := os.ReadFile(h.cfg)
	for i, code := range codes {
		if code != 200 || !strings.Contains(string(text), fmt.Sprintf("race%d.example.test", i)) {
			t.Errorf("race%d: %d, in the file %v", i, code, strings.Contains(string(text), fmt.Sprintf("race%d.example.test", i)))
		}
	}
	if !strings.Contains(string(text), "Host(`b`)") {
		t.Error("the route that was there is gone")
	}
}
