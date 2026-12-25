import argparse
import base64
import hashlib
import hmac
import json
import os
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
ROOT = HERE.parents[1]
IMAGE = 'ghcr.io/chr0nzz/traefik-manager:1.17.1'
SECRET = 'back-to-v1-secret-key-0123456789abcdef0123'
READS = ('/api/settings', '/api/routes', '/api/agents', '/api/notifications', '/api/notifications/channels', '/api/dashboard/config',
         '/api/mw/templates', '/api/auth/apikey/status', '/api/tls-options', '/api/configs', '/api/backups', '/api/auth/otp/status', '/api/auth/oidc')
QUIET = {'HTTPS_PROXY': 'http://127.0.0.1:1', 'HTTP_PROXY': 'http://127.0.0.1:1', 'NO_PROXY': '127.0.0.1', 'COOKIE_SECURE': 'false',
         'TRAEFIK_API_URL': 'http://127.0.0.1:1', 'SECRET_KEY': SECRET, 'WEB_CONCURRENCY': '1'}


def free_port():
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]


def wait_up(base, alive):
    for _ in range(600):
        try:
            if requests.get(base + '/api/health', timeout=2).status_code == 200:
                return
        except requests.RequestException:
            pass
        if not alive():
            break
        time.sleep(0.1)
    raise SystemExit('the program did not start')


class V1:
    def __init__(self, folder, env):
        port = free_port()
        self.name, self.base = f'tm-back-to-v1-{os.getpid()}-{port}', f'http://127.0.0.1:{port}'
        args = [x for k, v in {**QUIET, **env, 'PUID': os.getuid(), 'PGID': os.getgid()}.items() for x in ('-e', f'{k}={v}')]
        subprocess.run(['docker', 'run', '-d', '--name', self.name, '-p', f'127.0.0.1:{port}:5000', '-v', f'{folder}:/app/config', *args, IMAGE], check=True, capture_output=True)
        wait_up(self.base, lambda: True)

    def log(self):
        r = subprocess.run(['docker', 'logs', self.name], capture_output=True, text=True)
        return r.stdout + r.stderr

    def stop(self):
        subprocess.run(['docker', 'rm', '-f', self.name], capture_output=True)


class Go:
    def __init__(self, binary, folder, env):
        port = free_port()
        self.base, self.out = f'http://127.0.0.1:{port}', tempfile.TemporaryFile('w+')
        clean = {k: os.environ[k] for k in ('PATH', 'HOME', 'TMPDIR') if k in os.environ}
        self.proc = subprocess.Popen([binary], stdout=self.out, stderr=subprocess.STDOUT, cwd=ROOT, env={
            **clean, **QUIET, 'SETTINGS_PATH': f'{folder}/manager.yml', 'CONFIG_PATHS': f'{folder}/dynamic.yml', 'BACKUP_DIR': f'{folder}/backups', 'DOCKER_HOST': 'tcp://127.0.0.1:1',
            'GUNICORN_BIND': f'127.0.0.1:{port}', 'TM_APP_DIR': str(ROOT), **env})
        wait_up(self.base, lambda: self.proc.poll() is None)

    def log(self):
        self.out.seek(0)
        return self.out.read()

    def stop(self):
        self.proc.terminate()
        if self.proc.wait(30) != 0:
            raise SystemExit(f'stopped with {self.proc.returncode}')


def totp(secret):
    key = base64.b32decode(secret.upper() + '=' * (-len(secret) % 8))
    mac = hmac.new(key, struct.pack('>Q', int(time.time() // 30)), hashlib.sha1).digest()
    off = mac[-1] & 0x0F
    return '%06d' % ((struct.unpack('>I', mac[off:off + 4])[0] & 0x7FFFFFFF) % 1000000)


def token(session, base, path):
    m = re.search(r'name="csrf_token"[^>]*value="([^"]+)"', session.get(base + path, timeout=20).text)
    return m.group(1) if m else ''


def sign_in(base, manifest):
    s = requests.Session()
    r = s.post(base + '/login', data={'csrf_token': token(s, base, '/login'), 'password': manifest['password']}, allow_redirects=False, timeout=20)
    if r.headers.get('Location', '').endswith('/login/otp'):
        r = s.post(base + '/login/otp', data={'csrf_token': token(s, base, '/login/otp'), 'code': totp(manifest['otp_secret'])}, allow_redirects=False, timeout=20)
    if r.status_code != 302 or 'login' in r.headers.get('Location', ''):
        raise SystemExit(f'sign-in failed: {r.status_code} {r.headers.get("Location")}')
    return s


def answers(session, base, reads=READS):
    out = {}
    for path in reads:
        r = session.get(base + path, timeout=30)
        out[path] = r.json() if r.status_code == 200 else {'status': r.status_code, 'body': r.text[:300]}
    return out


def plain(value, folder):
    return json.loads(json.dumps(value).replace(str(folder), '/app/config'))


def compare(what, path, go, v1):
    if path == '/api/notifications':
        v1 = v1[len(v1) - len(go):] if len(v1) >= len(go) else v1
    if path == '/api/routes':
        go, v1 = ({**x, 'apps': sorted(x.get('apps', []), key=lambda a: str(a.get('id')))} for x in (go, v1))
    if path == '/api/backups':
        go, v1 = (sorted([x['name'], x['kind'], x['size']] for x in rows) for rows in (go, v1))
    if go == v1:
        return 0
    print(f'{what} {path}: different')
    if isinstance(go, dict) and isinstance(v1, dict):
        for k in sorted(set(go) | set(v1)):
            if go.get(k) != v1.get(k):
                print(f'   {k}: here {json.dumps(go.get(k))[:300]}\n   {" " * len(k)}  v1   {json.dumps(v1.get(k))[:300]}')
    else:
        print(f'   here {json.dumps(go)[:600]}\n   v1   {json.dumps(v1)[:600]}')
    return 1


def judge(what, here, v1, problems):
    for path, answer in here.items():
        problems += compare(what, path, answer, v1[path])
    return problems


def errors(what, log):
    bad = [line for line in log.splitlines() if re.search(r'\[ERROR\]|Traceback|decrypt|corrupt', line)]
    for line in bad[:5]:
        print(f'{what} log: {line[:200]}')
    return len(bad)


def the_day(work):
    out = work / 'day'
    subprocess.run(['go', 'test', './internal/launcher', '-count=1', '-run', '^TestADay$'], cwd=ROOT, check=True, env={**os.environ, 'TM_DAY_OUT': str(out)})
    saved = json.loads((out / 'answers.json').read_text())
    v1 = V1(out / 'config', {'SECRET_KEY': saved['secret_key'], 'BACKUP_DIR': '/app/config/backups', 'STATIC_CONFIG_PATH': '/app/config/traefik.yml'})
    try:
        s = requests.Session()
        s.headers['X-Api-Key'] = saved['key']
        got = answers(s, v1.base, saved['answers'])
        problems = judge('day', plain(saved['answers'], saved['dir']), got, 0) + errors('day', v1.log())
    finally:
        v1.stop()
    print(f'day: {len(got)} answers, {len(got["/api/notifications"])} notifications, {problems} problems')
    return problems


def refuses_cookies(what, session, v1):
    r = requests.get(v1.base + '/', cookies={'session': session.cookies.get('session')}, allow_redirects=False, timeout=20)
    if r.status_code != 302 or '/login' not in r.headers.get('Location', ''):
        print(f'{what}: v1 answers {r.status_code} to a cookie of the program')
        return 1
    return 0


def as_json(what, folder, old):
    now, kept = (folder / 'manager.yml').read_text(), folder / 'manager.yml.before-json'
    if json.loads(now) and kept.read_text() == old and kept.stat().st_mode & 0o177 == 0:
        return 0
    print(f'{what}: manager.yml is not JSON with a private copy of the old file')
    return 1


def the_fixture(version, binary, work):
    src, folder = HERE / 'fixtures' / version, work / version
    manifest = json.loads((src / 'manifest.json').read_text())
    shutil.copytree(src / 'config', folder)
    shutil.copytree(src / 'backups', folder / 'backups', dirs_exist_ok=True)
    runs, problems, old = [], 0, (folder / 'manager.yml').read_text()
    for n in (1, 2):
        go = Go(binary, folder, {})
        try:
            session = sign_in(go.base, manifest)
            runs.append(plain(answers(session, go.base), folder))
            problems += as_json(f'{version} start {n}', folder, old)
            problems += errors(f'{version} start {n}', go.log())
        finally:
            go.stop()
    seen = [{k: v for k, v in r.items() if k != '/api/notifications'} for r in runs]
    if seen[0] != seen[1]:
        problems += 1
        print(f'{version}: the second start answers differently')
    v1 = V1(folder, {'BACKUP_DIR': '/app/config/backups'})
    try:
        problems += refuses_cookies(version, session, v1)
        problems = judge(version, {k: v for k, v in runs[1].items() if k != '/api/notifications'}, answers(sign_in(v1.base, manifest), v1.base), problems) + errors(f'{version} v1', v1.log())
    finally:
        v1.stop()
    print(f'{version}: {problems} problems')
    return problems


def main():
    args = argparse.ArgumentParser()
    args.add_argument('what', nargs='*', help='day or fixture versions, all without one')
    wanted = args.parse_args().what
    versions = sorted((p.name for p in (HERE / 'fixtures').iterdir() if (p / 'manifest.json').exists()), key=lambda v: tuple(map(int, v.split('.'))))
    work = Path(tempfile.mkdtemp(prefix='tm-back-to-v1-'))
    try:
        problems = 0
        if not wanted or 'day' in wanted:
            problems += the_day(work)
        chosen = [v for v in versions if not wanted or v in wanted]
        if chosen:
            binary = work / 'traefik-manager'
            subprocess.run(['go', 'build', '-o', str(binary), './cmd/traefik-manager'], cwd=ROOT, check=True)
            problems += sum(the_fixture(v, str(binary), work) for v in chosen)
    finally:
        shutil.rmtree(work, ignore_errors=True)
    sys.exit(1 if problems else 0)


if __name__ == '__main__':
    main()
