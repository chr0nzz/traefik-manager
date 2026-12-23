import hashlib
import http.server
import threading

import pytest

from core import settings as settings_mod

KEY = 'tm-router-name-key'


class _Traefik(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.server.hits.append(self.path)
        body = b'{"name":"app@file"}'
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


@pytest.fixture
def traefik():
    server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), _Traefik)
    server.hits = []
    threading.Thread(target=server.serve_forever, daemon=True).start()
    settings_mod.update_settings(
        traefik_api_url=f'http://127.0.0.1:{server.server_port}',
        api_keys=[{'name': 't', 'preview': 't', 'hash': 'sha256:' + hashlib.sha256(KEY.encode()).hexdigest()}])
    yield server
    settings_mod.update_settings(api_keys=[])
    server.shutdown()
    server.server_close()


@pytest.mark.parametrize('name', [
    '..%2F..%2Foverview', '..%2F..%2F..%2Fversion', 'x%2F..%2F..%2F..%2Fversion', '%2e%2e%2f%2e%2e%2foverview',
    'a%3Fb', 'a%23b', 'a%25252e',
])
def test_the_name_stays_one_segment(traefik, client, anon_client, name):
    for c, headers in ((client, {}), (anon_client, {'X-Api-Key': KEY})):
        r = c.get(f'/api/traefik/router/http/{name}', headers=headers)
        assert r.status_code in (200, 400)
    for hit in traefik.hits:
        assert hit.startswith('/api/http/routers/'), hit
        assert '/' not in hit[len('/api/http/routers/'):], hit
        assert '?' not in hit and '#' not in hit, hit


@pytest.mark.parametrize('name', ['.', '..', '%2e', '%2E%2e'])
def test_dot_names_are_refused(traefik, client, name):
    r = client.get(f'/api/traefik/router/http/{name}')
    assert r.status_code in (400, 404, 308)
    assert traefik.hits == []


def test_a_normal_name_still_works(traefik, client):
    r = client.get('/api/traefik/router/tcp/db@file')
    assert r.status_code == 200 and r.get_json()['name'] == 'app@file'
    assert traefik.hits == ['/api/tcp/routers/db@file']
