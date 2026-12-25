import base64
import datetime
import hashlib
import json
import os
import random
import shutil
import sys
import time
import tempfile
import types
import uuid
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp())
os.environ['SETTINGS_PATH'] = str(TMP / 'manager.yml')
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

import bcrypt  # noqa: E402
import cryptography.fernet as fernet_mod  # noqa: E402
import pyotp  # noqa: E402
from cryptography.fernet import Fernet  # noqa: E402
from flask import Flask  # noqa: E402
from itsdangerous import TimestampSigner  # noqa: E402

from core import rate_store  # noqa: E402

SECRET_KEY = 'f3b1c0ffee5eed0ddba11ab1edeadbeefcafe0123456789abcdef0123456789a'
NOW = 1766100000
SALTS = random.Random(20261219)
time.time = lambda: float(NOW)
bcrypt.gensalt = lambda rounds=12, prefix=b'2b': bcrypt_salt(SALTS.randbytes(16), rounds)
fernet_mod.os = types.SimpleNamespace(urandom=SALTS.randbytes)


def keep(name, text):
    path = HERE / name
    if '--check' in sys.argv:
        if not path.exists() or path.read_text() != text:
            sys.exit(f'{path.relative_to(ROOT)} is out of date')
        return
    path.write_text(text)


def bcrypt_salt(raw, rounds):
    text = base64.b64encode(raw).decode().rstrip('=')
    alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/'
    return b'$2b$%02d$' % rounds + text.translate(str.maketrans(alphabet, './' + alphabet[:62])).encode()


def session_cookie(data, ts):
    app = Flask(__name__)
    app.secret_key = SECRET_KEY
    old = TimestampSigner.get_timestamp
    TimestampSigner.get_timestamp = lambda self: ts
    try:
        with app.app_context():
            payload = app.session_interface.serializer.dumps(data)
            return app.session_interface.get_signing_serializer(app).dumps(data), payload
    finally:
        TimestampSigner.get_timestamp = old


def sessions():
    cases = [
        ('login', {'authenticated': True, 'epoch': 3, 'last_active': 1766099990.123456,
                   'csrf_token': 'a' * 64, '_permanent': True}),
        ('empty', {}),
        ('unicode', {'otp_next': '/routes?q=café ☃ \U0001F600', 'lang': 'de'}),
        ('control', {'otp_next': 'a"b\\c\n\t\x01\x7f/<>&'}),
        ('tagged', {'pair': (1, 'two'), 'blob': b'\x00\xffhi', 'id': uuid.UUID(int=7),
                    'di': {' t': [1]}, 'nested': {'z': 1, 'a': [True, None, 2.5]}}),
        ('compressed', {'csrf_token': 'b' * 64, 'otp_next': '/x' * 400, 'authenticated': True}),
        ('numbers', {'big': 12345678901234567890, 'neg': -5, 'tiny': 1e-07, 'huge': 1e20,
                     'whole': 3.0, 'otp_started': NOW - 10}),
        ('order', {'b': 1, 'a': 2, 'B': 3, 'é': 4, '_x': 5}),
    ]
    out = []
    for name, data in cases:
        cookie, payload = session_cookie(data, NOW - 60)
        out.append({'name': name, 'ts': NOW - 60, 'cookie': cookie, 'payload': payload})
    return out


def passwords():
    out = []
    for pw in ['correct horse', 'pässwörd \U0001F511', 'a' * 72, 'short']:
        out.append({'password': pw, 'hash': bcrypt.hashpw(pw.encode(), bcrypt.gensalt(4)).decode()})
    out.append({'password': 'cost twelve', 'hash': bcrypt.hashpw(b'cost twelve', bcrypt.gensalt(12)).decode()})
    h = bcrypt.hashpw(b'prefix', bcrypt.gensalt(4)).decode()
    for p in ('$2a$', '$2y$'):
        out.append({'password': 'prefix', 'hash': p + h[4:]})
    return out


def api_keys():
    out = []
    for key in ['tm_' + 'x' * 40, 'kéy']:
        out.append({'key': key, 'hash': 'sha256:' + hashlib.sha256(key.encode()).hexdigest()})
    out.append({'key': 'legacy-key', 'hash': bcrypt.hashpw(b'legacy-key', bcrypt.gensalt(4)).decode()})
    return out


def fernet():
    key = Fernet.generate_key().decode()
    f = Fernet(key)
    tokens = []
    for plain in ['', 'JBSWY3DPEHPK3PXP', 'gh' + 'p' * 40, 'café \U0001F600', 'x' * 100]:
        tokens.append({'plain': plain, 'token': f.encrypt(plain.encode()).decode()})
    return {'key': key, 'tokens': tokens}


def totp():
    out = []
    for secret in ['JBSWY3DPEHPK3PXP', 'KRSXG5CTMVRXEZLUKRSXG5CTMVRXEZLU', 'jbswy3dpehpk3pxp', 'GEZDGNBVGY3TQOJQ']:
        t = pyotp.TOTP(secret)
        for at in [0 + 59, NOW, NOW + 29, 2000000000]:
            out.append({'secret': secret, 'at': at, 'code': t.at(at)})
    t = pyotp.TOTP('JBSWY3DPEHPK3PXP')
    code = t.at(NOW)
    wide = ''.join(chr(0xFF10 + int(c)) for c in code)
    sup = code.translate(str.maketrans('0123456789', '\u2070\u00b9\u00b2\u00b3\u2074\u2075\u2076\u2077\u2078\u2079'))
    checks = []
    for given in [code, wide, sup, ' ' + code, code[:5], '', code + '0']:
        checks.append({'secret': 'JBSWY3DPEHPK3PXP', 'at': NOW, 'given': given,
                       'ok': bool(t.verify(given, for_time=datetime.datetime.fromtimestamp(NOW), valid_window=1))})
    return {'codes': out, 'checks': checks}


def rates():
    st = rate_store.SharedStorage()
    st.incr('LIMITER/login/1/1/minute', 60)
    st.incr('LIMITER/login/1/1/minute', 60)
    st.incr('otp-attempts/abc', 600, 3)
    st.incr('gone', 600)
    st.incr('gone', 600, -1)
    path = Path(st._path())
    raw = path.read_text()
    return {'file': raw, 'written_at': time.time(), 'counts': {k: v[0] for k, v in json.loads(raw).items()},
            'expires': {k: v[1] for k, v in json.loads(raw).items()}}


def main():
    data = {
        'secret_key': SECRET_KEY,
        'now': NOW,
        'sessions': sessions(),
        'passwords': passwords(),
        'api_keys': api_keys(),
        'fernet': fernet(),
        'totp': totp(),
        'rates': rates(),
    }
    shutil.rmtree(TMP, ignore_errors=True)
    keep('python.json', json.dumps(data, indent=1, ensure_ascii=False) + '\n')


if __name__ == '__main__':
    main()
