package traefikapi

import (
	"context"
	"errors"
	"log"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/jsonin"
	"github.com/chr0nzz/traefik-manager/internal/pyjson"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	PageSize = 1000
	MaxPages = 50
	Timeout  = 3 * time.Second
)

type Client struct {
	Settings *settings.Store
	Reach    *reach.Client
	Getenv   func(string) string
	Warn     *log.Logger
	Error    *log.Logger
	Alone    bool
	MaxBody  int64
}

type Result struct {
	Value any
	None  bool
	Odd   bool
}

func none() Result { return Result{None: true} }

func get(m yamlrt.Map, k string) any {
	v, ok := m.Get(k)
	if !ok {
		return ""
	}
	return v
}

func (c *Client) request(ctx context.Context, path string) *reach.Response {
	s := c.Settings.Load()
	base := settings.PyStr(get(s, "traefik_api_url"))
	if settings.SafeAPIURLTo(base, c.Warn) == "" {
		c.Error.Printf("traefik_api_url failed safety check")
		return nil
	}
	if !reach.Usable(base + path) {
		return nil
	}
	user := settings.PyStr(get(s, "traefik_api_user"))
	pass := settings.PyStr(get(s, "traefik_api_password"))
	resp, err := c.Reach.Send(ctx, &reach.Request{Method: "GET", URL: base + path, Timeout: Timeout, MaxBody: c.MaxBody,
		Auth: user != "" && pass != "", User: user, Pass: pass, Open: true, Insecure: c.skipVerify()})
	if err != nil {
		if errors.Is(err, reach.ErrTooLarge) {
			c.Warn.Print("The answer of the Traefik API is too large and was not read")
			return &reach.Response{Status: -1}
		}
		return nil
	}
	if resp.Status == 200 {
		return resp
	}
	if resp.Status >= 300 && resp.Status < 400 {
		c.Warn.Printf("Traefik API answered HTTP %d: redirects are not followed, set traefik_api_url to the final URL", resp.Status)
	}
	return nil
}

func (c *Client) Get(ctx context.Context, path string) Result {
	resp := c.request(ctx, path)
	if resp == nil {
		return none()
	}
	return read(resp)
}

func read(resp *reach.Response) Result {
	if resp.Status < 0 {
		return Result{None: true, Odd: true}
	}
	out, err := Decode(resp)
	out.Odd = err != nil && !errors.Is(err, jsonin.ErrNotJSON)
	return out
}

func (c *Client) GetAll(ctx context.Context, path string, complete *[]bool) Result {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	out := none()
	page, shown := int64(1), ""
	fail := func() {
		if complete != nil {
			*complete = append(*complete, false)
		}
	}
	for i := 0; i < MaxPages; i++ {
		query := sep + "per_page=" + strconv.Itoa(PageSize)
		if page > 1 {
			query += "&page=" + shown
		}
		resp := c.request(ctx, path+query)
		if resp == nil {
			fail()
			return out
		}
		chunk := read(resp)
		if chunk.None {
			fail()
			return out
		}
		list, isList := chunk.Value.([]any)
		if !isList {
			if chunk.Value == nil {
				return none()
			}
			return chunk
		}
		if out.None {
			out = Result{Value: list}
		} else {
			out = Result{Value: append(append([]any{}, out.Value.([]any)...), list...)}
		}
		next, text := NextPage(resp, page)
		if next == 0 || len(list) == 0 {
			break
		}
		page, shown = next, text
	}
	return out
}

func NextPage(resp *reach.Response, page int64) (int64, string) {
	raw := strings.Join(resp.Header.Values("X-Next-Page"), ", ")
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, ""
		}
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if (err == nil || errors.Is(err, strconv.ErrRange)) && n > page {
		return n, strings.TrimLeft(raw, "0")
	}
	return 0, ""
}

func latin1(h http.Header) bool {
	_, params, _ := mime.ParseMediaType(h.Get("Content-Type"))
	switch strings.ToLower(params["charset"]) {
	case "iso-8859-1", "latin-1", "latin1":
		return true
	}
	return false
}

func fromLatin1(raw []byte) []byte {
	out := make([]byte, 0, len(raw)+len(raw)/8)
	for _, c := range raw {
		out = utf8.AppendRune(out, rune(c))
	}
	return out
}

func Decode(resp *reach.Response) (Result, error) {
	body := resp.Body
	if latin1(resp.Header) {
		body = fromLatin1(body)
	}
	v, err := pyjson.Loads(body)
	if err != nil {
		return none(), err
	}
	return Result{Value: v}, nil
}

func Encode(v any) ([]byte, error) { return auth.PyJSON(Plain(v)) }

func Plain(v any) any {
	switch x := v.(type) {
	case yamlrt.Map:
		m := make(map[string]any, len(x))
		for _, it := range x {
			m[it.Key] = Plain(it.Value)
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = Plain(e)
		}
		return out
	}
	return v
}
