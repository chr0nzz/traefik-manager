import hashlib
import http.server
import threading

import pytest

import core.agents_store as store
from core import agents_http
from core import settings as settings_mod

KEY = 'tm-proxy-dots-key'

DOT_PATHS = [
    '../health', '../../health', '../../hook/probe', 'x/../../health', 'routes/../../health',
    '%2e%2e/health', '%2E%2E/%2e%2e/health', '.%2e/health', '%2e./health', '..%2fhealth', '..%2f..%2fhealth',
    '%252e%252e/health', '%25252e%25252e/health', '..%252fhealth', '..%5chealth', '..\\health',
    '..;/health', '%2e%2e;x/health', 'x/%2e/health', './configs', 'configs/.', 'configs/..',
    'x/..%2f..%2fhealth', '.%09./health', '..%20/health',
]
METHODS = ['get', 'post', 'put', 'patch', 'delete']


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


@pytest.fixture(params=['', '/prefix', '/a/b'])
def agent(request):
    server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), _Agent)
    server.hits = []
    server.base = request.param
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


@pytest.mark.parametrize('path', DOT_PATHS)
def test_dot_segments_never_leave_the_host(agent, client, anon_client, path):
    for method in METHODS:
        r = getattr(client, method)(f'/api/agents/proxy/a1/{path}', json={}, headers={'X-CSRF-Token': 'testtoken'})
        if not agent.hits:
            assert r.status_code in (400, 404, 308), (method, r.status_code)
        r = getattr(anon_client, method)(f'/api/agents/proxy/a1/{path}', json={}, headers={'X-Api-Key': KEY})
        if not agent.hits:
            assert r.status_code in (400, 404, 308), (method, r.status_code)
    assert agent.hits == [], f'{path} was sent as {agent.hits}'


def test_the_refusal_is_a_clear_400(agent, client):
    r = client.get('/api/agents/proxy/a1/%2e%2e/health')
    assert r.status_code == 400 and r.get_json()['error']


@pytest.mark.parametrize('path', ['configs', 'traefik/routers', 'routes/app%40file/raw', 'routes/100%25/raw',
                                  'traefik/router/http/my%2Froute%40file', 'static/status', 'v1.2/x', '...'])
def test_normal_paths_stay_under_the_agent_api(agent, client, path):
    assert client.get(f'/api/agents/proxy/a1/{path}').status_code == 200
    assert len(agent.hits) == 1 and agent.hits[0].startswith(agent.base + '/api/')


def test_the_sent_path_must_stay_under_the_base():
    assert agents_http.leaves_api({'url': 'http://a:8090/prefix'}, '/api/configs') is False
    assert agents_http.leaves_api({'url': 'http://a:8090/prefix'}, '/api/../configs') is True
    assert agents_http.leaves_api({'url': 'http://a:8090'}, '/api/' + '%' + '25' * 30 + '2e') is True
