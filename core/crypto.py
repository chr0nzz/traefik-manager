import os
import threading
import time

from cryptography.fernet import Fernet, InvalidToken

from core import env, locks
from core.env import logger


def _private(path, flags):
    return os.open(path, flags, 0o600)


def _stored_key() -> str:
    for _ in range(20):
        with open(env.OTP_KEY_PATH) as f:
            key = f.read().strip()
        if key:
            break
        time.sleep(0.05)
    return key


def _create_key() -> str:
    key = Fernet.generate_key().decode()
    os.makedirs(os.path.dirname(env.OTP_KEY_PATH), exist_ok=True)
    tmp = f'{env.OTP_KEY_PATH}.tmp.{os.getpid()}.{threading.get_ident()}'
    try:
        with locks.open_new(tmp, opener=_private) as f:
            f.write(key)
            f.flush()
            os.fsync(f.fileno())
        try:
            os.link(tmp, env.OTP_KEY_PATH)
        except FileExistsError:
            raise
        except OSError:
            with open(env.OTP_KEY_PATH, 'x', opener=_private) as f:
                f.write(key)
    except FileExistsError:
        return _stored_key()
    finally:
        try:
            os.unlink(tmp)
        except OSError:
            pass
    logger.warning(
        "Generated a new secret encryption key at %s. Any secret stored with an earlier "
        "key - the two-factor secret, the OIDC client secret, the git backup token - "
        "can no longer be read and has to be entered again.", env.OTP_KEY_PATH)
    return key


def get_otp_fernet() -> Fernet:
    key = os.environ.get('OTP_ENCRYPTION_KEY', '').strip()
    if not key:
        key = _stored_key() if os.path.exists(env.OTP_KEY_PATH) else _create_key()
    return Fernet(key.encode() if isinstance(key, str) else key)

def encrypt_secret(secret: str) -> str:
    if not secret:
        return ''
    return get_otp_fernet().encrypt(secret.encode()).decode()


FERNET_PREFIX = 'gAAAAA'
_plaintext_count = 0


def looks_encrypted(value: str) -> bool:
    return isinstance(value, str) and value.startswith(FERNET_PREFIX)


def plaintext_secrets_seen() -> bool:
    return _plaintext_count > 0


def clear_plaintext_seen():
    global _plaintext_count
    _plaintext_count = 0


def decrypt_secret(token: str) -> str:
    if not token:
        return ''
    if not looks_encrypted(token):
        global _plaintext_count
        _plaintext_count += 1
        return token
    try:
        return get_otp_fernet().decrypt(token.encode()).decode()
    except (InvalidToken, Exception):
        logger.error("Failed to decrypt a stored secret - the encryption key does not match the "
                     "one it was stored with. Anything relying on that secret, including "
                     "two-factor sign-in, will behave as if it was never set. Restore %s or "
                     "OTP_ENCRYPTION_KEY, or set the secret again.", env.OTP_KEY_PATH)
        return ''
