import copy
import errno
import hashlib
import os
import re
import secrets
import shutil
import stat
import threading
from io import StringIO
from urllib.parse import urlsplit

from flask_babel import gettext
from ruamel.yaml import YAML
from ruamel.yaml.comments import CommentedMap
from ruamel.yaml.emitter import Emitter, RoundTripEmitter
from ruamel.yaml.representer import RoundTripRepresenter, SafeRepresenter

from core import env, i18n, locks
from core.env import logger


SECRET_FILE_MODE = 0o600


def open_private(tmp_path: str, final_path: str):
    mode, owner = SECRET_FILE_MODE, None
    try:
        owner = os.stat(final_path)
        mode = owner.st_mode & 0o777 & SECRET_FILE_MODE
    except OSError:
        pass
    try:
        os.unlink(tmp_path)
    except FileNotFoundError:
        pass
    fd = os.open(tmp_path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, mode)
    if owner is not None and os.geteuid() == 0 and (owner.st_uid, owner.st_gid) != (0, 0):
        try:
            os.fchown(fd, owner.st_uid, owner.st_gid)
        except OSError as exc:
            logger.warning("Could not keep the owner of %s (%s)", final_path, exc)
    return os.fdopen(fd, 'w')


def _name_wide_target(path) -> None:
    try:
        current = os.stat(path).st_mode & 0o777
    except OSError:
        return
    if current & 0o077:
        logger.warning("%s is a link, so its permissions were not narrowed. The file it leads to holds secrets and "
                       "is readable by other users (%o); chmod 600 that file by hand.", path, current)


def tighten_secret_files(*paths) -> None:
    for path in paths:
        try:
            fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
        except OSError as exc:
            if exc.errno == errno.ELOOP:
                _name_wide_target(path)
            continue
        try:
            current = os.fstat(fd).st_mode & 0o777
            if not current & 0o077:
                continue
            os.fchmod(fd, current & SECRET_FILE_MODE)
            logger.info("Narrowed %s from %o to %o - it holds secrets and was readable by "
                        "other users on the host", path, current, current & SECRET_FILE_MODE)
        except OSError as exc:
            logger.warning("Could not narrow the permissions on %s (%s). It holds secrets and "
                           "is readable by other users; chmod 600 it by hand.", path, exc)
        finally:
            os.close(fd)


_STR_TAG = 'tag:yaml.org,2002:str'
_UNSAFE_BREAKS = ('\x85', '\u2028', '\u2029')


class _WholeQuotedEmitter(Emitter):
    def write_double_quoted(self, text, split=True):
        super().write_double_quoted(text, split=False)


class _WholeQuotedRoundTripEmitter(RoundTripEmitter):
    def write_double_quoted(self, text, split=True):
        super().write_double_quoted(text, split=False)


class _BreakSafeRepresenter(RoundTripRepresenter):
    def represent_str(self, data):
        if any(c in data for c in _UNSAFE_BREAKS):
            return self.represent_scalar(_STR_TAG, data, style='"')
        return super().represent_str(data)


_BreakSafeRepresenter.add_representer(str, _BreakSafeRepresenter.represent_str)


class _QuotedStateRepresenter(SafeRepresenter):
    def represent_str(self, data):
        return self.represent_scalar(_STR_TAG, data, style='"')


_QuotedStateRepresenter.add_representer(str, _QuotedStateRepresenter.represent_str)


def state_yaml():
    y = YAML(typ='safe', pure=True)
    y.Representer = _QuotedStateRepresenter
    y.Emitter = _WholeQuotedEmitter
    return y


class ThreadLocalYAML:
    def __init__(self, typ=None):
        self._tl = threading.local()
        self._typ = typ

    def _y(self):
        y = getattr(self._tl, 'y', None)
        if y is None:
            if self._typ:
                y = YAML(typ=self._typ)
            else:
                y = YAML()
                y.Representer = _BreakSafeRepresenter
                y.Emitter = _WholeQuotedRoundTripEmitter
                y.preserve_quotes = True
                y.indent(mapping=2, sequence=4, offset=2)
                y.width = 4096
            self._tl.y = y
        return y

    def load(self, stream):
        return self._y().load(stream)

    def dump(self, data, stream):
        return self._y().dump(data, stream)


yaml = ThreadLocalYAML()
yaml_safe = ThreadLocalYAML(typ='safe')


_parsed_cache = {}
_parsed_cache_lock = threading.Lock()


def read_for_cache(path):
    try:
        with open(path, 'rb') as fh:
            blob = fh.read()
    except OSError:
        return None, None
    return blob, hashlib.blake2b(blob, digest_size=16).digest()


def cached_parse(name, digest):
    if digest is None:
        return None
    with _parsed_cache_lock:
        hit = _parsed_cache.get(name)
    if hit is None or hit[0] != digest:
        return None
    return copy.deepcopy(hit[1])


def store_parse(name, digest, value):
    if digest is not None:
        with _parsed_cache_lock:
            _parsed_cache[name] = (digest, copy.deepcopy(value))
    return value


def forget_parse(name=None):
    with _parsed_cache_lock:
        if name is None:
            _parsed_cache.clear()
        else:
            _parsed_cache.pop(name, None)


_INPLACE_PATHS = set()


def _attribute_names(source: int) -> list:
    if not hasattr(os, 'listxattr'):
        return []
    try:
        return os.listxattr(source)
    except OSError as e:
        if e.errno not in (errno.ENOTSUP, errno.ENODATA, errno.EINVAL):
            raise
        return []


def keep_stat(source: int, target: int):
    was = os.fstat(source)
    for name in _attribute_names(source):
        try:
            os.setxattr(target, name, os.getxattr(source, name))
        except OSError as e:
            if e.errno not in (errno.EPERM, errno.ENOTSUP, errno.ENODATA, errno.EINVAL, errno.EACCES):
                raise
    os.utime(target, ns=(was.st_atime_ns, was.st_mtime_ns))
    os.fchmod(target, stat.S_IMODE(was.st_mode))


def _keep_owner(was, target):
    try:
        os.fchown(target, was.st_uid, was.st_gid)
    except OSError as e:
        logger.debug("Could not keep the owner of a saved file: %s", e)


def _keep_stat_of(path, target):
    try:
        source = os.open(path, os.O_RDONLY | os.O_NONBLOCK)
    except OSError:
        try:
            was = os.stat(path)
        except FileNotFoundError:
            return
        os.fchmod(target, stat.S_IMODE(was.st_mode))
        _keep_owner(was, target)
        return
    try:
        keep_stat(source, target)
        _keep_owner(os.fstat(source), target)
    finally:
        os.close(source)


def _replace_or_copy(tmp: str, path: str):
    with open(tmp, 'rb', opener=lambda p, flags: os.open(p, flags | os.O_NOFOLLOW | os.O_NONBLOCK)) as written:
        _keep_stat_of(path, written.fileno())
        _put_in_place(tmp, path, written)


def _put_in_place(tmp, path, written):
    try:
        os.replace(tmp, path)
    except OSError as e:
        if e.errno not in (errno.EBUSY, errno.EXDEV):
            raise
        if path not in _INPLACE_PATHS:
            _INPLACE_PATHS.add(path)
            logger.info(f"{path} is a bind-mounted file, writing through it in place")
        with locks.file_lock(path):
            with open(path, 'wb') as out:
                shutil.copyfileobj(written, out)


def safe_file_path(path: str) -> str:
    if not path:
        return ''
    resolved = os.path.realpath(path)
    if resolved in getattr(env, 'ALLOWED_FILES', []):
        return resolved
    if any(resolved.startswith(p) for p in env.ALLOWED_FILE_PREFIXES):
        return resolved
    logger.warning(f"Blocked unsafe file path: {path!r}")
    return ''


def readable_config_path(path: str) -> str:
    if not path:
        return ''
    resolved = os.path.realpath(path)
    allowed  = list(env.ALLOWED_FILE_PREFIXES)
    exact    = []
    from_env = []
    for ev in ('STATIC_CONFIG_PATH', 'ACCESS_LOG_PATH', 'ACME_JSON_PATH', 'PLUGINS_DIR'):
        from_env.extend(os.environ.get(ev, '').split(','))
    for part, trusted in ([(p, True) for p in from_env]
                          + [(p, False) for p in getattr(env, 'READ_PATHS', [])]):
        part = part.strip()
        if not part:
            continue
        real = os.path.realpath(part)
        if not trusted and not os.path.isdir(real):
            exact.append(real)
            continue
        base = real if os.path.isdir(real) else os.path.dirname(real)
        if base and base != os.sep:
            allowed.append(base.rstrip(os.sep) + os.sep)
        else:
            exact.append(real)
    if resolved in exact or any(resolved.startswith(p) for p in allowed):
        return resolved
    logger.warning(f"Blocked read of unsafe path: {path!r}")
    return ''


_APP_DIR     = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
_CODE_DIRS   = ('core', 'templates', 'static', 'agent', 'scripts', 'tests', '.git')
_KERNEL_DIRS = ('/proc', '/sys', '/dev')


def _inside(real: str, base: str) -> bool:
    return real == base or real.startswith(base.rstrip(os.sep) + os.sep)


def _is_code(real: str) -> bool:
    app_dir = os.path.realpath(_APP_DIR)
    return (real == app_dir or any(_inside(real, os.path.join(app_dir, d)) for d in _CODE_DIRS)
            or (os.path.dirname(real) == app_dir and real.endswith('.py')))


def _settings_part_problem(kind: str, part: str) -> str:
    real = os.path.realpath(part)
    for base in _KERNEL_DIRS:
        if _inside(real, base):
            return i18n.Message(f'{part} is inside {base}',
                                lambda: gettext('%(path)s is inside %(base)s', path=part, base=base))
    config_dir = os.path.realpath(env.CONFIG_DIR)
    if ((env.is_own_state(real) and not (kind == 'geoip' and _inside(real, os.path.realpath(env.GEOIP_DIR))))
            or real in (os.path.realpath(env.SECRET_KEY_PATH), os.path.realpath(env.OTP_KEY_PATH))
            or (os.path.dirname(real) == config_dir and os.path.basename(real).startswith('.'))):
        return i18n.Message(f"{part} is one of Traefik Manager's own files",
                            lambda: gettext("%(path)s is one of Traefik Manager's own files", path=part))
    if _is_code(real):
        return i18n.Message(f"{part} is part of Traefik Manager's code",
                            lambda: gettext("%(path)s is part of Traefik Manager's code", path=part))
    if kind == 'static':
        if os.path.splitext(real)[1].lower() not in ('.yml', '.yaml', '.toml'):
            return i18n.Message(f'{part} is not a .yml, .yaml or .toml file',
                                lambda: gettext('%(path)s is not a .yml, .yaml or .toml file', path=part))
        if not os.path.isfile(real):
            return i18n.Message(f'{part} is not an existing file',
                                lambda: gettext('%(path)s is not an existing file', path=part))
    elif kind == 'acme':
        if not os.path.isdir(real) and not real.lower().endswith('.json'):
            return i18n.Message(f'{part} is not a .json file or a directory',
                                lambda: gettext('%(path)s is not a .json file or a directory', path=part))
    elif os.path.isdir(real):
        return i18n.Message(f'{part} is a directory, not a file',
                            lambda: gettext('%(path)s is a directory, not a file', path=part))
    return ''


def settings_path_problem(kind: str, path: str) -> str:
    raw   = str(path or '').strip()
    parts = [p.strip() for p in raw.split(',') if p.strip()] if kind == 'acme' else ([raw] if raw else [])
    for part in parts:
        problem = _settings_part_problem(kind, part)
        if problem:
            return problem
    return ''


def is_safe_path(path: str) -> bool:
    if not env.ACTIVE_CONFIG_DIR:
        return False
    try:
        return os.path.realpath(path).startswith(os.path.realpath(env.ACTIVE_CONFIG_DIR) + os.sep)
    except Exception:
        return False


def restorable(path: str, stores=()) -> bool:
    real = os.path.realpath(path)
    return bool(path) and not env.is_own_state(real) and not _is_code(real) \
        and real not in {os.path.realpath(s) for s in stores if s}


def resolve_config_path(s: str) -> str:
    if not s:
        return env.CONFIG_PATH
    s = s.strip()
    for p in env.CONFIG_PATHS:
        if s == p or s == os.path.basename(p):
            return p
    if env.ACTIVE_CONFIG_DIR and '/' not in s and '\\' not in s:
        if not s.endswith(('.yml', '.yaml')):
            s = s + '.yml'
        candidate = os.path.join(env.ACTIVE_CONFIG_DIR, s)
        if is_safe_path(candidate) and not env.is_own_state(candidate):
            return candidate
    logger.warning(f"Config file not in CONFIG_PATHS: {s!r}")
    return ''


_DOMAIN_SEP = re.compile(r'[\s,]+')


def parse_domains(raw) -> list:
    items = raw if isinstance(raw, (list, tuple)) else [raw]
    out = []
    for item in items:
        if item is None:
            continue
        for part in _DOMAIN_SEP.split(str(item)):
            d = part.strip().lower()
            if d and d not in out:
                out.append(d)
    return out


def safe_api_url(url: str) -> str:
    url = url.strip()
    if any(url.startswith(s) for s in env.ALLOWED_API_SCHEMES):
        return url
    logger.warning(f"Blocked unsafe API URL: {url!r}")
    return ''


def same_api_origin(a: str, b: str) -> bool:
    try:
        left, right = urlsplit(str(a or '').strip()), urlsplit(str(b or '').strip())
        left_port, right_port = left.port, right.port
    except ValueError:
        return False
    if not (left.scheme and left.hostname and right.scheme and right.hostname):
        return False
    defaults = {'http': 80, 'https': 443}
    return (left.scheme.lower() == right.scheme.lower()
            and left.hostname.lower() == right.hostname.lower()
            and (left_port or defaults.get(left.scheme.lower())) == (right_port or defaults.get(right.scheme.lower()))
            and left.path.rstrip('/') == right.path.rstrip('/'))


def _next_template(text, pos):
    while True:
        start = text.find('{{', pos)
        if start < 0:
            return -1, -1
        close = text.find('}', start + 2)
        if close < 0:
            return -1, -1
        if text.startswith('}', close + 1):
            return start, close + 2
        pos = close + 1


def _template_spans(text, literals=False):
    spans = []
    pos = 0
    tpl = _next_template(text, 0)
    lit = text.find(_TPL_PREFIX) if literals else -1
    while tpl[0] >= 0 or lit >= 0:
        if 0 <= tpl[0] and (lit < 0 or tpl[0] < lit):
            spans.append(tpl)
            pos = tpl[1]
        else:
            spans.append((lit, lit + len(_TPL_PREFIX)))
            pos = lit + len(_TPL_PREFIX)
        if 0 <= tpl[0] < pos:
            tpl = _next_template(text, pos)
        if 0 <= lit < pos:
            lit = text.find(_TPL_PREFIX, pos)
    return spans


def _replace_spans(text, fn, literals=False):
    spans = _template_spans(text, literals)
    if not spans:
        return text
    out = []
    pos = 0
    for start, end in spans:
        out.append(text[pos:start])
        out.append(fn(text[start:end]))
        pos = end
    out.append(text[pos:])
    return ''.join(out)


_TEMPLATE_NONCE = secrets.token_hex(8)


def sanitize_go_templates(raw):
    mapping = {}
    counter = [0]

    def _replace(match):
        key = f'__TM_TEMPLATE_{_TEMPLATE_NONCE}_{counter[0]}__'
        mapping[key] = match
        counter[0] += 1
        return key
    return _replace_spans(raw, _replace), mapping


def restore_go_templates(obj, mapping, _seen=None):
    if not mapping:
        return obj
    if isinstance(obj, str):
        for ph, orig in mapping.items():
            obj = obj.replace(ph, orig)
        return obj
    if not isinstance(obj, (dict, list)):
        return obj
    seen = {} if _seen is None else _seen
    if id(obj) in seen:
        return seen[id(obj)]
    if isinstance(obj, dict):
        out = {}
        seen[id(obj)] = out
        for k, v in obj.items():
            out[k] = restore_go_templates(v, mapping, seen)
        return out
    out = []
    seen[id(obj)] = out
    out.extend(restore_go_templates(item, mapping, seen) for item in obj)
    return out


_TPL_PREFIX = '__TM_TPL_'


def _token_prefix(nonce):
    return f'{_TPL_PREFIX}{nonce}_'


def _is_template(text):
    return len(text) >= 4 and text.startswith('{{') and text.endswith('}}') and '}' not in text[2:-2]


def hide_go_templates(raw: str, nonce: str) -> str:
    prefix = _token_prefix(nonce)
    return _replace_spans(raw, lambda t: prefix + t.encode('utf-8').hex() + '__', literals=True)


def show_go_templates(text: str, nonce: str) -> str:
    prefix = _token_prefix(nonce)
    if prefix not in text:
        return text

    def _original(m):
        try:
            decoded = bytes.fromhex(m.group(1)).decode('utf-8')
        except ValueError:
            return m.group(0)
        if decoded == _TPL_PREFIX or _is_template(decoded):
            return decoded
        return m.group(0)
    return re.sub(re.escape(prefix) + r'([0-9a-f]+)__', _original, text)


def _same_type(value, text):
    if text == value or type(value) is str:
        return text
    try:
        return type(value)(text)
    except TypeError:
        return text


def _hide_scalar(value, nonce):
    if not isinstance(value, str) or ('{{' not in value and _TPL_PREFIX not in value):
        return value
    return _same_type(value, hide_go_templates(value, nonce))


def _show_scalar(value, nonce):
    if not isinstance(value, str) or _TPL_PREFIX not in value:
        return value
    return _same_type(value, show_go_templates(value, nonce))


def _rename_keys(obj, renames):
    if isinstance(obj, CommentedMap):
        comments = obj.ca.items
        for pos, key, new_key in renames:
            note = comments.pop(key, None)
            value = obj[key]
            del obj[key]
            obj.insert(pos, new_key, value)
            if note is not None:
                comments[new_key] = note
        return
    mapping = {key: new_key for _, key, new_key in renames}
    pairs = [(mapping.get(k, k), v) for k, v in obj.items()]
    obj.clear()
    obj.update(pairs)


def _scalars_in(obj, fn, seen):
    if not isinstance(obj, (dict, list)):
        return fn(obj)
    if id(obj) in seen:
        return obj
    seen.add(id(obj))
    if isinstance(obj, list):
        for i, item in enumerate(obj):
            changed = _scalars_in(item, fn, seen)
            if changed is not item:
                obj[i] = changed
        return obj
    renames = []
    for pos, key in enumerate(list(obj.keys())):
        value = obj[key]
        changed = _scalars_in(value, fn, seen)
        if changed is not value:
            obj[key] = changed
        new_key = fn(key)
        if new_key != key:
            renames.append((pos, key, new_key))
    if renames:
        _rename_keys(obj, renames)
    return obj


def hide_go_templates_in(obj, nonce):
    return _scalars_in(obj, lambda v: _hide_scalar(v, nonce), set())


def show_go_templates_in(obj, nonce):
    return _scalars_in(obj, lambda v: _show_scalar(v, nonce), set())


class ConfigUnreadable(ValueError):
    def __init__(self, name, detail=''):
        self.name = os.path.basename(str(name or '')) or str(name or '')
        self.detail = detail
        error = detail or i18n.lazy_gettext('it is not a map of sections')
        super().__init__(i18n.lazy_gettext('%(file)s could not be parsed, so nothing was saved. '
                                           'Fix the file first: %(error)s', file=self.name, error=error))

    @property
    def message(self):
        return self.args[0]


def _config_mapping(name, text):
    try:
        data = yaml.load(text)
    except Exception as e:
        raise ConfigUnreadable(name, _parse_error_line(e)) from e
    if not data:
        return {}
    if not isinstance(data, dict):
        raise ConfigUnreadable(name)
    return normalize_empty_sections(data)


def load_config_text(raw, name='') -> dict:
    nonce = secrets.token_hex(8)
    data = _config_mapping(name, hide_go_templates(raw if isinstance(raw, str) else '', nonce))
    return show_go_templates_in(data, nonce) if data else data


def dump_config_text(data, name='') -> str:
    nonce = secrets.token_hex(8)
    hidden = hide_go_templates_in(copy.deepcopy(data) if data else {}, nonce)
    return show_go_templates(dump_readable(hidden, name), nonce)


def dump_readable(data, name) -> str:
    stream = StringIO()
    yaml.dump(data, stream)
    text = stream.getvalue()
    _config_mapping(name, text)
    return text


_PROTO_SECTIONS = {
    'http': ('routers', 'services', 'middlewares', 'serversTransports'),
    'tcp':  ('routers', 'services', 'middlewares', 'serversTransports'),
    'udp':  ('routers', 'services'),
    'tls':  ('options', 'stores'),
}


def normalize_empty_sections(data: dict) -> dict:
    for proto, sections in _PROTO_SECTIONS.items():
        if proto not in data:
            continue
        if data[proto] is None:
            data[proto] = {}
        block = data[proto]
        if not isinstance(block, dict):
            continue
        for section in sections:
            if section in block and block[section] is None:
                block[section] = {}
    return data


def load_config(path=None):
    if path is None:
        path = env.CONFIG_PATH
    if not os.path.exists(path):
        return {}
    with open(path, 'r') as f:
        raw = f.read()
    sanitized, _ = sanitize_go_templates(raw)
    try:
        data = yaml.load(sanitized)
    except Exception as e:
        raise ConfigUnreadable(path, _parse_error_line(e)) from e
    return normalize_empty_sections(data) if data and isinstance(data, dict) else {}


def strip_empty_sections(config: dict) -> dict:
    for proto in ('http', 'tcp', 'udp'):
        if proto in config:
            for section in ('routers', 'services', 'middlewares', 'serversTransports'):
                if section in config[proto] and not config[proto][section]:
                    del config[proto][section]
            if not config[proto]:
                del config[proto]
    if 'tls' in config and isinstance(config['tls'], dict):
        for section in ('options', 'certificates', 'stores'):
            if section in config['tls'] and not config['tls'][section]:
                del config['tls'][section]
        if not config['tls']:
            del config['tls']
    return config


def render_config(data, path) -> str:
    template_map = {}
    if os.path.exists(path):
        with open(path, 'r') as f:
            sanitized, template_map = sanitize_go_templates(f.read())
        _config_mapping(path, sanitized)
    content = dump_readable(data, path)
    for placeholder, original in template_map.items():
        content = content.replace(placeholder, original)
    return content


def save_config(data, path=None):
    path = env.CONFIG_PATH if path is None else path
    write_config_text(render_config(data, path), path)


def write_config_text(content, path):
    tmp = f"{path}.tmp.{os.getpid()}.{threading.get_ident()}"
    try:
        with locks.open_new(tmp, 'w', instead_of=path) as f:
            f.write(content)
            f.flush()
            os.fsync(f.fileno())
        _replace_or_copy(tmp, path)
    finally:
        try:
            os.unlink(tmp)
        except OSError:
            pass
    logger.info(f"Configuration saved: {path}")


_RULE_HOST_RE = re.compile(r'(!?)\s*Host\(`([^`]+)`\)')

_RULE_HOST_ANY_RE = re.compile(
    r'(!?)\s*\b(?:Host|HostSNI)\(\s*((?:(?:`[^`]*`|"(?:[^"\\]|\\.)*")\s*,?\s*)+)\)', re.IGNORECASE)
_RULE_VALUE_RE  = re.compile(r'`([^`]*)`|"((?:[^"\\]|\\.)*)"')
_RULE_REGEXP_RE = re.compile(r'\b(?:HostRegexp|HostSNIRegexp)\s*\(', re.IGNORECASE)


def rule_hosts(rule) -> list:
    return [m.group(2) for m in _RULE_HOST_RE.finditer(str(rule or '')) if m.group(1) != '!']


def rule_host_patterns(rule) -> tuple:
    text = str(rule or '')
    hosts = []
    for match in _RULE_HOST_ANY_RE.finditer(text):
        if match.group(1) == '!':
            continue
        for backtick, quoted in _RULE_VALUE_RE.findall(match.group(2)):
            value = (backtick or quoted).replace('\\"', '"').strip()
            if value:
                hosts.append(value)
    return hosts, bool(_RULE_REGEXP_RE.search(text))


def svc_key(name):
    if not isinstance(name, str):
        return ''
    return name.split('@')[0] if '@' in name else name


def as_dict(val):
    return val if isinstance(val, dict) else {}


def drop_malformed_sections(data: dict) -> list:
    dropped = []
    for proto, sections in _PROTO_SECTIONS.items():
        if proto not in data:
            continue
        block = data[proto]
        if not isinstance(block, dict):
            del data[proto]
            dropped.append(proto)
            continue
        for section in sections:
            if section in block and not isinstance(block[section], dict):
                del block[section]
                dropped.append(f'{proto}.{section}')
    return dropped


_TOP_LEVEL = ''
_SERVICE_SECTIONS = ('http', 'tcp', 'udp')


class ParsedConfigFile:
    __slots__ = ('path', 'exists', 'display', 'error', 'dropped')

    def __init__(self, path):
        self.path = path
        self.exists = False
        self.display = {}
        self.error = None
        self.dropped = []

    def services_view(self) -> dict:
        return {sec: {'services': list(as_dict(self.display.get(sec)).get('services') or {})}
                for sec in _SERVICE_SECTIONS}


def _parse_error_line(exc) -> str:
    msg = str(exc)
    return next((l.strip() for l in msg.splitlines() if l.strip()), msg)


def _parse_into(out: ParsedConfigFile, raw: str) -> ParsedConfigFile:
    sanitized, mapping = sanitize_go_templates(raw)
    try:
        data = yaml.load(sanitized)
    except Exception as e:
        out.error = _parse_error_line(e)
        lenient = YAML()
        lenient.allow_duplicate_keys = True
        try:
            data = lenient.load(sanitized)
        except Exception:
            return out
    if data is None:
        return out
    if not isinstance(data, dict):
        out.dropped = [_TOP_LEVEL]
        return out
    normalize_empty_sections(data)
    out.dropped = drop_malformed_sections(data)
    out.display = restore_go_templates(data, mapping) if mapping else data
    return out


def parse_config_file(path) -> ParsedConfigFile:
    out = ParsedConfigFile(path)
    if not os.path.exists(path):
        return out
    out.exists = True
    try:
        with open(path, 'r') as f:
            raw = f.read()
    except (OSError, UnicodeDecodeError):
        out.error = gettext('Could not read this file')
        return out
    return _parse_into(out, raw)


def parse_config_text(name: str, raw) -> ParsedConfigFile:
    out = ParsedConfigFile(name)
    out.exists = True
    return _parse_into(out, raw if isinstance(raw, str) else '')


def _load_config_display(path):
    return parse_config_file(path).display


def _dropped_text(section: str) -> str:
    if section == _TOP_LEVEL:
        return gettext('The file is not a map of sections, so nothing in it is shown')
    return gettext('%(section)s is not a map, so it is not shown', section=section)


def parse_errors_from(parsed) -> list:
    errors = []
    for p in parsed:
        if not p.exists:
            continue
        name = os.path.basename(p.path)
        if p.error is not None:
            errors.append({'file': name, 'error': p.error})
        errors.extend({'file': name, 'error': _dropped_text(s)} for s in p.dropped)
    return errors


def _get_config_parse_errors():
    return parse_errors_from(parse_config_file(p) for p in env.CONFIG_PATHS)
