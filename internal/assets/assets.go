package assets

import (
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/policy"
	"github.com/chr0nzz/traefik-manager/internal/sendfile"
)

const prefix = "/static/"

//go:embed types.json
var typesJSON []byte

var types = func() (t struct {
	Types map[string]string `json:"types"`
}) {
	if err := json.Unmarshal(typesJSON, &t); err != nil {
		panic(err)
	}
	return t
}()

type API struct {
	AppDir string
}

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{"static": files{a}}
}

type files struct{ a *API }

func (files) Prepare(*gate.Call) bool         { return true }
func (files) Limits(*gate.Call) []*gate.Limit { return nil }

func (f files) Decide(c *gate.Call) bool {
	name, inside := clean(c.Path())
	if !inside {
		c.State = gate.NotFound()
		return true
	}
	file, info, err := open(filepath.Join(f.a.AppDir, "static"), name)
	switch {
	case err != nil:
		if errors.Is(err, fs.ErrPermission) {
			c.Error().Printf("Cannot read the static file %s", name)
		}
		c.State = gate.NotFound()
		return true
	}
	c.OnDone(func() { file.Close() })
	ctype, packed := typeOf(name)
	reply, part := sendfile.Plan(c.Request(), sendfile.Info{Path: filepath.Join(f.a.AppDir, "static") + "/" + name, Type: ctype,
		Size: info.Size(), ModTime: info.ModTime()}, sendfile.NoMaxAge, c.Now())
	if packed != "" && reply.Status != http.StatusRequestedRangeNotSatisfiable {
		reply.Header.Set("Content-Encoding", packed)
	}
	if name == "sw.js" {
		reply.Header.Set("Service-Worker-Allowed", c.BasePath()+"/")
	}
	if part != nil {
		if _, err := file.Seek(part.From, io.SeekStart); err != nil {
			c.State = gate.NotFound()
			return true
		}
		reply.Stream = &gate.Stream{Body: file, Size: part.To - part.From}
	}
	c.State = reply
	return true
}

func (files) Serve(c *gate.Call) gate.Reply { return c.State.(gate.Reply) }

func clean(path string) (string, bool) {
	rest, ok := strings.CutPrefix(policy.Normalize(path), prefix)
	if !ok || strings.ContainsRune(rest, 0) {
		return "", false
	}
	name := pathpkg.Clean(rest)
	return name, filepath.IsLocal(name)
}

func open(dir, name string) (*os.File, os.FileInfo, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fs.ErrNotExist
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

var (
	packedAs  = map[string]string{".svgz": ".svg.gz", ".tgz": ".tar.gz", ".taz": ".tar.gz", ".tz": ".tar.gz", ".tbz2": ".tar.bz2", ".txz": ".tar.xz"}
	encodings = map[string]string{".gz": "gzip", ".Z": "compress", ".bz2": "bzip2", ".xz": "xz", ".br": "br"}
)

func typeOf(name string) (ctype, packed string) {
	name = name[strings.LastIndex(name, "/")+1:]
	ext := extension(name)
	if full, ok := packedAs[strings.ToLower(ext)]; ok {
		name = strings.TrimSuffix(name, ext) + full
		ext = extension(name)
	}
	if packed = encodings[ext]; packed != "" {
		name = strings.TrimSuffix(name, ext)
		ext = extension(name)
	}
	for _, e := range []string{ext, strings.ToLower(ext)} {
		if t := types.Types[e]; t != "" {
			return t, packed
		}
	}
	return "application/octet-stream", packed
}

func extension(name string) string {
	at := strings.LastIndex(name, ".")
	if at < 0 || strings.Trim(name[:at], ".") == "" {
		return ""
	}
	return name[at:]
}
