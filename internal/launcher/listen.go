package launcher

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
)

var localPeer net.Addr = &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}

type localPeerListener struct{ net.Listener }

func (l localPeerListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return localPeerConn{c}, nil
}

type localPeerConn struct{ net.Conn }

func (localPeerConn) RemoteAddr() net.Addr { return localPeer }

func listen(network, address string) (net.Listener, error) {
	if network != "unix" {
		return net.Listen(network, address)
	}
	if err := removeSocket(address); err != nil {
		return nil, err
	}
	ln, err := net.Listen(network, address)
	if err != nil {
		return nil, err
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	return localPeerListener{ln}, nil
}

func removeSocket(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode().Type() != fs.ModeSocket {
		return fmt.Errorf("%s is there already and is not a socket, so it stays. Choose another path or move it away", path)
	}
	return os.Remove(path)
}
