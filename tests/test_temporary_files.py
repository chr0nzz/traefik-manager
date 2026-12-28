import os
import re
import stat
import threading

import pytest

import core.acme_store as acme_store
import core.backups as backups
import core.config as cfg_mod
import core.env as env
import core.git as git_mod
from conftest import ROOT


@pytest.fixture
def victim(tmp_path):
    path = tmp_path / 'victim'
    path.write_text('important')
    path.chmod(0o600)
    yield path
    assert path.read_text() == 'important' and stat.S_IMODE(path.stat().st_mode) == 0o600


def _planted(path, victim):
    tmp = f'{path}.tmp.{os.getpid()}.{threading.get_ident()}'
    os.symlink(victim, tmp)
    return tmp


@pytest.mark.parametrize('write', [
    lambda app, path: cfg_mod.save_config({'http': {}}, path),
    lambda app, path: app._atomic_write(path, 'http: {}\n'),
    lambda app, path: app._write_restored(path, 'http: {}\n'),
])
def test_a_save_does_not_follow_a_link_in_place_of_its_temporary_file(tmp_path, victim, app_module, write):
    folder = tmp_path / 'conf'
    folder.mkdir()
    path = folder / 'dynamic.yml'
    path.write_text('tcp: {}\n')
    path.chmod(0o644)
    _planted(path, victim)
    write(app_module, str(path))
    assert 'http' in path.read_text() and not path.is_symlink()
    assert os.listdir(folder) == ['dynamic.yml']
    assert stat.S_IMODE(path.stat().st_mode) == 0o644


def test_a_swapped_temporary_file_is_not_used(tmp_path, victim):
    path = tmp_path / 'dynamic.yml'
    path.write_text('tcp: {}\n')
    path.chmod(0o644)
    tmp = _planted(path, victim)
    with pytest.raises(OSError):
        cfg_mod._replace_or_copy(tmp, str(path))
    assert path.read_text() == 'tcp: {}\n' and not path.is_symlink()


def test_a_save_keeps_mode_and_times(tmp_path):
    path = tmp_path / 'dynamic.yml'
    path.write_text('tcp: {}\n')
    path.chmod(0o640)
    os.utime(path, (1000, 2000))
    cfg_mod.save_config({'http': {}}, str(path))
    assert (stat.S_IMODE(path.stat().st_mode), path.stat().st_mtime) == (0o640, 2000)


def test_a_backup_is_a_new_file_with_the_mode_of_its_source(tmp_path, monkeypatch, victim):
    monkeypatch.setattr(env, 'BACKUP_DIR', str(tmp_path / 'bak'))
    (tmp_path / 'bak').mkdir()
    stamps = iter(['20260101_000000', '20260101_000001'])
    monkeypatch.setattr(backups, '_stamp', lambda: next(stamps))
    monkeypatch.setattr(backups, '_pause', lambda: None)
    path = tmp_path / 'dynamic.yml'
    path.write_text('tcp: {}\n')
    path.chmod(0o600)
    dangling = tmp_path / 'made'
    os.symlink(dangling, tmp_path / 'bak' / f'{backups.backup_base(str(path))}.20260101_000000.bak')
    made = backups.create_backup(str(path))
    assert made.endswith('20260101_000001.bak') and not dangling.exists()
    assert open(made).read() == 'tcp: {}\n' and stat.S_IMODE(os.stat(made).st_mode) == 0o600


def test_a_narrowed_file_is_not_the_target_of_a_link(tmp_path):
    target = tmp_path / 'target'
    target.write_text('x')
    target.chmod(0o644)
    own = tmp_path / 'own'
    own.write_text('x')
    own.chmod(0o644)
    os.symlink(target, tmp_path / 'link')
    cfg_mod.tighten_secret_files(str(tmp_path / 'link'), str(own))
    assert stat.S_IMODE(target.stat().st_mode) == 0o644
    assert stat.S_IMODE(own.stat().st_mode) == 0o600


def test_a_store_and_its_backup_stay_private(tmp_path, monkeypatch):
    monkeypatch.setattr(env, 'BACKUP_DIR', str(tmp_path))
    store = tmp_path / 'acme.json'
    store.write_text('{}')
    store.chmod(0o644)
    assert stat.S_IMODE(os.stat(acme_store.backup(str(store))).st_mode) == 0o600
    acme_store.write_in_place(str(store), {'le': {}})
    assert stat.S_IMODE(store.stat().st_mode) == 0o600


def test_no_mode_is_set_through_a_path_and_no_temporary_file_follows_a_link():
    assert git_mod
    for path in [ROOT / 'app.py', *sorted((ROOT / 'core').glob('*.py'))]:
        src = path.read_text()
        assert not re.search(r'os\.l?ch(mod|own)\(|shutil\.(copystat|copy2|copy|copymode)\(', src), path.name
        assert not re.search(r"(?<![\w.])open\((tmp|dest), *'[wa]", src), path.name
