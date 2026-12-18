import http.server
import threading

import pytest

from core import notifications, notify_providers


class _Handler(http.server.BaseHTTPRequestHandler):
    def _handle(self):
        length = int(self.headers.get('Content-Length') or 0)
        self.rfile.read(length)
        self.server.hits.append((self.command, self.path, self.headers.get('Authorization')))
        if self.server.location:
            self.send_response(307)
            self.send_header('Location', self.server.location)
            self.send_header('Content-Length', '0')
            self.end_headers()
            return
        self.send_response(200)
        self.send_header('Content-Length', '0')
        self.end_headers()

    do_GET = do_POST = _handle

    def log_message(self, *args):
        pass


def _serve(location=''):
    server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), _Handler)
    server.hits = []
    server.location = location
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server


@pytest.fixture
def servers():
    target = _serve()
    redirector = _serve(f'http://127.0.0.1:{target.server_port}/stolen')
    yield redirector, target
    for s in (redirector, target):
        s.shutdown()
        s.server_close()


@pytest.mark.parametrize('kind', ['discord', 'slack', 'ntfy', 'generic', 'unifiedpush', 'gotify'])
def test_channels_do_not_follow_redirects(servers, kind):
    redirector, target = servers
    channel = {'kind': kind, 'url': f'http://127.0.0.1:{redirector.server_port}/hook',
               'username': 'user', 'password': 'channel-password-1', 'token': 'channel-token-12345'}
    ok, err = notify_providers.send(channel, 'info', 'Test', 'hello', '2026-01-01T00:00:00')
    assert ok is False and '307' in err
    assert len(redirector.hits) == 1
    assert target.hits == []


@pytest.mark.parametrize('wtype', ['discord', 'slack', 'ntfy', 'generic'])
def test_the_webhook_test_does_not_follow_redirects(servers, wtype):
    redirector, target = servers
    notifications._send_webhook(f'http://127.0.0.1:{redirector.server_port}/hook', wtype, 'info', 'hello',
                                '2026-01-01T00:00:00', 'user', 'channel-password-1')
    assert len(redirector.hits) == 1
    assert target.hits == []


def test_a_direct_answer_still_works(servers):
    _, target = servers
    channel = {'kind': 'generic', 'url': f'http://127.0.0.1:{target.server_port}/hook'}
    assert notify_providers.send(channel, 'info', 'Test', 'hello', '2026-01-01T00:00:00') == (True, '')
