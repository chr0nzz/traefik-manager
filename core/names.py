import re

from flask_babel import gettext

FORBIDDEN = re.compile(r'[@/,:{}]|[\x00-\x1f\x7f]')
MAX_LEN   = 100
RESERVED  = ('.', '..')
MESSAGE   = 'A name cannot contain @ / , : { or }'


def refers_to(ref, name) -> bool:
    bare, _, provider = str(ref or '').strip().partition('@')
    return bool(bare) and bare == name and provider in ('', 'file')


def own_name(ref) -> str:
    bare, _, provider = str(ref or '').strip().partition('@')
    return bare if provider in ('', 'file') else ''


def name_error(name) -> str:
    if not isinstance(name, str) or not name.strip():
        return gettext('Give it a name')
    name = name.strip()
    if name in RESERVED:
        return gettext('That name is reserved')
    if len(name) > MAX_LEN:
        return gettext('Keep the name to %(max)d characters or fewer', max=MAX_LEN)
    if FORBIDDEN.search(name):
        return gettext('A name cannot contain any of these characters: %(chars)s', chars='@ / , : { }')
    return ''


def valid(name) -> bool:
    return not name_error(name)
