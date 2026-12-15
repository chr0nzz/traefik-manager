import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import pytest

import core.crowdsec as crowd
import core.notify_providers as notify
import core.settings as settings_mod

SECRET = 'outbound-secret-value-1234'
CODES = (301, 302, 303, 307, 308)
SINK_BODY = {'token': 't', 'expire': '2099-01-01T00:00:00Z', 'id_token': '', 'access_token': 'x'}


class _Server:
    def __init__(self, handler):
        self.httpd = ThreadingHTTPServer(('127.0.0.1', 0), handler)
        self.port = self.httpd.server_address[1]
        self.thread = threading.Thread(target=self.httpd.serve_forever, daemon=True)
        self.thread.start()

    def close(self):
        self.httpd.shutdown()
        self.httpd.server_close()


def _sink_handler(seen):
    class Sink(BaseHTTPRequestHandler):
        def log_message(self, *a):
            pass

        def _answer(self):
            length = int(self.headers.get('Content-Length') or 0)
            body = self.rfile.read(length).decode('utf-8', 'replace') if length else ''
            seen.append({'path': self.path, 'headers': dict(self.headers), 'body': body})
            out = json.dumps(SINK_BODY).encode()
            self.send_response(200)
            self.send_header('Content-Type', 'application/json')
            self.send_header('Content-Length', str(len(out)))
            self.end_headers()
            self.wfile.write(out)

        do_GET = do_POST = do_PUT = do_DELETE = _answer

    return Sink


def _origin_handler(code, target):
    class Origin(BaseHTTPRequestHandler):
        def log_message(self, *a):
            pass

        def _answer(self):
            length = int(self.headers.get('Content-Length') or 0)
            if length:
                self.rfile.read(length)
            self.send_response(code)
            self.send_header('Location', target + self.path)
            self.send_header('Content-Length', '0')
            self.end_headers()

        do_GET = do_POST = do_PUT = do_DELETE = _answer

    return Origin


@pytest.fixture
def sink():
    seen = []
    srv = _Server(_sink_handler(seen))
    srv.url = f'http://127.0.0.1:{srv.port}'
    srv.seen = seen
    yield srv
    srv.close()


@pytest.fixture
def origin_for(sink):
    made = []

    def make(code):
        srv = _Server(_origin_handler(code, f'http://localhost:{sink.port}'))
        srv.url = f'http://127.0.0.1:{srv.port}'
        made.append(srv)
        return srv

    yield make
    for srv in made:
        srv.close()


def _leaked(seen):
    return [r for r in seen if SECRET in json.dumps(r)]


def _channel(kind, monkeypatch, base):
    if kind == 'gotify':
        return {'kind': 'gotify', 'url': base, 'token': SECRET}
    if kind == 'pushbullet':
        monkeypatch.setattr(notify, 'PUSHBULLET_URL', base + '/v2/pushes')
        return {'kind': 'pushbullet', 'token': SECRET}
    monkeypatch.setattr(notify, 'PUSHOVER_URL', base + '/1/messages.json')
    return {'kind': 'pushover', 'token': SECRET, 'token2': 'user-key'}


@pytest.mark.parametrize('code', CODES)
@pytest.mark.parametrize('kind', ['gotify', 'pushbullet', 'pushover'])
def test_notification_requests_do_not_follow_redirects(kind, code, sink, origin_for, monkeypatch):
    origin = origin_for(code)
    ok, err = notify.send(_channel(kind, monkeypatch, origin.url), 'info', 'T', 'hello', 'now')
    assert sink.seen == [], 'the redirect target must not be contacted'
    assert not ok
    assert f'HTTP {code}' in err
    assert SECRET not in err


@pytest.mark.parametrize('kind', ['gotify', 'pushbullet', 'pushover'])
def test_notification_requests_still_send(kind, sink, monkeypatch):
    ok, err = notify.send(_channel(kind, monkeypatch, sink.url), 'info', 'T', 'hello', 'now')
    assert ok, err
    assert len(sink.seen) == 1 and _leaked(sink.seen)


def test_telegram_request_does_not_follow_redirects(monkeypatch):
    seen = {}

    class _R:
        status_code = 200
        text = ''

    def _post(url, **kw):
        seen.update(kw)
        return _R()

    monkeypatch.setattr(notify.requests, 'post', _post)
    ok, _ = notify.send({'kind': 'telegram', 'token': SECRET, 'token2': '1'}, 'info', 'T', 'hi', 'now')
    assert ok
    assert seen.get('allow_redirects') is False


def _crowdsec(monkeypatch, lapi, machine=False):
    monkeypatch.setattr(crowd, '_cs_lapi_url', lambda: lapi)
    monkeypatch.setattr(crowd, '_cs_api_key', lambda: '' if machine else SECRET)
    monkeypatch.setattr(crowd, '_cs_machine_id', lambda: 'machine' if machine else '')
    monkeypatch.setattr(crowd, '_cs_machine_password', lambda: SECRET if machine else '')
    monkeypatch.setattr(crowd, '_cs_has_cert', lambda: False)
    monkeypatch.setattr(crowd, '_cs_tls_kwargs', lambda: {})
    monkeypatch.setattr(crowd, 'cs_timeout', lambda: 3)
    crowd.cs_jwt_reset()


@pytest.mark.parametrize('code', CODES)
def test_crowdsec_key_requests_do_not_follow_redirects(code, sink, origin_for, monkeypatch):
    _crowdsec(monkeypatch, origin_for(code).url)
    with pytest.raises(crowd.CrowdSecUnavailable) as exc:
        crowd._cs_request_strict('GET', '/v1/decisions')
    assert SECRET not in str(exc.value)
    with pytest.raises(crowd.CrowdSecUnavailable) as exc:
        crowd._cs_alert_fetch('/v1/alerts')
    assert SECRET not in str(exc.value)
    assert sink.seen == [], 'the redirect target must not be contacted'


@pytest.mark.parametrize('code', CODES)
def test_crowdsec_machine_requests_do_not_follow_redirects(code, sink, origin_for, monkeypatch):
    _crowdsec(monkeypatch, origin_for(code).url, machine=True)
    assert crowd._cs_jwt() == ''
    monkeypatch.setattr(crowd, '_cs_jwt', lambda lapi=None: SECRET)
    assert crowd._cs_machine_request('GET', '/v1/alerts') is None
    assert sink.seen == [], 'the redirect target must not be contacted'
    crowd.cs_jwt_reset()


def test_crowdsec_requests_still_work(sink, monkeypatch):
    _crowdsec(monkeypatch, sink.url)
    assert crowd._cs_request_strict('GET', '/v1/decisions') == SINK_BODY
    _crowdsec(monkeypatch, sink.url, machine=True)
    assert crowd._cs_jwt() == 't'
    assert crowd._cs_machine_request('GET', '/v1/alerts') == SINK_BODY
    assert [r['path'] for r in _leaked(sink.seen)] == ['/v1/decisions', '/v1/watchers/login']
    crowd.cs_jwt_reset()


def _start_oidc(client, monkeypatch, token_endpoint, methods):
    s = settings_mod.load_settings()
    settings_mod.save_settings(
        domains=s['domains'], cert_resolver=s['cert_resolver'],
        traefik_api_url=s['traefik_api_url'], auth_enabled=True,
        password_hash=s['password_hash'], visible_tabs=s['visible_tabs'],
        setup_complete=True, oidc_enabled=True,
        oidc_provider_url='https://idp.example.com',
        oidc_client_id='tm-client', oidc_client_secret=SECRET,
    )
    cfg = {
        'authorization_endpoint': 'https://idp.example.com/authorize',
        'token_endpoint': token_endpoint,
        'token_endpoint_auth_methods_supported': methods,
    }

    class _Disc:
        status_code = 200

        def json(self):
            return cfg

        def raise_for_status(self):
            pass

    monkeypatch.setattr('app.requests.get', lambda *a, **k: _Disc())
    client.get('/auth/oidc/login')
    with client.session_transaction() as sess:
        return sess['oidc_state']


@pytest.mark.parametrize('code', CODES)
@pytest.mark.parametrize('methods', [['client_secret_post'], ['client_secret_basic']])
def test_oidc_token_request_does_not_follow_redirects(code, methods, client, sink, origin_for, monkeypatch):
    state = _start_oidc(client, monkeypatch, origin_for(code).url + '/token', methods)
    resp = client.get(f'/auth/oidc/callback?code=abc&state={state}')
    assert resp.status_code == 302
    assert sink.seen == [], 'the redirect target must not be contacted'
