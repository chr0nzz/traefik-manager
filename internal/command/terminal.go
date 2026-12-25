package command

import (
	"errors"
	"io"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

var (
	errAborted    = errors.New("aborted")
	errNoTerminal = errors.New("--prompt needs a terminal. Run it with 'docker exec -it', or send the password with --stdin")
)

func openTerminal() (*os.File, func(), error) {
	if tty, err := os.OpenFile("/dev/tty", os.O_RDWR|syscall.O_NOCTTY, 0); err == nil {
		return tty, func() { tty.Close() }, nil
	}
	if _, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TCGETS); err != nil {
		return nil, nil, errNoTerminal
	}
	return os.Stdin, func() {}, nil
}

func askTerminal(prompt string) (string, error) {
	tty, done, err := openTerminal()
	if err != nil {
		return "", err
	}
	defer done()
	fd := int(tty.Fd())
	before, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return "", errNoTerminal
	}
	hidden := *before
	hidden.Lflag &^= unix.ECHO
	hidden.Lflag |= unix.ICANON | unix.ISIG
	hidden.Iflag |= unix.ICRNL
	restore := func() { unix.IoctlSetTermios(fd, unix.TCSETSF, before) }
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(stop)
	if err := unix.IoctlSetTermios(fd, unix.TCSETSF, &hidden); err != nil {
		return "", errNoTerminal
	}
	defer restore()
	out := io.Writer(tty)
	if tty == os.Stdin {
		out = os.Stderr
	}
	io.WriteString(out, prompt)
	type answer struct {
		text string
		err  error
	}
	read := make(chan answer, 1)
	go func() {
		text, err := typedLine(tty)
		read <- answer{text, err}
	}()
	select {
	case <-stop:
		io.WriteString(out, "\n")
		return "", errAborted
	case a := <-read:
		io.WriteString(out, "\n")
		return a.text, a.err
	}
}

func typedLine(in io.Reader) (string, error) {
	var line []byte
	one := make([]byte, 1)
	for {
		n, err := in.Read(one)
		if n == 1 {
			if one[0] == '\n' {
				return string(line), nil
			}
			if line = append(line, one[0]); len(line) > maxLine {
				return "", errors.New(tooLong)
			}
			continue
		}
		if err != nil {
			return "", errAborted
		}
	}
}
