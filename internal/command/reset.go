package command

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/launcher"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/startup"
)

const resetOptions = `
Options:
  --disable-otp    Also disable two-factor authentication (use if TOTP app is
                   lost).
  --prompt         Ask for the new password twice instead of generating a
                   temporary one.
  --stdin          Read the new password from standard input.
  --password TEXT  Set the new password directly. Prefer --stdin for scripts.
  --help           Show this message and exit.
`

const (
	maxLine = 64 << 10

	tooShort = "Password must be at least 8 characters."
	tooLong  = "Password must be 72 bytes or fewer, which is the bcrypt limit. Accented and non-Latin characters take more than one byte each."
	notText  = "The password on standard input is not valid UTF-8."
	adminSet = "ADMIN_PASSWORD is set, and it overrides the stored password. Change or unset that variable instead, or this password will not work."
	visible  = "Warning: --password is visible in ps output and shell history. Use --stdin instead for scripts."
)

type resetFlags struct {
	help, disableOTP, prompt, stdin, given bool
	password                               string
	extra                                  []string
}

type usageError struct {
	text string
	full bool
}

func (e *usageError) Error() string { return e.text }

func parseReset(args []string) (resetFlags, error) {
	var f resetFlags
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			f.extra = append(f.extra, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			f.extra = append(f.extra, arg)
			continue
		}
		name, value, hasValue := strings.Cut(arg, "=")
		if name == "--password" {
			if !hasValue {
				if i++; i >= len(args) {
					return f, &usageError{text: "Option '--password' requires an argument."}
				}
				value = args[i]
			}
			f.password, f.given = value, true
			continue
		}
		flag := map[string]*bool{"--help": &f.help, "--disable-otp": &f.disableOTP, "--prompt": &f.prompt, "--stdin": &f.stdin}[name]
		if flag == nil {
			if !strings.HasPrefix(name, "--") {
				name = "-" + string([]rune(name)[1])
			}
			return f, &usageError{text: fmt.Sprintf("No such option '%s'.", name), full: true}
		}
		if hasValue {
			return f, &usageError{text: fmt.Sprintf("Option '%s' does not take a value.", name)}
		}
		*flag = true
	}
	return f, nil
}

func (c *Command) reset(name string, args []string) int {
	usageLine := "Usage: " + name + " [OPTIONS]\n"
	f, err := parseReset(args)
	if err == nil && f.help {
		io.WriteString(c.Stdout, usageLine+resetOptions)
		return 0
	}
	if err == nil && len(f.extra) > 0 {
		plural := ""
		if len(f.extra) > 1 {
			plural = "s"
		}
		err = &usageError{text: fmt.Sprintf("Got unexpected extra argument%s (%s)", plural, strings.Join(f.extra, " ")), full: true}
	}
	var bad *usageError
	if errors.As(err, &bad) {
		if bad.full {
			fmt.Fprintf(c.Stderr, "%sTry '%s --help' for help.\n\n", usageLine, name)
		}
		return c.fail(2, "%s", bad.text)
	}
	var used []string
	for _, o := range []struct {
		name string
		on   bool
	}{{"--prompt", f.prompt}, {"--stdin", f.stdin}, {"--password", f.given}} {
		if o.on {
			used = append(used, o.name)
		}
	}
	if len(used) > 1 {
		return c.fail(1, "Use only one of %s.", strings.Join(used, ", "))
	}
	password, err := c.newPassword(f)
	if err != nil {
		if errors.Is(err, errAborted) {
			io.WriteString(c.Stderr, "Aborted!\n")
			return 1
		}
		return c.fail(1, "%v", err)
	}
	explicit := len(used) > 0
	if explicit {
		if why := passwordProblem(password); why != "" {
			return c.fail(1, "%s", why)
		}
		if settings.PyStrip(c.env("ADMIN_PASSWORD")) != "" {
			return c.fail(1, adminSet)
		}
	}
	restart := c.needsRestart()
	if err := c.save(password, explicit, f.disableOTP); err != nil {
		return c.fail(1, "%v", err)
	}
	c.told(password, explicit, f.disableOTP, restart)
	return 0
}

func (c *Command) newPassword(f resetFlags) (string, error) {
	switch {
	case f.prompt:
		return c.askTwice(c.Stdout)
	case f.stdin:
		return firstLine(c.Stdin)
	case f.given:
		fmt.Fprintln(c.Stderr, visible)
		return f.password, nil
	}
	return startup.NewPassword(), nil
}

func (c *Command) askTwice(told io.Writer) (string, error) {
	for {
		first, err := c.Ask("New password: ")
		if err != nil {
			return "", err
		}
		again, err := c.Ask("Repeat for confirmation: ")
		if err != nil {
			return "", err
		}
		if first == again {
			return first, nil
		}
		fmt.Fprintln(told, "Error: The two entered values do not match.")
	}
}

func firstLine(in io.Reader) (string, error) {
	var line []byte
	one := make([]byte, 1)
	for {
		n, err := in.Read(one)
		if n == 1 {
			if one[0] == '\n' {
				break
			}
			if line = append(line, one[0]); len(line) > maxLine {
				return "", errors.New(tooLong)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("The password could not be read from standard input: %w", err)
		}
	}
	if !utf8.Valid(line) {
		return "", errors.New(notText)
	}
	return strings.TrimRight(strings.TrimPrefix(string(line), "\ufeff"), "\r"), nil
}

func (c *Command) needsRestart() bool {
	blob, _, err := settings.ReadFile(c.settingsPath())
	if err != nil {
		return false
	}
	data, err := settings.Document(blob)
	return err == nil && settings.HeldIn(data).Unfinished()
}

func (c *Command) told(password string, explicit, disabled, restart bool) {
	bar := strings.Repeat("=", 60)
	lines := []string{bar, "TRAEFIK MANAGER - PASSWORD RESET"}
	if explicit {
		lines = append(lines, "New password set. It is not shown here.")
	} else {
		lines = append(lines, "New temporary password: "+password)
	}
	if disabled {
		lines = append(lines, "Two-factor authentication has been DISABLED.")
	}
	if !explicit {
		lines = append(lines, "You will be required to change it on next login.")
	}
	if restart {
		lines = append(lines, filepath.Base(c.settingsPath())+" was missing, empty or cut off. What was missing has its default value now.", "Restart Traefik Manager if it is running, or this password does not work.")
	}
	io.WriteString(c.Stdout, strings.Join(append(lines, bar), "\n")+"\n")
}

func (c *Command) settingsPath() string {
	dir := strings.TrimSpace(c.env("TM_APP_DIR"))
	if dir == "" {
		dir = "/app"
	}
	return launcher.SettingsPath(dir, c.env)
}

func (c *Command) save(password string, explicit, disableOTP bool) error {
	path := c.settingsPath()
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	logger := launcher.NewLevelLogger(c.Stderr, "WARNING")
	warn, errl := launcher.WarnLogger(logger), launcher.ErrorLogger(logger)
	fileio.LockWarn.Store(warn)
	given := giveBack(path)
	defer given()
	secrets := &auth.Secrets{ConfigDir: filepath.Dir(path), Getenv: c.env, Logger: errl}
	store := &settings.Store{Path: path, KeepOwner: os.Geteuid() == 0, Warn: warn, Env: c.Lookup, Secrets: secrets}
	agents := agentstore.Open(path, secrets, nil, warn)
	if _, err := os.Lstat(agents.Path); errors.Is(err, fs.ErrNotExist) {
		if _, err := agents.Prepare(); err != nil {
			return fmt.Errorf("The agents in %s could not be moved to %s, so the password is unchanged: %w", path, agents.Path, err)
		}
	}
	changes := settings.Changes{
		{Key: "password_hash", Value: hash},
		{Key: "must_change_password", Value: !explicit},
		{Key: "setup_password_reset", Value: !explicit},
	}
	if disableOTP {
		changes = append(changes, settings.Changes{{Key: "otp_secret", Value: ""}, {Key: "otp_enabled", Value: false}}...)
	}
	_, err = store.BumpSessionEpoch(changes)
	if now := c.settingsPath(); err == nil && now != path {
		return fmt.Errorf("Traefik Manager moved its settings to %s in this moment. Run the command again", now)
	}
	var refused *settings.UnreadableError
	if err != nil && !errors.As(err, &refused) {
		return fmt.Errorf("%s could not be written, the password is unchanged: %w", path, err)
	}
	return err
}

func giveBack(path string) func() {
	st, err := os.Stat(path)
	if err != nil {
		st, err = os.Stat(filepath.Dir(path))
	}
	if err != nil || os.Geteuid() != 0 {
		return func() {}
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid == 0 {
		return func() {}
	}
	var fresh []string
	agents := settings.OwnFile(path, "agents")
	for _, p := range []string{path, path + ".lock", agents, agents + ".lock", filepath.Join(filepath.Dir(path), auth.OTPKeyFile)} {
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			fresh = append(fresh, p)
		}
	}
	return func() {
		for _, p := range fresh {
			f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
			if err != nil {
				continue
			}
			if st, err := f.Stat(); err == nil && st.Mode().IsRegular() {
				if now, ok := st.Sys().(*syscall.Stat_t); ok && now.Uid == 0 && now.Nlink == 1 {
					f.Chown(int(owner.Uid), int(owner.Gid))
				}
			}
			f.Close()
		}
	}
}
