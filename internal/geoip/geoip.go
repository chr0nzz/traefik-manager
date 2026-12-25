package geoip

import (
	"bytes"
	"errors"
	"io"
	"net/netip"
	"os"
	"strings"
	"sync"
	"syscall"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/oschwald/maxminddb-golang/v2"
)

const (
	MaxUnpacked = 384 << 20
	tailBytes   = 128 << 10
)

var (
	marker         = []byte("\xab\xcd\xefMaxMind.com")
	errNotDatabase = errors.New("not a GeoIP database")
	metadataKeys   = []string{"binary_format_major_version", "binary_format_minor_version", "build_epoch", "database_type", "description",
		"ip_version", "languages", "node_count", "record_size"}
)

type Country struct {
	Code string
	Name any
}

type stamp struct {
	inode uint64
	mtime int64
	size  int64
}

type Database struct {
	mu     sync.Mutex
	path   string
	at     stamp
	reader *maxminddb.Reader
}

func stampOf(st os.FileInfo) stamp {
	s := stamp{mtime: st.ModTime().UnixNano(), size: st.Size()}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		s.inode = sys.Ino
	}
	return s
}

func load(path string) (*maxminddb.Reader, stamp, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, stamp{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, stamp{}, err
	}
	at := stampOf(st)
	if !st.Mode().IsRegular() || st.Size() > MaxUnpacked {
		return nil, at, errNotDatabase
	}
	tail := make([]byte, min(st.Size(), tailBytes))
	if _, err := f.ReadAt(tail, st.Size()-int64(len(tail))); err != nil && err != io.EOF {
		return nil, at, err
	}
	head := bytes.LastIndex(tail, marker)
	if head < 0 {
		return nil, at, errNotDatabase
	}
	for _, key := range metadataKeys {
		if !bytes.Contains(tail[head:], append([]byte{0x40 | byte(len(key))}, key...)) {
			return nil, at, errNotDatabase
		}
	}
	whole := make([]byte, st.Size())
	if _, err := io.ReadFull(f, whole); err != nil {
		return nil, at, err
	}
	reader, err := maxminddb.OpenBytes(whole)
	if err != nil {
		return nil, at, err
	}
	return reader, at, nil
}

func Check(path string) error {
	_, _, err := load(path)
	return err
}

func (d *Database) Open(path string) (*maxminddb.Reader, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.reader != nil && d.path == path && d.at == stampOf(st) {
		return d.reader, nil
	}
	d.reader = nil
	reader, at, err := load(path)
	if err != nil {
		return nil, err
	}
	d.path, d.at, d.reader = path, at, reader
	return reader, nil
}

func field(v any, k string) any {
	m, _ := v.(map[string]any)
	return m[k]
}

func Lookup(r *maxminddb.Reader, ip string) *Country {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return nil
	}
	var record any
	if err := r.Lookup(addr).Decode(&record); err != nil {
		return nil
	}
	country := field(record, "country")
	code, ok := field(country, "iso_code").(string)
	if !ok || code == "" {
		return nil
	}
	code = strings.ToUpper(code)
	name, _ := field(field(country, "names"), "en").(string)
	if name == "" {
		name = code
	}
	return &Country{Code: code, Name: name}
}

func Addresses(raw []any, most int) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range raw {
		ip := settings.PyStrip(settings.PyStr(v))
		if ip == "" || seen[ip] {
			continue
		}
		if len(out) >= most {
			break
		}
		seen[ip] = true
		out = append(out, ip)
	}
	return out
}
