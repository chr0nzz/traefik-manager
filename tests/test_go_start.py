import json
import os
import pty
import re
import select
import socket
import subprocess
import time

import bcrypt
import pytest

from test_upgrade_fixtures import Browser, ROOT, go_binary  # noqa: F401

OFFLINE = ['unshare', '-rn', 'sh', '-c', 'ip link set lo up && exec "$@"', 'sh']
READY = 'Traefik Manager: Server is UP and Ready'


@pytest.fixture(scope='module')
def offline():
    try:
        ok = subprocess.run([*OFFLINE, 'true'], capture_output=True, timeout=20).returncode == 0
    except (OSError, subprocess.TimeoutExpired):
        ok = False
    return OFFLINE if ok else []


def _environment(config, tmp_path):
    env = {k: v for k, v in os.environ.items()
           if not k.startswith(('CONFIG_', 'SETTINGS_', 'OIDC_', 'ADMIN_', 'TRUSTED_', 'TM_', 'DOCKER_', 'ACCESS_'))}
    dead = 'http://127.0.0.1:1'
    env.update(SETTINGS_PATH=str(config / 'manager.yml'), CONFIG_PATHS=str(config / 'dynamic.yml'),
               BACKUP_DIR=str(tmp_path / 'backups'), TRAEFIK_API_URL='http://traefik.invalid:8080',
               GIT_CONFIG_GLOBAL=str(tmp_path / 'gitconfig'), GIT_CONFIG_NOSYSTEM='1', COOKIE_SECURE='false',
               HTTP_PROXY=dead, HTTPS_PROXY=dead, http_proxy=dead, https_proxy=dead, DOCKER_HOST='tcp://127.0.0.1:1')
    return env


class Running:
    def __init__(self, binary, config, tmp_path, prefix, **more):
        with socket.socket() as s:
            s.bind(('127.0.0.1', 0))
            port = s.getsockname()[1]
        env = _environment(config, tmp_path)
        env.update(GUNICORN_BIND=f'127.0.0.1:{port}', TM_APP_DIR=str(ROOT), **more)
        self.config, self.path = config, tmp_path / f'run-{time.monotonic_ns()}.log'
        with open(self.path, 'wb') as fh:
            self.proc = subprocess.Popen([*prefix, binary], env=env, stdout=fh, stderr=subprocess.STDOUT, cwd=ROOT,
                                         start_new_session=True)

    def log(self):
        return self.path.read_text(errors='replace')

    def until(self, done, what, seconds=60):
        end = time.monotonic() + seconds
        while time.monotonic() < end:
            if done():
                return
            assert self.proc.poll() is None, self.log()[-3000:]
            time.sleep(0.05)
        raise AssertionError(f'{what}\n{self.log()[-3000:]}')

    def stop(self):
        self.proc.terminate()
        self.proc.wait(60)
        return self.log()


def _config(tmp_path, text=None):
    config = tmp_path / 'config'
    config.mkdir()
    (config / 'dynamic.yml').write_text('http:\n  routers: {}\n')
    if text is not None:
        (config / 'manager.yml').write_text(text)
        (config / 'manager.yml').chmod(0o600)
    return config


def _saved(config):
    return json.loads((config / 'manager.yml').read_text())


def _stored(config):
    return _saved(config)['password_hash']


def _reset(binary, config, tmp_path, *args, **kw):
    env = _environment(config, tmp_path)
    env.update(kw.pop('env', {}))
    return subprocess.run([binary, 'reset-password', *args], env=env, capture_output=True, text=True, timeout=60, **kw)


def test_a_first_start_shows_one_password_and_every_line_once(go_binary, offline, tmp_path):  # noqa: F811
    config = _config(tmp_path)
    tm = Running(go_binary, config, tmp_path, offline, LOGIN_FAILURE_LIMIT='lots')
    try:
        tm.until(lambda: READY in tm.log(), 'not ready')
        time.sleep(1)
    finally:
        log = tm.stop()
    shown = re.findall(r'  Password: (\S+)', log)
    assert len(shown) == 1, log
    assert bcrypt.checkpw(shown[0].encode(), _stored(config).encode())
    assert _saved(config)['must_change_password'] is True and _saved(config)['setup_complete'] is False
    for line in (READY, 'Settings Path:', 'Auth Enabled:', 'TRUSTED_PROXIES is not set', 'AUTO-GENERATED PASSWORD', 'LOGIN_FAILURE_LIMIT: '):
        assert log.count(line) == 1, (line, log)
    assert '[WARNING] [traefik-manager]   TRAEFIK MANAGER - AUTO-GENERATED PASSWORD' in log
    assert (config / 'manager.yml').stat().st_mode & 0o777 == 0o600


def _routes(browser):
    return browser.get('/api/routes')[0]


def test_a_running_program_sees_the_reset_at_once_and_sessions_end(go_binary, offline, tmp_path):  # noqa: F811
    old = bcrypt.hashpw(b'the-old-password', bcrypt.gensalt(4)).decode()
    config = _config(tmp_path, f"password_hash: '{old}'\nsetup_complete: true\notp_enabled: false\n")
    tm = Running(go_binary, config, tmp_path, [])
    try:
        tm.until(lambda: READY in tm.log(), 'not ready')
        base = 'http://' + re.search(r'Listening on (\S+)', tm.log()).group(1)
        first = Browser(base)
        first.send('/login', password='the-old-password')
        assert _routes(first) == 200
        health = _environment(config, tmp_path)
        health['GUNICORN_BIND'] = base.removeprefix('http://')
        assert subprocess.run([go_binary, 'healthcheck'], env=health, timeout=20).returncode == 0
        r = _reset(go_binary, config, tmp_path, '--stdin', input='a-brand-new-password\n')
        assert r.returncode == 0, r.stderr
        assert _routes(first) == 401
        second = Browser(base)
        second.send('/login', password='the-old-password')
        assert _routes(second) == 401
        second.send('/login', password='a-brand-new-password')
        assert _routes(second) == 200
    finally:
        log = tm.stop()
    assert 'a-brand-new-password' not in log + r.stdout + r.stderr


def test_the_health_check_works_below_a_base_path(go_binary, offline, tmp_path):  # noqa: F811
    config = _config(tmp_path, 'password_hash: x\nsetup_complete: true\n')
    tm = Running(go_binary, config, tmp_path, [], BASE_PATH='/tm')
    try:
        tm.until(lambda: READY in tm.log(), 'not ready')
        env = _environment(config, tmp_path)
        env.update(GUNICORN_BIND=re.search(r'Listening on (\S+)', tm.log()).group(1), BASE_PATH='/tm')
        r = subprocess.run([go_binary, 'healthcheck'], env=env, timeout=20, capture_output=True, text=True)
        assert r.returncode == 0, r.stderr
    finally:
        tm.stop()
    r = subprocess.run([go_binary, 'healthcheck'], env=env, timeout=20, capture_output=True, text=True)
    assert r.returncode == 1 and 'does not answer' in r.stderr


def _terminal(binary, config, tmp_path, answers, stdin_too=True):
    pid, fd = pty.fork()
    if pid == 0:
        os.execve(binary, [binary, 'reset-password', '--prompt'], _environment(config, tmp_path))
    seen = b''
    left = list(answers)
    end = time.monotonic() + 30
    while time.monotonic() < end:
        if select.select([fd], [], [], 0.2)[0]:
            try:
                got = os.read(fd, 4096)
            except OSError:
                break
            if not got:
                break
            seen += got
            if left and seen.rstrip().endswith(b':') and got.strip():
                os.write(fd, left.pop(0))
    _, status = os.waitpid(pid, 0)
    os.close(fd)
    return os.waitstatus_to_exitcode(status), seen.decode()


def test_the_prompt_hides_what_is_typed(go_binary, tmp_path):  # noqa: F811
    config = _config(tmp_path, 'password_hash: x\nsetup_complete: true\n')
    code, seen = _terminal(go_binary, config, tmp_path, [b'typed-password\n', b'other-password\n', b'typed-password\n', b'typed-password\n'])
    assert code == 0, seen
    assert seen.count('New password: ') == 2 and seen.count('Repeat for confirmation: ') == 2
    assert 'Error: The two entered values do not match.' in seen
    assert 'typed-password' not in seen and 'other-password' not in seen
    assert bcrypt.checkpw(b'typed-password', _stored(config).encode())
    before = (config / 'manager.yml').read_text()
    code, seen = _terminal(go_binary, config, tmp_path, [b'\x03'])
    assert code == 1 and 'Aborted!' in seen
    assert (config / 'manager.yml').read_text() == before


def test_the_prompt_without_a_terminal_is_an_error(go_binary, tmp_path):  # noqa: F811
    config = _config(tmp_path, 'password_hash: x\n')
    r = _reset(go_binary, config, tmp_path, '--prompt', input='typed-password\ntyped-password\n', start_new_session=True)
    assert r.returncode == 1 and '--prompt needs a terminal' in r.stderr and '--stdin' in r.stderr
    assert (config / 'manager.yml').read_text() == 'password_hash: x\n'


def test_stdin_keeps_the_password_out_of_the_process_list(go_binary, tmp_path):  # noqa: F811
    config = _config(tmp_path)
    proc = subprocess.Popen([go_binary, 'reset-password', '--stdin'], env=_environment(config, tmp_path), stdin=subprocess.PIPE,
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    proc.stdin.write(b'a-brand-new-password')
    proc.stdin.flush()
    time.sleep(0.3)
    for name in ('cmdline', 'environ'):
        with open(f'/proc/{proc.pid}/{name}', 'rb') as fh:
            assert b'a-brand-new' not in fh.read()
    out, err = proc.communicate(b'\n', timeout=30)
    assert proc.returncode == 0 and b'a-brand-new' not in out + err
    assert os.listdir(config) and all(b'a-brand-new' not in p.read_bytes() for p in config.iterdir() if p.is_file())


def test_the_name_flask_only_knows_the_reset(go_binary, tmp_path):  # noqa: F811
    config = _config(tmp_path, 'password_hash: x\n')
    flask = tmp_path / 'flask'
    flask.symlink_to(go_binary)
    r = _reset(str(flask), config, tmp_path, '--help')
    assert r.returncode == 0 and '--stdin' in r.stdout and r.stdout.startswith('Usage: flask reset-password')
    assert _reset(str(flask), config, tmp_path, '--stdin', input='a-brand-new-password\n').returncode == 0
    r = subprocess.run([str(flask), 'run'], env=_environment(config, tmp_path), capture_output=True, text=True, timeout=20)
    assert r.returncode == 2 and 'traefik-manager reset-password' in r.stderr
