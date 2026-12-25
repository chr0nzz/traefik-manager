package traefikctl

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

const ownTimeout = 5 * time.Second

var (
	containerID    = regexp.MustCompile(`^[0-9a-f]{12,64}$`)
	containerMount = regexp.MustCompile(`/(?:containers|overlay-containers)/([0-9a-f]{64})/`)
	ownMounts      = map[string]bool{"/etc/hostname": true, "/etc/hosts": true, "/etc/resolv.conf": true}
)

func idFromMounts(mountinfo string) string {
	for _, line := range strings.Split(mountinfo, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || !ownMounts[f[4]] {
			continue
		}
		if m := containerMount.FindStringSubmatch(f[3]); m != nil {
			return m[1]
		}
	}
	return ""
}

func (c *Control) ownID() string {
	if c.Mounts != nil {
		if id := idFromMounts(c.Mounts()); id != "" {
			return id
		}
	}
	if id := c.getenv("HOSTNAME"); containerID.MatchString(id) {
		return id
	}
	return ""
}

func ProcMounts() string {
	b, _ := os.ReadFile("/proc/self/mountinfo")
	return string(b)
}

func (c *Control) OwnLabels(ctx context.Context) (map[string]string, error) {
	id := c.ownID()
	if id == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, ownTimeout)
	defer cancel()
	d, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer d.stop()
	body, err := d.call(ctx, http.MethodGet, d.api+"/containers/json", listQuery(-1), maxListBody)
	if err != nil {
		return nil, err
	}
	var list []struct {
		Id     string
		Labels map[string]string
	}
	if json.Unmarshal(body, &list) != nil {
		return nil, errors.New("the Docker API container list cannot be read")
	}
	for _, item := range list {
		if strings.HasPrefix(item.Id, id) {
			return item.Labels, nil
		}
	}
	return nil, nil
}
