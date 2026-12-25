package launcher

import (
	"io"
	"log"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/logtext"
)

type pyStyle struct {
	out   io.Writer
	now   func() time.Time
	level string
	least int
}

var levels = map[string]int{"NOTSET": 0, "DEBUG": 10, "INFO": 20, "WARN": 30, "WARNING": 30, "ERROR": 40, "FATAL": 50, "CRITICAL": 50}

func (p pyStyle) Write(b []byte) (int, error) {
	t := p.now()
	level := p.level
	if level == "" {
		level = "INFO"
	}
	if levels[level] < p.least {
		return len(b), nil
	}
	head := t.Format("2006-01-02 15:04:05") + "," + t.Format(".000")[1:] + " [" + level + "] [traefik-manager] "
	if _, err := p.out.Write(append([]byte(head), logtext.OneLine(b)...)); err != nil {
		return 0, err
	}
	return len(b), nil
}

func NewLogger(out io.Writer) *log.Logger {
	return NewLevelLogger(out, "")
}

func NewLevelLogger(out io.Writer, least string) *log.Logger {
	return log.New(pyStyle{out: out, now: time.Now, least: levels[strings.ToUpper(least)]}, "", 0)
}

func warnLogger(l *log.Logger) *log.Logger { return levelLogger(l, "WARNING") }

func levelLogger(l *log.Logger, level string) *log.Logger {
	if p, ok := l.Writer().(pyStyle); ok {
		p.level = level
		return log.New(p, "", 0)
	}
	return l
}

func ErrorLogger(l *log.Logger) *log.Logger { return levelLogger(l, "ERROR") }

func WarnLogger(l *log.Logger) *log.Logger { return warnLogger(l) }
