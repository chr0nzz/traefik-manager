package routes

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	TooLarge     = "This file is too large to be shown"
	wideByteCost = 12
)

func (p *Parsed) failed(why string) *Parsed {
	p.Error, p.Display, p.Dropped = &why, NewDict(), nil
	return p
}

func parseWide(ctx context.Context, budget *Budget, out *Parsed, raw []byte) (p *Parsed, err error) {
	defer guard(&err, nil)
	budget.spend((rawByteCost + wideByteCost) * len(raw))
	sanitized, mapping := yamlrt.SanitizeTemplates(normalized(raw))
	restorer := yamlrt.NewRestorer(mapping)
	cfg, perr := ownfile.ParseConfig(trimMark(sanitized), budget.valueRoom())
	if errors.Is(perr, ownfile.ErrTooManyValues) {
		return nil, ErrUndecided
	}
	if perr != nil {
		return out.failed(perr.Error()), nil
	}
	if ctx.Err() != nil {
		return nil, ErrUndecided
	}
	budget.spend(valueCost * cfg.Values)
	if cfg.Twice != "" {
		e := dupError
		out.Error = &e
	}
	c := &converter{ctx: ctx, restorer: restorer, req: budget}
	switch v := c.wide(cfg.Value).(type) {
	case nil:
	case *Dict:
		out.show(v)
	default:
		out.Dropped = []string{""}
	}
	return out, nil
}

func trimMark(s string) string {
	if len(s) >= 3 && s[:3] == "\ufeff" {
		return s[3:]
	}
	return s
}

func (c *converter) wide(v any) any {
	if c.ctx.Err() != nil {
		stop("cancelled")
	}
	switch x := v.(type) {
	case yamlrt.Map:
		d := NewDict()
		for _, it := range x {
			if k := c.restore(it.Key); !d.Has(k) {
				d.Set(k, c.wide(it.Value))
			}
		}
		return d
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = c.wide(e)
		}
		return out
	case string:
		return c.restore(x)
	case nil, bool, int64, float64, json.Number:
		return v
	}
	stop("value type")
	return nil
}
