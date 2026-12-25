import argparse
import base64
import hashlib
import hmac
import json
import re
import shutil
import socket
import struct
import subprocess
import sys
import tempfile
import time
from pathlib import Path

import requests

HERE = Path(__file__).resolve().parent
IMAGE = 'ghcr.io/chr0nzz/traefik-manager'
PASSWORD = 'Fixture-pass-123'
DOMAIN = 'example.com'
CSRF_RE = re.compile(r'name="csrf_token"[^>]*value="([^"]+)"|<meta name="csrf-token" content="([^"]+)"')


def free_port():
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]


def totp(secret, at=None):
    key = base64.b32decode(secret.upper() + '=' * (-len(secret) % 8))
    counter = int((at or time.time()) // 30)
    mac = hmac.new(key, struct.pack('>Q', counter), hashlib.sha1).digest()
    off = mac[-1] & 0x0F
    return '%06d' % ((struct.unpack('>I', mac[off:off + 4])[0] & 0x7FFFFFFF) % 1000000)


class Driver:
    def __init__(self, base):
        self.base = base
        self.s = requests.Session()
        self.csrf = ''
        self.steps = []

    def token(self, path):
        r = self.s.get(self.base + path, allow_redirects=True, timeout=20)
        m = CSRF_RE.search(r.text)
        if m:
            self.csrf = m.group(1) or m.group(2)
        return r

    def step(self, name, method, path, **kw):
        headers = kw.pop('headers', {})
        if self.csrf:
            headers.setdefault('X-CSRF-Token', self.csrf)
        headers.setdefault('X-Requested-With', 'fetch')
        try:
            r = self.s.request(method, self.base + path, headers=headers, allow_redirects=False, timeout=30, **kw)
            body = r.text[:300]
            self.steps.append({'step': name, 'status': r.status_code, 'body': body})
            return r
        except requests.RequestException as e:
            self.steps.append({'step': name, 'status': None, 'body': str(e)[:300]})
            return None

    def form(self, name, path, data):
        data = dict(data)
        data.setdefault('csrf_token', self.csrf)
        return self.step(name, 'POST', path, data=data)

    def json(self, name, method, path, body):
        return self.step(name, method, path, json=body)


def wait_up(base, limit=60):
    end = time.time() + limit
    while time.time() < end:
        try:
            requests.get(base + '/login', timeout=2)
            return True
        except requests.RequestException:
            time.sleep(0.5)
    return False


def temp_passwords(container, limit=20):
    end = time.time() + limit
    while time.time() < end:
        r = subprocess.run(['docker', 'logs', container], capture_output=True, text=True)
        found = re.findall(r'Password: (\S+)', r.stdout + r.stderr)
        if found:
            time.sleep(1)
            r = subprocess.run(['docker', 'logs', container], capture_output=True, text=True)
            return list(dict.fromkeys(re.findall(r'Password: (\S+)', r.stdout + r.stderr)))
        time.sleep(0.5)
    return []


def drive(d, temps):
    temp = ''
    for candidate in temps:
        d.s.cookies.clear()
        d.token('/login')
        r = d.form('login temp password', '/login', {'password': candidate})
        if r is not None and r.status_code == 302:
            temp = candidate
            break
    if not temp:
        raise RuntimeError('no temporary password signed in')
    d.token('/setup')
    setup = {
        'password': PASSWORD, 'confirm': PASSWORD, 'domains': DOMAIN, 'cert_resolver': 'letsencrypt',
        'traefik_api_url': 'http://traefik:8080', 'traefik_api_user': '', 'traefik_api_password': '',
        'visible_tabs': 'dashboard,routes,middlewares,services,certs,logs,plugins,settings',
        'self_route_domain': '', 'self_route_service': '', 'self_route_entry_point': '',
        'default_theme': 'dark', 'default_language': 'en', 'geoip_enabled': '',
    }
    d.form('setup', '/setup', setup)
    r = d.s.get(d.base + '/force-change-password', allow_redirects=False, timeout=20)
    if r.status_code in (301, 302, 303) and '/login' in r.headers.get('Location', ''):
        d.token('/login')
        d.form('login temp password again', '/login', {'password': temp})
    d.token('/force-change-password')
    d.form('forced change', '/force-change-password', {'new_password': PASSWORD, 'confirm_password': PASSWORD})
    d.s.cookies.clear()
    d.token('/login')
    d.form('login', '/login', {'password': PASSWORD})
    d.token('/')
    route = {
        'serviceName': 'web', 'subdomain': 'web', 'domain': DOMAIN, 'targetIp': '10.0.0.10', 'targetPort': '8080',
        'protocol': 'http', 'scheme': 'http', 'useTls': 'true', 'certResolver': 'letsencrypt',
        'entryPoints': 'websecure', 'entryPoint': 'websecure', 'configFile': 'dynamic.yml', 'passHostHeader': 'true',
        'middlewares': '', 'isEdit': 'false', 'originalId': '',
    }
    d.form('route http', '/save', route)
    d.form('route http second', '/save', {**route, 'serviceName': 'app', 'subdomain': 'app', 'targetIp': '10.0.0.11',
                                          'targetPort': '3000'})
    d.form('route tcp', '/save', {**route, 'serviceName': 'db', 'subdomain': 'db', 'protocol': 'tcp',
                                  'targetIp': ['10.0.0.20'] * 3, 'targetPort': ['5432'] * 3,
                                  'tcpRule': 'HostSNI(`db.example.com`)', 'entryPoints': ['postgres'] * 3,
                                  'entryPoint': 'postgres', 'certResolver': ['letsencrypt'] * 2, 'useTls': 'true'})
    d.form('middleware headers', '/save-middleware', {
        'middlewareName': 'secure-headers', 'configFile': 'dynamic.yml', 'isMwEdit': 'false', 'mwProtocol': 'http',
        'middlewareContent': 'headers:\n  stsSeconds: 31536000\n  frameDeny: true\n',
    })
    d.form('middleware basic auth', '/save-middleware', {
        'middlewareName': 'admin-auth', 'configFile': 'dynamic.yml', 'isMwEdit': 'false', 'mwProtocol': 'http',
        'middlewareContent': "basicAuth:\n  users:\n    - 'admin:$apr1$fixture$0123456789abcdefghijk.'\n",
    })
    d.form('route edit with middleware', '/save', {**route, 'isEdit': 'true', 'originalId': 'web',
                                                   'middlewares': 'secure-headers'})
    d.json('toggle app off', 'POST', '/api/routes/app/toggle', {'enable': False, 'enabled': False})
    d.json('api key', 'POST', '/api/auth/apikey/generate', {'device_name': 'fixture', 'confirm_password': PASSWORD})
    d.json('dashboard config', 'POST', '/api/dashboard/config',
           {'custom_groups': [{'name': 'Apps', 'routes': ['web']}], 'route_overrides': {'web': {'name': 'Web', 'icon': 'nginx'}},
            'groups': [{'name': 'Apps', 'routes': ['web']}], 'overrides': {'web': {'name': 'Web', 'icon': 'nginx'}}})
    d.json('middleware template', 'POST', '/api/mw/templates',
           {'name': 'Fixture headers', 'type': 'headers', 'content': 'headers:\n  frameDeny: true\n', 'yaml': 'headers:\n  frameDeny: true\n'})
    d.json('agent', 'POST', '/api/agents', {'name': 'remote', 'url': 'http://10.0.0.50:8090', 'api_key': 'fixture-agent-key-0123456789',
                                            'confirm_password': PASSWORD})
    d.json('notification channel', 'POST', '/api/notifications/channels',
           {'kind': 'generic', 'name': 'Hook', 'url': 'http://10.0.0.60/hook', 'username': 'hook', 'password': 'fixture-hook-pass',
            'enabled': True, 'events': ['route_down']})
    d.json('webhook settings', 'POST', '/api/settings',
           {'domains': [DOMAIN], 'cert_resolver': 'letsencrypt', 'traefik_api_url': 'http://traefik:8080',
            'webhook_url': 'http://10.0.0.60/legacy', 'webhook_type': 'generic'})
    r = d.json('otp setup', 'POST', '/api/auth/otp/setup', {})
    secret = ''
    if r is not None and r.status_code == 200:
        try:
            secret = r.json().get('secret', '')
        except ValueError:
            secret = ''
    if secret:
        d.json('otp enable', 'POST', '/api/auth/otp/enable', {'code': totp(secret)})
    d.json('backup', 'POST', '/api/backup/create', {})
    return secret


def generate(version, out_root, keep):
    tag = version
    out = out_root / version
    work = Path(tempfile.mkdtemp(prefix=f'tm-fixture-{version}-'))
    config = work / 'config'
    backups = work / 'backups'
    config.mkdir()
    backups.mkdir()
    (config / 'dynamic.yml').write_text('http:\n  routers: {}\n  services: {}\n')
    for p in (work, config, backups):
        p.chmod(0o777)
    (config / 'dynamic.yml').chmod(0o666)
    port = free_port()
    name = f'tm-fixture-{version.replace(".", "-")}'
    subprocess.run(['docker', 'rm', '-f', name], capture_output=True)
    run = ['docker', 'run', '-d', '--name', name, '-p', f'127.0.0.1:{port}:5000',
           '-v', f'{config}:/app/config', '-v', f'{backups}:/app/backups',
           '-e', 'WEB_CONCURRENCY=1', '-e', 'COOKIE_SECURE=false', '-e', 'TRAEFIK_API_URL=http://traefik:8080', '-e', f'DOMAINS={DOMAIN}',
           '-e', 'PUID=' + str(__import__('os').getuid()), '-e', 'PGID=' + str(__import__('os').getgid()),
           f'{IMAGE}:{tag}']
    started = subprocess.run(run, capture_output=True, text=True)
    if started.returncode != 0:
        raise SystemExit(f'{version}: docker run failed: {started.stderr}')
    try:
        base = f'http://127.0.0.1:{port}'
        up = wait_up(base, 20)
        state = subprocess.run(['docker', 'inspect', '-f', '{{.State.Running}}', name], capture_output=True, text=True).stdout.strip()
        if state != 'true':
            subprocess.run(['docker', 'start', name], capture_output=True)
            up = wait_up(base)
        elif up:
            time.sleep(2)
            state = subprocess.run(['docker', 'inspect', '-f', '{{.State.Running}}', name], capture_output=True, text=True).stdout.strip()
            if state != 'true':
                subprocess.run(['docker', 'start', name], capture_output=True)
                up = wait_up(base)
        if not up:
            raise SystemExit(f'{version}: did not start\n' + subprocess.run(['docker', 'logs', name], capture_output=True, text=True).stderr[-2000:])
        temps = temp_passwords(name)
        subprocess.run(['docker', 'restart', '-t', '10', name], capture_output=True)
        if not wait_up(base):
            raise SystemExit(f'{version}: did not come back after the restart')
        d = Driver(base)
        secret = drive(d, temps)
        time.sleep(1)
    finally:
        logs = subprocess.run(['docker', 'logs', name], capture_output=True, text=True)
        subprocess.run(['docker', 'stop', '-t', '10', name], capture_output=True)
        if not keep:
            subprocess.run(['docker', 'rm', name], capture_output=True)
    subprocess.run(['docker', 'run', '--rm', '--entrypoint', 'sh', '-v', f'{work}:/w', f'{IMAGE}:{tag}', '-c',
                    f'chown -R {__import__("os").getuid()}:{__import__("os").getgid()} /w'], capture_output=True)
    if out.exists():
        shutil.rmtree(out)
    out.mkdir(parents=True)
    shutil.copytree(config, out / 'config', ignore=shutil.ignore_patterns('cache'))
    if any(backups.iterdir()):
        shutil.copytree(backups, out / 'backups')
    manifest = {
        'version': version,
        'image': f'{IMAGE}:{tag}',
        'password': PASSWORD,
        'otp_secret': secret,
        'steps': d.steps,
    }
    (out / 'manifest.json').write_text(json.dumps(manifest, indent=2) + '\n')
    (out / 'container.txt').write_text(scrub(logs.stdout + logs.stderr, temps))
    shutil.rmtree(work, ignore_errors=True)
    ok = sum(1 for s in d.steps if s['status'] and s['status'] < 400)
    print(f'{version}: {ok}/{len(d.steps)} steps answered below 400, otp={"yes" if secret else "no"}')


def scrub(text, temps):
    for t in temps:
        text = text.replace(t, '<temporary password>')
    return text


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('versions', nargs='+')
    ap.add_argument('--out', default=str(HERE / 'fixtures'))
    ap.add_argument('--keep', action='store_true')
    a = ap.parse_args()
    for v in a.versions:
        generate(v, Path(a.out), a.keep)


if __name__ == '__main__':
    sys.exit(main())
