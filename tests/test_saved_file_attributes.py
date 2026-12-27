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


@pytest.mark.parametrize('readable', [True, False])
@pytest.mark.parametrize('refused', [False, True])
def test_a_saved_file_gets_its_owner_last(config, monkeypatch, refused, readable):
    calls = []
    chmod, utime = os.fchmod, os.utime
    if not readable:
        opened = os.open

        def no_read(path, flags, *args, **kwargs):
            if str(path) == str(config) and flags & os.O_ACCMODE == os.O_RDONLY and flags & os.O_NONBLOCK:
                raise PermissionError(errno.EACCES, 'no')
            return opened(path, flags, *args, **kwargs)
        monkeypatch.setattr(os, 'open', no_read)

    def fchown(fd, uid, gid):
        calls.append(('owner', uid, gid))
        if refused:
            raise PermissionError(errno.EPERM, 'no')

    def fchmod(fd, mode):
        calls.append(('mode', mode))
        chmod(fd, mode)

    def times(fd, **kwargs):
        calls.append(('times',))
        utime(fd, **kwargs)
    monkeypatch.setattr(os, 'utime', times)
    monkeypatch.setattr(os, 'fchown', fchown)
    monkeypatch.setattr(os, 'fchmod', fchmod)
    cfg_mod.save_config({'http': {}}, str(config))
    was = config.stat()
    assert calls == [('times',)] * readable + [('mode', 0o640), ('owner', was.st_uid, was.st_gid)]
    calls.clear()
    backups.create_backup(str(config))
    cfg_mod.save_config({'http': {}}, str(config.parent / 'new.yml'))
    assert calls == [('times',), ('mode', 0o640)]


@pytest.mark.skipif(os.geteuid() != 0, reason='only root can give a file away')
def test_root_gives_a_saved_file_back_to_its_owner(config):
    os.chown(config, 1234, 2345)
    cfg_mod.save_config({'http': {}}, str(config))
    was = config.stat()
    assert (was.st_uid, was.st_gid, stat.S_IMODE(was.st_mode)) == (1234, 2345, 0o640)


def test_a_temporary_file_is_private_until_the_end(config, monkeypatch, app_module):
    seen = []
    real = cfg_mod._replace_or_copy

    def look(tmp, path):
        seen.append(stat.S_IMODE(os.stat(tmp).st_mode))
        real(tmp, path)
    monkeypatch.setattr(cfg_mod, '_replace_or_copy', look)
    cfg_mod.save_config({'http': {}}, str(config))
    app_module._atomic_write(str(config), 'http: {}\n')
    app_module._write_restored(str(config), 'http: {}\n')
    assert seen == [0o600] * 3 and stat.S_IMODE(config.stat().st_mode) == 0o640
    plain, new = config.parent / 'plain', config.parent / 'new.yml'
    plain.write_text('')
    cfg_mod.save_config({'http': {}}, str(new))
    assert stat.S_IMODE(new.stat().st_mode) == stat.S_IMODE(plain.stat().st_mode)
