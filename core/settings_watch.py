import hashlib
import json
import os
import tempfile
import threading

from core import env

RUN_VAR = 'TM_RUN_ID'
SIGN_IN_KEYS = ('otp_enabled', 'oidc_enabled')

_lock = threading.Lock()
_seen = {}


def held_in(data: dict) -> dict:
    hashed   = data.get('password_hash')
    password = hashed is not None and bool(str(hashed).strip())
    return {
        'empty':    not data,
        'keys':     [str(k) for k in data],
        'given':    [k for k in SIGN_IN_KEYS if data.get(k) is not None],
        'on':       [k for k in SIGN_IN_KEYS if data.get(k)],
        'password': password,
        'admin':    bool(data.get('admin_password_fp')),
        'complete': bool(data.get('setup_complete')) or (password and 'otp_enabled' not in data),
        'local':    bool(data.get('auth_enabled', True)),
        'no_local': 'auth_enabled' in data and data['auth_enabled'] is None,
    }


def _settled(held) -> bool:
    return bool(held) and (held['password'] or held['complete'] or held['admin'])


def _cut_short(before, now, known) -> bool:
    old = [k for k in before['keys'] if k in known]
    new = [k for k in now['keys'] if k in known]
    return 0 < len(new) < len(old) and new == old[:len(new)]


def _lost(before, now, known) -> str:
    if not before:
        return ''
    if _settled(before) and now['empty']:
        return 'the file is empty now'
    if before['password'] and not now['password']:
        return 'password_hash is gone'
    if before['complete'] and not now['complete']:
        return 'setup_complete is gone or off'
    if before['local'] and now['no_local']:
        return 'auth_enabled has no value'
    for key in before['on']:
        if key not in now['given']:
            return f'{key} is gone'
    if _settled(before) and _cut_short(before, now, known):
        return 'the end of the file is gone'
    return ''


def _proc(pid, name) -> bytes:
    with open(f'/proc/{pid}/{name}', 'rb') as fh:
        return fh.read().rstrip(b'\0')


def _run_id() -> str:
    given = os.environ.get(RUN_VAR, '')
    if given:
        return given
    parent = os.getppid()
    try:
        mine = _proc('self', 'cmdline').replace(b'gunicorn: worker', b'gunicorn: master')
        if mine != _proc(parent, 'cmdline'):
            return ''
        started = _proc(parent, 'stat').rpartition(b')')[2].split()[19]
        booted  = _proc('sys/kernel/random', 'boot_id')
    except (OSError, IndexError):
        return ''
    return hashlib.sha256(b'%d %b %b' % (parent, started, booted)).hexdigest()[:32]


def _shared_path() -> str:
    run = _run_id()
    return os.path.join(tempfile.gettempdir(), f'.tm-settings-seen-{run}.json') if run.isalnum() else ''


def _recall():
    path = _shared_path()
    if path:
        try:
            with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW), encoding='utf-8') as fh:
                entry = json.load(fh) if os.fstat(fh.fileno()).st_uid == os.geteuid() else {}
            if entry['path'] == env.SETTINGS_PATH:
                return entry
        except (OSError, ValueError, KeyError, TypeError):
            pass
    return _seen.get(env.SETTINGS_PATH)


def _remember(entry):
    _seen[env.SETTINGS_PATH] = entry
    path = _shared_path()
    if not path:
        return
    tmp = f'{path}.{os.getpid()}.{threading.get_ident()}'
    try:
        with os.fdopen(os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), 'w', encoding='utf-8') as fh:
            json.dump(entry, fh)
        os.replace(tmp, path)
    except OSError:
        pass


def accept(digest: str, held: dict, epoch: int, known) -> str:
    with _lock:
        entry = _seen.get(env.SETTINGS_PATH)
        if entry and entry['digest'] == digest and not held['empty']:
            return ''
        entry  = _recall()
        reason = _lost(entry and entry['held'], held, known)
        if not reason:
            _remember({'path': env.SETTINGS_PATH, 'digest': digest, 'held': held, 'epoch': epoch})
        return reason


def missing() -> str:
    with _lock:
        entry = _recall()
        return 'the file is gone' if entry and _settled(entry['held']) else ''


def last_epoch() -> int:
    with _lock:
        entry = _recall()
        return entry['epoch'] if entry else 0


def forget():
    with _lock:
        _seen.clear()
        path = _shared_path()
        if path:
            try:
                os.unlink(path)
            except OSError:
                pass
