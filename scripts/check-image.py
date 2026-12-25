import argparse
import base64
import datetime
import hashlib
import hmac
import importlib.util
import io
import json
import pathlib
import re
import struct
import subprocess
import sys
import tarfile
import tempfile
import time

ROOT = pathlib.Path(__file__).resolve().parents[1]
FIXTURE = ROOT / 'contract' / 'upgrade' / 'fixtures' / '1.17.1'
V1 = 'ghcr.io/chr0nzz/traefik-manager:1.17.1'
PACKAGES = {'git', 'ca-certificates', 'curl', 'tzdata', 'su-exec'}
NAMES = {'flask', 'gunicorn', 'python', 'python3'}
PROGRAM = b'path\tgithub.com/chr0nzz/traefik-manager/cmd/traefik-manager\n'
MARKER = 'app/core/docker_api.py'
FILES = {
    '.dockerenv', 'dev/console', 'etc/hostname', 'etc/hosts', 'etc/resolv.conf', 'etc/apk/arch', 'etc/apk/repositories', 'etc/apk/world',
    'lib/apk/db/installed', 'lib/apk/db/lock', 'lib/apk/db/scripts.tar.gz', 'lib/apk/db/triggers', 'var/log/apk.log',
    'usr/local/bin/traefik-manager', 'app/scripts/docker-entrypoint.sh', MARKER,
}
FOLDERS = {'app', 'app/backups', 'app/config', 'app/core', 'app/locale', 'app/scripts', 'app/static', 'dev/pts', 'dev/shm'}
STATIC = ('.css', '.html', '.ico', '.js', '.json', '.md', '.png', '.svg', '.ttf', '.webmanifest', '.woff2', '.yaml')
NOTICES = (
    'phosphor/LICENSE', 'dagre-LICENSE', 'monaco/LICENSE', 'monaco/ThirdPartyNotices.txt', 'monaco-themes/LICENSE', 'scalar/LICENSE',
    'scalar/THIRD_PARTY_NOTICES', 'fonts/inter/LICENSE', 'fonts/jetbrains-mono/LICENSE', 'fonts/TwemojiCountryFlags-LICENSE.md',
)
CATALOGUE = re.compile(r'app/locale/(?:LINGUAS|messages\.pot|[A-Za-z_]+/LC_MESSAGES/messages\.po)')
CONFIG = {
    'Entrypoint': ['/app/scripts/docker-entrypoint.sh'], 'Cmd': ['traefik-manager'], 'User': '', 'WorkingDir': '/app',
    'ExposedPorts': {'5000/tcp': {}},
}
VARIABLES = {
    'CERT_RESOLVER': 'cloudflare', 'DOMAINS': 'example.com', 'TRAEFIK_API_URL': 'http://traefik:8080', 'HOME': '/tmp', 'LANG': 'C.UTF-8',
}
READY = 'Traefik Manager: Server is UP and Ready'
OLD_COMMANDS = {
    'the command of v1': ['gunicorn', '--config', '/app/gunicorn.conf.py', 'app:app'],
    'own settings': ['gunicorn', '--bind', '0.0.0.0:5000', '--workers', '2', '--threads', '4', '--timeout', '120', '--access-logfile', '-', 'app:app'],
    'through a shell': ['sh', '-c', 'exec gunicorn -b 0.0.0.0:5000 -w 4 app:app'],
}
HASH_LINE = "import bcrypt; print(bcrypt.hashpw(b'yournewpassword', bcrypt.gensalt()).decode())"

spec = importlib.util.spec_from_file_location('agent_image', ROOT / 'scripts' / 'check-agent-image.py')
agent_image = importlib.util.module_from_spec(spec)
spec.loader.exec_module(agent_image)


class Wrong(Exception):
    pass


def need(ok, text):
    if not ok:
        raise Wrong(text)


def docker(*args, check=True, limit=300, data=None):
    done = subprocess.run(['docker', *args], capture_output=True, timeout=limit, input=data)
    if check and done.returncode:
        raise Wrong(f"docker {' '.join(args[:4])}: {done.stderr.decode(errors='replace').strip()[-1500:]}")
    return done


def one_time_code(secret):
    key = base64.b32decode(secret.upper() + '=' * (-len(secret) % 8))
    mac = hmac.new(key, struct.pack('>Q', int(time.time() // 30)), hashlib.sha1).digest()
    at = mac[-1] & 0x0F
    return '%06d' % ((struct.unpack('>I', mac[at:at + 4])[0] & 0x7FFFFFFF) % 1000000)


def content_problems(archive):
    def read(name):
        try:
            return archive.extractfile(name).read()
        except (KeyError, AttributeError):
            return b''

    found = []
    owned, packages = agent_image.installed(read('lib/apk/db/installed').decode())
    asked = set(read('etc/apk/world').decode().split())
    if asked != PACKAGES | agent_image.BASE_PACKAGES:
        found.append(f'packages asked for: {sorted(asked ^ (PACKAGES | agent_image.BASE_PACKAGES))} differ')
    found += [f'package {p} is installed' for p in sorted(packages) if p.startswith(agent_image.REFUSED_PACKAGES)]
    names = set()
    for member in archive:
        name = member.name.rstrip('/')
        names.add(name)
        if member.mode & 0o6000:
            found.append(f'{name} runs with the rights of its owner')
        if name.endswith(('.py', '.pyc', '.mo')) and name != MARKER:
            found.append(f'{name} belongs to v1')
        if name in owned:
            continue
        if member.issym():
            known = member.linkname == '/bin/busybox' or name.startswith('etc/ssl/certs/') or \
                (name.startswith('usr/local/bin/') and name.rsplit('/', 1)[1] in NAMES and member.linkname == 'traefik-manager')
        elif member.isdir():
            known = name in FOLDERS or name.startswith(('app/static/', 'app/locale/'))
        else:
            known = name in FILES or CATALOGUE.fullmatch(name) or name.startswith('app/static/vendor/') or \
                (name.startswith('app/static/') and name.endswith(STATIC))
        if not known:
            found.append(f'{name} does not belong in the image')
        if member.isfile() and member.mode & 0o022:
            found.append(f'{name} can be changed by everyone')
        if name.startswith('app/') and not member.issym() and not member.mode & (0o005 if member.isdir() else 0o004) == (0o005 if member.isdir() else 0o004):
            found.append(f'{name} cannot be read by a plain user')
    for name in ('app/static/css/tailwind.css', 'app/static/vendor/phosphor.css', 'app/static/vendor/monaco/vs/loader.js', 'app/static/vendor/fonts/inter.css',
                 'app/static/vendor/scalar/standalone.js', 'app/locale/de/LC_MESSAGES/messages.po', *(f'usr/local/bin/{n}' for n in NAMES),
                 *(f'app/static/vendor/{n}' for n in NOTICES)):
        if name not in names:
            found.append(f'{name} is missing')
    if PROGRAM not in read('usr/local/bin/traefik-manager'):
        found.append('usr/local/bin/traefik-manager is not built from ./cmd/traefik-manager')
    if read('app/scripts/docker-entrypoint.sh') != (ROOT / 'scripts' / 'docker-entrypoint.sh').read_bytes():
        found.append('the entrypoint is not scripts/docker-entrypoint.sh')
    if not re.search(rb'(?m)^def restart\(container\b', read(MARKER)):
        found.append(f'{MARKER}: released versions of tm do not find the restart support')
    return found


def config_problems(config):
    found = [f'{key} is {config.get(key)!r}, not {want!r}' for key, want in CONFIG.items() if (config.get(key) or type(want)()) != want]
    have = dict(entry.split('=', 1) for entry in config.get('Env') or [])
    have.pop('PATH', '')
    if have != VARIABLES:
        found.append(f'the image sets {have}, not {VARIABLES}')
    if (config.get('Healthcheck') or {}).get('Test') != ['CMD', 'traefik-manager', 'healthcheck']:
        found.append('the health check is not the command of the program')
    if (config.get('Labels') or {}).get('org.opencontainers.image.source') != 'https://github.com/chr0nzz/traefik-manager':
        found.append('the labels are missing')
    return found


def image_problems(image, platform):
    box = docker('create', *(['--platform', platform] if platform else []), image).stdout.decode().strip()
    try:
        config = json.loads(docker('inspect', box).stdout)[0]['Config']
        archive = tarfile.open(fileobj=io.BytesIO(docker('export', box).stdout))
    finally:
        docker('rm', '-f', box)
    return content_problems(archive) + config_problems(config)


class Lab:
    def __init__(self, image, v1, prefix):
        self.image, self.v1, self.prefix, self.made, self.count = image, v1, prefix, [], 0

    def name(self):
        self.count += 1
        return f'{self.prefix}-{self.count}'

    def __enter__(self):
        return self

    def __exit__(self, *_):
        for kind, name in reversed(self.made):
            docker(*{'box': ('rm', '-f'), 'volume': ('volume', 'rm', '-f')}[kind], name, check=False)

    def volume(self, owner='0:0', files=None):
        name = self.name()
        docker('volume', 'create', name)
        self.made.append(('volume', name))
        box = self.name()
        self.made.append(('box', box))
        docker('create', '--name', box, '--network', 'none', '-v', f'{name}:/v', '--entrypoint', 'chown', self.image, '-R', owner, '/v')
        if files:
            docker('cp', f'{files}/.', f'{box}:/v')
        docker('start', '-a', box)
        docker('rm', '-f', box)
        return name

    def box(self, *options, command=(), image=None, put=()):
        name = self.name()
        self.made.append(('box', name))
        docker('create', '--network', 'none', '--name', name, *options, image or self.image, *command)
        for path, target in put:
            docker('cp', path, f'{name}:{target}')
        docker('start', name)
        return Box(name)


class Box:
    def __init__(self, name):
        self.name = name

    def state(self):
        return json.loads(docker('inspect', self.name).stdout)[0]['State']

    def log(self):
        done = docker('logs', self.name)
        return (done.stdout + done.stderr).decode(errors='replace')

    def ready(self, line=READY, health=True):
        for _ in range(300):
            state = self.state()
            need(state['Running'], f"stopped with {state['ExitCode']}: {self.log()[-1500:]}")
            if line in self.log() and (not health or state['Health']['Status'] == 'healthy'):
                return self
            need(state['Health']['Status'] != 'unhealthy', f"the health check fails: {state['Health']['Log'][-1:]}")
            time.sleep(0.2)
        raise Wrong(f"not ready: {state['Health']} {self.log()[-1500:]}")

    def run(self, *command, data=None, check=True, options=()):
        return docker('exec', *options, *(['-i'] if data is not None else []), self.name, *command, data=data, check=check)

    def text(self, *command):
        return self.run(*command).stdout.decode().strip()

    def user(self):
        status = self.text('cat', '/proc/1/status')
        return tuple(re.search(rf'(?m)^{k}:\t(\d+)', status).group(1) for k in ('Uid', 'Gid'))

    def owner(self, path):
        return self.text('stat', '-c', '%u:%g %a', path)

    def ask(self, path, **form):
        fields = [x for k, v in form.items() for x in ('--data-urlencode', f'{k}={v}')]
        out = self.text('curl', '-s', '-b', '/tmp/jar', '-c', '/tmp/jar', '-w', '\n%{http_code} %{redirect_url}', *fields, f'http://127.0.0.1:5000{path}')
        body, _, last = out.rpartition('\n')
        code, _, target = last.partition(' ')
        return int(code), target.removeprefix('http://127.0.0.1:5000'), body

    def sign_in(self, password, otp=''):
        self.run('rm', '-f', '/tmp/jar')
        for path, fields in (('/login', {'password': password}), ('/login/otp', {'code': otp and one_time_code(otp)})):
            token = re.search(r'name="csrf_token"[^>]*value="([^"]+)"', self.ask(path)[2])
            code, target, _ = self.ask(path, csrf_token=token.group(1), **fields)
            if target != '/login/otp':
                return code == 302 and not target.startswith('/login')
        return False

    def stop(self):
        began = time.monotonic()
        docker('stop', '-t', '20', self.name)
        took, code = time.monotonic() - began, self.state()['ExitCode']
        need(code == 0, f'SIGTERM ends it with {code}')
        need(took < 15, f'SIGTERM takes {took:.0f} s')


def first_password(box):
    found = re.findall(r'  Password: (\S+)', box.log())
    need(len(found) == 1, f'{len(found)} first passwords in the log')
    return found[0]


def as_root(lab):
    box = lab.box().ready()
    need(box.user() == ('0', '0'), f'runs as {box.user()}')
    need(box.sign_in(first_password(box)), 'the first password does not sign in')
    need(box.owner('/app/config/manager.yml') == '0:0 600', box.owner('/app/config/manager.yml'))
    box.stop()


def as_puid(lab):
    config, backups = lab.volume(), lab.volume()
    for path in (config, backups):
        docker('run', '--rm', '--network', 'none', '--name', lab.name(), '-v', f'{path}:/v', '--entrypoint', 'chown', lab.image, '1234:2345', '/v')
    box = lab.box('-e', 'PUID=1234', '-e', 'PGID=2345', '-v', f'{config}:/app/config:nocopy', '-v', f'{backups}:/app/backups:nocopy').ready()
    need(box.user() == ('1234', '2345'), f'runs as {box.user()}')
    need(box.owner('/app/config/manager.yml') == '1234:2345 600', box.owner('/app/config/manager.yml'))
    done = box.run('flask', 'reset-password', '--stdin', data=b'image-check-password\n')
    need(b'image-check-password' not in done.stdout + done.stderr, 'the password is shown')
    need(box.owner('/app/config/manager.yml') == '1234:2345 600', f"after a reset: {box.owner('/app/config/manager.yml')}")
    need(box.sign_in('image-check-password'), 'the new password does not sign in')
    box.stop()


def as_plain_user(lab):
    config, backups = lab.volume('1000:1000'), lab.volume('1000:1000')
    box = lab.box('--user', '1000:1000', '-v', f'{config}:/app/config:nocopy', '-v', f'{backups}:/app/backups:nocopy').ready()
    need(box.user() == ('1000', '1000'), f'runs as {box.user()}')
    need(box.sign_in(first_password(box)), 'the first password does not sign in')
    box.stop()


def read_only(lab):
    for options, owner in (((), '0:0'), (('--user', '1000:1000'), '1000:1000')):
        config, backups = lab.volume(owner), lab.volume(owner)
        box = lab.box('--read-only', '--tmpfs', '/tmp', '--cap-drop', 'ALL', '--security-opt', 'no-new-privileges', *options,
                      '-v', f'{config}:/app/config:nocopy', '-v', f'{backups}:/app/backups:nocopy').ready()
        need(box.sign_in(first_password(box)), 'the first password does not sign in')
        need(' ERROR' not in box.log() and '[ERROR]' not in box.log(), box.log()[-1500:])
        box.stop()


def reset(lab):
    box = lab.box().ready()
    for name in ('flask', 'traefik-manager'):
        out = box.text(name, 'reset-password')
        temporary = re.search(r'New temporary password: (\S+)', out)
        need(temporary and box.sign_in(temporary.group(1)), f'{name} reset-password: {out}')
        chosen = f'{name}-chosen-1'
        box.run(name, 'reset-password', '--stdin', data=chosen.encode())
        need(box.sign_in(chosen) and not box.sign_in(temporary.group(1)), f'{name} reset-password --stdin')
    need('--stdin' in box.text('flask', 'reset-password', '--help'), 'tm looks for --stdin in the help')
    need(box.run('flask', 'run', check=False).returncode == 2, 'flask knows more than the reset')


def hashes(lab):
    box = lab.box().ready(health=False)
    done = box.run('traefik-manager', 'hash-password', '--stdin', data=b'image-check-password\n')
    need(re.fullmatch(rb'\$2b\$12\$[./A-Za-z0-9]{53}\n', done.stdout) and not done.stderr, repr(done))
    done = box.run('traefik-manager', 'hash-password', 'image-check-password', check=False)
    need(done.returncode == 2 and not done.stdout and b'image-check-password' not in done.stderr, repr(done))
    for name in ('python', 'python3'):
        done = box.run(name, '-c', HASH_LINE, check=False)
        need(done.returncode == 1 and not done.stdout and b'traefik-manager hash-password' in done.stderr, repr(done))


def old_commands(lab):
    for what, command in OLD_COMMANDS.items():
        box = lab.box('-e', 'WEB_CONCURRENCY=4', '-e', 'GUNICORN_THREADS=8', command=command).ready()
        log = box.log()
        need(log.count("The start command 'gunicorn' is not needed") == 1, f'{what}: {log[:1500]}')
        need(log.count('Set and without effect since version 2: GUNICORN_THREADS, WEB_CONCURRENCY') == 1, f'{what}: {log[:1500]}')
        need(box.text('cat', '/proc/1/cmdline').startswith('gunicorn'), f'{what}: another process has number 1')
        box.stop()
    box = lab.box(command=['gunicorn', '--certfile', '/c.pem', '--keyfile', '/k.pem', 'app:app'])
    need(docker('wait', box.name).stdout.strip() == b'1' and 'cannot read the certificate' in box.log(), box.log())
    need(READY not in box.log(), 'serves something without the certificate')
    with tempfile.TemporaryDirectory() as folder:
        subprocess.run(['openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '2', '-subj', '/CN=localhost', '-keyout', f'{folder}/k.pem',
                        '-out', f'{folder}/c.pem'], check=True, capture_output=True)
        certs = lab.volume(files=folder)
    box = lab.box('-v', f'{certs}:/certs:ro', command=['gunicorn', '--certfile', '/certs/c.pem', '--keyfile', '/certs/k.pem', 'app:app']).ready()
    need(box.text('curl', '-sk', '-o', '/dev/null', '-w', '%{http_code}', 'https://127.0.0.1:5000/login') == '200', 'no HTTPS')
    need(box.text('curl', '-s', '-o', '/dev/null', '-w', '%{http_code}', 'http://127.0.0.1:5000/login') == '400', 'answers without HTTPS')
    need('handshake error' not in box.log(), 'the health check fills the log')
    box.stop()


OWN_CONFIG = "import multiprocessing\nworkers = multiprocessing.cpu_count()\nbind = ['0.0.0.0:8443']\ncertfile = 'c.pem'\nkeyfile = 'k.pem'\nca_certs = 'ca.pem'\n" \
    "cert_reqs = ssl.CERT_REQUIRED\nchdir = '/certs'\npythonpath = '/app'\n"


def certificates(folder):
    def openssl(*args):
        subprocess.run(['openssl', *args], check=True, capture_output=True, cwd=folder)

    openssl('req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '2', '-subj', '/CN=lab', '-keyout', 'ca.key', '-out', 'ca.pem')
    for name in ('c', 'client'):
        key = 'k.pem' if name == 'c' else 'client.key'
        openssl('req', '-newkey', 'rsa:2048', '-nodes', '-subj', f'/CN={name}', '-keyout', key, '-out', f'{name}.csr')
        openssl('x509', '-req', '-in', f'{name}.csr', '-CA', 'ca.pem', '-CAkey', 'ca.key', '-CAcreateserial', '-days', '2', '-out', f'{name}.pem')


def asks_for_a_certificate(box, what):
    def code(*options, scheme='https'):
        return box.run('curl', '-sk', '-o', '/dev/null', '-w', '%{http_code}', *options, f'{scheme}://127.0.0.1:8443/login', check=False).stdout.decode()

    need(code('--cert', '/certs/client.pem', '--key', '/certs/client.key') == '200', f'{what}: no answer with a certificate: {box.log()[-1500:]}')
    need(code() == '000', f'{what}: an answer without a certificate')
    need(code(scheme='http') in ('000', '400'), f'{what}: an answer without HTTPS')
    need(box.run('curl', '-s', '-o', '/dev/null', 'http://127.0.0.1:5000/', check=False).returncode == 7, f'{what}: another port is open')


def own_config_files(lab):
    with tempfile.TemporaryDirectory() as name:
        folder = pathlib.Path(name)
        certificates(folder)
        (folder / 'own.py').write_text('import ssl\n' + OWN_CONFIG)
        (folder / 'computed.py').write_text(OWN_CONFIG.replace("'c.pem'", "'c' + '.pem'"))
        (folder / 'hook.py').write_text(OWN_CONFIG + 'def ssl_context(config, factory):\n    return factory()\n')
        certs = lab.volume(files=folder)
        mount, own, shipped = ('-v', f'{certs}:/certs:ro'), folder / 'own.py', '/app/gunicorn.conf.py'
        ways = {
            '--config': {'command': ['gunicorn', '--config', '/certs/own.py', 'app:app']},
            'file:': {'command': ['gunicorn', '-c', 'file:/certs/own.py', 'app:app']},
            'GUNICORN_CMD_ARGS': {'options': ('-e', 'GUNICORN_CMD_ARGS=--config /certs/own.py'), 'command': ['gunicorn', 'app:app']},
            'GUNICORN_CMD_ARGS alone': {'options': ('-e', 'GUNICORN_CMD_ARGS=--bind 0.0.0.0:8443 --certfile /certs/c.pem --keyfile /certs/k.pem --ca-certs /certs/ca.pem --cert-reqs 2')},
            'the folder it starts in': {'command': ['gunicorn', 'app:app'], 'put': [(own, shipped)]},
            'mounted over the shipped one': {'put': [(own, shipped)]},
        }
        for what, way in ways.items():
            for image in filter(None, (lab.v1, lab.image)):
                box = lab.box(*mount, *way.get('options', ()), command=way.get('command', ()), put=way.get('put', ()), image=image)
                box.ready(line='Server is UP', health=False)
                asks_for_a_certificate(box, f'{what} with {image}')
                docker('rm', '-f', box.name)
        for name, words in {'computed.py': ('line 4', '--certfile'), 'hook.py': ('line 10', 'ssl_context'), 'none.py': ('no such file', '--certfile')}.items():
            box = lab.box(*mount, command=['gunicorn', '-c', f'/certs/{name}', 'app:app'])
            need(docker('wait', box.name).stdout.strip() == b'2' and all(w in box.log() for w in (f'/certs/{name}', *words)), f'{name}: {box.log()}')
            need('Listening' not in box.log(), f'{name}: it listens')


def upgrade_live(lab):
    if not lab.v1:
        return
    for options, owner in (((), '0:0'), (('-e', 'PUID=1000', '-e', 'PGID=1000'), '1000:1000')):
        config, backups = lab.volume(owner), lab.volume(owner)
        volumes = ('-v', f'{config}:/app/config:nocopy', '-v', f'{backups}:/app/backups:nocopy')
        old = lab.box(*options, *volumes, image=lab.v1)
        old.ready(line='Server is UP', health=False)
        password = first_password(old)
        need(old.sign_in(password), 'v1 does not take its own password')
        docker('stop', old.name)
        need(b'password_hash:' in docker('cp', f'{old.name}:/app/config/manager.yml', '-').stdout, 'v1 wrote no manager.yml')
        docker('rm', '-f', old.name)
        new = lab.box(*options, *volumes).ready()
        need(new.sign_in(password), 'the password of v1 does not sign in')
        need(new.owner('/app/config/manager.yml') == f'{owner} 600', new.owner('/app/config/manager.yml'))
        need(new.text('head', '-c', '1', '/app/config/manager.yml') == '{', 'manager.yml is not JSON')
        need('password_hash:' in new.text('cat', '/app/config/manager.yml.before-json'), 'the old file is not kept')
        need(new.owner('/app/config/manager.yml.before-json') == f'{owner} 600', new.owner('/app/config/manager.yml.before-json'))
        need('AUTO-GENERATED' not in new.log(), 'a new first password')
        new.stop()


def upgrade_fixture(lab):
    known = json.loads((FIXTURE / 'manifest.json').read_text())
    config, backups = lab.volume(files=FIXTURE / 'config'), lab.volume()
    for _ in range(2):
        box = lab.box('-v', f'{config}:/app/config:nocopy', '-v', f'{backups}:/app/backups:nocopy').ready()
        need(box.sign_in(known['password'], known['otp_secret']), 'the password and code of v1 do not sign in')
        code, _, body = box.ask('/api/routes')
        names = {a['name'] for a in json.loads(body)['apps']}
        need(code == 200 and {'web', 'db'} <= names, f'{code} {sorted(names)}')
        box.stop()


def user_values(lab):
    trap = '$(touch /tmp/ran);`touch /tmp/ran`;"\';touch /tmp/ran #'
    for env in ({'PUID': f'1000{trap}'}, {'PUID': '1000', 'PGID': trap}):
        box = lab.box(*(x for k, v in env.items() for x in ('-e', f'{k}={v}')))
        need(docker('wait', box.name).stdout.strip() == b'1' and 'must be numbers' in box.log(), box.log())
        need(docker('cp', f'{box.name}:/tmp/ran', '-', check=False).returncode, 'a value was run as a command')
    values = ('BASE_PATH', 'DOMAINS', 'CERT_RESOLVER', 'TRAEFIK_API_URL', 'TRUSTED_PROXIES', 'LOGIN_FAILURE_LIMIT', 'GUNICORN_THREADS', 'STATIC_CONFIG_PATH')
    box = lab.box('-e', 'PUID=1000', '-e', f'SETTINGS_PATH=/app/config/{trap.replace("/", "")}/manager.yml', *(x for k in values for x in ('-e', f'{k}={trap}'))).ready(health=False)
    need(box.run('ls', '/tmp/ran', check=False).returncode, 'a value was run as a command')
    box.run('traefik-manager', 'reset-password', '--stdin', data=trap.encode())
    need(box.run('ls', '/tmp/ran', check=False).returncode, 'a password was run as a command')


def tools(lab):
    box = lab.box('-e', 'TZ=Asia/Tokyo').ready(health=False)
    stamp = datetime.datetime.strptime(re.search(r'(?m)^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d)', box.log()).group(1), '%Y-%m-%d %H:%M:%S')
    ahead = stamp - datetime.datetime.now(datetime.timezone.utc).replace(tzinfo=None)
    need(abs(ahead - datetime.timedelta(hours=9)) < datetime.timedelta(minutes=5), f'the log is {ahead} ahead of UTC with TZ=Asia/Tokyo')
    need('git version' in box.text('git', '--version') and 'curl' in box.text('curl', '--version'), 'git or curl does not run')
    need(int(box.text('grep', '-c', 'BEGIN CERTIFICATE', '/etc/ssl/certs/ca-certificates.crt')) > 100, 'the certificates are missing')
    seen = docker('run', '--rm', '--name', lab.name(), '--network', 'none', '--read-only', '--cap-drop', 'ALL', '--security-opt', 'no-new-privileges',
                  '--entrypoint', 'cat', lab.image, f'/{MARKER}').stdout
    need(b'\ndef restart(container' in seen, 'tm does not find the restart support')


STARTS = {
    'as root': as_root, 'with PUID and PGID': as_puid, 'as a plain user': as_plain_user, 'with a read-only root': read_only, 'password resets': reset,
    'password hashes and the old python line': hashes, 'old start commands and variables': old_commands, 'own gunicorn config files': own_config_files, 'volume of the real 1.17.1': upgrade_live,
    'saved folder of 1.17.1': upgrade_fixture, 'values of the user are never run': user_values, 'time zone, git, certificates, tm': tools,
}


def main():
    parser = argparse.ArgumentParser(description='List the image, start it in every supported way and upgrade a volume of 1.17.1')
    parser.add_argument('image')
    parser.add_argument('--platform', default='', help='with another platform only the content is checked')
    parser.add_argument('--start', action='store_true', help='also start it, needs a few minutes')
    parser.add_argument('--v1', default=V1, help='released image that writes a volume first, empty to skip it')
    parser.add_argument('--prefix', default='tm-image-check', help='start of the names of its containers and volumes')
    parser.add_argument('--only', default='', help='only the starts whose name holds this')
    args = parser.parse_args()
    found = image_problems(args.image, args.platform)
    if args.start:
        for name, check in STARTS.items():
            if args.only not in name:
                continue
            with Lab(args.image, args.v1, f'{args.prefix}-{int(time.time())}') as lab:
                try:
                    check(lab)
                    print(f'ok    {name}', flush=True)
                except (Wrong, subprocess.TimeoutExpired, AttributeError, ValueError, KeyError) as e:
                    print(f'WRONG {name}', flush=True)
                    found.append(f'{name}: {type(e).__name__}: {e}')
    if found:
        sys.exit(f'{args.image}:\n' + '\n'.join(found))
    size = int(docker('image', 'inspect', '-f', '{{.Size}}', args.image).stdout)
    print(f"{args.image}: only the program, its pages, the catalogues, the entrypoint and {', '.join(sorted(PACKAGES))}. {size // 1000 ** 2} MB")


if __name__ == '__main__':
    main()
