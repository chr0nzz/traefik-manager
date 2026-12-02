import http.server
import logging
import os
import subprocess
import sys
import threading

import pytest

import app as tm
from core import docker_api

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


class _Proxy(http.server.BaseHTTPRequestHandler):
    def _answer(self, code, body=b'{}'):
        self.send_response(code)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body) if code != 204 else 0))
        self.end_headers()
        if code != 204:
            self.wfile.write(body)

    def _handle(self):
        self.server.seen.append((self.command, self.path.split('?')[0].split('/', 2)[-1]))
        path = self.path.split('?')[0]
        if path.endswith('/version'):
            self._answer(200, b'{"ApiVersion": "1.44"}')
        elif path.endswith('/_ping'):
            self._answer(200, b'OK')
        elif self.command == 'POST' and path.endswith('/containers/traefik/restart'):
            self._answer(self.server.restart_code)
        elif path.endswith('/containers/json') and self.server.listing:
            self._answer(200, b'[]')
        else:
            self._answer(403, b'{"message": "refused"}')

    do_GET = do_POST = do_HEAD = _handle

    def log_message(self, *args):
        pass


@pytest.fixture
def proxy(monkeypatch):
    server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), _Proxy)
    server.seen, server.listing, server.restart_code = [], False, 204
    threading.Thread(target=server.serve_forever, daemon=True).start()
    monkeypatch.setenv('DOCKER_HOST', f'tcp://127.0.0.1:{server.server_port}')
    monkeypatch.setenv('RESTART_METHOD', 'proxy')
    monkeypatch.setenv('TRAEFIK_CONTAINER', 'traefik')
    monkeypatch.setattr(docker_api, '_open_proxy', {'at': 0.0, 'host': '', 'open': False})
    yield server
    server.shutdown()
    server.server_close()


@pytest.mark.parametrize('method', ['proxy', 'socket'])
def test_restart_does_not_inspect_the_container(proxy, monkeypatch, method):
    monkeypatch.setenv('RESTART_METHOD', method)
    assert tm.trigger_traefik_restart() == (True, '')
    assert [m for m, _ in proxy.seen if m == 'POST'] == ['POST']
    assert not [p for m, p in proxy.seen if m == 'GET' and 'containers' in p]


@pytest.mark.parametrize('code,hint', [(403, 'ALLOW_RESTARTS=1'), (404, 'TRAEFIK_CONTAINER'), (500, 'TRAEFIK_CONTAINER')])
def test_a_refused_restart_is_reported(proxy, client, code, hint):
    proxy.restart_code = code
    with tm.app.test_request_context():
        ok, err = tm.trigger_traefik_restart()
    assert ok is False and hint in err
    r = client.post('/api/static/restart', headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 500 and hint in r.get_json()['error']


@pytest.mark.parametrize('listing', [True, False])
def test_the_startup_warning_follows_what_the_proxy_allows(proxy, tmp_path, listing):
    proxy.listing = listing
    (tmp_path / 'dynamic.yml').write_text('http: {}\n')
    env = {**os.environ, 'SETTINGS_PATH': str(tmp_path / 'manager.yml'), 'CONFIG_PATHS': str(tmp_path / 'dynamic.yml'),
           'BACKUP_DIR': str(tmp_path / 'backups')}
    proc = subprocess.run([sys.executable, '-c', 'import core.monitor as m; m.start = lambda: False; import app'],
                          cwd=ROOT, env=env, capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stderr
    assert ('allows more than restarting Traefik' in proc.stdout + proc.stderr) is listing


def test_refused_labels_are_logged_with_the_settings_to_use(proxy, caplog, monkeypatch):
    monkeypatch.delenv('TRAEFIK_CONTAINER')
    with caplog.at_level(logging.INFO):
        tm._read_traefik_labels()
    found = [r for r in caplog.records if 'labels are not read' in r.getMessage()]
    assert len(found) == 1 and found[0].levelno == logging.WARNING
    for name in ('STATIC_CONFIG_PATH', 'TRAEFIK_CONTAINER', 'RESTART_METHOD'):
        assert name in found[0].getMessage()


def test_refused_labels_are_not_a_warning_when_everything_is_set(proxy, caplog):
    with caplog.at_level(logging.INFO):
        tm._read_traefik_labels()
    found = [r for r in caplog.records if 'labels are not read' in r.getMessage()]
    assert [r.levelno for r in found] == [logging.INFO]


def test_refused_self_route_detection_is_logged(proxy, caplog):
    with caplog.at_level(logging.INFO):
        assert tm._detect_self_route_from_own_labels() == ('', '')
    assert 'not detected from labels' in caplog.text


def test_the_runtime_says_when_the_proxy_is_too_open(proxy, client):
    proxy.listing = True
    assert client.get('/api/traefik/runtime').get_json()['proxy_too_open'] is True


def test_the_runtime_is_quiet_for_a_restricted_proxy_and_caches(proxy, client):
    for _ in range(2):
        assert client.get('/api/traefik/runtime').get_json()['proxy_too_open'] is False
    assert len([p for m, p in proxy.seen if p.endswith('containers/json')]) == 1


def test_no_check_outside_proxy_mode(proxy, monkeypatch):
    proxy.listing = True
    monkeypatch.setenv('RESTART_METHOD', 'socket')
    assert docker_api.proxy_too_open() is False
    monkeypatch.setenv('RESTART_METHOD', 'proxy')
    monkeypatch.setenv('DOCKER_HOST', 'unix:///var/run/docker.sock')
    assert docker_api.proxy_too_open() is False
    assert proxy.seen == []


def test_a_refused_lookup_still_reads_as_docker_with_the_poison_pill(proxy, client, monkeypatch):
    monkeypatch.setenv('RESTART_METHOD', 'poison-pill')
    assert client.get('/api/traefik/runtime').get_json()['runtime'] == 'docker'


def test_every_proxy_example_pins_the_same_image():
    import re
    pinned = set()
    for base, _, names in [*os.walk(os.path.join(ROOT, 'docs')), *os.walk(os.path.join(ROOT, 'static', 'js'))]:
        if any(part in ('node_modules', 'dist', 'cache') for part in base.split(os.sep)):
            continue
        for name in names:
            if not name.endswith(('.md', '.js', '.vue')):
                continue
            with open(os.path.join(base, name), encoding='utf-8') as fh:
                text = fh.read()
            for ref in re.findall(r"image: '?tecnativa/docker-socket-proxy([^\s'\\]*)", text):
                assert re.fullmatch(r':3\.4@sha256:[0-9a-f]{64}', ref), (name, ref)
                pinned.add(ref)
    assert len(pinned) == 1


def test_every_proxy_example_uses_the_restart_only_settings():
    found = [os.path.join('docs', n) for n in os.listdir(os.path.join(ROOT, 'docs')) if n.endswith('.md')]
    found += [os.path.join('static', 'js', n) for n in os.listdir(os.path.join(ROOT, 'static', 'js')) if n.endswith('.js')]
    found.append(os.path.join('docs', '.vitepress', 'theme', 'components', 'ComposeUpgrader.vue'))
    checked = 0
    for rel in found:
        with open(os.path.join(ROOT, rel), encoding='utf-8') as fh:
            text = fh.read()
        if 'docker-socket-proxy' not in text:
            continue
        assert 'CONTAINERS: 1' not in text and 'CONTAINERS=1' not in text, rel
        if 'ALLOW_RESTARTS' in text:
            checked += 1
    assert checked >= 6


def test_tm_cli_finds_restart_support_in_the_image():
    import pathlib
    import re
    source = pathlib.Path(__file__).resolve().parent.parent / 'core' / 'docker_api.py'
    assert re.search(r'^def restart\(container', source.read_text(), re.M)
