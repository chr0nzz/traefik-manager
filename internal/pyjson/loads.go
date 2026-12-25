package pyjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"

	"github.com/chr0nzz/traefik-manager/internal/jsonin"
)

func Loads(raw []byte) (any, error) {
	text, err := jsonin.Text(raw)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	v, err := DecodeValue(dec)
	if err == nil {
		if _, err = dec.Token(); err == io.EOF {
			return v, nil
		}
		return nil, jsonin.Why(text)
	}
	for _, known := range []error{ErrTooDeep, jsonin.ErrNotFinite, jsonin.ErrNotJSON} {
		if errors.Is(err, known) {
			return nil, known
		}
	}
	return nil, jsonin.Why(text)
}
