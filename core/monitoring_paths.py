import json
import os
import re

from flask_babel import gettext

from core import config, env, i18n

_FILE_KEYS = frozenset({'certfile', 'keyfile', 'cafiles', 'rootcas', 'cert', 'key', 'ca', 'usersfile'})
_HEAD_BYTES = 64 * 1024
_STORE_BYTES = 64 * 1024 * 1024
_PEM_LINE = re.compile(rb'^-----BEGIN [A-Z0-9 ]+-----', re.MULTILINE)
_USER_LINE = re.compile(
    rb'^[^:"=\r\n]*(?:"[^:"=\r\n]*)?:(?:\$(?:apr1|1|2[abxy]?|5|6)\$|\{S?SHA\})'
    rb'|^[^:"=\r\n]+:[^:\r\n]*:[0-9a-fA-F]{32}[ \t]*\r?$', re.MULTILINE)
_named_cache = {}
_database_cache = {}


def _inside_problem(part, base):
    return i18n.Message(f'{part} is inside {base}',
                        lambda: gettext('%(path)s is inside %(base)s', path=part, base=base))


def _keys_problem(part):
    return i18n.Message(f'{part} holds certificates or keys',
                        lambda: gettext('%(path)s holds certificates or keys', path=part))


def _database_problem(part):
    return i18n.Message(f'{part} is not a GeoIP database',
                        lambda: gettext('%(path)s is not a GeoIP database', path=part))


def _real_paths(value) -> list:
    return [os.path.realpath(p.strip()) for p in str(value or '').split(',') if p.strip()]


def _collect(node, found):
    if isinstance(node, dict):
        for key, value in node.items():
            if str(key).lower() in _FILE_KEYS:
                for item in value if isinstance(value, list) else [value]:
                    if isinstance(item, str) and os.path.isabs(item) and '\n' not in item:
                        found.add(os.path.realpath(item))
            _collect(value, found)
    elif isinstance(node, list):
        for item in node:
            _collect(item, found)


def _stamp(path):
    st = os.stat(path)
    return st.st_ino, st.st_mtime_ns, st.st_size


def _named_in(path) -> set:
    try:
        stamp = _stamp(path)
    except OSError:
        return set()
    hit = _named_cache.get(path)
    if hit is None or hit[0] != stamp:
        found = set()
        _collect(config.parse_config_file(path).display, found)
        hit = _named_cache[path] = (stamp, found)
    return hit[1]


def _is_store(data) -> bool:
    if not isinstance(data, dict):
        return False
    return (isinstance(data.get('Account'), dict) or isinstance(data.get('Certificates'), list)
            or any(isinstance(block, dict) and ('Account' in block or 'Certificates' in block) for block in data.values()))


def _holds_keys(real) -> bool:
    if not os.path.isfile(real):
        return False
    try:
        with open(real, 'rb') as f:
            head = f.read(_HEAD_BYTES)
            if _PEM_LINE.search(head) or _USER_LINE.search(head):
                return True
            if not head.lstrip().startswith(b'{'):
                return False
            try:
                return _is_store(json.loads(head.lstrip().split(b'\n', 1)[0]))
            except ValueError:
                return _is_store(json.loads(head + f.read(_STORE_BYTES)))
    except (OSError, ValueError, RecursionError):
        return False


def is_database(path) -> bool:
    if not os.path.isfile(path):
        return False
    try:
        stamp = _stamp(path)
    except OSError:
        return False
    hit = _database_cache.get(path)
    if hit is None or hit[0] != stamp:
        import maxminddb
        try:
            maxminddb.open_database(path).close()
            valid = True
        except Exception:
            valid = False
        hit = _database_cache[path] = (stamp, valid)
    return hit[1]


def _named_like_a_log(real, base, folders) -> bool:
    names = [os.path.basename(real)]
    if base not in folders:
        names.append(os.path.basename(os.path.dirname(real)))
    return any(word in name.lower() for name in names for word in ('log', 'access'))


def problem(kind, part, acme, static_path, own_files):
    real = os.path.realpath(part)
    if kind == 'geoip' and is_database(real):
        return ''
    stores  = [p for value in acme for p in _real_paths(value)]
    folders = [p for p in stores if os.path.isdir(p)]
    named   = {p for p in stores if p not in folders} | {p for value in own_files for p in _real_paths(value)}
    for path in [*env.CONFIG_PATHS, static_path]:
        named |= _named_in(path) if path else set()
    if real in named or _holds_keys(real):
        return _keys_problem(part)
    etc  = os.path.realpath('/etc')
    base = os.path.dirname(real) if os.path.dirname(real) in folders else etc if real.startswith(etc + os.sep) else ''
    if base and not (kind == 'log' and _named_like_a_log(real, base, folders)):
        return _inside_problem(part, base)
    if kind == 'geoip':
        empty = not os.path.exists(real) or (os.path.isfile(real) and not os.path.getsize(real))
        if not empty or not real.lower().endswith('.mmdb'):
            return _database_problem(part)
    return ''
