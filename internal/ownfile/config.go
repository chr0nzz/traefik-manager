package ownfile

import "errors"

type Config struct {
	Value  any
	Twice  string
	Line   int
	Values int
}

var ErrTooManyValues = errors.New("it holds too many values")

func ParseConfig(text string, room int) (Config, error) {
	docs, err := parseYAML(text, v1Depth, room)
	var se *SyntaxError
	if errors.As(err, &se) && se.Msg == tooManyValues {
		return Config{}, ErrTooManyValues
	}
	if err != nil {
		return Config{}, err
	}
	if len(docs) > 1 {
		return Config{}, &SyntaxError{Line: docs[1].line, Msg: "a second document"}
	}
	if len(docs) == 0 {
		return Config{}, nil
	}
	b := &builder{budget: min(2*len(text)+spareNodes, room), config: true}
	start := b.budget
	v, err := b.value(docs[0])
	if errors.Is(err, errTooMany) {
		return Config{}, ErrTooManyValues
	}
	if err == nil && b.refused != nil {
		err = b.refused
	}
	if err != nil {
		return Config{}, err
	}
	out := Config{Value: v, Values: start - b.budget}
	if b.twice != nil {
		out.Twice, out.Line = b.twice.Msg, b.twice.Line+1
	}
	return out, nil
}
