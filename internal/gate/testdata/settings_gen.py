import json
import os
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp())
os.environ['SETTINGS_PATH'] = str(TMP / 'cfg' / 'manager.yml')
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
sys.path.insert(0, str(ROOT / 'internal' / 'localetest'))

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

import frozen  # noqa: E402
from core import i18n  # noqa: E402
from core import settings  # noqa: E402

LOC = frozen.unpack(TMP / 'locale')
i18n.LOCALE_DIR = str(LOC)
i18n.available_tags.cache_clear()

KEY = "{name: a, hash: 'sha256:aa', preview: tm_a}"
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

CASES = [
    '', '\n', '# only a comment\n', 'auth_enabled: false\n', 'auth_enabled: "false"\n', 'auth_enabled: no\n',
    'auth_enabled: 0\n', 'auth_enabled: null\n', 'auth_enabled: []\n', 'auth_enabled: [1]\n', 'auth_enabled: FALSE\n',
    'auth_enabled: off\n', 'auth_enabled: 0.0\n', 'auth_enabled: ""\n',
    'session_epoch: 3\n', 'session_epoch: "4"\n', 'session_epoch: " 5 "\n', 'session_epoch: 6.9\n',
    'session_epoch: -2\n', 'session_epoch: true\n', 'session_epoch: x\n', 'session_epoch: [1]\n',
    'session_epoch: null\n', 'session_epoch: "1_000"\n', 'session_epoch: "7.0"\n', 'session_epoch: .inf\n',
    'session_epoch: .nan\n', 'session_epoch: 0x10\n', 'session_epoch: 0o10\n',
    'must_change_password: true\nsetup_complete: true\n', 'must_change_password: yes\n',
    'password_hash: x\n', 'password_hash: x\notp_enabled: false\n', 'password_hash: ""\n', 'password_hash:\n',
    'password_hash: x\nsetup_complete: false\n', 'password_hash: x\nsetup_complete: false\notp_enabled: true\n',
    f'api_keys: [{KEY}]\n', f'api_keys: [{KEY}, {{name: b, hash: "", preview: p}}, {{name: c, hash: h}}, 5, x]\n',
    "api_keys: [{name: a, hash: 123, preview: p}]\n", 'api_keys: {}\n', 'api_keys: []\napi_key_hash: legacy\n',
    'api_key_hash: legacy\n', 'api_key_hash: "  "\n', 'api_keys: x\napi_key_hash: legacy\n',
    'oidc_enabled: true\n', 'oidc_enabled: 0\n', 'default_language: de\n', 'default_language: DE\n',
    'default_language: pt_br\n', 'default_language: xx\n', 'default_language: 5\n', 'default_language: ""\n',
    'default_language: " fr "\n', 'default_language: en-CA\n',
    '- a\n- b\n', 'just text\n', 'a: [\n', 'auth_enabled: false\nauth_enabled: true\n',
    'auth_enabled: false\n---\nsession_epoch: 2\n', '---\nauth_enabled: false\n...\n',
    'auth_enabled: false\n---\n- x\n---\nsession_epoch: 9\n', '---\n---\n', 'a: [\n---\nauth_enabled: false\n',
    '﻿auth_enabled: false\n', 'auth_enabled: false\r\nsession_epoch: 2\r\n', 'auth_enabled: &a false\nb: *a\n',
    '? [a]\n: 1\nauth_enabled: false\n', '1: x\nauth_enabled: false\n', 'auth_enabled: !!str false\n',
    'auth_enabled: 2001-12-14\n', 'b: &b {auth_enabled: false, session_epoch: 3}\n<<: *b\n',
    'b: &b {auth_enabled: false}\nc: &c {auth_enabled: true, session_epoch: 4}\n<<: [*b, *c]\n',
    'b: &b {auth_enabled: false}\nauth_enabled: true\n<<: *b\n', '<<: 5\nauth_enabled: false\n', 'session_epoch: 2001-12-14\n',    'auth_enabled: false\nroute_check_interval: .inf\n', 'auth_enabled: false\nnotifications_read_until: -.inf\n',
    'auth_enabled: false\nroute_check_interval: 1e400\n', 'auth_enabled: false\nsession_epoch: -1e400\n',
    f'auth_enabled: false\napi_keys: [{KEY}]\nroute_check_interval: .inf\n',
    'auth_enabled: false\ncert_resolver: 0x' + 'f' * 3600 + '\n', 'auth_enabled: false\ncert_resolver: 0x' + 'f' * 3570 + '\n',
    'auth_enabled: false\nui_prefs: {staticOpenSections: [0o' + '7' * 4800 + ']}\n',
    'auth_enabled: false\napi_keys: []\napi_key_hash: 0b' + '1' * 14400 + '\n',
    'auth_enabled: false\nroute_check_interval: x\nagent_api_rate_limit: .inf\nbackup_keep_count: .nan\n',
    'auth_enabled: false\n? [a, 1]\n: x\n', 'auth_enabled: false\ncert_resolver: {? [a] : 0x' + 'f' * 3600 + '}\n',
    'auth_enabled: false\n? {a: 1}\n: x\n', 'auth_enabled: false\n? [[a]]\n: x\n',
    'auth_enabled: false\n? [a]\n: 1\n? [a]\n: 2\n', 'auth_enabled: false\n? [0x' + 'f' * 3600 + ']\n: 1\n',
    'auth_enabled: false\n? [{a: 1}]\n: 1\n', 'auth_enabled: false\n? []\n: 1\n',
    'auth_enabled: false\ncert_resolver:\n  ? [0x' + 'f' * 3600 + ']\n  : 1\n',
    'auth_enabled: false\ndisabled_routes:\n  ? [0x' + 'f' * 3600 + ']\n  : 1\n',
    'auth_enabled: false\nx: ' + '1' * 4301 + '\n', 'auth_enabled: false\nx: -' + '1' * 4301 + '\n',
    'auth_enabled: false\nx: ' + '1_' * 2150 + '1\n', 'auth_enabled: false\nx: +' + '1' * 4300 + '\n',
    'auth_enabled: false\nsession_epoch: ' + '1' * 4301 + '\n', 'auth_enabled: false\nx: ' + '1' * 400 + '\n',
    'auth_enabled: false\ncert_resolver: ' + '1' * 4301 + '\n', 'auth_enabled: false\nx: -_\n',
    'auth_enabled: false\nsession_epoch: .5e+400\n', 'auth_enabled: false\nsession_epoch: -.5e+400\n',
    'auth_enabled: false\nx: ._e+4\n', 'auth_enabled: false\nsession_epoch: .5e400\n',
    'auth_enabled: false\ncert_resolver: 0x' + 'f' * 3601 + '\n', 'auth_enabled: false\ndefault_language: -0o' + '7' * 9000 + '\n',
    "auth_enabled: false\nsession_epoch: '" + '1' * 4301 + "'\n", "session_epoch: '" + '9' * 4301 + "'\n",
    "session_epoch: '-" + '9' * 4301 + "'\n", "session_epoch: '-" + '9' * 4300 + "'\n", "session_epoch: '+" + '9' * 4301 + "'\n",
    'auth_enabled: false\ncert_resolver: -%#x\n' % (10 ** 4300 - 1), 'auth_enabled: false\ncert_resolver: -%#x\n' % 10 ** 4300,
    'auth_enabled: false\ncert_resolver: ._5e+400\n', 'auth_enabled: false\nsession_epoch: 1_0.5e400\n',
]
out = []
for text in CASES:
    for oidc_env in ('', 'true'):
        os.environ['OIDC_ENABLED'] = oidc_env
        s, fell = load(text.encode('utf-8'))
        out.append({
            'unusable': fell,
            'yaml': text, 'oidc_env': oidc_env,
            'auth_enabled': s['auth_enabled'], 'oidc_enabled': s['oidc_enabled'],
            'session_epoch': s['session_epoch'], 'must_change_password': s['must_change_password'],
            'setup_complete': s['setup_complete'], 'api_key_hashes': [k['hash'] for k in s['api_keys']],
            'default_language': s['default_language'],
        })
os.environ.pop('OIDC_ENABLED')
out.append({'yaml': None, 'invalid_utf8': True, **{k: v for k, v in out[0].items() if k != 'yaml'}})
s, fell = load(b'auth_enabled: false\n\xff\n')
out[-1].update(auth_enabled=s['auth_enabled'], unusable=fell)
compiled = sorted(p.parent.parent.name for p in LOC.glob('*/LC_MESSAGES/messages.mo'))
text = json.dumps({'compiled': compiled, 'cases': out}, indent=1, ensure_ascii=False) + '\n'
target = HERE / 'settings.json'
if '--check' in sys.argv:
    if not target.exists() or target.read_text() != text:
        sys.exit(f'{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}')
    sys.exit(0)
target.write_text(text)
if "--check" not in sys.argv:
    print(len(out), 'cases')
