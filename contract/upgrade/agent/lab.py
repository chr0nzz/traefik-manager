import json
import os
import re
import secrets
import signal
import subprocess
import sys
import tempfile
import time
from pathlib import Path

import requests

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
IMAGE = 'ghcr.io/chr0nzz/traefik-manager-agent'
MAIN_KEY = 'fixture-main-key-0123456789'
GIT_TOKEN = 'fixture-git-token-0123456789'
BASE = 'alpine:3.25.0'
GIT_PORT = 8080

GIT_SERVER = r'''
import base64, os, subprocess
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
WANT = 'Basic ' + base64.b64encode(('bot:' + os.environ['TOKEN']).encode()).decode()

class H(BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'

    def log_message(self, *a):
        pass

    def answer(self):
        if self.headers.get('Transfer-Encoding', '').lower() == 'chunked':
            body = b''
            while True:
                n = int(self.rfile.readline().strip() or b'0', 16)
                body += self.rfile.read(n)
                self.rfile.readline()
                if n == 0:
                    break
        else:
            body = self.rfile.read(int(self.headers.get('Content-Length') or 0))
        if self.headers.get('Authorization') != WANT:
            self.send_response(401)
            self.send_header('WWW-Authenticate', 'Basic realm="git"')
            self.send_header('Content-Length', '0')
            self.end_headers()
            return
        path, _, query = self.path.partition('?')
        env = {'PATH': os.environ['PATH'], 'GIT_PROJECT_ROOT': '/srv', 'GIT_HTTP_EXPORT_ALL': '1', 'REMOTE_USER': 'bot',
               'REQUEST_METHOD': self.command, 'PATH_INFO': path, 'QUERY_STRING': query, 'REMOTE_ADDR': '127.0.0.1',
               'CONTENT_TYPE': self.headers.get('Content-Type', ''), 'CONTENT_LENGTH': str(len(body)),
               'HTTP_CONTENT_ENCODING': self.headers.get('Content-Encoding', ''), 'GIT_CONFIG_GLOBAL': '/tmp/gitconfig'}
        out = subprocess.run(['git', 'http-backend'], input=body, env=env, capture_output=True).stdout
        head, _, rest = out.partition(b'\r\n\r\n')
        status, lines = 200, []
        for line in head.decode().split('\r\n'):
            name, _, value = line.partition(': ')
            if name.lower() == 'status':
                status = int(value.split()[0])
            elif name:
                lines.append((name, value))
        self.send_response(status)
        for name, value in lines:
            self.send_header(name, value)
        self.send_header('Content-Length', str(len(rest)))
        self.end_headers()
        self.wfile.write(rest)

    do_GET = do_POST = answer

ThreadingHTTPServer(('0.0.0.0', 8080), H).serve_forever()
'''


def sh(*args, check=True, data=None):
    r = subprocess.run([str(a) for a in args], input=data, capture_output=True)
    if check and r.returncode != 0:
        raise RuntimeError(f"{' '.join(map(str, args[:6]))}: {r.stderr.decode(errors='replace')[-2000:]}")
    return r.stdout.decode(errors='replace')


class Lab:
    def __init__(self):
        for sig in (signal.SIGTERM, signal.SIGINT):
            signal.signal(sig, lambda *_: sys.exit(1))
        self.id = 'tma610-' + secrets.token_hex(3)
        self.work = Path(tempfile.mkdtemp(prefix=self.id + '-'))
        self.names, self.images, self.count = [], [], 0
        sh('docker', 'network', 'create', '--internal', '--label', 'tma610=1', self.id)

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        for name in reversed(self.names):
            sh('docker', 'rm', '-f', '-v', name, check=False)
        sh('docker', 'network', 'rm', self.id, check=False)
        for image in self.images:
            sh('docker', 'rmi', image, check=False)
        sh('docker', 'run', '--rm', '--network', 'none', '-v', f'{self.work}:/w', BASE, 'sh', '-c', 'rm -rf /w/* /w/.[!.]*', check=False)
        self.work.rmdir()

    def build(self, name, dockerfile, context=None):
        tag = f'{self.id}-{name}'
        where = context or tempfile.mkdtemp(prefix='ctx-', dir=self.work)
        sh('docker', 'build', '-q', '-t', tag, '-f', '-', where, data=dockerfile.encode())
        self.images.append(tag)
        return tag

    def run(self, image, *args, alias='', env=None, mounts=(), command=(), name=''):
        self.count += 1
        name = f'{self.id}-{name or "c"}{self.count}'
        cmd = ['docker', 'run', '-d', '--name', name, '--label', 'tma610=1', '--network', self.id]
        if alias:
            cmd += ['--network-alias', alias]
        for k, v in (env or {}).items():
            cmd += ['-e', f'{k}={v}']
        for m in mounts:
            cmd += ['-v', m]
        self.names.append(name)
        sh(*cmd, *args, image, *command)
        return name

    def address(self, name):
        return json.loads(sh('docker', 'inspect', name))[0]['NetworkSettings']['Networks'][self.id]['IPAddress']

    def stop(self, name, wait=12):
        sh('docker', 'stop', '-t', wait, name)
        code = sh('docker', 'inspect', '-f', '{{.State.ExitCode}}', name).strip()
        logs = subprocess.run(['docker', 'logs', name], capture_output=True, text=True)
        sh('docker', 'rm', '-v', name)
        self.names.remove(name)
        return code, logs.stdout + logs.stderr

    def git_image(self):
        return self.build('git', f'FROM {BASE}\nRUN apk add --no-cache git git-daemon python3\n')

    def git_server(self, image, folder):
        folder.mkdir(exist_ok=True)
        (folder / 'server.py').write_text(GIT_SERVER)
        if not (folder / 'r.git').exists():
            sh('docker', 'run', '--rm', '--network', 'none', '-v', f'{folder}:/srv', image, 'sh', '-c',
               'git init -q --bare -b main /srv/r.git && cd /srv/r.git && git config http.receivepack true && '
               'tree=$(printf "backup\\n" | git hash-object -w --stdin | xargs -I{} printf "100644 blob {}\\tREADME.md\\n" | git mktree) && '
               'git update-ref refs/heads/main $(GIT_AUTHOR_NAME=Someone GIT_AUTHOR_EMAIL=someone@example.com GIT_COMMITTER_NAME=Someone '
               'GIT_COMMITTER_EMAIL=someone@example.com git commit-tree -m first $tree)')
        name = self.run(image, alias='git', env={'TOKEN': GIT_TOKEN}, mounts=[f'{folder}:/srv'], name='git',
                        command=['sh', '-c', "git config --file /tmp/gitconfig safe.directory '*' && exec python3 /srv/server.py"])
        end = time.time() + 20
        while time.time() < end:
            try:
                requests.get(f'http://{self.address(name)}:{GIT_PORT}/', timeout=1)
                return name
            except requests.RequestException:
                time.sleep(0.2)
        raise RuntimeError('git server did not start')

    def git(self, image, folder, *args):
        return sh('docker', 'run', '--rm', '--network', 'none', '-v', f'{folder}:/srv', image, 'git', '-c', 'safe.directory=*',
                  '-C', '/srv/r.git', *args)


class Agent:
    def __init__(self, lab, image, folder, single=False, puid='', extra=None):
        self.lab, self.folder = lab, folder
        env = {
            'TMA_API_KEY': MAIN_KEY, 'TRAEFIK_API_URL': 'http://traefik:8080', 'STATIC_CONFIG_PATH': '/etc/traefik/traefik.yml',
            'ACME_JSON_PATH': '/etc/traefik/acme.json', 'CONFIG_PATH': '/app/config/dynamic.yml' if single else '/app/config',
            'GIT_BACKUP_ENABLED': 'true', 'GIT_BACKUP_AUTO_PUSH': 'false', 'GIT_BACKUP_REPO': f'http://git:{GIT_PORT}/r.git',
            'GIT_BACKUP_USERNAME': 'bot', 'GIT_BACKUP_TOKEN': GIT_TOKEN, 'TMA_RATE_LIMIT': '0', **(extra or {}),
        }
        if puid:
            env.update(PUID=puid, PGID=puid)
        self.name = lab.run(image, env=env, name='agent', mounts=[f'{folder}/config:/app/config', f'{folder}/backups:/app/backups',
                                                                  f'{folder}/traefik:/etc/traefik'])
        self.base = f'http://{lab.address(self.name)}:8090'
        end = time.time() + 20
        while time.time() < end:
            try:
                self.version = requests.get(self.base + '/health', timeout=2).json()['version']
                return
            except (requests.RequestException, ValueError, KeyError):
                time.sleep(0.2)
        logs = subprocess.run(['docker', 'logs', self.name], capture_output=True, text=True)
        raise RuntimeError('agent did not start: ' + (logs.stdout + logs.stderr)[-1500:])

    def ask(self, method, path, body=None, key=MAIN_KEY):
        r = requests.request(method, self.base + path, json=body, headers={'X-Api-Key': key}, timeout=40)
        try:
            return r.status_code, r.json()
        except ValueError:
            return r.status_code, r.text[:300]

    def must(self, method, path, body=None, key=MAIN_KEY):
        status, answer = self.ask(method, path, body, key)
        if status != 200 or isinstance(answer, dict) and answer.get('ok') is False:
            raise RuntimeError(f'{method} {path}: {status} {answer}')
        return answer

    def stop(self, wait=12):
        return self.lab.stop(self.name, wait)


LIST = r'''
import hashlib, json, os, stat, sys
out = {}
for top, dirs, files in os.walk('/w'):
    for n in dirs + files:
        p = os.path.join(top, n)
        s = os.lstat(p)
        row = [oct(stat.S_IMODE(s.st_mode)), s.st_uid, s.st_gid]
        if stat.S_ISREG(s.st_mode):
            row += [s.st_mtime_ns, s.st_ino, hashlib.sha256(open(p, 'rb').read()).hexdigest()]
        out[os.path.relpath(p, '/w')] = row
print(json.dumps(out))
'''


def listing(git_image, folder):
    return json.loads(sh('docker', 'run', '--rm', '--network', 'none', '-v', f'{folder}:/w:ro', git_image, 'python3', '-c', LIST))


def newer(version, than):
    return tuple(int(x) for x in version.split('.')) >= tuple(int(x) for x in than.split('.'))


def scrub(text):
    return re.sub(r'\b[0-9a-f]{64}\b', '<key>', text.replace(MAIN_KEY, '<main key>').replace(GIT_TOKEN, '<git token>'))


def user():
    return os.getuid(), os.getgid()
