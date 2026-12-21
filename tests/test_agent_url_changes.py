import hashlib
import http.server
import json
import logging
import os
import shutil
import subprocess
import threading

import pytest

import core.agents_store as store
from core import agents_http, monitor
from core import settings as settings_mod
from tests.conftest import tm

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
KEY = 'tm-agent-url-key'
OLD = 'http://a1:8090'
NEW = 'https://elsewhere.example.com'


@pytest.fixture(autouse=True)
def agent():
    store.save_agents_file([{'id': 'a1', 'name': 'alpha', 'url': OLD, 'api_key': 'right-key',
                             'crowdsec_api_key': 'cs', 'git_backup_token': 'tok'}])
    yield
    store.save_agents_file([])


@pytest.fixture
def keyed():
    settings_mod.update_settings(
        api_keys=[{'name': 't', 'preview': 't', 'hash': 'sha256:' + hashlib.sha256(KEY.encode()).hexdigest()}])
    yield tm.app.test_client()
    settings_mod.update_settings(api_keys=[])


def _stored():
    return store.load_agents()[0]


@pytest.fixture(params=['session', 'api-key'])
def put(request, client, keyed):
    def send(payload, agent_id='a1'):
        if request.param == 'session':
            return client.put(f'/api/agents/{agent_id}', json=payload, headers={'X-CSRF-Token': 'testtoken'})
        return keyed.put(f'/api/agents/{agent_id}', json=payload, headers={'X-Api-Key': KEY})
    return send


@pytest.mark.parametrize('extra,code', [
    ({}, 'agent_key_required'),
    ({'current_api_key': ''}, 'agent_key_required'),
    ({'current_api_key': None}, 'agent_key_required'),
    ({'current_api_key': 'wrong'}, 'agent_key_invalid'),
    ({'current_api_key': '***'}, 'agent_key_invalid'),
    ({'current_api_key': 'clé'}, 'agent_key_invalid'),
    ({'current_api_key': ['right-key']}, 'agent_key_invalid'),
    ({'current_api_key': '\ud800'}, 'agent_key_invalid'),
])
def test_a_new_url_without_the_right_key_saves_nothing(put, extra, code):
    before = _stored()
    r = put({'url': NEW, 'name': 'renamed', **extra})
    body = r.get_json()
    assert r.status_code == 403 and body['ok'] is False and body['code'] == code and body['error']
    assert _stored() == before


def test_a_new_url_with_the_current_key_is_saved(put, caplog):
    with caplog.at_level(logging.DEBUG):
        r = put({'url': NEW + '/', 'current_api_key': ' right-key '})
    assert r.status_code == 200 and _stored()['url'] == NEW
    assert 'right-key' not in r.get_data(as_text=True) and 'right-key' not in caplog.text
    with open(tm.AGENTS_PATH) as fh:
        assert 'current_api_key' not in fh.read()


@pytest.mark.parametrize('same', [OLD, OLD + '/', OLD + '///', f'  {OLD}/ '])
def test_the_same_url_needs_nothing(put, same):
    assert put({'url': same, 'name': 'renamed'}).status_code == 200
    assert _stored()['name'] == 'renamed' and _stored()['url'] == OLD


def test_the_same_url_ignores_a_wrong_key(put):
    assert put({'url': OLD, 'current_api_key': 'wrong'}).status_code == 200


def test_other_fields_need_nothing(put):
    payload = {'name': 'n2', 'restart_method': 'proxy', 'docker_host': 'tcp://p:2375', 'cert_resolver': 'le',
               'traefik_api_url': 'http://other:8080', 'crowdsec_lapi_url': 'http://cs:8080', 'crowdsec_api_key': 'cs2',
               'unknown': 1}
    assert put(payload).status_code == 200
    assert _stored()['docker_host'] == 'tcp://p:2375' and 'unknown' not in _stored()


def test_an_agent_without_a_readable_key_refuses_until_rotated(client, confirm_password):
    store.save_agents_file([{'id': 'a1', 'name': 'alpha', 'url': OLD, 'api_key': ''}])
    r = client.put('/api/agents/a1', json={'url': NEW, 'current_api_key': 'x'}, headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 403
    rotated = client.post('/api/agents/a1/rotate-key', json=confirm_password, headers={'X-CSRF-Token': 'testtoken'}).get_json()
    key = rotated['agent']['api_key_raw']
    r = client.put('/api/agents/a1', json={'url': NEW, 'current_api_key': key}, headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 200 and _stored()['url'] == NEW


def test_an_unknown_agent_is_still_not_found(put):
    assert put({'url': NEW}, 'missing').status_code == 404


def test_wrong_keys_are_limited_without_blocking_other_edits(put):
    for _ in range(10):
        assert put({'url': NEW, 'current_api_key': 'wrong'}).status_code == 403
    assert put({'url': NEW, 'current_api_key': 'right-key'}).status_code == 429
    assert put({'name': 'still editable', 'url': OLD}).status_code == 200
    assert _stored()['url'] == OLD


def test_an_odd_wrong_key_counts_towards_the_limit(put):
    for _ in range(10):
        assert put({'url': NEW, 'current_api_key': '\ud800'}).status_code == 403
    assert put({'url': NEW, 'current_api_key': 'right-key'}).status_code == 429


@pytest.mark.parametrize('body', [[], ['url'], 'url', '', 5, 0, True, False])
def test_a_body_that_is_not_an_object_is_refused(put, body):
    before = _stored()
    r = put(body)
    assert r.status_code == 400 and r.get_json()['error']
    assert _stored() == before


def test_an_agent_url_edit_sends_the_key_only_when_the_url_changed():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_agent_url_key.mjs where it is')
    proc = subprocess.run([node, os.path.join(ROOT, 'scripts', 'test_agent_url_key.mjs')], cwd=ROOT,
                          capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stdout + proc.stderr


class _Redirecting(http.server.BaseHTTPRequestHandler):
    def _handle(self):
        self.server.hits.append((self.path, self.headers.get('X-Api-Key')))
        code = self.server.code
        if self.path.startswith('/moved'):
            body = b'{"version": "9.9.9"}'
            self.send_response(200)
            self.send_header('Content-Type', 'application/json')
        else:
            body = b''
            self.send_response(code)
            self.send_header('Location', f'http://127.0.0.1:{self.server.server_port}/moved')
            self.send_header('X-Custom', 'no')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    do_GET = do_POST = do_PUT = do_DELETE = do_PATCH = _handle

    def log_message(self, *args):
        pass


@pytest.fixture(params=[301, 302, 303, 307, 308])
def redirecting(request):
    server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), _Redirecting)
    server.code, server.hits = request.param, []
    threading.Thread(target=server.serve_forever, daemon=True).start()
    store.save_agents_file([{'id': 'a1', 'name': 'alpha', 'api_key': 'right-key',
                             'url': f'http://127.0.0.1:{server.server_port}'}])
    yield server
    server.shutdown()
    server.server_close()


def _not_followed(server):
    return server.hits and not [p for p, _ in server.hits if p.startswith('/moved')]


def test_agent_calls_do_not_follow_redirects(redirecting):
    with pytest.raises(agents_http.AgentRedirect) as e:
        agents_http._agent_request(_stored(), 'GET', '/api/configs', allow_redirects=True)
    assert 'final URL' in str(e.value) and _not_followed(redirecting)


@pytest.mark.parametrize('method', ['get', 'post', 'put', 'delete', 'patch'])
def test_the_proxy_reports_the_redirect_itself(redirecting, client, method):
    r = getattr(client, method)('/api/agents/proxy/a1/traefik/overview', headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 502 and 'final URL' in r.get_json()['error']
    assert 'Location' not in r.headers and 'X-Custom' not in r.headers
    assert 'moved' not in r.get_data(as_text=True) and _not_followed(redirecting)


@pytest.mark.parametrize('path', ['/api/agents/a1/routes', '/api/static/config?server=a1',
                                  '/api/traefik/services?agent_id=a1'])
def test_other_agent_reads_report_it(redirecting, client, path):
    r = client.get(path)
    assert r.status_code == 502 and 'final URL' in json.dumps(r.get_json()) and _not_followed(redirecting)


def test_health_reports_it_and_does_not_follow(redirecting, client):
    d = client.get('/api/agents/a1/health').get_json()
    assert d['ok'] is False and 'final URL' in d['error'] and d['status'] == redirecting.code
    assert _not_followed(redirecting)


def test_the_monitor_reads_it_as_down(redirecting, caplog):
    with caplog.at_level(logging.WARNING):
        assert monitor._agent_up(_stored()) is False
    assert 'final URL' in caplog.text and _not_followed(redirecting)
