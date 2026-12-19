import hashlib
import http.server
import threading

import pytest

import core.agents_store as store
from core import agents_http
from core import settings as settings_mod
from tests.conftest import post_json, tm

KEY = 'tm-proxy-scope-key'
HEADERS = {'X-Api-Key': KEY}

KEY_PATHS = [
    'keys', 'keys/', 'keys/abc', '/keys', '//keys', './keys', 'x/../keys', 'x/y/../../keys', 'keys/./abc',
    '../api/keys', '..//api//keys', '%6beys', 'k%65ys', '%256beys', '%25256beys', '%2fkeys', 'x%2f..%2fkeys',
    'x/%2e%2e/keys', 'x/%252e%252e/keys', '%2e%2fkeys', 'keys%2fabc', 'keys%252fabc', 'keys%3fx=1', 'keys%253fx',
    'keys%23x', 'Keys', 'KEYS/abc', 'keys;a=b', 'x%5c..%5ckeys', 'keys%20', 'keys%09', 'keys%00', 'ke%0ays',
    'keys/../keys', 'keys//..;%20', '../api/keys//..;%20', 'keys%2f..%5capi', 'keys%2f%2f%5c%2e%2e//', 'keys/..;/configs', '../../api/keys', 'static/../keys?x=1', '%2e%2e/api/keys',
]
OTHER_PATHS = ['traefik/routers', 'configs', 'static/status', 'restore/keys.yml.20260101_000000.bak',
               'routes/keys/raw', 'traefik/router/http/keys', 'monkeys', 'backup/git/commit/abc/diff',
               'traefik/router/http/my%2Froute%40file', 'routes/100%25/raw']


class _Agent(http.server.BaseHTTPRequestHandler):
    def _handle(self):
        self.server.hits.append(self.path)
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', '2')
        self.end_headers()
        self.wfile.write(b'{}')

    do_GET = do_POST = do_PUT = do_DELETE = do_PATCH = _handle

    def log_message(self, *args):
        pass


@pytest.fixture(params=['', '/prefix', '/api'])
def agent(request):
    server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), _Agent)
    server.hits = []
    threading.Thread(target=server.serve_forever, daemon=True).start()
    store.save_agents_file([{'id': 'a1', 'name': 'alpha', 'api_key': 'k',
                             'url': f'http://127.0.0.1:{server.server_port}{request.param}'}])
    settings_mod.update_settings(
        api_keys=[{'name': 't', 'preview': 't', 'hash': 'sha256:' + hashlib.sha256(KEY.encode()).hexdigest()}])
    yield server
    settings_mod.update_settings(api_keys=[])
    store.save_agents_file([])
    server.shutdown()
    server.server_close()


@pytest.mark.parametrize('path', KEY_PATHS)
def test_a_key_never_reaches_the_agent_keys(agent, anon_client, path):
    for method in ('get', 'post', 'delete'):
        r = getattr(anon_client, method)(f'/api/agents/proxy/a1/{path}', headers=HEADERS)
        if not agent.hits:
            assert r.status_code in (400, 403, 404, 308)
    assert agent.hits == [], f'{path} was sent as {agent.hits}'


@pytest.mark.parametrize('path', OTHER_PATHS)
def test_a_key_still_reaches_everything_else(agent, anon_client, path):
    assert anon_client.get(f'/api/agents/proxy/a1/{path}', headers=HEADERS).status_code == 200
    assert len(agent.hits) == 1


def test_a_key_next_to_a_session_is_refused(agent, client):
    assert client.get('/api/agents/proxy/a1/keys', headers=HEADERS).status_code == 403
    assert agent.hits == []


@pytest.mark.parametrize('method', ['get', 'post'])
def test_a_session_keeps_agent_keys(agent, client, method, confirm_password):
    r = getattr(client, method)('/api/agents/proxy/a1/keys', json=confirm_password, headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 200 and agent.hits[0].endswith('/api/keys')


def test_a_session_deletes_an_agent_key(agent, client):
    r = client.delete('/api/agents/proxy/a1/keys/abc', headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 200 and agent.hits[0].endswith('/api/keys/abc')


def test_without_sign_in_agent_keys_still_work(agent, client):
    settings_mod.update_settings(auth_enabled=False)
    try:
        assert client.get('/api/agents/proxy/a1/keys').status_code == 200
    finally:
        settings_mod.update_settings(auth_enabled=True)


def test_the_refusal_explains_itself(agent, anon_client):
    r = anon_client.get('/api/agents/proxy/a1/keys', headers=HEADERS)
    assert r.status_code == 403 and 'agent keys' in r.get_json()['error']


def test_the_path_judged_is_the_one_sent():
    assert agents_http.targets_agent_keys({'url': 'http://a:8090/api/keys?x='}, '/api/configs') is True
    assert agents_http.targets_agent_keys({'url': 'http://a:8090/?x='}, '/api/keys') is False
    assert agents_http.targets_agent_keys({'url': 'http://a:8090/api'}, '/keys') is True


def test_endless_encoding_is_refused():
    path = '/api/' + '%' + '25' * 30 + '41'
    assert agents_http.targets_agent_keys({'url': 'http://a:8090'}, path) is True


def test_settings_leave_out_key_hashes_and_the_password_fingerprint(agent, client, monkeypatch):
    settings_mod.update_settings(admin_password_fp='fp')
    real = tm.load_settings
    monkeypatch.setattr(tm, 'load_settings', lambda: {**real(), 'api_key_hash': 'sha256:old'})
    body = client.get('/api/settings').get_json()
    settings_mod.update_settings(admin_password_fp='')
    for field in ('api_keys', 'api_key_hash', 'admin_password_fp'):
        assert field not in body
    assert body['domains'] and body['api_key_enabled'] is True
    assert settings_mod.load_settings()['api_keys']


def test_saving_settings_answers_without_them_and_keeps_them(agent, client):
    settings_mod.update_settings(admin_password_fp='fp')
    r = post_json(client, '/api/settings', {'domains': ['example.com'], 'traefik_api_url': 'http://traefik:8080'})
    saved = settings_mod.load_settings()
    settings_mod.update_settings(admin_password_fp='')
    assert r.status_code == 200, r.get_data(as_text=True)
    for field in ('api_keys', 'api_key_hash', 'admin_password_fp'):
        assert field not in r.get_json()['settings']
    assert saved['api_keys'] and saved['admin_password_fp'] == 'fp'
