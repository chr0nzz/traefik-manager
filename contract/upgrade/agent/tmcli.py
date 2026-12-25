import argparse
import json
import os
import re
import secrets
import subprocess
import sys
import time
from pathlib import Path

import requests
from check import v2_image
from lab import HERE, IMAGE, ROOT, Lab, sh
from ruamel.yaml import YAML

CASES = HERE / 'tmcli'
SYSTEMD = 'docker.io/jrei/systemd-ubuntu:24.04'
WORLD = r'''
import http.server, json, os, socket, socketserver, ssl, threading
SEEN = []
class H(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def address_string(self): return "x"
    def any(self):
        self.rfile.read(int(self.headers.get("Content-Length") or 0))
        if self.path == "/seen":
            code, out = 200, SEEN[:]
        else:
            SEEN.append(self.command + " " + self.path)
            code, out = 200, [] if "/api/" in self.path or "decisions" in self.path else {}
            if self.path.endswith("overview"): out = {"http": {}}
            if self.path.startswith("/containers/json"): code = 403
            if "/restart" in self.path: code = 204
            if "stream" in self.path: out = {"new": [], "deleted": []}
        body = b"" if code == 204 else json.dumps(out).encode()
        self.send_response(code)
        if code != 204: self.send_header("Content-Length", str(len(body)))
        self.send_header("Content-Type", "application/json"); self.end_headers(); self.wfile.write(body)
    do_GET = do_POST = do_DELETE = any
class Unix(socketserver.ThreadingMixIn, socketserver.UnixStreamServer): pass
if os.path.exists("/w/docker.sock"): os.unlink("/w/docker.sock")
servers = [http.server.ThreadingHTTPServer(("0.0.0.0", p), H) for p in (8080, 2375)] + [Unix("/w/docker.sock", H)]
tls = http.server.ThreadingHTTPServer(("0.0.0.0", 8443), H)
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); ctx.load_cert_chain("/w/tls.pem"); tls.socket = ctx.wrap_socket(tls.socket, server_side=True)
for s in servers + [tls]: threading.Thread(target=s.serve_forever).start()
'''
ROUTES = 'http:\n  routers:\n    web: {rule: "Host(`web.example.com`)", service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: "http://10.0.0.1"}]}}\n'
STATIC = 'entryPoints:\n  web: {address: ":80"}\n'


def variables(text):
    return dict(line.split('=', 1) for line in text.splitlines() if '=' in line)


def secrets_of(case):
    return {k: v.strip("'") for k, v in variables((case / 'env').read_text()).items()}


def fill(path):
    path.parent.mkdir(parents=True, exist_ok=True)
    if path.name in ('dynamic.yml',):
        path.write_text(ROUTES)
    elif path.name == 'traefik.yml':
        path.write_text(STATIC)
    elif path.name == 'acme.json':
        path.write_text('{}')
        path.chmod(0o600)
    elif path.suffix == '.log':
        path.write_text('')
    else:
        path.mkdir(exist_ok=True)
        if path.name in ('config', 'dynamic', 'conf.d'):
            (path / 'dynamic.yml').write_text(ROUTES)


def check(ask, env, key, problems, who, seen, signal):
    status, health = ask('GET', '/health', '')
    if status != 200 or not health.get('ok') or not health.get('version'):
        problems.append(f'{who}: health {status} {health}')
    if ask('GET', '/api/configs', '')[0] != 401:
        problems.append(f'{who}: configs without a key')
    status, configs = ask('GET', '/api/configs', key)
    if status != 200 or [f['name'] for f in configs['files']] != ['dynamic.yml']:
        problems.append(f'{who}: configs {status} {configs}')
        return
    text = configs['files'][0]['content'].split('# saved')[0] + f'# saved by {who}\n'
    status, answer = ask('POST', '/api/configs', key, {'name': 'dynamic.yml', 'content': text})
    if status != 200 or f'# saved by {who}' not in ask('GET', '/api/configs', key)[1]['files'][0]['content']:
        problems.append(f'{who}: save {status} {answer}')
    if not ask('GET', '/api/backups', key)[1]['backups']:
        problems.append(f'{who}: no backup')
    status, state = ask('GET', '/api/static/status', key)
    if state.get('restart_method') != env.get('RESTART_METHOD', '') or not state.get('up'):
        problems.append(f'{who}: static status {state}')
    seen()
    status, answer = ask('POST', '/api/static/restart', key, {})
    if not env.get('RESTART_METHOD'):
        if status != 400:
            problems.append(f'{who}: a restart without a method answers {status}')
        return
    time.sleep(0.9)
    done = signal() if env['RESTART_METHOD'] == 'poison-pill' else f'POST /containers/{env["TRAEFIK_CONTAINER"]}/restart?t=10' in seen()
    if status != 200 or not done:
        problems.append(f'{who}: restart {status} {answer}, done {done}')


def certificate_file(folder):
    from cryptography import x509
    from cryptography.hazmat.primitives import hashes, serialization
    from cryptography.hazmat.primitives.asymmetric import ec
    from cryptography.x509.oid import NameOID
    import datetime
    key = ec.generate_private_key(ec.SECP256R1())
    name = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, 'traefik.internal')])
    now = datetime.datetime(2026, 1, 1)
    cert = x509.CertificateBuilder().subject_name(name).issuer_name(name).public_key(key.public_key()).serial_number(7).not_valid_before(now)
    cert = cert.not_valid_after(now + datetime.timedelta(days=36500)).sign(key, hashes.SHA256())
    pem = key.private_bytes(serialization.Encoding.PEM, serialization.PrivateFormat.TraditionalOpenSSL, serialization.NoEncryption())
    (folder / 'tls.pem').write_bytes(pem + cert.public_bytes(serialization.Encoding.PEM))


def compose_case(lab, case, images, git_image):
    service = YAML(typ='safe').load((case / 'docker-compose.yml').read_text())['services']['traefik-manager-agent']
    given = secrets_of(case)
    env = {k: re.sub(r'\$\{(\w+)\}', lambda m: given[m.group(1)], v) for k, v in (e.split('=', 1) for e in service['environment'])}
    work = lab.work / case.name
    (work / 'world').mkdir(parents=True)
    certificate_file(work / 'world')
    world = lab.run(git_image, '--network-alias', 'traefik', '--network-alias', 'traefik-edge', '--network-alias', 'socket-proxy', '--network-alias', 'traefik.internal',
                    '--network-alias', 'crowdsec', name='world', mounts=[f'{work}/world:/w'], command=['python3', '-u', '-c', WORLD])
    time.sleep(1.5)
    problems, mounts, signals = [], [], None
    for m in service['volumes']:
        source, target, *mode = m.split(':')
        if source == '/var/run/docker.sock':
            where = work / 'world' / 'docker.sock'
        else:
            where = work / 'host' / source.lstrip('./')
            where.parent.mkdir(parents=True, exist_ok=True)
            fill(where)
        if target == '/signals':
            signals = where
        mounts.append(':'.join([str(where), target, *mode]))
    port = service['ports'][0].split(':')[1]

    def seen():
        rows = requests.get(f'http://{lab.address(world)}:8080/seen', timeout=5).json()
        out, seen.last = rows[seen.last:], len(rows)
        return out
    seen.last = 0
    for who, image in images:
        name = lab.run(image, env=env, mounts=mounts, name='agent')
        base = f'http://{lab.address(name)}:{port}'

        def ask(method, path, key, body=None):
            r = requests.request(method, base + path, json=body, headers={'X-Api-Key': key} if key else {}, timeout=20)
            return r.status_code, r.json()

        def signal():
            f = signals / 'restart.sig'
            sh('docker', 'exec', name, 'sh', '-c', 'test -f /signals/restart.sig && rm /signals/restart.sig && touch /signals/seen')
            found = (signals / 'seen').exists() and not f.exists()
            sh('docker', 'exec', name, 'rm', '-f', '/signals/seen')
            return found
        for _ in range(50):
            try:
                requests.get(base + '/health', timeout=1)
                break
            except requests.RequestException:
                time.sleep(0.2)
        check(ask, env, given['TMA_API_KEY'], problems, who, seen, signal)
        code, log = lab.stop(name, 12 if who == 'v2' else 1)
        if who == 'v2' and code != '0':
            problems.append(f'exit code {code}: {log[-300:]}')
        if any(v in log for v in given.values()):
            problems.append(f'{who}: a secret is in the log')
    lab.stop(world, 1)
    return problems


def pod(*args, check=True, data=None):
    r = subprocess.run(['podman', *map(str, args)], input=data, capture_output=True)
    if check and r.returncode != 0:
        raise RuntimeError(f"podman {' '.join(map(str, args[:3]))}: {r.stderr.decode()[-1500:]}")
    return r.stdout.decode()


CLIENT = r'''
import json, sys, urllib.request
port, method, path, key, body = sys.argv[1:]
req = urllib.request.Request(f"http://127.0.0.1:{port}{path}", method=method, data=body.encode() if body else None, headers={"X-Api-Key": key} if key else {})
try:
    r = urllib.request.urlopen(req, timeout=20)
except urllib.error.HTTPError as e:
    r = e
print(json.dumps([r.status, json.loads(r.read())]))
'''


def unit_case(case, box, programs):
    unit, given = (case / 'tma.service').read_text(), secrets_of(case)
    env = {**given, **dict(m.split('=', 1) for m in re.findall(r'^Environment="(.*)"$', unit, re.M))}
    problems = []

    def inside(*args, check=True, data=None):
        return pod('exec', *(['-i'] if data is not None else []), box, *args, check=check, data=data)
    inside('sh', '-c', 'systemctl stop tma world 2>/dev/null; systemctl reset-failed 2>/dev/null; rm -rf /etc/traefik /etc/traefik-manager-agent /app /var/log/traefik /var/lib/traefik /w; '
           'mkdir -p /etc/traefik-manager-agent /etc/traefik/conf.d /etc/traefik/plugins /var/log/traefik /var/lib/traefik/signals /w')
    for path, text in (('/etc/systemd/system/tma.service', unit), ('/etc/traefik-manager-agent/env', (case / 'env').read_text()), ('/etc/traefik/dynamic.yml', ROUTES),
                       ('/etc/traefik/conf.d/dynamic.yml', ROUTES), ('/etc/traefik/traefik.yml', STATIC), ('/etc/traefik/acme.json', '{}'), ('/var/log/traefik/access.log', ''),
                       ('/w/world.py', WORLD.replace('8080, 2375', '8080, 8081, 2375').replace('"/w/docker.sock"', '"/var/run/docker.sock"')), ('/w/client.py', 'import urllib.error\n' + CLIENT),
                       ('/w/tls.pem', programs['tls']), ('/etc/systemd/system/world.service', '[Service]\nExecStart=/usr/bin/python3 -u /w/world.py\n')):
        inside('sh', '-c', f'cat > {path}', data=text.encode())
    inside('sh', '-c', 'chmod 600 /etc/traefik-manager-agent/env /etc/traefik/acme.json; systemctl daemon-reload; systemctl start world')
    time.sleep(1)
    port = env['TMA_PORT']

    def ask(method, path, key, body=None):
        return json.loads(inside('python3', '/w/client.py', port, method, path, key, '' if body is None else json.dumps(body)))

    def seen():
        rows = json.loads(inside('python3', '/w/client.py', '2375', 'GET', '/seen', '', ''))[1]
        out, seen.last = rows[seen.last:], len(rows)
        return out
    seen.last = 0

    def signal():
        return 'yes' in inside('sh', '-c', f'test -f {env.get("SIGNAL_FILE_PATH")} && rm {env.get("SIGNAL_FILE_PATH")} && echo yes', check=False)
    for who in ('v1', 'v2'):
        pod('cp', programs[who], f'{box}:/usr/local/bin/tma.new')
        inside('sh', '-c', f'chmod 755 /usr/local/bin/tma.new && mv /usr/local/bin/tma.new /usr/local/bin/tma && systemctl {"start" if who == "v1" else "restart"} tma')
        for _ in range(50):
            try:
                if ask('GET', '/health', '')[0] == 200:
                    break
            except RuntimeError:
                time.sleep(0.2)
        check(ask, env, given['TMA_API_KEY'], problems, who, seen, signal)
        state = inside('systemctl', 'show', 'tma', '-p', 'ActiveState,NRestarts,User')
        if 'ActiveState=active' not in state or 'NRestarts=0' not in state:
            problems.append(f'{who}: {state}')
        log = inside('journalctl', '-u', 'tma', '--no-pager', '-o', 'cat')
        if any(v in log for v in given.values()):
            problems.append(f'{who}: a secret is in the journal')
    inside('systemctl', 'stop', 'tma')
    end = inside('systemctl', 'show', 'tma', '-p', 'Result,ExecMainStatus,ActiveState')
    if 'Result=success' not in end or 'ExecMainStatus=0' not in end or 'ActiveState=inactive' not in end:
        problems.append(f'stop: {end}')
    return problems


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--golden', help='testdata/golden of the tm CLI: the copies must be the same')
    ap.add_argument('--only', default='')
    a = ap.parse_args()
    failed = 0
    cases = sorted(c for c in CASES.iterdir() if c.name.startswith(a.only or 'ag'))
    if a.golden:
        for c in cases:
            f = Path(a.golden) / c.name / 'files'
            for name, at in (('docker-compose.yml', 'docker-compose.yml'), ('tma.service', 'etc/systemd/system/tma.service'),
                             ('env', '.env' if (c / 'docker-compose.yml').exists() else 'etc/traefik-manager-agent/env')):
                if (c / name).exists() and (c / name).read_text() != (f / at).read_text():
                    failed += 1
                    print(f'{c.name}/{name}: not the same as in the tm CLI')
        if {c.name for c in cases} != {p.name for p in Path(a.golden).glob((a.only or 'ag') + '*')}:
            failed += 1
            print('the tm CLI has other cases')
    with Lab() as lab:
        def report(case, problems):
            print(f'{case.name}: ' + ('; '.join(problems) if problems else 'ok'), flush=True)
            return bool(problems)
        compose = [c for c in cases if (c / 'docker-compose.yml').exists()]
        if compose:
            git_image, v2 = lab.git_image(), v2_image(lab)
            for case in compose:
                failed += report(case, compose_case(lab, case, (('v1', f'{IMAGE}:1.17.1'), ('v2', v2)), git_image))
        units = [c for c in cases if (c / 'tma.service').exists()]
        if units:
            programs = {'v1': lab.work / 'tma-v1', 'v2': lab.work / 'tma-v2'}
            for who, where in (('v1', ROOT / 'contract' / 'agent-v1'), ('v2', ROOT / 'cmd' / 'tma')):
                subprocess.run(['go', 'build', '-o', programs[who], '.'], cwd=where, check=True, env={**os.environ, 'CGO_ENABLED': '0'})
            certificate_file(lab.work)
            programs['tls'] = (lab.work / 'tls.pem').read_text()
            box = f'tma610-units-{secrets.token_hex(3)}'
            tag = f'localhost/{box}'
            pod('build', '-q', '-t', tag, '-f', '-', lab.work, data=f'FROM {SYSTEMD}\nRUN apt-get update -qq && apt-get install -y -qq python3-minimal git\n'.encode())
            try:
                pod('run', '-d', '--name', box, '--systemd=always', '--network', 'none', tag)
                time.sleep(4)
                for case in units:
                    failed += report(case, unit_case(case, box, programs))
            finally:
                pod('rm', '-f', '-t', '2', box, check=False)
                pod('rmi', tag, check=False)
    return 1 if failed else 0


if __name__ == '__main__':
    sys.exit(main())
