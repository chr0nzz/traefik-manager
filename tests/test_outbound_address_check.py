import http.server
import socket
import threading

import pytest
import requests

from core import http_ua, net_guard
from core import reachability as reach

HDR = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}
HOST = 'rebind.example.test'


class _Hit(http.server.BaseHTTPRequestHandler):
    def _answer(self):
        self.server.hits.append(self.path)
        body = b'{"issuer": "http://rebind.example.test", "Version": "3.8.3"}'
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        if self.command != 'HEAD':
            self.wfile.write(body)

    do_GET = do_HEAD = do_POST = _answer

    def log_message(self, *args):
        pass


class _V6Server(http.server.ThreadingHTTPServer):
    address_family = socket.AF_INET6


@pytest.fixture
def loopback6():
    try:
        server = _V6Server(('::1', 0), _Hit)
    except OSError:
        pytest.skip('no IPv6 loopback')
    server.hits = []
    threading.Thread(target=server.serve_forever, daemon=True).start()
    yield server
    server.shutdown()
    server.server_close()


@pytest.fixture
def rebinding(monkeypatch, loopback6):
    real = socket.getaddrinfo
    port = loopback6.server_address[1]
    def fake(host, p, *args, **kwargs):
        if host != HOST:
            return real(host, p, *args, **kwargs)
        if p is None:
            return [(socket.AF_INET, socket.SOCK_STREAM, 6, '', ('203.0.113.5', 0))]
        return [(socket.AF_INET6, socket.SOCK_STREAM, 6, '', ('::1', port, 0, 0))]

    monkeypatch.setattr(socket, 'getaddrinfo', fake)
    return f'http://{HOST}:{port}'


def test_the_guard_refuses_a_changed_answer(rebinding, loopback6):
    assert reach.ssrf_ok(rebinding)
    with pytest.raises(requests.exceptions.ConnectionError, match='not allowed'):
        http_ua.guarded_get(rebinding + '/x', timeout=3)
    assert loopback6.hits == []


def test_unguarded_calls_still_reach_loopback(loopback6):
    port = loopback6.server_address[1]
    assert http_ua.get(f'http://[::1]:{port}/plain', timeout=3).status_code == 200
    assert loopback6.hits == ['/plain']


def test_safe_get_refuses_a_changed_answer(rebinding, loopback6):
    with pytest.raises(requests.exceptions.ConnectionError, match='not allowed'):
        reach.safe_get(rebinding + '/x', timeout=3)
    assert loopback6.hits == []


def test_the_probe_refuses_a_changed_answer(rebinding, loopback6):
    assert reach.ssrf_ok(rebinding)
    result = reach.probe(rebinding + '/')
    assert result['ok'] is False
    assert loopback6.hits == []


def test_oidc_test_refuses_a_changed_answer(client, rebinding, loopback6):
    r = client.post('/api/auth/oidc/test', json={'provider_url': rebinding}, headers=HDR)
    assert r.get_json()['ok'] is False
    assert loopback6.hits == []


def test_route_ping_refuses_a_changed_answer(client, rebinding, loopback6):
    r = client.get('/api/ping', query_string={'url': rebinding + '/'}, headers=HDR)
    assert r.get_json()['ok'] is False
    assert loopback6.hits == []


def test_connection_test_refuses_a_changed_answer(client, rebinding, loopback6):
    r = client.post('/api/settings/test-connection', json={'url': rebinding}, headers=HDR)
    assert r.get_json()['ok'] is False
    assert loopback6.hits == []


def test_webhook_test_refuses_a_changed_answer(client, rebinding, loopback6):
    r = client.post('/api/settings/webhook-test', json={'url': rebinding + '/hook', 'webhook_type': 'generic'},
                    headers=HDR)
    assert r.get_json()['ok'] is False
    assert loopback6.hits == []


def test_the_guard_ends_with_its_block(rebinding, loopback6):
    with net_guard.guarded():
        assert net_guard.active()
    assert not net_guard.active()


@pytest.mark.parametrize('value', ['169.254.1.1', '::1', '0.0.0.0', '224.0.0.1', 'fe80::1%eth0', 'not-an-ip', ''])
def test_blocked_addresses(value):
    assert net_guard.blocked_ip(value)


@pytest.mark.parametrize('value', ['127.0.0.1', '10.0.0.1', '203.0.113.5', '2001:db8::1'])
def test_allowed_addresses(value):
    assert not net_guard.blocked_ip(value)


@pytest.fixture
def setup_open():
    from core import settings as settings_mod
    settings_mod.update_settings(setup_complete=False)
    yield
    settings_mod.update_settings(setup_complete=True)


def test_setup_connection_test_refuses_a_changed_answer(client, setup_open, rebinding, loopback6):
    r = client.post('/api/setup/test-connection', json={'url': rebinding}, headers=HDR)
    assert r.get_json()['ok'] is False
    assert loopback6.hits == []


def test_setup_crowdsec_test_refuses_a_changed_answer(client, setup_open, rebinding, loopback6):
    r = client.post('/setup/test-crowdsec', json={'url': rebinding, 'key': 'k'}, headers=HDR)
    assert r.get_json()['ok'] is False
    assert loopback6.hits == []


class _Sock:
    def __init__(self, peer):
        self.peer = peer
        self.closed = False

    def getpeername(self):
        return (self.peer, 1)

    def close(self):
        self.closed = True


class _Conn:
    host = 'proxy.example.test'

    def __init__(self, proxy):
        self.proxy = proxy


def test_proxy_connections_are_not_checked():
    sock = _Sock('::1')
    assert net_guard._check(_Conn(proxy='http://[::1]:3128'), sock) is sock
    assert not sock.closed


def test_direct_connections_to_blocked_peers_are_closed():
    sock = _Sock('169.254.169.254')
    with pytest.raises(net_guard.BlockedAddress):
        net_guard._check(_Conn(proxy=None), sock)
    assert sock.closed
