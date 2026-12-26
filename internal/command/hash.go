package command

import (
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

const hashUsage = `Usage: traefik-manager hash-password [OPTIONS]

Asks for a password twice and prints its bcrypt hash for password_hash in
the settings file. Nothing is saved.

Options:
  --stdin  Read the password from standard input.
  --help   Show this message and exit.
`

func passwordProblem(password string) string {
	switch {
	case password == "":
		return "Password must not be empty."
	case !utf8.ValidString(password):
		return "The password is not valid UTF-8."
	case auth.PasswordProblem(password) == "short":
		return tooShort
	case auth.PasswordProblem(password) != "":
		return tooLong
	}
	return ""
}

func (c *Command) hash(args []string) int {
	stdin := false
	for _, arg := range args {
		switch arg {
		case "--help", "-h":
			io.WriteString(c.Stdout, hashUsage)
			return 0
		case "--stdin":
			stdin = true
		default:
			return c.fail(2, "hash-password takes no password and no other option on the command line, where ps and the shell history show it. Type it when asked, or use --stdin.")
		}
	}
	read := func() (string, error) { return c.askTwice(c.Stderr) }
	if stdin {
		read = func() (string, error) { return firstLine(c.Stdin) }
	}
	password, err := read()
	if errors.Is(err, errAborted) {
		io.WriteString(c.Stderr, "Aborted!\n")
		return 1
	}
	if err != nil {
		return c.fail(1, "%v", err)
	}
	if why := passwordProblem(password); why != "" {
		return c.fail(1, "%s", why)
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return c.fail(1, "%v", err)
	}
	if _, err := fmt.Fprintln(c.Stdout, hash); err != nil {
		return c.fail(1, "The hash could not be written: %v", err)
	}
	return 0
}
