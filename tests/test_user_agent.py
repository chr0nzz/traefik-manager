import json
import pathlib
import re
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import pytest

from core import env, http_ua

ROOT = pathlib.Path(__file__).resolve().parent.parent
TM_UA = f'traefik-manager/{env.APP_VERSION}'
HEALTH_UA = f'traefik-manager/{env.APP_VERSION} (health check)'


class _Recorder(BaseHTTPRequestHandler):
    seen = None

    def _answer(self, body=True):
        length = int(self.headers.get('Content-Length') or 0)
        if length:
            self.rfile.read(length)
        self.seen.append((self.command, self.path, self.headers.get('User-Agent')))
        if self.path.startswith('/redirect'):
            self.send_response(302)
            self.send_header('Location', '/landing')
            self.send_header('Content-Length', '0')
            self.end_headers()
            return
        payload = json.dumps({'tag_name': 'v9.9.9', 'html_url': 'https://x', 'body': ''}).encode()
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(payload)))
        self.end_headers()
        if body:
            self.wfile.write(payload)

    def do_GET(self):
        self._answer()

    def do_POST(self):
        self._answer()

    def do_DELETE(self):
        self._answer()

    def do_HEAD(self):
        self._answer(body=False)

    def log_message(self, *args):
        pass


@pytest.fixture
def server():
    seen = []
    handler = type('Handler', (_Recorder,), {'seen': seen})
    srv = ThreadingHTTPServer(('127.0.0.1', 0), handler)
    thread = threading.Thread(target=srv.serve_forever, daemon=True)
    thread.start()
    srv.seen = seen
    srv.base = f'http://127.0.0.1:{srv.server_address[1]}'
    yield srv
    srv.shutdown()
    srv.server_close()


def _agents(seen, path):
    return [ua for _m, p, ua in seen if p.startswith(path)]


def test_constants_are_fixed_strings():
    assert http_ua.USER_AGENT == TM_UA
    assert http_ua.HEALTH_CHECK_USER_AGENT == HEALTH_UA
    assert http_ua.HEALTH_CHECK_USER_AGENT.startswith('traefik-manager/')


def test_every_helper_sends_the_tm_user_agent(server):
    http_ua.get(server.base + '/g', timeout=3)
    http_ua.post(server.base + '/p', json={}, timeout=3)
    http_ua.head(server.base + '/h', timeout=3)
    http_ua.request('DELETE', server.base + '/d', timeout=3)
    assert _agents(server.seen, '/g') == [TM_UA]
    assert _agents(server.seen, '/p') == [TM_UA]
    assert _agents(server.seen, '/h') == [TM_UA]
    assert _agents(server.seen, '/d') == [TM_UA]


def test_health_helpers_add_the_health_check_suffix(server):
    http_ua.health_get(server.base + '/hg', timeout=3)
    http_ua.health_head(server.base + '/hh', timeout=3)
    assert _agents(server.seen, '/hg') == [HEALTH_UA]
    assert _agents(server.seen, '/hh') == [HEALTH_UA]


def test_a_user_agent_set_by_the_caller_wins_and_headers_are_not_mutated(server):
    headers = {'user-agent': 'provider-required/1', 'X-Api-Key': 'k'}
    http_ua.get(server.base + '/own', headers=headers, timeout=3)
    assert _agents(server.seen, '/own') == ['provider-required/1']
    assert headers == {'user-agent': 'provider-required/1', 'X-Api-Key': 'k'}
    shared = {'X-Api-Key': 'k'}
    http_ua.get(server.base + '/shared', headers=shared, timeout=3)
    assert shared == {'X-Api-Key': 'k'}


def test_redirect_defaults_are_unchanged(server):
    head = http_ua.head(server.base + '/redirect-h', timeout=3)
    assert head.status_code == 302
    pinned = http_ua.get(server.base + '/redirect-g', timeout=3, allow_redirects=False)
    assert pinned.status_code == 302
    assert not any(p == '/landing' for _m, p, _ua in server.seen)
    followed = http_ua.get(server.base + '/redirect-f', timeout=3)
    assert followed.status_code == 200
    assert _agents(server.seen, '/landing') == [TM_UA]


def test_route_ping_probe_uses_the_health_check_agent(server, client):
    r = client.get(f'/api/ping?url={server.base}/route&fallback={server.base}/backend')
    assert r.get_json().get('ok') is True
    assert _agents(server.seen, '/route')
    assert set(_agents(server.seen, '/route')) == {HEALTH_UA}


def test_server_pool_probe_uses_the_health_check_agent(server, client):
    client.get(f'/api/ping?url={server.base}/route&servers={server.base}/s1&servers={server.base}/s2')
    seen = _agents(server.seen, '/s1') + _agents(server.seen, '/s2')
    assert seen and set(seen) == {HEALTH_UA}


def test_reachability_defaults_use_the_health_check_agent(server):
    from core import reachability
    reachability.probe(server.base + '/default-probe')
    assert set(_agents(server.seen, '/default-probe')) == {HEALTH_UA}


def test_update_check_sends_the_tm_agent(server, monkeypatch):
    from core import updates
    monkeypatch.setattr(updates, 'GITHUB_LATEST', server.base + '/releases/{repo}')
    monkeypatch.setattr(updates, '_release_cache', {})
    updates.release_info('owner/repo')
    assert _agents(server.seen, '/releases/') == [TM_UA]


def test_crowdsec_lapi_call_sends_the_tm_agent(server):
    from core import crowdsec
    crowdsec._cs_request_strict('GET', '/v1/decisions', lapi=server.base, key='bouncer')
    assert _agents(server.seen, '/v1/decisions') == [TM_UA]


def test_notification_webhook_sends_the_tm_agent(server):
    from core import notifications
    notifications._send_webhook(server.base + '/ntfy', 'ntfy', 'info', 'hello', 'now')
    notifications._send_webhook(server.base + '/generic', 'generic', 'info', 'hello', 'now')
    assert _agents(server.seen, '/ntfy') == [TM_UA]
    assert _agents(server.seen, '/generic') == [TM_UA]


def test_notify_provider_sends_the_tm_agent(server):
    from core import notify_providers
    ok, err = notify_providers.send({'kind': 'ntfy', 'url': server.base + '/provider'}, 'info', 'T', 'hello', 'now')
    assert ok, err
    assert _agents(server.seen, '/provider') == [TM_UA]


def test_traefik_api_call_sends_the_tm_agent(server, monkeypatch):
    from core import config, settings as settings_mod, traefik
    monkeypatch.setattr(settings_mod, 'load_settings', lambda: {'traefik_api_url': server.base})
    monkeypatch.setattr(config, 'safe_api_url', lambda url: True)
    traefik._traefik_request('/api/overview')
    assert _agents(server.seen, '/api/overview') == [TM_UA]


def test_agent_calls_send_the_tm_agent(server):
    from core import agents_http, monitor
    agents_http._agent_request({'url': server.base, 'api_key': 'k'}, 'GET', '/api/configs')
    monitor._agent_up({'url': server.base, 'name': 'a'})
    assert _agents(server.seen, '/api/configs') == [TM_UA]
    assert _agents(server.seen, '/health') == [TM_UA]


def test_agent_redirects_are_still_refused(server):
    from core import agents_http
    with pytest.raises(agents_http.AgentRedirect):
        agents_http._agent_request({'url': server.base, 'api_key': 'k'}, 'GET', '/redirect')
    assert not any(p == '/landing' for _m, p, _ua in server.seen)


_BARE = re.compile(r'\brequests\s*\.\s*(get|post|put|patch|delete|head|options|request|Session|session)\b'
                   r'|\burlopen\b|\burllib\.request\b|\bhttp\.client\.HTTPS?Connection\b'
                   r'|\bhttpx\b|\baiohttp\b'
                   r'|\bfrom\s+requests\s+import\b|\bimport\s+requests\s+as\b|\bgetattr\(\s*requests\b')


def test_no_outbound_call_bypasses_the_user_agent_helper():
    sources = [ROOT / 'app.py'] + sorted((ROOT / 'core').rglob('*.py'))
    found = []
    for path in sources:
        if path.name == 'http_ua.py':
            continue
        for n, line in enumerate(path.read_text().splitlines(), 1):
            if _BARE.search(line):
                found.append(f'{path.relative_to(ROOT)}:{n}: {line.strip()}')
    assert not found, 'use core.http_ua for outbound HTTP:\n' + '\n'.join(found)
