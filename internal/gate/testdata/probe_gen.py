import gzip
import hashlib
import io
import json
import os
import random
import sys
import tempfile
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp())
CFG = TMP / 'cfg'
CFG.mkdir()
(CFG / 'dynamic.yml').write_text('http:\n  routers: {}\n')
os.environ.update(
    SETTINGS_PATH=str(CFG / 'manager.yml'),
    CONFIG_PATHS=str(CFG / 'dynamic.yml'),
    BACKUP_DIR=str(TMP / 'backups'),
    TRAEFIK_API_URL='http://traefik.invalid',
    STATIC_CONFIG_PATH=str(CFG / 'traefik.yml'),
    GIT_CONFIG_GLOBAL=str(TMP / 'gitconfig'),
    INACTIVITY_TIMEOUT_MINUTES='30',
    SECRET_KEY='probe-corpus-secret-key-0123456789abcdef',
)
for k in ('AUTH_ENABLED', 'ADMIN_PASSWORD', 'OIDC_ENABLED', 'BASE_PATH', 'COOKIE_SECURE'):
    os.environ.pop(k, None)
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
sys.path.insert(0, str(ROOT / 'internal' / 'localetest'))

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

from core import config  # noqa: E402
import frozen  # noqa: E402
from core import i18n  # noqa: E402
from core import settings  # noqa: E402

LOC = frozen.unpack(TMP / 'locale')
i18n.LOCALE_DIR = str(LOC)
i18n.available_tags.cache_clear()

import core.monitor as monitor  # noqa: E402

monitor.start = lambda: False

NOW = 1766100000.0
time.time = lambda: NOW

import app as tm  # noqa: E402
from itsdangerous import TimestampSigner  # noqa: E402

TimestampSigner.get_timestamp = lambda self: int(NOW)


def stub_views():
    for ep, view in list(tm.app.view_functions.items()):
        if getattr(view, '__wrapped__', None) is None:
            tm.app.view_functions[ep] = lambda *a, **k: ('VIEW', 299)
            continue
        fn = view
        while getattr(fn.__wrapped__, '__wrapped__', None) is not None:
            fn = fn.__wrapped__
        inner = fn.__wrapped__
        done = False
        for cell in fn.__closure__ or ():
            if cell.cell_contents is inner:
                cell.cell_contents = lambda *a, **k: ('VIEW', 299)
                done = True
        if not done:
            raise SystemExit(f'cannot stub {ep}')


stub_views()

USED_DEFAULTS = []
_log = settings.logger


class _Spy:
    def __getattr__(self, name):
        return getattr(_log, name)

    def warning(self, msg, *a, **k):
        if 'using defaults' in str(msg):
            USED_DEFAULTS.append(True)


settings.logger = _Spy()


def load(blob):
    USED_DEFAULTS.clear()
    settings._mark_readable()
    s = settings._load_settings(blob)
    return s, bool(USED_DEFAULTS or settings.settings_unreadable())


API_KEY = 'tm_probe_key_0123456789abcdef'
KEY_HASH = 'sha256:' + hashlib.sha256(API_KEY.encode()).hexdigest()
AUTH = ("auth_enabled: false\nsession_epoch: 5\noidc_enabled: true\nsetup_complete: true\n"
        f"api_keys:\n  - name: a\n    hash: {KEY_HASH}\n    preview: tm_a\n")
KEY = f"{{name: a, hash: '{KEY_HASH}', preview: tm_a}}"

TAGS = ['!custom', '!<!foo>', '!<tag:yaml.org,2002:str>', '!<tag:yaml.org,2002:int>', '!!python/name:os.system',
        '!!python/object:os.x', '!!python/tuple', '!!map', '!!seq', '!!str', '!!int', '!!float', '!!bool', '!!null',
        '!!timestamp', '!!binary', '!!set', '!!omap', '!!pairs', '!!merge', '!!value', '!!yaml', '!', '!e!foo',
        '!!python/str', '!x!y']
TAGGED = ['x', '1', '[a]', '{a: 1}', '[1]', '{}', '[]', 'true', 'false', '2001-12-14', "''", '"x"', '~', '1.5',
          '0x10', 'YQ==', '[{a: 1}]', '[[a, 1]]', '{a: , b: }', '[a, a]', '9' * 4400, '[' + '9' * 4400 + ']']

YEARS = ['0000', '0001', '0002', '1999', '2001', '2024', '9998', '9999']
MONTHS = ['0', '00', '1', '01', '2', '02', '12', '13', '99']
DAYS = ['0', '00', '1', '01', '28', '29', '30', '31', '32']
HOURS = ['0', '00', '9', '23', '24', '25', '99']
MINS = ['00', '59', '60', '99']
SECS = ['00', '59', '60', '61']
FRACS = ['', '.', '.5', '.123456', '.1234564', '.1234565', '.9999994', '.9999995', '.' + '9' * 12]
TZS = ['', 'Z', ' Z', '+0', '-0', '-5', '+05', '+05:30', '-24', '+23', '+23:59', '-23:59', '+24:00', '+99:99',
       '+1:99', '+00:60', ' -5', '\t+1']
SEPS = ['T', 't', ' ', '  ', '\t']


def stamps(rng, n):
    out = set()
    for y in YEARS:
        for m in MONTHS:
            for d in DAYS:
                out.add(f'{y}-{m}-{d}')
    for y in ('2001', '2004', '1900', '2000', '2100'):
        out.update(f'{y}-02-{d}' for d in ('28', '29', '30'))
    while len(out) < n:
        out.add(f'{rng.choice(YEARS)}-{rng.choice(MONTHS)}-{rng.choice(DAYS)}{rng.choice(SEPS)}{rng.choice(HOURS)}:'
                f'{rng.choice(MINS)}:{rng.choice(SECS)}{rng.choice(FRACS)}{rng.choice(TZS)}')
    return sorted(out)


def cases():
    rng = random.Random(20261221)
    out = []
    add = out.append
    for tag in TAGS:
        for val in TAGGED:
            add(f'{AUTH}x: {tag} {val}\n')
            add(f'{AUTH}{tag} {val}: y\n')
            add(f'--- {tag} {val}\n')
        add(f'{AUTH}auth_enabled_x: 1\n? {tag} [auth_enabled]\n: true\n')
        add(f'auth_enabled: {tag} false\n')
        add(f'auth_enabled: {tag} ""\n')
        add(f'session_epoch: {tag} 7\nauth_enabled: false\n')
        add(f'--- {tag}\nauth_enabled: false\n')
        add(f'{AUTH}cert_resolver: {tag} [' + '1' * 4400 + ']\n')
        add(f'{AUTH}x: &a {tag} 1\ny: *a\n')
        add(f'{AUTH}x: {tag} &a 1\ny: *a\n')
        add(f'{AUTH}x: {tag}\n  a: 1\n')
        add(f'{AUTH}x: {tag}\n  - 1\n')
        add(f'{AUTH}x:\n  - {tag} 1\n')
        add(f'api_keys:\n  - name: a\n    hash: {tag} {KEY_HASH}\n    preview: tm_a\nauth_enabled: false\n')
    for coll in ('!!set', '!!omap', '!!pairs'):
        for body in ('{a, b}', '[a, b]', '[{a: 1}, {b: 2}]', '[{a: 1, b: 2}]', '[a]', '{a: 1}', '[[a, 1]]', '[{a: 1}, {a: 2}]',
                     '[{' + '9' * 4400 + ': 1}]', '{' + '9' * 4400 + '}', '\n  ? a\n  ? b', '\n  - a: 1\n  - b: 2',
                     '\n  - a\n  - b', '\n  a: 1', ''):
            add(f'{AUTH}x: {coll} {body}\n')
            add(f'{AUTH}cert_resolver: {coll} {body}\n')
            add(f'--- {coll} {body}\n')
        add(f'--- {coll}\n? auth_enabled\n? session_epoch\n')
    for d in ('%YAML 1.1', '%YAML 1.2', '%YAML 1.3', '%YAML 2.0', '%TAG !e! tag:example.com,2000:', '%TAG ! tag:x,2000:',
              '%FOO bar', '%YAML 1.1\n%YAML 1.1'):
        add(f'{d}\n---\n{AUTH}')
        add(f'{d}\n--- !e!x\n{AUTH}')
        add(f'{d}\n---\n{AUTH}x: 0o17\ny: 0b11\nz: 1:20\nw: yes\nv: on\n')
        add(f'{AUTH}---\n{d}\n')
    for ch in ('\x85', '\u2028', '\u2029'):
        add(f'auth_enabled: false{ch}session_epoch: 5\n')
        add(f'{AUTH}x: a{ch}b\n')
        add(f'{AUTH}x: "a{ch}b"\n')
        add(f"{AUTH}x: 'a{ch}b'\n")
        add(f'{AUTH}# c{ch}omment\n')
        add(f'{AUTH}x: |\n  a{ch}b\n')
        add(f'{ch}{AUTH}')
        add(f'{AUTH}{ch}')
        add(f'auth_enabled: true{ch}auth_enabled: false\n')
    for t in ('auth_enabled:\tfalse\n', 'auth_enabled: \tfalse\n', 'auth_enabled:\t\tfalse\n', 'x:\ty\nauth_enabled: false\n',
              'auth_enabled: false\nx: [a,\tb]\n', 'auth_enabled: false\nx: {a:\tb}\n', 'auth_enabled: false\n\tx: 1\n',
              'auth_enabled: false\nx: a\tb\n', 'auth_enabled: false\nx: "a:\tb"\n', 'auth_enabled: false # a:\tb\n',
              'auth_enabled: false\nx:\t\n', 'auth_enabled: false\nx: \t# c\n', '? auth_enabled\n:\tfalse\n',
              'auth_enabled: false\nx:\n  -\ta\n', 'auth_enabled: false\nx: |\n  a:\tb\n', 'auth_enabled\t: false\n'):
        add(t)
        add(AUTH + t)
    merge = 'b: &b {auth_enabled: false, session_epoch: 3}\nc: &c {auth_enabled: true}\n'
    for m in ('<<: *b\n<<: *c\n', '<<: *c\n<<: *b\n', '<<: *b\n"<<": *c\n', "<<: *b\n'<<': x\n", '<<: [*b]\n<<: [*c]\n',
              '<<: *b\n<<: *b\n', 'x:\n  <<: *b\n  <<: *c\n', '<<: *b\n', '<<: [*b, *c]\n', '"<<": *b\n',
              '<< : *b\n<<  : *c\n', '<<: *b\nauth_enabled: true\n<<: *c\n'):
        add(merge + m)
    for s in stamps(rng, 1200):
        add(f'{AUTH}x: {s}\n')
    for s in stamps(random.Random(7), 400)[::2]:
        add(f'auth_enabled: false\n{s}: y\n')
        add(f'auth_enabled: {s}\n')
        add(f'session_epoch: {s}\nauth_enabled: false\n')
        add(f'api_keys:\n  - name: a\n    hash: {KEY_HASH}\n    preview: tm_a\n    created_at: {s}\nauth_enabled: false\n')
        add(f'api_keys:\n  - name: a\n    hash: {s}\n    preview: tm_a\nauth_enabled: false\n')
        add(f'api_keys: []\napi_key_hash: {s}\nauth_enabled: false\n')
        add(f'{AUTH}x: [{s}]\n')
        add(f'{AUTH}x: "{s}"\n')
    for v in (' ١٢ ', '１２', '٣', '١_٢', '١٢٣٤٥', '߁', '໒', '𝟙𝟚', '１２.5', '-１２', '+٣', ' ১০ ', '²', '١ ٢', '٣\u00a0',
              '\u3000١٢\u3000', '\u2003٧', '\\x1c3', '3\\x1f', '\\x853', '\\u180e3', '\\u200b3',
              '\\v3\\f', '\\u20283', '\\x1d١٢'):
        add(f'auth_enabled: false\nsession_epoch: "{v}"\n')
        add(f"auth_enabled: false\nsession_epoch: '{v}'\n")
    for bom in ('', '\ufeff'):
        for nl in ('\n', '\r\n', '\r'):
            add(bom + f'{AUTH}x: !!str 1\n'.replace('\n', nl))
            add(bom + f'{AUTH}x: 2001-02-30\n'.replace('\n', nl))
            add(bom + AUTH.replace('\n', nl))
    fixtures = sorted((ROOT / 'contract' / 'upgrade' / 'fixtures').glob('*/config/manager.yml'))
    seeds = [p.read_text() for p in fixtures] + [AUTH, 'auth_enabled: false\n', f'api_keys: [{KEY}]\nauth_enabled: false\n']
    alphabet = ['!', '!!str ', '!!set ', '!x ', '&a ', '*a', '<<: ', '%YAML 1.1\n', '%', '---\n', '...\n', '\u2028', '\x85',
                '\u2029', ':\t', '\t', '? ', '- ', '[', ']', '{', '}', '"', "'", '#', '|', '>', ': ', '\n', ' ', '2001-13-01',
                '2001-02-29', '2004-02-29', '2001-12-14 21:59:43.10 -5', '2001-12-14T25:00:00Z', '1', '0x1', '١٢', 'true',
                '~', ',', '\r', '\ufeff']
    for i in range(1400):
        seed = list(rng.choice(seeds))
        for _ in range(rng.randint(1, 3)):
            pos = rng.randrange(len(seed) + 1)
            if rng.random() < 0.2 and seed:
                del seed[min(pos, len(seed) - 1)]
            else:
                seed.insert(pos, rng.choice(alphabet))
        add(''.join(seed))
    seen, uniq = set(), []
    for c in out:
        if c not in seen:
            seen.add(c)
            uniq.append(c)
    return uniq


CSRF = 'c' * 64
SESSIONS = {
    'session': {'authenticated': True, 'epoch': 5, 'last_active': NOW - 60, 'csrf_token': CSRF},
    'session0': {'authenticated': True, 'epoch': 0, 'last_active': NOW - 60, 'csrf_token': CSRF},
}
CALLERS = [
    ('anon', None, {}),
    ('session', 'session', {'X-CSRF-Token': CSRF}),
    ('session0', 'session0', {'X-CSRF-Token': CSRF}),
    ('key', None, {'X-Api-Key': API_KEY}),
    ('badkey', None, {'X-Api-Key': 'tm_wrong'}),
]
ENVS = [{}, {'AUTH_ENABLED': 'false'}, {'OIDC_ENABLED': 'true'}, {'AUTH_ENABLED': 'true'}]
ROUTES = [('GET', '/'), ('GET', '/api/routes'), ('POST', '/api/auth/external-ack')]
with tm.app.app_context():
    _ser = tm.app.session_interface.get_signing_serializer(tm.app)
    COOKIES = {k: _ser.dumps(v) for k, v in SESSIONS.items()}
ANSWERS = []
_answer_index = {}


def intern_answer(a):
    key = json.dumps(a, ensure_ascii=False)
    if key not in _answer_index:
        _answer_index[key] = len(ANSWERS)
        ANSWERS.append(a)
    return _answer_index[key]


def cookie_kind(resp):
    sc = resp.headers.getlist('Set-Cookie')
    if not sc:
        return ''
    value = sc[0].split(';', 1)[0].split('=', 1)[1]
    return 'set' if value else 'clear'


def answers(blob):
    (CFG / 'manager.yml').write_bytes(blob)
    out = []
    for env in ENVS:
        for k in ('AUTH_ENABLED', 'OIDC_ENABLED'):
            os.environ.pop(k, None)
        os.environ.update(env)
        config._parsed_cache.clear()
        for method, path in ROUTES:
            for _name, sess, headers in CALLERS:
                client = tm.app.test_client()
                if sess:
                    client.set_cookie('session', COOKIES[sess])
                kw = {'json': {}} if method == 'POST' else {}
                resp = client.open(path, method=method, headers=headers, **kw)
                body = resp.get_data(as_text=True) if resp.status_code != 299 else ''
                out.append(intern_answer([resp.status_code, resp.headers.get('Location') or '', body, cookie_kind(resp)]))
    for k in ('AUTH_ENABLED', 'OIDC_ENABLED'):
        os.environ.pop(k, None)
    config._parsed_cache.clear()
    return out


out = []
for text in cases():
    s, fell = load(text.encode('utf-8'))
    out.append({
        'yaml': text, 'unusable': fell,
        'auth_enabled': s['auth_enabled'], 'oidc_enabled': s['oidc_enabled'],
        'session_epoch': s['session_epoch'], 'must_change_password': s['must_change_password'],
        'setup_complete': s['setup_complete'], 'api_key_hashes': [k['hash'] for k in s['api_keys']],
        'default_language': s['default_language'], 'answers': answers(text.encode('utf-8')),
    })
compiled = sorted(p.parent.parent.name for p in LOC.glob('*/LC_MESSAGES/messages.mo'))
meta = {'secret_key': os.environ['SECRET_KEY'], 'now': NOW, 'inactivity_minutes': 30, 'api_key': API_KEY, 'csrf': CSRF,
        'cookies': COOKIES, 'callers': [[n, se or '', h] for n, se, h in CALLERS], 'envs': ENVS,
        'routes': [list(r) for r in ROUTES], 'answers': ANSWERS}
text = json.dumps({'compiled': compiled, 'requests': meta, 'cases': out}, indent=0, ensure_ascii=False) + '\n'
target = HERE / 'probes.json.gz'
if '--check' in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()).decode() != text:
        sys.exit(f'{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}')
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode='wb', mtime=0, filename='') as gz:
    gz.write(text.encode())
target.write_bytes(buf.getvalue())
print(len(out), 'cases,', sum(c['unusable'] for c in out), 'v1 fallbacks,', len(out) * len(ENVS) * len(ROUTES) * len(CALLERS), 'v1 answers')
