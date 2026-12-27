import errno
import os
import stat

import pytest

import core.backups as backups
import core.config as cfg_mod
import core.env as env

XATTR = [errno.ENOTSUP, errno.ENODATA, errno.EINVAL]


@pytest.fixture
def config(tmp_path, monkeypatch):
    monkeypatch.setattr(env, 'BACKUP_DIR', str(tmp_path / 'bak'))
    path = tmp_path / 'dynamic.yml'
    path.write_text('tcp: {}\n')
    path.chmod(0o640)
    return path


def _save_and_back_up(path):
    made = backups.create_backup(str(path))
    cfg_mod.save_config({'http': {}}, str(path))
    assert 'http' in path.read_text() and open(made).read() == 'tcp: {}\n'
    assert [stat.S_IMODE(os.stat(p).st_mode) for p in (path, made)] == [0o640, 0o640]


def _fails(code):
    def fail(*args, **kwargs):
        raise OSError(code, os.strerror(code))
    return fail


@pytest.mark.parametrize('code', XATTR)
def test_a_file_system_without_attributes_is_fine(config, monkeypatch, code):
    monkeypatch.setattr(os, 'listxattr', _fails(code))
    _save_and_back_up(config)


@pytest.mark.parametrize('call', ['getxattr', 'setxattr'])
@pytest.mark.parametrize('code', [errno.EPERM, errno.EACCES, *XATTR])
def test_an_attribute_that_cannot_be_copied_is_left_out(config, monkeypatch, call, code):
    monkeypatch.setattr(os, 'listxattr', lambda *a, **k: ['user.a', 'user.b'])
    monkeypatch.setattr(os, 'getxattr', lambda *a, **k: b'x')
    monkeypatch.setattr(os, 'setxattr', lambda *a, **k: None)
    monkeypatch.setattr(os, call, _fails(code))
    _save_and_back_up(config)


@pytest.mark.parametrize('call, code', [('listxattr', errno.EIO), ('setxattr', errno.ENOSPC)])
def test_other_attribute_errors_are_still_errors(config, monkeypatch, call, code):
    monkeypatch.setattr(os, 'listxattr', lambda *a, **k: ['user.a'])
    monkeypatch.setattr(os, 'getxattr', lambda *a, **k: b'x')
    monkeypatch.setattr(os, call, _fails(code))
    with pytest.raises(OSError):
        cfg_mod.save_config({'http': {}}, str(config))
    assert config.read_text() == 'tcp: {}\n'


def test_a_system_without_attribute_calls_is_fine(config, monkeypatch):
    monkeypatch.delattr(os, 'listxattr')
    _save_and_back_up(config)
