import os

import pytest

import core.env as env
import core.settings as settings_mod
from core import config
from conftest import SETTINGS_PATH


@pytest.fixture
def as_root(monkeypatch):
    given = []
    real_stat, real_fstat = os.stat, os.fstat

    def owned(st, uid, gid):
        fields = list(st)
        fields[4], fields[5] = uid, gid
        return os.stat_result(fields)

    def fake_stat(path, *a, **k):
        st = real_stat(path, *a, **k)
        return owned(st, 1234, 5678) if str(path) in (str(SETTINGS_PATH), env.CONFIG_DIR) else st

    monkeypatch.setattr(os, 'geteuid', lambda: 0)
    monkeypatch.setattr(os, 'stat', fake_stat)
    monkeypatch.setattr(os, 'fstat', lambda fd: owned(real_fstat(fd), 0, 0))
    monkeypatch.setattr(os, 'fchown', lambda fd, uid, gid: given.append((os.readlink(f'/proc/self/fd/{fd}'), uid, gid)))
    return given


def test_root_keeps_the_owner_and_mode_of_the_settings(app_module, as_root):
    os.chmod(SETTINGS_PATH, 0o600)
    result = app_module.app.test_cli_runner().invoke(args=['reset-password', '--stdin'], input='another-password\n')
    assert result.exit_code == 0, result.output
    path, uid, gid = as_root[0]
    assert path.startswith(str(SETTINGS_PATH) + '.tmp.')
    assert (uid, gid) == (1234, 5678)
    assert os.lstat(SETTINGS_PATH).st_mode & 0o777 == 0o600


def test_new_files_go_to_the_owner_of_the_settings(app_module, as_root, monkeypatch, tmp_path):
    folder = SETTINGS_PATH.parent
    (folder / 'old-file').write_text('')
    target = tmp_path / 'elsewhere'
    target.write_text('x')
    monkeypatch.setattr(env, '_NAMES_AT_START', set(os.listdir(folder)))
    made = [folder / 'manager-new.lock', folder / 'new-link', folder / 'second-name']
    made[0].write_text('')
    made[1].symlink_to(target)
    os.link(target, made[2])
    try:
        result = app_module.app.test_cli_runner().invoke(args=['reset-password', '--stdin'], input='short\n')
        assert result.exit_code == 1
        assert [os.path.basename(p) for p, _uid, _gid in as_root] == ['manager-new.lock']
    finally:
        for path in made + [folder / 'old-file']:
            path.unlink()


def test_other_users_change_no_owner(app_module, monkeypatch):
    monkeypatch.setattr(os, 'fchown', lambda *a: pytest.fail('chown'))
    settings_mod.update_settings(default_theme='dark')
    env.give_new_files_to_owner()


def test_a_private_file_is_never_written_through_a_link(tmp_path):
    target = tmp_path / 'target'
    target.write_text('kept')
    (tmp_path / 'file.tmp').symlink_to(target)
    with config.open_private(str(tmp_path / 'file.tmp'), str(tmp_path / 'file')) as fh:
        fh.write('new')
    assert target.read_text() == 'kept'
    assert (tmp_path / 'file.tmp').read_text() == 'new'
