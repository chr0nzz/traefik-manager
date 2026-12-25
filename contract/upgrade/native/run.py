import argparse
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
APP, DATA = '/opt/traefik-manager', '/var/lib/traefik-manager'
UNIT = '/etc/systemd/system/traefik-manager.service'
NEXT = '2.0.0'
RELEASES = 'chr0nzz/traefik-manager/releases/download'
TAILWIND = 'tailwindcss-linux-x64'
OWN = {'SERVER_SOFTWARE', 'TM_APP_DIR', 'TM_BIND', 'GUNICORN_BIND', 'INVOCATION_ID', 'JOURNAL_STREAM', 'SYSTEMD_EXEC_PID', 'LC_CTYPE', 'MEMORY_PRESSURE_WATCH', 'MEMORY_PRESSURE_WRITE'}
READY = 'Server is UP and Ready'
ANSWERS = '''mode: tm-native
tls: {method: none}
native: {install_dir: /opt/traefik-manager, data_dir: /var/lib/traefik-manager, port: "5000", service_user: true}
config: {layout: single, path: /etc/traefik/dynamic.yml}
mounts: {access_logs: false, certs: false, static_config: false}
restart: {method: none}
'''


class Wrong(Exception):
    pass


def need(ok, text):
    if not ok:
        raise Wrong(text)


def call(*args, data=None, check=True, limit=900, **more):
    done = subprocess.run([str(a) for a in args], input=data, capture_output=True, text=True, timeout=limit, **more)
    if check and done.returncode:
        raise Wrong(f"{' '.join(map(str, args))[:300]}: {done.returncode}\n{(done.stdout + done.stderr)[-2500:]}")
    return done


def of_docs(where, start, kind='ini'):
    text = call('git', '-C', ROOT, 'show', f'{where}:docs/linux.md').stdout
    return next(b for b in re.findall(rf'(?ms)^```{kind}\n(.*?)^```', text) if start in b)


class Hub:
    def __init__(self, tmp):
        self.www, self.tmp = tmp / 'www', tmp
        self.git = self.www / 'chr0nzz' / 'traefik-manager.git'
        env = {**os.environ, 'GIT_CONFIG_GLOBAL': str(tmp / 'gitconfig'), 'GIT_CONFIG_NOSYSTEM': '1'}
        for who in ('AUTHOR', 'COMMITTER'):
            env |= {f'GIT_{who}_NAME': 'Lab', f'GIT_{who}_EMAIL': 'lab@localhost'}
        (tmp / 'gitconfig').write_text('')
        work = tmp / 'work'
        call('git', 'clone', '-q', ROOT, work, env=env)
        version = work / 'internal' / 'version' / 'version.go'
        version.write_text(re.sub(r'App = "[^"]+"', f'App = "{NEXT}"', version.read_text()))
        call('git', '-C', work, 'commit', '-qam', 'version', env=env)
        call('git', 'clone', '-q', '--bare', '--no-local', '--single-branch', work, self.git, env=env)
        call('git', '-C', self.git, 'repack', '-adq', env=env)
        self.next = call('git', '-C', work, 'rev-parse', 'HEAD').stdout.strip()
        self.files = self.www / RELEASES / f'v{NEXT}'
        self.files.mkdir(parents=True)
        name = 'traefik-manager-linux-amd64'
        call('go', 'build', '-trimpath', '-ldflags', '-s -w', '-o', self.files / name, './cmd/traefik-manager', cwd=work,
             env={**os.environ, 'CGO_ENABLED': '0', 'GOOS': 'linux', 'GOARCH': 'amd64'})
        call('docker', 'build', '-q', '--target', 'stylesheet', '--output', self.files, work)
        self.sums = ''.join(f'{hashlib.sha256((self.files / n).read_bytes()).hexdigest()}  {n}\n' for n in (name, 'tailwind.css'))
        (self.files / 'SHA256SUMS').write_text(self.sums)
        self.tailwind(work, 'v1.17.1')
        call('openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '2', '-subj', '/CN=github.com', '-addext', 'subjectAltName=DNS:github.com',
             '-keyout', tmp / 'hub.key', '-out', tmp / 'hub.pem')

    def tailwind(self, work, commit):
        scripts = Path(tempfile.mkdtemp(prefix='scripts-', dir=self.tmp))
        for name in ('fetch-asset.sh', 'vendor-assets.sha256'):
            (scripts / name).write_text(call('git', '-C', work, 'show', f'{commit}:scripts/{name}').stdout)
        url = next(url for url in (scripts / 'vendor-assets.sha256').read_text().split() if url.endswith(f'/{TAILWIND}'))
        call('sh', scripts / 'fetch-asset.sh', url, self.www / url.removeprefix('https://github.com/'))


class Lab:
    def __init__(self, hub, prefix, first):
        self.hub, self.name = hub, f'{prefix}-{int(time.time())}'
        call('docker', 'run', '-d', '--name', self.name, '--cgroupns', 'private', '--security-opt', 'writable-cgroups=true', '--cpus', '8', '--tmpfs', '/run',
             '--tmpfs', '/run/lock', '--add-host', 'github.com:127.0.0.1', f'{prefix}-systemd')
        self.sh('mkdir -p /lab')
        for path in (hub.www, hub.tmp / 'hub.key', hub.tmp / 'hub.pem', HERE / 'guest.py', HERE.parent / 'generate.py'):
            call('docker', 'cp', path, f'{self.name}:/lab/')
        self.sh('chown -R root: /lab && chmod -R go+rX /lab && cp /lab/hub.pem /usr/local/share/ca-certificates/hub.crt && update-ca-certificates')
        self.main(first)
        self.sh('systemd-run -q --unit hub python3 /lab/guest.py hub; for i in $(seq 50); do curl -sf -o /dev/null https://github.com/ && exit; sleep 0.1; done; exit 1')
        self.sh("mkdir -p /etc/traefik && printf 'http:\\n  routers: {}\\n  services: {}\\n' > /etc/traefik/dynamic.yml")
        self.otp, self.password = '', 'Fixture-pass-123'

    def __enter__(self):
        return self

    def __exit__(self, *_):
        call('docker', 'rm', '-f', '-v', self.name, check=False)

    def sh(self, text, check=True, data=None):
        done = call('docker', 'exec', *(['-i'] if data is not None else []), self.name, 'bash', '-c', text, check=False, data=data)
        if check and done.returncode:
            raise Wrong(f'{text[:300]}: {done.returncode}\n{(done.stdout + done.stderr)[-2500:]}\n{self.journal()[-2500:]}')
        return done

    def out(self, text):
        return self.sh(text).stdout.strip()

    def journal(self):
        return call('docker', 'exec', self.name, 'journalctl', '-u', 'traefik-manager', '--no-pager', '-o', 'cat', check=False).stdout

    def main(self, commit):
        self.sh(f'cd /lab/www/chr0nzz/traefik-manager.git && git config --system safe.directory "*" && git update-ref refs/heads/main {commit} '
                '&& git symbolic-ref HEAD refs/heads/main && git update-server-info')

    def break_release(self, how):
        path = f'/lab/www/{RELEASES}/v{NEXT}'
        self.sh({'gone': f'mv {path} {path}.away', 'back': f'rm -rf {path}; mv {path}.away {path}',
                 'styles': f'rm -rf {path}; cp -r {path}.away {path} && echo x >> {path}/tailwind.css',
                 'wrong': f'mkdir {path} && cp {path}.away/SHA256SUMS {path}/ && head -c 5000 {path}.away/traefik-manager-linux-amd64 > {path}/traefik-manager-linux-amd64'}[how])

    def pid(self):
        return self.out('systemctl show -p MainPID --value traefik-manager')

    def up(self, base='http://127.0.0.1:5000'):
        self.sh(f'for i in $(seq 200); do curl -skf -o /dev/null {base}/login && exit; systemctl is-active -q traefik-manager || sleep 0.3; sleep 0.1; done; exit 1')

    def seen(self, base='http://127.0.0.1:5000'):
        self.up(base)
        got = json.loads(self.out(f"python3 /lab/guest.py look {base} '{self.password}' '{self.otp}'"))
        need(got['signed_in'], f"cannot sign in {got['steps']}\n{self.journal()[-1500:]}")
        return got

    def of_service(self, command):
        pid = self.pid()
        return self.out(f"sudo -u '#'$(stat -c %u /proc/{pid}) {command.format(pid)}")

    def program(self):
        return self.of_service('readlink /proc/{}/exe')

    def environment(self):
        raw = self.of_service("cat /proc/{}/environ").replace('\0', '\n')
        return {k: v for k, _, v in (line.partition('=') for line in raw.splitlines()) if k not in OWN}

    def state(self):
        owners = self.out(f'cd {DATA} && for f in manager.yml backups; do stat -c "%n %U:%G %a" $f; done; stat -c "%n %U" /etc/traefik/dynamic.yml')
        return {'user': self.out(f'stat -c %U /proc/{self.pid()}'), 'environment': self.environment(), 'owners': owners, 'dynamic.yml': self.out('cat /etc/traefik/dynamic.yml')}

    def first_use(self, base='http://127.0.0.1:5000'):
        self.up()
        found = re.findall(r'Password: (\S+)', self.journal())
        need(found, f'no first password\n{self.journal()[-1500:]}')
        done = json.loads(self.out(f"python3 /lab/guest.py setup {base} '{found[-1]}'"))
        need(not [s for s in done['failed'] if s['step'] in ('setup', 'login', 'route http', 'otp enable')], done['failed'])
        self.otp = done['secret']

    def is_v1(self, pid):
        need(self.pid() == pid and 'python' in self.program(), 'v1 does not run any more')
        self.seen()

    def is_v2(self, before, base='http://127.0.0.1:5000', routes=None):
        now = self.seen(base)
        need(self.program() == f'{APP}/traefik-manager', 'another program runs')
        need(self.sh('pgrep -f venv/bin/gunicorn', check=False).returncode == 1, 'gunicorn is still there')
        need(self.out('systemctl show -p NRestarts --value traefik-manager') == '0', f'it was started again by systemd\n{self.journal()[-1500:]}')
        need('Listening on 0.0.0.0:5000' in self.journal(), 'another address')
        self.sh('curl -skf -o /dev/null ' + base.replace('127.0.0.1', self.out('hostname -i').split()[0]) + '/login')
        after = self.state()
        for key in ('user', 'environment', 'dynamic.yml'):
            need(after[key] == before[key], f'{key} changed: {before[key]} {after[key]}')
        need(sorted(x.split()[:2] for x in after['owners'].splitlines()) == sorted(x.split()[:2] for x in before['owners'].splitlines()), after['owners'])
        if routes:
            for key in ('name', 'rule', 'target'):
                need([a.get(key) for a in now['routes']['apps']] == [a.get(key) for a in routes['routes']['apps']], f'the routes changed: {key}')
            for key in ('domains', 'cert_resolver', 'traefik_api_url'):
                need(now['settings'].get(key) == routes['settings'].get(key), f'{key} changed')
        return now

    def obeys(self, base='http://127.0.0.1:5000'):
        pid = self.pid()
        self.sh('systemctl kill -s HUP traefik-manager; sleep 0.5')
        need(self.pid() == pid, 'SIGHUP ends it')
        need('not applicable' in self.sh('systemctl reload traefik-manager', check=False).stderr, 'reload does something else than with v1')
        self.sh('systemctl restart traefik-manager')
        self.up(base)
        need(self.pid() != pid, 'restart does nothing')
        began = time.monotonic()
        self.sh('systemctl stop traefik-manager')
        need(time.monotonic() - began < 15, 'stop takes too long')
        need(self.out('systemctl show -p Result --value traefik-manager') == 'success', 'stop is a failure for systemd')
        need(self.sh('curl -s http://127.0.0.1:5000/', check=False).returncode == 7, 'still listening')
        self.sh('systemctl start traefik-manager')
        self.up(base)


PIP = f'cd {APP} && source venv/bin/activate && pip install -q -r requirements.txt gunicorn'
UPDATE = f'cd {APP} && git pull -q && {PIP} && bash scripts/setup-assets.sh'


def install_v1(lab, tag, more=''):
    lab.sh(f'git clone -q https://github.com/chr0nzz/traefik-manager.git {APP} && cd {APP} && python3 -m venv venv && {PIP} && bash scripts/setup-assets.sh')
    unit(lab, of_docs(tag, 'ExecStart=/opt/traefik-manager/venv/bin/gunicorn').replace('    app:app', f'{more}    app:app'))


def unit(lab, text):
    lab.sh(f'mkdir -p {DATA}/backups && useradd --system --no-create-home --shell /usr/sbin/nologin traefik-manager '
           f'&& chown traefik-manager: /etc/traefik /etc/traefik/dynamic.yml {DATA} {DATA}/backups')
    lab.sh(f'cat > {UNIT} && systemctl daemon-reload && systemctl enable -q --now traefik-manager', data=text)


def reset(lab, command):
    lab.password = 'Chosen-in-the-shell-1'
    done = lab.sh(command, data=lab.password)
    need(lab.password not in done.stdout + done.stderr, 'the password is shown')
    lab.seen()


def by_hand(lab, tag):
    install_v1(lab, tag)
    lab.first_use()
    before, routes, pid = lab.state(), lab.seen(), lab.pid()
    print('   installed', tag, len(routes['routes']['apps']), 'routes, user', before['user'], flush=True)
    lab.main(lab.hub.next)
    lab.break_release('gone')
    failed = lab.sh(UPDATE, check=False)
    need(failed.returncode and 'Could not download the checksums' in failed.stderr and 'Do not restart' in failed.stderr, failed.stderr)
    lab.is_v1(pid)
    lab.break_release('wrong')
    failed = lab.sh(f'bash {APP}/scripts/setup-assets.sh', check=False)
    need(failed.returncode and 'does not match its checksum' in failed.stderr, failed.stderr)
    lab.is_v1(pid)
    lab.break_release('styles')
    failed = lab.sh(f'bash {APP}/scripts/setup-assets.sh', check=False)
    need(failed.returncode and 'tailwind.css does not match its checksum' in failed.stderr, failed.stderr)
    lab.is_v1(pid)
    lab.break_release('back')
    print('   a failed download leaves', tag, 'running', flush=True)
    lab.sh('systemctl restart traefik-manager; sleep 2')
    need(f'Run: bash {APP}/scripts/setup-assets.sh and start again' in lab.journal(), lab.journal()[-1500:])
    lab.sh(f'{UPDATE} && systemctl reset-failed traefik-manager; systemctl restart traefik-manager')
    lab.is_v2(before, routes=routes)
    need(f'{lab.out(f"sha256sum < {APP}/static/css/tailwind.css")[:64]}  tailwind.css' in lab.hub.sums, 'another stylesheet')
    lab.obeys()
    lab.is_v2(before, routes=routes)
    print('   version', NEXT, 'runs from the old unit, stop, restart and HUP work', flush=True)
    reset(lab, f'cd {APP} && SETTINGS_PATH={DATA}/manager.yml venv/bin/flask reset-password --stdin')
    need(lab.out(f'stat -c %U {DATA}/manager.yml') == before['user'], 'a reset by root takes the file away')
    lab.sh(f'cd {APP} && git checkout -q v1.17.1 && python3 -m venv venv && venv/bin/pip install -q -r requirements.txt gunicorn && bash scripts/setup-assets.sh '
           '&& systemctl restart traefik-manager')
    old = lab.seen()
    need('python' in lab.program(), 'v1 does not run')
    need([a['name'] for a in old['routes']['apps']] == [a['name'] for a in routes['routes']['apps']], 'v1 misses routes')
    lab.sh(f'cd {APP} && git checkout -q main && {UPDATE} && systemctl restart traefik-manager')
    lab.is_v2(before, routes=routes)
    print('   back to v1.17.1 and forward again', flush=True)
    new_lines = of_docs('HEAD', 'ExecStart=/opt/traefik-manager/traefik-manager\n').split('Environment=TM_APP_DIR')[1].split('\n\n')[0]
    text = lab.out(f'cat {UNIT}')
    text = re.sub(r'(?s)ExecStart=.*?app:app', lambda _: 'Environment=TM_APP_DIR' + new_lines, text)
    lab.sh(f'cat > {UNIT} && systemctl daemon-reload && systemctl restart traefik-manager && rm -rf {APP}/venv', data=text + '\n')
    lab.is_v2(before, routes=routes)
    lab.obeys()
    need('not needed since version 2' not in lab.journal().rsplit(READY, 2)[1], 'the new unit still counts as an old one')
    print('   the unit moved to the new start line, without the venv', flush=True)


def https(lab):
    lab.sh("openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=tm.test -keyout /etc/ssl/tm.key -out /etc/ssl/tm.pem && useradd --system x && chmod 644 /etc/ssl/tm.key")
    install_v1(lab, 'v1.17.1', '    --certfile /etc/ssl/tm.pem --keyfile /etc/ssl/tm.key \\\n')
    base = 'https://127.0.0.1:5000'
    lab.up(base)
    lab.sh(f'cd {APP} && sudo -u traefik-manager env SETTINGS_PATH={DATA}/manager.yml venv/bin/flask reset-password --stdin', data=lab.password)
    before = lab.state()
    lab.main(lab.hub.next)
    lab.sh(f'{UPDATE} && systemctl restart traefik-manager')
    lab.up(base)
    lab.is_v2(before, base)
    need(lab.out("curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:5000/login") == '400', 'answers without HTTPS')
    old = lab.out('echo | openssl s_client -connect 127.0.0.1:5000 2>/dev/null | openssl x509 -noout -fingerprint')
    lab.sh('openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=tm.test -keyout /etc/ssl/new.key -out /etc/ssl/new.pem; chmod 644 /etc/ssl/new.key; '
           'mv /etc/ssl/new.key /etc/ssl/tm.key; mv /etc/ssl/new.pem /etc/ssl/tm.pem')
    need(lab.out('echo | openssl s_client -connect 127.0.0.1:5000 2>/dev/null | openssl x509 -noout -fingerprint') != old, 'the renewed certificate is not used')
    lab.sh(f'GUNICORN_BIND=127.0.0.1:5000 {APP}/traefik-manager healthcheck')


def docs_of_now(lab):
    lab.sh(f'git clone -q https://github.com/chr0nzz/traefik-manager.git {APP} && bash {APP}/scripts/setup-assets.sh')
    unit(lab, of_docs('HEAD', 'Description=Traefik Manager\n'))
    lab.first_use()
    lab.is_v2(lab.state())
    lab.obeys()
    need(lab.sh(f'sudo -u traefik-manager touch {APP}/traefik-manager', check=False).returncode, 'the service can change its own program')
    reset(lab, f'sudo -u traefik-manager env SETTINGS_PATH={DATA}/manager.yml {APP}/traefik-manager reset-password --stdin')
    again = lab.sh(f'cd {APP} && git pull && bash scripts/setup-assets.sh && systemctl restart traefik-manager')
    need('there already' in again.stdout, again.stdout)
    lab.seen()


def tm(lab, command, check=True, data=None):
    return lab.sh(f'/usr/local/bin/tm {command}', check=check, data=data)


def with_tm(lab, binary, first='v1'):
    call('docker', 'cp', binary, f'{lab.name}:/usr/local/bin/tm')
    lab.sh('chown root: /usr/local/bin/tm && chmod 755 /usr/local/bin/tm && useradd --system --no-create-home --shell /usr/sbin/nologin traefik-manager '
           '&& chown traefik-manager: /etc/traefik /etc/traefik/dynamic.yml && cat > /lab/answers.yml', data=ANSWERS)
    tm(lab, 'install --mode tm-native --answers /lab/answers.yml --yes')
    lab.first_use()
    before, routes, pid = lab.state(), lab.seen(), lab.pid()
    owners = lab.out(f'stat -c "%U %n" {APP} {APP}/app.py')
    print('   tm installed it, user', before['user'], '\n   ' + owners.replace('\n', '\n   '), flush=True)
    if first == 'v1':
        lab.main(lab.hub.next)
        lab.break_release('gone')
        failed = tm(lab, 'update', check=False)
        need(failed.returncode and 'Could not download the checksums' in failed.stdout + failed.stderr, failed.stdout + failed.stderr)
        lab.is_v1(pid)
        lab.break_release('back')
        print('   a failed tm update leaves v1.17.1 running', flush=True)
        done = tm(lab, 'update')
        print('   ' + '\n   '.join((done.stdout + done.stderr).strip().splitlines()[-8:]), flush=True)
    lab.is_v2(before, routes=routes)
    lab.obeys()
    need(lab.out(f'stat -c "%U %a" {APP}/traefik-manager') == 'traefik-manager 755', 'another owner')
    lab.password = 'Chosen-with-tm-123'
    done = tm(lab, 'password reset --stdin', data=lab.password + '\n')
    lab.is_v2(before, routes=routes)
    need(READY in tm(lab, 'logs --no-follow', check=False).stdout + lab.journal(), 'no log')
    for command in ('status', 'doctor', 'update'):
        done = tm(lab, command, check=False)
        print(f'   tm {command}: {done.returncode}\n      ' + '\n      '.join((done.stdout + done.stderr).strip().splitlines()[-14:]), flush=True)
    lab.is_v2(before, routes=routes)


def main():
    parser = argparse.ArgumentParser(description='Native Linux installs of v1 updated to this commit, in throwaway containers with systemd')
    parser.add_argument('--tm', type=Path, help='a released tm for amd64, for the two runs with tm')
    parser.add_argument('--only', default='')
    parser.add_argument('--prefix', default='tm910')
    args = parser.parse_args()
    need(call('uname', '-m').stdout.strip() == 'x86_64', 'only for amd64')
    runs = {'by hand from v1.17.1': ('v1.17.1', lambda lab: by_hand(lab, 'v1.17.1')), 'by hand from v1.10.0': ('v1.10.0', lambda lab: by_hand(lab, 'v1.10.0')),
            'HTTPS in the old unit': ('v1.17.1', https), 'new install from the docs': ('', docs_of_now)}
    if args.tm:
        runs |= {'tm install and tm update': ('v1.17.1', lambda lab: with_tm(lab, args.tm)), 'tm installs this version': ('', lambda lab: with_tm(lab, args.tm, 'v2'))}
    tmp = Path(tempfile.mkdtemp(prefix='tm-native-'))
    failed = []
    try:
        call('docker', 'build', '-q', '-t', f'{args.prefix}-systemd', HERE)
        hub = Hub(tmp)
        for name, (first, run) in runs.items():
            if args.only not in name:
                continue
            began = time.monotonic()
            try:
                with Lab(hub, args.prefix, call('git', '-C', ROOT, 'rev-parse', f'{first}^{{commit}}').stdout.strip() if first else hub.next) as lab:
                    run(lab)
                print(f'ok    {name} ({time.monotonic() - began:.0f} s)', flush=True)
            except (Wrong, subprocess.TimeoutExpired, KeyError, IndexError, StopIteration, ValueError) as e:
                failed.append(name)
                print(f'WRONG {name}: {type(e).__name__}: {e}', flush=True)
    finally:
        shutil.rmtree(tmp, ignore_errors=True)
        call('docker', 'rmi', f'{args.prefix}-systemd', check=False)
    sys.exit(1 if failed else 0)


if __name__ == '__main__':
    main()
