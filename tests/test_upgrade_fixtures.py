import base64
import contextlib
import hashlib
import hmac
import http.cookiejar
import json
import os
import re
import shutil
import socket
import struct
import subprocess
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parent.parent
FIXTURES = ROOT / 'contract' / 'upgrade' / 'fixtures'
VERSIONS = sorted((p.name for p in FIXTURES.iterdir() if (p / 'manifest.json').exists()),
                  key=lambda v: tuple(int(x) for x in v.split('.'))) if FIXTURES.exists() else []

def created(manifest, step):
    return any(s['step'] == step and s['status'] == 200 for s in manifest['steps'])


def test_fixtures_cover_every_minor_release():
    assert len(VERSIONS) >= 18
    minors = {tuple(v.split('.')[:2]) for v in VERSIONS}
    assert {('1', str(m)) for m in range(0, 18)} <= minors


V1_LIST = ('127.0.0.0/8, ::1/128, 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, fc00::/7, fe80::/10, '
           '100.64.0.0/10')
NARROW_LIST = '127.0.0.0/8, ::1/128, 172.16.0.0/12'


@pytest.fixture(scope='module')
def go_binary(tmp_path_factory):
    binary = os.environ.get('TM_GO_BIN')
    if binary:
        return binary
    go = shutil.which('go')
    if not go:
        pytest.skip('Go is not installed and TM_GO_BIN is not set')
    out = tmp_path_factory.mktemp('gobin') / 'traefik-manager'
    subprocess.run([go, 'build', '-o', str(out), './cmd/traefik-manager'], cwd=ROOT, check=True, timeout=600)
    return str(out)


@contextlib.contextmanager
def started(binary, config, tmp_path):
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        port = s.getsockname()[1]
    env = {k: v for k, v in os.environ.items()
           if not k.startswith(('CONFIG_', 'SETTINGS_', 'OIDC_', 'ADMIN_', 'TRUSTED_', 'TM_'))}
    env.update(
        SETTINGS_PATH=str(config / 'manager.yml'), CONFIG_PATHS=str(config / 'dynamic.yml'),
        BACKUP_DIR=str(tmp_path / 'backups'), TRAEFIK_API_URL='http://traefik.invalid:8080',
        STATIC_CONFIG_PATH=str(config / 'traefik.yml'),
        GIT_CONFIG_GLOBAL=str(tmp_path / 'gitconfig'), GIT_CONFIG_NOSYSTEM='1', COOKIE_SECURE='false',
        GUNICORN_BIND=f'127.0.0.1:{port}', TM_APP_DIR=str(ROOT),
    )
    log = tmp_path / f'start-{time.monotonic_ns()}.log'
    with open(log, 'wb') as fh:
        proc = subprocess.Popen([binary], env=env, stdout=fh, stderr=subprocess.STDOUT, cwd=ROOT,
                                start_new_session=True)
    try:
        for _ in range(600):
            if 'Server is UP and Ready' in log.read_text(errors='replace') or proc.poll() is not None:
                break
            time.sleep(0.1)
        assert 'Server is UP and Ready' in log.read_text(errors='replace'), log.read_text(errors='replace')[-3000:]
        yield f'http://127.0.0.1:{port}', log
    finally:
        proc.terminate()
        proc.wait(30)


def start_once(binary, config, tmp_path):
    with started(binary, config, tmp_path) as (_, log):
        pass
    return log.read_text(errors='replace')


class Browser:
    def __init__(self, base):
        self.base = base
        self.open = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar())).open

    def get(self, path, **headers):
        try:
            with self.open(urllib.request.Request(self.base + path, headers=headers), timeout=20) as r:
                return r.status, json.load(r)
        except urllib.error.HTTPError as e:
            return e.code, None

    def send(self, path, **fields):
        page = self.open(self.base + path, timeout=20).read().decode()
        token = re.search(r'name="csrf_token"[^>]*value="([^"]+)"', page).group(1)
        body = urllib.parse.urlencode({'csrf_token': token, **fields}).encode()
        return self.open(self.base + path, body, timeout=20).geturl().removeprefix(self.base)


def one_time_code(secret):
    key = base64.b32decode(secret.upper() + '=' * (-len(secret) % 8))
    mac = hmac.new(key, struct.pack('>Q', int(time.time() // 30)), hashlib.sha1).digest()
    at = mac[-1] & 0x0F
    return '%06d' % ((struct.unpack('>I', mac[at:at + 4])[0] & 0x7FFFFFFF) % 1000000)


def api_key(manifest):
    for step in manifest['steps']:
        if step['step'] == 'api key' and step['status'] == 200 and step['body'].rstrip().endswith('}'):
            return json.loads(step['body']).get('key', '')
    return ''


@pytest.mark.parametrize('version', VERSIONS)
def test_a_fixture_from_an_older_version_still_works(go_binary, version, tmp_path):
    src = FIXTURES / version
    manifest = json.loads((src / 'manifest.json').read_text())
    config = tmp_path / 'config'
    shutil.copytree(src / 'config', config)
    for run in ('first start', 'second start'):
        with started(go_binary, config, tmp_path) as (base, log):
            browser = Browser(base)
            landed = browser.send('/login', password=manifest['password'])
            if manifest.get('otp_secret'):
                assert landed == '/login/otp', (run, landed)
                landed = browser.send('/login/otp', code=one_time_code(manifest['otp_secret']))
            assert '/login' not in landed, (run, landed)
            status, routes = browser.get('/api/routes')
            assert status == 200, run
            names = {a.get('name') or a.get('id'): bool(a.get('enabled', True)) for a in routes['apps']}
            assert {'web', 'db'} <= set(names), (run, names)
            if 'app' in names:
                assert names['app'] is False, (run, names)
            assert browser.get('/api/settings')[1]['domains'] == ['example.com'], run
            key = api_key(manifest)
            if key:
                assert Browser(base).get('/api/routes', **{'X-Api-Key': key})[0] == 200, run
            assert Browser(base).get('/api/routes')[0] == 401, run
            if created(manifest, 'agent'):
                agents = browser.get('/api/agents')[1]['agents']
                assert ('remote', True) in [(a['name'], bool(a.get('api_key'))) for a in agents], (run, agents)
            if manifest.get('otp_secret'):
                assert browser.get('/api/auth/otp/status')[1]['otp_enabled'] is True, run
        assert 'decrypt' not in log.read_text(errors='replace').lower(), run


def trusted_line(text):
    lines = [ln.split('Trusted Proxies: ', 1)[1].strip() for ln in text.splitlines() if 'Trusted Proxies: ' in ln]
    assert lines, text[-3000:]
    return lines[-1]


def test_every_fixture_keeps_the_v1_trusted_proxies(go_binary, tmp_path):
    for version in VERSIONS:
        config = tmp_path / version / 'config'
        shutil.copytree(FIXTURES / version / 'config', config)
        for run in range(2):
            text = start_once(go_binary, config, tmp_path / version)
            assert trusted_line(text) == V1_LIST, (version, run)
            assert 'forwarding headers are accepted from' in text and 'Set TRUSTED_PROXIES' in text, version
        assert (config / '.trusted_proxies_default').read_text() == 'v1\n', version


def test_a_fresh_volume_gets_the_narrow_list_and_keeps_it(go_binary, tmp_path):
    config = tmp_path / 'config'
    config.mkdir()
    first = start_once(go_binary, config, tmp_path)
    assert trusted_line(first) == NARROW_LIST
    assert (config / 'manager.yml').exists()
    assert (config / '.trusted_proxies_default').read_text() == 'narrow\n'
    assert trusted_line(start_once(go_binary, config, tmp_path)) == NARROW_LIST
