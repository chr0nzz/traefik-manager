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
        'issuer': 'https://idp.example.com',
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


def _discovery_handler(seen, issuer_of):
    class Provider(BaseHTTPRequestHandler):
        def log_message(self, *a):
            pass

        def _base(self):
            return f'http://127.0.0.1:{self.server.server_address[1]}'

        def _answer(self):
            length = int(self.headers.get('Content-Length') or 0)
            body = self.rfile.read(length).decode('utf-8', 'replace') if length else ''
            seen.append({'path': self.path, 'headers': dict(self.headers), 'body': body})
            base = self._base()
            if '/.well-known/openid-configuration' in self.path:
                out = {'issuer': issuer_of(base), 'authorization_endpoint': base + '/authorize',
                       'token_endpoint': base + '/token',
                       'token_endpoint_auth_methods_supported': ['client_secret_post']}
            else:
                out = SINK_BODY
            data = json.dumps(out).encode()
            self.send_response(200)
            self.send_header('Content-Type', 'application/json')
            self.send_header('Content-Length', str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        do_GET = do_POST = _answer

    return Provider


@pytest.fixture
def provider_for():
    made = []

    def make(issuer_of=lambda base: base):
        seen = []
        srv = _Server(_discovery_handler(seen, issuer_of))
        srv.url = f'http://127.0.0.1:{srv.port}'
        srv.seen = seen
        made.append(srv)
        return srv

    yield make
    for srv in made:
        srv.close()


def _oidc_settings(provider_url):
    s = settings_mod.load_settings()
    settings_mod.save_settings(
        domains=s['domains'], cert_resolver=s['cert_resolver'],
        traefik_api_url=s['traefik_api_url'], auth_enabled=True,
        password_hash=s['password_hash'], visible_tabs=s['visible_tabs'],
        setup_complete=True, oidc_enabled=True,
        oidc_provider_url=provider_url,
        oidc_client_id='tm-client', oidc_client_secret=SECRET,
    )


def _callback(client):
    with client.session_transaction() as sess:
        sess['oidc_state'] = 'state-value'
        sess['oidc_nonce'] = 'nonce-value'
        sess['oidc_verifier'] = 'verifier-value'
    return client.get('/auth/oidc/callback?code=abc&state=state-value')


@pytest.mark.parametrize('code', CODES)
def test_oidc_discovery_does_not_follow_redirects(code, client, provider_for):
    other = provider_for()
    origin = _Server(_origin_handler(code, other.url))
    try:
        _oidc_settings(f'http://127.0.0.1:{origin.port}')
        login = client.get('/auth/oidc/login')
        resp = _callback(client)
    finally:
        origin.close()
    assert not _leaked(other.seen)
    assert other.seen == [], 'the redirect target must not be contacted'
    assert '/login' in login.headers.get('Location', '')
    assert resp.status_code == 302 and '/login' in resp.headers.get('Location', '')


def test_oidc_discovery_requires_a_matching_issuer(client, provider_for):
    elsewhere = provider_for()
    provider = provider_for(issuer_of=lambda base: elsewhere.url)
    _oidc_settings(provider.url)
    login = client.get('/auth/oidc/login')
    _callback(client)
    assert '/login' in login.headers.get('Location', '')
    assert [r['path'] for r in provider.seen] == ['/.well-known/openid-configuration'] * 2, provider.seen
    assert not _leaked(provider.seen)


@pytest.mark.parametrize('stored, issued', [('', ''), ('/', ''), ('', '/')])
def test_oidc_discovery_accepts_the_issuer_with_or_without_a_trailing_slash(stored, issued, client, provider_for):
    provider = provider_for(issuer_of=lambda base: base + '/realms/x' + issued)
    _oidc_settings(provider.url + '/realms/x' + stored)
    login = client.get('/auth/oidc/login')
    assert login.headers.get('Location', '').startswith(provider.url + '/authorize?')
    _callback(client)
    assert [r['path'] for r in provider.seen][-1] == '/token'
    assert _leaked(provider.seen)


def test_oidc_test_button_reports_an_issuer_mismatch(client, provider_for, monkeypatch):
    import app as app_module
    monkeypatch.setattr(app_module, '_ssrf_ok', lambda url: True)
    from tests.conftest import post_json
    provider = provider_for(issuer_of=lambda base: 'https://other.example.com')
    body = post_json(client, '/api/auth/oidc/test', {'provider_url': provider.url}).get_json()
    assert body['ok'] is False and 'other.example.com' in body['error']


def _git_sink(seen):
    class GitSink(BaseHTTPRequestHandler):
        def log_message(self, *a):
            pass

        def do_GET(self):
            auth = self.headers.get('Authorization') or ''
            seen.append(auth)
            if not auth:
                self.send_response(401)
                self.send_header('WWW-Authenticate', 'Basic realm="x"')
            else:
                self.send_response(404)
            self.send_header('Content-Length', '0')
            self.end_headers()

    return GitSink


@pytest.mark.parametrize('code', (301, 302, 307, 308))
def test_git_network_calls_do_not_follow_redirects(code, tmp_path):
    import base64

    from core import git as git_mod
    seen = []
    sink = _Server(_git_sink(seen))
    origin = _Server(_origin_handler(code, f'http://127.0.0.1:{sink.port}'))
    try:
        out, err, rc = git_mod._git_run(['ls-remote', '--', f'http://127.0.0.1:{origin.port}/repo.git'],
                                        cwd=str(tmp_path), credentials={'username': 'u', 'token': SECRET})
    finally:
        origin.close()
        sink.close()
    sent = [base64.b64decode(a.split()[1]).decode() for a in seen if a.startswith('Basic ')]
    assert not any(SECRET in s for s in sent), 'credentials must not reach the redirect target'
    assert rc != 0
    assert SECRET not in out + err


def _traefik_settings(monkeypatch, base):
    import core.traefik as traefik_mod
    real = settings_mod.load_settings

    def fake():
        out = dict(real())
        out.update({'traefik_api_url': base, 'traefik_api_user': 'u', 'traefik_api_password': SECRET})
        return out

    monkeypatch.setattr(settings_mod, 'load_settings', fake)
    monkeypatch.setattr(traefik_mod.settings_mod, 'load_settings', fake)
    import app as app_module
    monkeypatch.setattr(app_module, 'load_settings', fake)


@pytest.mark.parametrize('code', CODES)
def test_traefik_api_requests_do_not_follow_redirects(code, client, sink, origin_for, monkeypatch, caplog):
    import core.traefik as traefik_mod
    origin = origin_for(code)
    _traefik_settings(monkeypatch, origin.url)
    with caplog.at_level('WARNING', logger='traefik-manager'):
        assert traefik_mod.traefik_api_get('/api/overview') is None
    assert any('redirects are not followed' in r.getMessage() and SECRET not in r.getMessage() for r in caplog.records)
    r = client.get('/api/traefik/ping')
    assert r.status_code == 503
    assert sink.seen == []


def test_traefik_api_requests_still_work(client, sink, monkeypatch):
    import core.traefik as traefik_mod
    _traefik_settings(monkeypatch, sink.url)
    assert traefik_mod.traefik_api_get('/api/overview') == SINK_BODY
    assert client.get('/api/traefik/ping').status_code == 200
    assert len(sink.seen) == 2
