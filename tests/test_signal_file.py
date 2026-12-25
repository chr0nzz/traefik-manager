import os

import pytest


@pytest.fixture
def signal(app_module, monkeypatch, tmp_path):
    path = tmp_path / 'signals' / 'restart.sig'
    monkeypatch.setenv('SIGNAL_FILE_PATH', str(path))
    return path


def test_the_signal_file_is_made_and_emptied(app_module, signal):
    assert app_module._restart_via_signal_file() is True
    signal.write_text('old')
    os.utime(signal, (1, 1))
    assert app_module._restart_via_signal_file() is True
    assert signal.read_text() == '' and signal.stat().st_mtime > 1


@pytest.mark.parametrize('kind', ['link', 'pipe', 'folder'])
def test_the_signal_file_is_a_regular_file(app_module, signal, tmp_path, kind):
    signal.parent.mkdir()
    target = tmp_path / 'target'
    target.write_text('kept')
    {'link': lambda: signal.symlink_to(target), 'pipe': lambda: os.mkfifo(signal), 'folder': signal.mkdir}[kind]()
    assert app_module._restart_via_signal_file() is False
    assert target.read_text() == 'kept'
