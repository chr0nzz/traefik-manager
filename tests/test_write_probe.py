import errno
import os

import pytest

import core.env as env


def test_the_write_probe_follows_no_link_and_leaves_nothing(tmp_path):
    victim = tmp_path / 'victim'
    victim.write_text('important')
    folder = tmp_path / 'folder'
    folder.mkdir()
    link = folder / f'.tm-write-probe.{os.getpid()}'
    link.symlink_to(victim)
    assert env._probe_writable(str(folder)) == ''
    assert victim.read_text() == 'important'
    assert [p for p in os.listdir(folder) if p != link.name] == []


@pytest.mark.skipif(os.geteuid() == 0, reason='root writes everywhere')
def test_the_write_probe_still_sees_a_read_only_folder(tmp_path):
    tmp_path.chmod(0o500)
    try:
        assert 'denied' in env._probe_writable(str(tmp_path))
    finally:
        tmp_path.chmod(0o700)


def test_a_write_probe_that_fails_half_way_is_removed(tmp_path, monkeypatch):
    class Full:
        def __init__(self, fh):
            self.fh = fh

        def __enter__(self):
            return self

        def __exit__(self, *a):
            self.fh.close()

        def write(self, text):
            raise OSError(errno.ENOSPC, 'No space left on device')
    real = open
    monkeypatch.setattr('builtins.open', lambda *a, **k: Full(real(*a, **k)))
    said = env._probe_writable(str(tmp_path))
    monkeypatch.undo()
    assert 'No space left' in said and os.listdir(tmp_path) == []
