import json
import os
import subprocess
import sys

import pytest

import core.settings as settings_mod
from core import config, monitor, settings_watch
from conftest import PASSWORD_HASH, SETTINGS_PATH, _reset_settings, post_json

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


@pytest.fixture(autouse=True)
def _whole_file():
    settings_mod.update_settings(otp_enabled=True, otp_secret='JBSWY3DPEHPK3PXP', session_epoch=4,
                                 oidc_enabled=True, oidc_allowed_emails='a@example.com')
    yield
    settings_watch.forget()
    if SETTINGS_PATH.is_dir():
        SETTINGS_PATH.rmdir()
    SETTINGS_PATH.write_text(f"password_hash: '{PASSWORD_HASH}'\nsetup_complete: true\n")
    settings_mod.load_settings(fresh=True)
    _reset_settings()
    settings_mod.update_settings(otp_enabled=False, otp_secret='', oidc_enabled=False, oidc_allowed_emails='')


def _without(text, key):
    return ''.join(line for line in text.splitlines(True) if not line.startswith(key + ':'))


CHANGES = {
    'empty':              lambda t: '',
    'comment only':       lambda t: '# nothing here\n',
    'syntax':             lambda t: t + 'x: [unclosed\n',
    'infinite interval':  lambda t: t.replace('route_check_interval: 300', 'route_check_interval: .inf'),
    'infinite epoch':     lambda t: t.replace('session_epoch: 4', 'session_epoch: .inf'),
    'two documents':      lambda t: t + '---\nx: [unclosed\n',
    'end before hash':    lambda t: t.split('password_hash')[0],
    'end before setup':   lambda t: t.split('setup_complete')[0],
    'end before codes':   lambda t: t.split('otp_enabled')[0],
    'end before oidc':    lambda t: t.split('oidc_enabled')[0],
    'end before keys':    lambda t: t.split('backup_keep_count')[0],
    'no hash':            lambda t: _without(t, 'password_hash'),
    'no codes':           lambda t: _without(t, 'otp_enabled'),
    'no provider switch': lambda t: _without(t, 'oidc_enabled'),
    'no sign-in value':   lambda t: t.replace('auth_enabled: true', 'auth_enabled:'),
}


def _change(name):
    text = SETTINGS_PATH.read_text()
    changed = CHANGES[name](text)
    assert changed != text
    SETTINGS_PATH.write_text(changed)
    return changed


@pytest.mark.parametrize('name', list(CHANGES))
def test_a_file_that_lost_settings_is_kept_and_setup_stays_closed(anon_client, client, name):
    changed = _change(name)
    for method in ('get', 'post'):
        r = getattr(anon_client, method)('/setup')
        assert r.status_code == 503
    with pytest.raises(config.ConfigUnreadable):
        settings_mod.update_settings(default_theme='light')
    with pytest.raises(config.ConfigUnreadable):
        settings_mod.modify_settings(lambda s: {'default_theme': 'light'})
    assert SETTINGS_PATH.read_text() == changed


@pytest.mark.parametrize('name', ['gone', 'folder'])
def test_a_file_that_is_no_longer_there_is_not_made_again(anon_client, name):
    SETTINGS_PATH.unlink()
    if name == 'folder':
        SETTINGS_PATH.mkdir()
    assert anon_client.get('/setup').status_code == 503
    with pytest.raises(config.ConfigUnreadable):
        settings_mod.update_settings(default_theme='light')
    assert SETTINGS_PATH.is_dir() if name == 'folder' else not SETTINGS_PATH.exists()


def test_a_shortened_file_is_not_used(anon_client, app_module):
    import bcrypt
    settings_mod.update_settings(password_hash=bcrypt.hashpw(b'right-password', bcrypt.gensalt(4)).decode())
    _change('end before codes')
    anon_client.get('/login')
    with anon_client.session_transaction() as s:
        token = s['csrf_token']
    anon_client.post('/login', data={'password': 'right-password', 'csrf_token': token})
    with anon_client.session_transaction() as s:
        assert not s.get('authenticated')


def test_a_signed_in_browser_gets_the_reason_and_changes_nothing(client, app_module):
    with client.session_transaction() as s:
        s['epoch'] = 4
    changed = _change('syntax')
    r = post_json(client, '/api/settings/theme', {'theme': 'light'})
    assert r.status_code == 503
    assert r.get_json()['code'] == 'settings_unreadable'
    assert 'manager.yml' in r.get_json()['error']
    assert client.get('/').status_code == 503
    assert SETTINGS_PATH.read_text() == changed


def test_a_session_that_is_over_stays_over(client):
    with client.session_transaction() as s:
        s['epoch'] = 0
    _change('syntax')
    assert client.get('/api/settings').status_code == 401


def test_a_visitor_gets_the_same_refusal_as_always(anon_client):
    _change('syntax')
    assert anon_client.get('/api/settings').status_code == 401
    assert anon_client.get('/').status_code == 302
    assert anon_client.get('/login').status_code == 200
    assert anon_client.get('/auth/oidc/login').headers['Location'].endswith('/login?auto=0')


def test_the_repaired_file_counts_at_once(anon_client):
    good = SETTINGS_PATH.read_text()
    for name in ('syntax', 'empty', 'end before codes'):
        _change(name)
        assert anon_client.get('/setup').status_code == 503
        SETTINGS_PATH.write_text(good)
        assert settings_mod.load_settings()['session_epoch'] == 4
        assert settings_mod.settings_unreadable() == ''


def test_a_value_changed_by_hand_counts(anon_client):
    text = SETTINGS_PATH.read_text()
    SETTINGS_PATH.write_text(text.replace('otp_enabled: true', 'otp_enabled: false'))
    assert settings_mod.load_settings()['otp_enabled'] is False
    assert settings_mod.settings_unreadable() == ''


def test_checks_wait_until_the_file_is_whole(monkeypatch):
    ran = []
    monkeypatch.setattr(monitor, '_checks', [('probe', 1, lambda: ran.append(1))])
    _change('empty')
    monitor.run_checks_once(force=True)
    assert ran == []


def test_a_file_with_the_sign_in_off_and_a_mistake_shows_the_sign_in_page(anon_client):
    settings_mod.update_settings(auth_enabled=False, auth_external_ack=True, oidc_enabled=False, otp_enabled=False)
    good = SETTINGS_PATH.read_text()
    assert anon_client.get('/').status_code == 200
    SETTINGS_PATH.write_text(good + 'x: [unclosed\n')
    assert '/login' in anon_client.get('/').headers['Location']
    assert anon_client.get('/login').status_code == 200
    SETTINGS_PATH.write_text(good)
    assert anon_client.get('/').status_code == 200


def _start(tmp_path, text, *more, code='import app', **extra):
    tmp_path.mkdir(exist_ok=True)
    path = tmp_path / 'manager.yml'
    if text is not None:
        path.write_text(text)
    (tmp_path / 'dynamic.yml').write_text('http:\n  routers: {}\n')
    environ = {k: v for k, v in os.environ.items() if k not in ('ADMIN_PASSWORD', 'TM_RUN_ID')}
    environ.update(SETTINGS_PATH=str(path), BACKUP_DIR=str(tmp_path / 'backups'), CONFIG_PATHS=str(tmp_path / 'dynamic.yml'),
                   TRAEFIK_API_URL='http://traefik.invalid:8080', PYTHONPATH=ROOT, TMPDIR=str(tmp_path), **extra)
    run = subprocess.run([sys.executable, '-c', code, *more], env=environ, cwd=tmp_path, input='another-password\n',
                         stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=120)
    return run, path


RESET = 'import app, sys; app.app.cli.main(args=["reset-password"] + sys.argv[1:])'


@pytest.mark.parametrize('name', ['syntax', 'infinite interval', 'two documents'])
def test_the_start_and_the_reset_command_keep_a_file_they_cannot_read(tmp_path, name):
    text = CHANGES[name](SETTINGS_PATH.read_text())
    run, path = _start(tmp_path, text)
    assert run.returncode == 0, run.stdout
    assert path.read_text() == text
    assert 'AUTO-GENERATED' not in run.stdout
    run, path = _start(tmp_path, text, '--stdin', code=RESET)
    assert run.returncode == 1, run.stdout
    assert 'manager.yml could not be parsed' in run.stdout
    assert path.read_text() == text


def test_a_start_without_a_password_makes_one(tmp_path):
    whole = SETTINGS_PATH.read_text()
    for n, text in enumerate((None, '', _without(whole, 'password_hash'))):
        run, path = _start(tmp_path / str(n), text)
        assert 'AUTO-GENERATED' in run.stdout, run.stdout
        assert "password_hash: $2b$" in path.read_text()
        if text:
            assert 'otp_enabled: true' in path.read_text()


def test_the_reset_command_says_when_the_password_was_missing(tmp_path):
    run, _path = _start(tmp_path, None, '--stdin', code=RESET)
    assert run.returncode == 0, run.stdout
    assert 'Restart Traefik Manager if it is running' in run.stdout


def test_a_new_worker_of_the_same_run_knows_what_the_file_had(tmp_path):
    text = SETTINGS_PATH.read_text()
    code = ('import app; from core import settings as s; s.load_settings(); '
            'print("reason:", s.settings_unreadable())')
    run, path = _start(tmp_path, text, code=code, TM_RUN_ID='run1')
    assert 'reason: \n' in run.stdout, run.stdout
    for name in ('empty', 'end before codes', 'no hash'):
        cut = CHANGES[name](text)
        run, path = _start(tmp_path, cut, code=code, TM_RUN_ID='run1')
        assert 'Restore it, or restart' in run.stdout.split('reason:')[1], run.stdout
        assert path.read_text() == cut
    seen = json.loads((tmp_path / '.tm-settings-seen-run1.json').read_text())
    assert PASSWORD_HASH not in json.dumps(seen)
    assert (tmp_path / '.tm-settings-seen-run1.json').stat().st_mode & 0o777 == 0o600


WORKERS = """
import os, sys
def worker():
    pid = os.fork()
    if not pid:
        import app
        from core import settings
        settings.load_settings()
        print("reason:", settings.settings_unreadable(), flush=True)
        os._exit(0)
    os.waitpid(pid, 0)
worker()
open(os.environ["SETTINGS_PATH"], "w").close()
worker()
"""


def test_workers_of_one_parent_share_what_the_file_had_without_a_run_id(tmp_path):
    text = SETTINGS_PATH.read_text()
    run, path = _start(tmp_path, text, code=WORKERS)
    first, second = [line for line in run.stdout.splitlines() if line.startswith('reason:')]
    assert first == 'reason: '
    assert 'the file is empty now' in second
    assert path.read_text() == ''
    assert 'AUTO-GENERATED' not in run.stdout


def test_a_start_of_its_own_uses_the_file_as_it_is(tmp_path):
    code = 'import app; from core import settings as s; s.load_settings(); print("reason:", s.settings_unreadable())'
    for text in (SETTINGS_PATH.read_text(), ''):
        run, _path = _start(tmp_path, text, code=code)
        assert 'reason: \n' in run.stdout, run.stdout
    assert not list(tmp_path.glob('.tm-settings-seen-*'))
