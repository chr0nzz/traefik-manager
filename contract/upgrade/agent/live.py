import hashlib
import json
import os
import socket
import ssl
import subprocess
import sys
import threading
import time

import requests
from check import v2_image
from generate import certificate
from lab import MAIN_KEY, ROOT, Lab, sh
from ruamel.yaml import YAML

requests.packages.urllib3.disable_warnings()
CALLER = 'tm_live_key_0123456789'
HOST_IMAGE = 'ghcr.io/chr0nzz/traefik-manager:1.17.1'
TRAEFIK = 'traefik:v3.8.3'
MANY = 400
INTERNAL = 4
STATIC = '''entryPoints:
  web: {address: ":80"}
  websecure: {address: ":443"}
api: {insecure: true}
ping: {}
log: {level: DEBUG}
providers:
  providersThrottleDuration: 100ms
  file: {directory: /dynamic, watch: true}
certificatesResolvers:
  letsencrypt:
    acme: {email: a@example.com, storage: /acme.json, caServer: "http://127.0.0.1:1/directory", httpChallenge: {entryPoint: web}}
'''
BACKEND = '''
import http.server
class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self):
        out = ("backend " + self.headers.get("X-Marked", "-")).encode()
        self.send_response(200); self.send_header("Content-Length", str(len(out))); self.end_headers(); self.wfile.write(out)
http.server.ThreadingHTTPServer(("0.0.0.0", 9000), H).serve_forever()
'''


def dynamic(marker='0'):
    rows = ''.join(f'    many{i}: {{rule: "Host(`many{i}.example.com`)", service: web, priority: {i + 1}}}\n' for i in range(MANY))
    return f'''# kept comment {marker}
http:
  routers:
    web: {{rule: "Host(`web.example.com`)", service: web, entryPoints: [web]}}
    secure: {{rule: "Host(`web.example.com`)", service: web, entryPoints: [websecure], tls: {{certResolver: letsencrypt}}}}
{rows}  services:
    web: {{loadBalancer: {{servers: [{{url: "http://backend:9000"}}]}}}}
'''


class Live:
    def __init__(self, lab, single_mount):
        self.lab, self.problems = lab, []
        self.dir = lab.work / ('one' if single_mount else 'folder')
        for sub in ('dynamic', 'backups', 'signals', 'host'):
            (self.dir / sub).mkdir(parents=True)
            (self.dir / sub).chmod(0o777)
        (self.dir / 'dynamic' / 'dynamic.yml').write_text(dynamic())
        (self.dir / 'traefik.yml').write_text(STATIC)
        cert, key = certificate()
        (self.dir / 'acme.json').write_text(json.dumps({'letsencrypt': {'Account': None, 'Certificates': [
            {'domain': {'main': 'web.example.com'}, 'certificate': cert, 'key': key, 'Store': 'default'}]}}))
        (self.dir / 'acme.json').chmod(0o600)
        self.backend = lab.run(self.python, alias='backend', name='backend', command=['python3', '-c', BACKEND])
        mounts = [f'{self.dir}/traefik.yml:/etc/traefik/traefik.yml:ro', f'{self.dir}/acme.json:/acme.json', f'{self.dir}/signals:/signals']
        mounts.append(f'{self.dir}/dynamic/dynamic.yml:/dynamic/dynamic.yml:ro' if single_mount else f'{self.dir}/dynamic:/dynamic:ro')
        self.traefik = lab.run(TRAEFIK, '--restart', 'unless-stopped', '--health-interval', '2s', '--health-cmd',
                               '[ ! -f /signals/restart.sig ] || (rm /signals/restart.sig && kill -TERM 1)', alias='traefik', name='traefik', mounts=mounts)
        self.agent = lab.run(self.image, alias='agent', name='agent', env={
            'TMA_API_KEY': MAIN_KEY, 'TRAEFIK_API_URL': 'http://traefik:8080', 'CONFIG_PATH': '/dynamic', 'STATIC_CONFIG_PATH': '/etc/traefik/traefik.yml',
            'ACME_JSON_PATH': '/etc/traefik/acme.json', 'RESTART_METHOD': 'poison-pill', 'SIGNAL_FILE_PATH': '/signals/restart.sig', 'TMA_RATE_LIMIT': '0',
            'TMA_RESTART_LIMIT': '0', 'TMA_RESTART_TOTAL_LIMIT': '0'},
            mounts=[(f'{self.dir}/dynamic/dynamic.yml:/dynamic/dynamic.yml' if single_mount else f'{self.dir}/dynamic:/dynamic'), f'{self.dir}/backups:/app/backups',
                    f'{self.dir}/traefik.yml:/etc/traefik/traefik.yml', f'{self.dir}/acme.json:/etc/traefik/acme.json', f'{self.dir}/signals:/signals'])
        digest = hashlib.sha256(CALLER.encode()).hexdigest()
        (self.dir / 'host' / 'manager.yml').write_text(
            "setup_complete: true\nauth_enabled: true\npassword_hash: '$2b$04$UVymuUNyLo8EqbQuNqOVfOTcHlV0mmSsRgppGGOnSS08bB1kHDKBS'\nsession_epoch: 2\ntraefik_api_url: http://127.0.0.1:1\n"
            f"domains: [example.com]\ncert_resolver: letsencrypt\napi_keys:\n- {{id: k1, name: t, hash: 'sha256:{digest}', preview: x, created_at: '2025-12-01 10:00'}}\n")
        (self.dir / 'host' / 'agents.yml').write_text(f"agents:\n- {{id: a1, name: edge, url: 'http://agent:8090', api_key: {MAIN_KEY}}}\n")
        (self.dir / 'host' / 'dynamic.yml').write_text('http: {}\n')
        self.host = lab.run(HOST_IMAGE, '--entrypoint', '/tm', '-w', '/src', alias='host', name='host', env={
            'SETTINGS_PATH': '/app/config/manager.yml', 'CONFIG_PATHS': '/app/config/dynamic.yml', 'TM_APP_DIR': '/src', 'GUNICORN_BIND': '0.0.0.0:5000',
            'COOKIE_SECURE': 'false'}, mounts=[f'{lab.work}/src:/src:ro', f'{lab.work}/tm:/tm:ro', f'{self.dir}/host:/app/config'])
        self.wait_for('host', lambda: requests.get(self.url('/api/health'), timeout=2).status_code < 500, 60)
        self.wait_for('agent', lambda: self.call('GET', '/api/agents/a1/health').json().get('ok'), 30)
        self.wait_for('Traefik', lambda: self.routers() >= MANY + 2, 30)

    def url(self, path):
        return f'http://{self.lab.address(self.host)}:5000{path}'

    def wait_for(self, what, ready, limit=15):
        end, last = time.time() + limit, None
        while time.time() < end:
            try:
                if ready():
                    return True
            except (requests.RequestException, OSError, KeyError, ValueError) as e:
                last = e
            time.sleep(0.1)
        self.problems.append(f'{what}: not within {limit} s ({last})')
        return False

    def call(self, method, path, body=None, form=None):
        return requests.request(method, self.url(path), json=body, data=form, headers={'X-Api-Key': CALLER, 'X-Requested-With': 'fetch'}, timeout=60)

    def must(self, what, method, path, body=None, form=None):
        r = self.call(method, path, body, form)
        if r.status_code != 200 or r.json().get('ok') is False:
            self.problems.append(f'{what}: {r.status_code} {r.text[:300]}')
        return r

    def routers(self):
        address = self.lab.address(self.traefik)
        r = requests.get(f'http://{address}:8080/api/overview', timeout=3).json()['http']['routers']
        if r.get('errors'):
            self.problems.append(f'Traefik reports {r["errors"]} broken routers')
        return r['total'] - INTERNAL

    def ask(self, host):
        scheme = 'http' if host.startswith('web.') else 'https'
        return requests.get(f'{scheme}://{self.lab.address(self.traefik)}/', headers={'Host': host}, timeout=3, verify=False)

    def certificate(self):
        ctx = ssl.create_default_context()
        ctx.check_hostname, ctx.verify_mode = False, ssl.CERT_NONE
        with socket.create_connection((self.lab.address(self.traefik), 443), timeout=3) as s, ctx.wrap_socket(s, server_hostname='web.example.com') as t:
            return b'TRAEFIK DEFAULT CERT' not in t.getpeercert(binary_form=True)

    def logs(self, name):
        r = subprocess.run(['docker', 'logs', name], capture_output=True, text=True)
        return r.stdout + r.stderr

    def started(self):
        return json.loads(sh('docker', 'inspect', self.traefik))[0]['State']['StartedAt']

    def steps(self):
        route = {'serviceName': 'fresh', 'subdomain': 'fresh', 'domain': 'example.com', 'targetIp': 'backend', 'targetPort': '9000', 'protocol': 'http', 'scheme': 'http',
                 'entryPoints': 'websecure', 'agent_id': 'a1', 'configFile': 'dynamic.yml'}
        assert self.ask('fresh.example.com').status_code == 404 and self.ask('web.example.com').text == 'backend -'
        self.must('route save', 'POST', '/save', form=route)
        self.wait_for('the new route', lambda: self.ask('fresh.example.com').text == 'backend -')
        self.must('middleware save', 'POST', '/save-middleware', form={'middlewareName': 'mark', 'configFile': 'dynamic.yml', 'agent_id': 'a1',
                                                                      'middlewareContent': 'headers:\n  customRequestHeaders:\n    X-Marked: "yes"\n'})
        proxy = '/api/agents/proxy/a1/'
        raw = self.call('GET', proxy + 'routes/fresh/raw').json()
        text = YAML(typ='safe').load(raw['raw'])
        text['http']['routers']['fresh']['middlewares'] = ['mark']
        self.must('raw save', 'POST', proxy + 'routes/fresh/raw', {'content': json.dumps(text), 'fingerprints': raw.get('fingerprints') or {}})
        self.wait_for('the middleware', lambda: self.ask('fresh.example.com').text == 'backend yes')
        time.sleep(1.1)
        kept = self.must('backup', 'POST', proxy + 'backup/create', {})
        assert kept.status_code == 200
        self.must('route delete', 'POST', '/delete/dynamic.yml::fresh', form={'agent_id': 'a1'})
        self.wait_for('the route is gone', lambda: self.ask('fresh.example.com').status_code == 404)
        time.sleep(1.1)
        names = [b['name'] for b in self.call('GET', proxy + 'backups').json()['backups'] if b['name'].startswith('dynamic.yml.')]
        with_route = next(n for n in sorted(names, reverse=True) if 'fresh' in (self.dir / 'backups' / 'backups' / n).read_text())
        self.must('restore', 'POST', proxy + 'restore/' + with_route, {})
        self.wait_for('the restored route', lambda: self.ask('fresh.example.com').text == 'backend yes')
        self.wait_for('the certificate', self.certificate)
        before = self.started()
        r = self.must('certificate delete', 'POST', '/api/certs/delete', {'server': 'a1', 'certs': [{'resolver': 'letsencrypt', 'main': 'web.example.com'}]})
        if not r.json().get('restarted'):
            self.problems.append(f'certificate delete did not restart: {r.text[:200]}')
        self.wait_for('Traefik restarted after the certificate', lambda: self.started() != before, 40)
        self.wait_for('Traefik is back', lambda: self.routers() >= MANY + 3, 40)
        self.wait_for('the certificate is gone', lambda: not self.certificate())
        before = self.started()
        self.must('restart', 'POST', proxy + 'static/restart', {})
        self.wait_for('Traefik restarted', lambda: self.started() != before, 40)
        self.wait_for('Traefik is back again', lambda: self.routers() >= MANY + 3, 40)
        self.wait_for('the route after the restart', lambda: self.ask('fresh.example.com').text == 'backend yes')

    def storm(self, saves):
        stop, seen = threading.Event(), {'samples': [], 'reads': 0, 'short': 0, 'low': 0, 'asked': 0}
        path = self.dir / 'dynamic' / 'dynamic.yml'

        def read():
            while not stop.is_set():
                text = path.read_text()
                seen['reads'] += 1
                bad = not text.rstrip('\n').endswith('backend:9000"}]}}') or not text.startswith('# kept')
                seen['short'] += bad
                if bad and len(seen['samples']) < 3:
                    seen['samples'].append(f'{len(text)} bytes, {text[:20]!r} ... {text[-40:]!r}')

        def count():
            while not stop.is_set():
                try:
                    seen['low'] += self.routers() != MANY + 2
                    seen['asked'] += 1
                except requests.RequestException as e:
                    self.problems.append(f'Traefik: {e}')

        self.must('level', 'POST', '/api/agents/proxy/a1/configs', {'name': 'dynamic.yml', 'content': dynamic('start')})
        self.wait_for('the start of the storm', lambda: self.routers() == MANY + 2)
        time.sleep(1)
        threads = [threading.Thread(target=f, daemon=True) for f in (read, read, count)]
        for t in threads:
            t.start()
        size = len(self.logs(self.traefik))
        for i in range(saves):
            r = requests.post(f'http://{self.lab.address(self.agent)}:8090/api/configs', json={'name': 'dynamic.yml', 'content': dynamic(str(i) * (1 + i % 50))},
                              headers={'X-Api-Key': MAIN_KEY}, timeout=30)
            if r.status_code != 200:
                self.problems.append(f'save {i}: {r.status_code} {r.text[:200]}')
        time.sleep(2)
        stop.set()
        for t in threads:
            t.join(10)
        seen['loads'] = self.logs(self.traefik)[size:].count('Configuration received')
        return seen

    def check_logs(self):
        for line in self.logs(self.traefik).splitlines():
            low = line.lower()
            if 'acme' not in low and ('ERR' in line or 'error' in low) and ('file' in low and ('provider' in low or 'yaml' in low or 'dynamic' in low)):
                self.problems.append('Traefik log: ' + line[:300])
        for name in (self.agent, self.host):
            for line in self.logs(name).splitlines():
                if MAIN_KEY in line or CALLER in line:
                    self.problems.append(f'{name}: a key is in the log')
                if 'panic' in line or 'Traceback' in line:
                    self.problems.append(f'{name}: {line[:300]}')

    def close(self):
        for name in (self.host, self.agent, self.traefik, self.backend):
            sh('docker', 'rm', '-f', '-v', name, check=False)
            if name in self.lab.names:
                self.lab.names.remove(name)


def main():
    saves = int(sys.argv[1]) if len(sys.argv) > 1 else 90
    kinds = {'folder': (False,), 'file': (True,)}.get(sys.argv[2] if len(sys.argv) > 2 else '', (False, True))
    failed = 0
    with Lab() as lab:
        Live.python, Live.image = lab.git_image(), v2_image(lab)
        src = lab.work / 'src'
        src.mkdir()
        packed = subprocess.run(['git', 'archive', 'HEAD', 'static', 'locale'], cwd=ROOT, check=True, capture_output=True).stdout
        subprocess.run(['tar', 'x', '-C', src], input=packed, check=True)
        subprocess.run(['go', 'build', '-o', lab.work / 'tm', './cmd/traefik-manager'], cwd=ROOT, check=True, env={**os.environ, 'CGO_ENABLED': '0'})
        for single in kinds:
            live = Live(lab, single)
            try:
                live.steps()
                seen = live.storm(saves)
                live.check_logs()
                kind = 'one mounted file' if single else 'mounted folder'
                print(f'{kind}: {saves} saves, {seen["reads"]} reads, {seen["short"]} half files, {seen["loads"]} loads by Traefik, '
                      f'{seen["asked"]} looks at the router count, {seen["low"]} wrong. {" | ".join(seen["samples"])} ' + ('; '.join(live.problems) if live.problems else 'ok'), flush=True)
                failed += bool(live.problems or seen['short'] and not single or seen['low'])
            finally:
                if live.problems:
                    print(live.logs(live.host)[-1500:], live.logs(live.agent)[-1500:])
                live.close()
    return 1 if failed else 0


if __name__ == '__main__':
    sys.exit(main())
