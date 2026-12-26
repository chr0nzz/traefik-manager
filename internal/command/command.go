package command

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/launcher"
	"github.com/chr0nzz/traefik-manager/internal/version"
)

const (
	program = "traefik-manager"
	oldName = "flask"
	resetIs = "reset-password"
	hashIs  = "hash-password"
)

type Command struct {
	Args   []string
	Lookup func(string) (string, bool)
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Ask    func(prompt string) (string, error)
	Setenv func(name, value string) error
	Serve  func(launcher.TLSFiles) int
	Become func(user, group string, withGroups bool) error
}

func FromOS(serve func(launcher.TLSFiles) int) *Command {
	return &Command{Args: os.Args, Lookup: os.LookupEnv, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Ask: askTerminal, Setenv: os.Setenv, Serve: serve, Become: become}
}

func (c *Command) env(name string) string {
	v, _ := c.Lookup(name)
	return v
}

func (c *Command) fail(code int, format string, args ...any) int {
	fmt.Fprintf(c.Stderr, "Error: "+format+"\n", args...)
	return code
}

func (c *Command) Run() int {
	name, args := program, []string{}
	if len(c.Args) > 0 {
		name, args = filepath.Base(c.Args[0]), c.Args[1:]
	}
	switch name {
	case "gunicorn":
		return c.gunicorn(args)
	case "python", "python3":
		return c.fail(1, "There is no Python in this image since version 2. For a password hash use '%s %s', for a new password '%s %s'.", program, hashIs, program, resetIs)
	case oldName:
		if len(args) == 0 || args[0] != resetIs {
			return c.fail(2, "This is not Flask. Traefik Manager keeps this name for 'flask reset-password' only. Use '%s %s'.", program, resetIs)
		}
		return c.reset(oldName+" "+resetIs, args[1:])
	}
	if len(args) == 0 {
		return c.start()
	}
	switch args[0] {
	case resetIs:
		return c.reset(program+" "+resetIs, args[1:])
	case hashIs:
		return c.hash(args[1:])
	case "healthcheck":
		if len(args) > 1 {
			return c.fail(2, "healthcheck takes no options.")
		}
		return c.health()
	case "--version":
		fmt.Fprintln(c.Stdout, version.App)
		return 0
	case "--help", "-h", "help":
		io.WriteString(c.Stdout, usage)
		return 0
	}
	io.WriteString(c.Stderr, usage)
	return c.fail(2, "No such command '%s'.", strings.ToValidUTF8(args[0], "?"))
}

const usage = `Usage: traefik-manager [COMMAND]

Without a command, Traefik Manager starts.

Commands:
  reset-password  Set a new password, see 'traefik-manager reset-password --help'.
  hash-password   Print the hash of a password for the settings file, nothing is saved.
  healthcheck     Ask the running Traefik Manager if it answers, exit 0 or 1.
  --version       Print the version.
`
