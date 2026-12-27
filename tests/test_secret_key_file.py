import errno
import os
import stat
import threading

import pytest
from cryptography.fernet import Fernet

import core.crypto as crypto
import core.env as env


def _fails(code):
    def fail(*args, **kwargs):
        raise OSError(code, os.strerror(code))
    return fail


@pytest.fixture
def key_path(tmp_path, monkeypatch):
    monkeypatch.delenv('OTP_ENCRYPTION_KEY', raising=False)
    path = tmp_path / 'keys' / '.otp_key'
    monkeypatch.setattr(env, 'OTP_KEY_PATH', str(path))
    return path


@pytest.mark.parametrize('links', [True, False])
def test_two_that_make_the_key_at_once_use_one(key_path, monkeypatch, links):
    if not links:
        monkeypatch.setattr(os, 'link', _fails(errno.EPERM))
    ready = threading.Barrier(2)
    generate = Fernet.generate_key

    def together():
        ready.wait(5)
        return generate()
    monkeypatch.setattr(Fernet, 'generate_key', staticmethod(together))
    for _ in range(25):
        key_path.unlink(missing_ok=True)
        made = []
        work = [threading.Thread(target=lambda: made.append(crypto.get_otp_fernet().encrypt(b'x'))) for _ in range(2)]
        for t in work:
            t.start()
        for t in work:
            t.join()
        monkeypatch.setattr(Fernet, 'generate_key', staticmethod(generate))
        stored = crypto.get_otp_fernet()
        monkeypatch.setattr(Fernet, 'generate_key', staticmethod(together))
        assert [stored.decrypt(m) for m in made] == [b'x', b'x']
        assert os.listdir(key_path.parent) == ['.otp_key'] and stat.S_IMODE(key_path.stat().st_mode) == 0o600


def test_a_key_behind_a_link_is_read(key_path, tmp_path):
    key = Fernet.generate_key()
    (tmp_path / 'secret').write_bytes(key)
    key_path.parent.mkdir()
    key_path.symlink_to(tmp_path / 'secret')
    assert crypto.get_otp_fernet().decrypt(Fernet(key).encrypt(b'x')) == b'x'
    assert key_path.is_symlink()
