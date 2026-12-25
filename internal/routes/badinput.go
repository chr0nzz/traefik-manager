package routes

import (
	"strings"
	"unicode"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

type BadInput struct{ Spec *i18n.Spec }

func (e *BadInput) Error() string { return i18n.Render(e.Spec, i18n.Null) }

var (
	badNumber = &i18n.Spec{ID: "A number in this request is too large, so nothing was saved"}
	badValue  = &i18n.Spec{ID: "A value in this request has the wrong type, so nothing was saved"}
	badText   = &i18n.Spec{ID: "The list of backends in this request cannot be read, so nothing was saved"}
)

func badBody(spec *i18n.Spec) { panic(bail{why: spec.ID, body: true, spec: spec}) }

func (b *bail) err() error {
	if b != nil && b.spec != nil {
		return &BadInput{Spec: b.spec}
	}
	return ErrUndecided
}

func plainDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 0x80 {
			for _, zero := range digitZeros {
				if r >= zero && r <= zero+9 {
					return '0' + (r - zero)
				}
			}
		}
		return r
	}, s)
}

var digitZeros = func() []rune {
	var out []rune
	for _, t := range unicode.Nd.R16 {
		for r := rune(t.Lo); r <= rune(t.Hi); r += 10 {
			out = append(out, r)
		}
	}
	for _, t := range unicode.Nd.R32 {
		for r := rune(t.Lo); r <= rune(t.Hi); r += 10 {
			out = append(out, r)
		}
	}
	return out
}()
