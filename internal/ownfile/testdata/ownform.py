import datetime
import json
import math
import re
from json.encoder import encode_basestring

from ruamel.yaml import YAML

_ESCAPE = re.compile('[\x7f-\uffff]')


def _join(text):
    if not any('\ud800' <= c <= '\udfff' for c in text):
        return text
    return text.encode('utf-16-le', 'surrogatepass').decode('utf-16-le', 'replace')


def _text(value):
    return _ESCAPE.sub(lambda m: '\\u%04x' % ord(m.group()), encode_basestring(_join(value)))


def _float(value):
    if math.isnan(value):
        return 'null'
    if math.isinf(value):
        return '1e999' if value > 0 else '-1e999'
    return repr(value)


def _key(key):
    if isinstance(key, str):
        return _join(key)
    if isinstance(key, (datetime.date, bytes)):
        return _plain(key)
    return _write(key, '')


def _plain(value):
    return value.decode('utf-8', 'replace') if isinstance(value, bytes) else str(value)


def _write(value, nl):
    if value is None:
        return 'null'
    if isinstance(value, bool):
        return 'true' if value else 'false'
    if isinstance(value, str):
        return _text(value)
    if isinstance(value, int):
        return str(int(value))
    if isinstance(value, float):
        return _float(value)
    if isinstance(value, (datetime.date, bytes)):
        return _text(_plain(value))
    inner = nl + '  ' if nl else ''
    if isinstance(value, dict):
        items = {_key(k): v for k, v in value.items()}
        body = [f'{inner}{_text(k)}: {_write(v, inner)}' for k, v in items.items()]
        opened, closed = '{', '}'
    elif isinstance(value, (list, tuple)):
        body = [inner + _write(v, inner) for v in value]
        opened, closed = '[', ']'
    else:
        raise TypeError(f'cannot store a {type(value).__name__}')
    if not body:
        return opened + closed
    return opened + ','.join(body) + nl + closed


def dumps(value):
    return _write(value, '\n') + '\n'


def is_json(text):
    try:
        json.loads(text)
        return True
    except (ValueError, RecursionError):
        return False


def loads(text):
    try:
        return json.loads(text)
    except (ValueError, RecursionError):
        return YAML(typ='safe').load(text)
