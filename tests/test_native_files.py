import json
import os
import re
import shutil
import signal
import socket
import subprocess
import sys
import time

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
FILES = ('app.py', 'gunicorn.conf.py', 'requirements.txt')
PROGRAM = f'''#!{sys.executable}
import json, os, sys
stdin = sys.stdin.read() if '--stdin' in sys.argv else ''
args = open('/proc/self/cmdline').read().split(chr(0))[2:-1]
print(json.dumps({{'args': args, 'pid': os.getpid(), 'stdin': stdin, 'env': dict(os.environ), 'cwd': os.getcwd()}}))
'''
CONFIG_READER = '''import importlib.util, os, sys
path = sys.argv[sys.argv.index('--config') + 1] if '--config' in sys.argv else './gunicorn.conf.py'
spec = importlib.util.spec_from_file_location('__config__', path)
spec.loader.exec_module(importlib.util.module_from_spec(spec))
'''
APP_READER = '''import os, sys
sys.path.insert(0, os.getcwd())
import app
'''


@pytest.fixture
def folder(tmp_path):
    where = tmp_path / 'it is; $(touch ran)'
    where.mkdir()
    for name in FILES:
        shutil.copy(os.path.join(ROOT, name), where / name)
    _program(where)
    (tmp_path / 'gunicorn').write_text(CONFIG_READER)
    (tmp_path / 'flask').write_text(APP_READER)
    return where


def _program(where):
    (where / 'traefik-manager').write_text(PROGRAM)
    (where / 'traefik-manager').chmod(0o755)


def _run(folder, *command, cwd=None, data='', **env):
    child = subprocess.Popen([sys.executable, *map(str, command)], cwd=cwd or folder, env={**os.environ, **env}, text=True,
                             stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    out, err = child.communicate(data, timeout=30)
    return child, out, err


def _started(folder, *command, **more):
    child, out, err = _run(folder, *command, **more)
    assert child.returncode == 0, err
    told = json.loads(out)
    assert told['pid'] == child.pid, 'systemd follows this process'
    assert told['env']['TM_APP_DIR'] == str(folder)
    return told


def test_the_old_unit_starts_the_program(folder):
    gunicorn = folder.parent / 'gunicorn'
    options = ['--bind', '127.0.0.1:8080', '--env', 'A=$(id)', 'app:app']
    for config in (['--config', folder / 'gunicorn.conf.py'], ['--config', 'gunicorn.conf.py'], []):
        told = _started(folder, gunicorn, *config, *options, KEPT='a b')
        assert told['args'] == [*map(str, config), *options]
        assert told['env']['KEPT'] == 'a b'


def test_python_app_py_starts_the_program(folder):
    assert _started(folder, 'app.py')['args'] == []
    assert _started(folder, folder / 'app.py', cwd='/')['args'] == []


def test_the_old_reset_command_reaches_the_program(folder):
    told = _started(folder, folder.parent / 'flask', 'reset-password', '--stdin', '--disable-otp', data='geheim')
    assert told['args'] == ['reset-password', '--stdin', '--disable-otp'] and told['stdin'] == 'geheim'
    told = _started(folder, folder.parent / 'flask', '--app', 'app', 'reset-password')
    assert told['args'] == ['reset-password']


def test_nothing_in_the_environment_chooses_the_program(folder, tmp_path):
    evil = tmp_path / 'evil'
    evil.mkdir()
    (evil / 'traefik-manager').write_text('#!/bin/sh\necho evil\n')
    (evil / 'traefik-manager').chmod(0o755)
    told = _started(folder, folder / 'app.py', cwd=evil, TM_APP_DIR=str(evil), PATH=str(evil), PWD=str(evil), HOME=str(evil))
    assert told['cwd'] == str(evil)
    assert not list(tmp_path.rglob('ran'))


def test_a_program_that_is_not_there_is_a_clear_text(folder, tmp_path):
    program = folder / 'traefik-manager'

    def link():
        shutil.copy(folder.parent / 'other', folder / 'real')
        program.symlink_to(folder / 'real')

    (tmp_path / 'other').write_text(PROGRAM)
    (tmp_path / 'other').chmod(0o755)
    cases = {'missing': lambda: None, 'a link': link, 'a folder': program.mkdir, 'not executable': lambda: (program.write_text(PROGRAM), program.chmod(0o644))}
    for name, make in cases.items():
        shutil.rmtree(program) if program.is_dir() else program.unlink(missing_ok=True)
        make()
        for command in ([tmp_path / 'gunicorn', 'app:app'], ['app.py'], [tmp_path / 'flask', 'reset-password']):
            child, out, err = _run(folder, *command)
            assert child.returncode == 3 and not out, f'{name}: {err}'
            assert f'bash {folder}/scripts/setup-assets.sh' in err and 'Traceback' not in err


def test_another_server_gets_a_clear_text(folder):
    child, out, err = _run(folder, folder.parent / 'flask', 'run')
    assert child.returncode == 3 and not out and '--config' in err and 'gunicorn.conf.py' in err


def test_no_packages_are_asked_for():
    with open(os.path.join(ROOT, 'requirements.txt'), encoding='utf-8') as fh:
        assert fh.read().strip() == ''


def test_the_files_stay_small_and_out_of_the_image():
    for name in FILES[:2]:
        with open(os.path.join(ROOT, name), encoding='utf-8') as fh:
            text = fh.read()
        assert len(text.splitlines()) < 45
        assert not re.search(r'subprocess|os\.system|shell|import (?!os$|runpy$|stat$|sys$)', text, re.M)
    with open(os.path.join(ROOT, '.dockerignore'), encoding='utf-8') as fh:
        rules = fh.read().split()
    assert rules[0] == '*' and not {f'!{name}' for name in (*FILES, 'traefik-manager')} & set(rules)


@pytest.mark.parametrize('named', [['--config', 'own.py'], ['-c', 'file:own.py'], []])
def test_an_own_config_file_never_starts_another_server(tmp_path, named):
    for name in FILES:
        shutil.copy(os.path.join(ROOT, name), tmp_path / name)
    _program(tmp_path)
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        port = s.getsockname()[1]
    subprocess.run(['openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '2', '-subj', '/CN=localhost', '-keyout', tmp_path / 'k.pem', '-out', tmp_path / 'c.pem'],
                   check=True, capture_output=True)
    (tmp_path / 'own.py').write_text(f'bind = "127.0.0.1:{port}"\ncertfile = "c.pem"\nkeyfile = "k.pem"\nca_certs = "c.pem"\ncert_reqs = 2\nworkers = 1\n')
    env = {**os.environ, 'GUNICORN_CMD_ARGS': '' if named else '--config own.py'}
    done = subprocess.run([sys.executable, '-m', 'gunicorn', *named, 'app:app'], cwd=tmp_path, env=env, capture_output=True, text=True, timeout=60)
    assert done.returncode == 3, done.stdout + done.stderr
    assert f'or gunicorn with --config {tmp_path}/gunicorn.conf.py' in done.stderr and '"pid"' not in done.stdout
    with socket.socket() as s:
        assert s.connect_ex(('127.0.0.1', port)), 'something listens'


def test_the_real_gunicorn_becomes_the_program(tmp_path):
    for name in FILES:
        shutil.copy(os.path.join(ROOT, name), tmp_path / name)
    for name in ('static', 'locale'):
        (tmp_path / name).symlink_to(os.path.join(ROOT, name))
    subprocess.run(['go', 'build', '-o', str(tmp_path / 'traefik-manager'), './cmd/traefik-manager'], cwd=ROOT, check=True)
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        port = s.getsockname()[1]
    env = {**os.environ, 'SETTINGS_PATH': str(tmp_path / 'manager.yml'), 'CONFIG_PATH': str(tmp_path / 'dynamic.yml'), 'BACKUP_DIR': str(tmp_path / 'backups')}
    log = tmp_path / 'log'
    with open(log, 'w') as out:
        child = subprocess.Popen([sys.executable, '-m', 'gunicorn', '--bind', f'127.0.0.1:{port}', '--workers', '1', '--log-level', 'info', 'app:app'],
                                 cwd=tmp_path, env=env, stdout=out, stderr=out)
    try:
        for _ in range(200):
            if 'Server is UP and Ready' in log.read_text() or child.poll() is not None:
                break
            time.sleep(0.1)
        assert f'Listening on 127.0.0.1:{port}' in log.read_text(), log.read_text()
        assert os.readlink(f'/proc/{child.pid}/exe') == str(tmp_path / 'traefik-manager')
        child.send_signal(signal.SIGHUP)
        time.sleep(0.3)
        assert child.poll() is None
        child.send_signal(signal.SIGTERM)
        assert child.wait(20) == 0
    finally:
        child.kill()
