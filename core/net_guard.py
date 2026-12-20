import contextvars
import ipaddress
from contextlib import contextmanager

from urllib3.connection import HTTPConnection

_GUARD = contextvars.ContextVar('tm_outbound_guard', default=False)


class BlockedAddress(ConnectionError):
    pass


def blocked_ip(value) -> bool:
    try:
        ip = ipaddress.ip_address(str(value).split('%')[0])
    except ValueError:
        return True
    return bool(ip.is_link_local or ip.is_multicast or ip.is_reserved or ip.is_unspecified)


def _check(conn, sock):
    if getattr(conn, 'proxy', None) is not None:
        return sock
    try:
        peer = sock.getpeername()[0]
    except OSError:
        peer = ''
    if blocked_ip(peer):
        sock.close()
        raise BlockedAddress(f'{conn.host} resolved to an address that is not allowed')
    return sock


def _install():
    original = HTTPConnection._new_conn
    if getattr(original, '_tm_guard', False):
        return

    def _new_conn(self):
        sock = original(self)
        if _GUARD.get():
            return _check(self, sock)
        return sock

    _new_conn._tm_guard = True
    HTTPConnection._new_conn = _new_conn


_install()


def active() -> bool:
    return _GUARD.get()


@contextmanager
def guarded():
    token = _GUARD.set(True)
    try:
        yield
    finally:
        _GUARD.reset(token)
