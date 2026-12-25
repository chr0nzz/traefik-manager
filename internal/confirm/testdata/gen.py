import datetime as _dt
import gzip
import hashlib
import json
import logging
import os
import shutil
import sys
import tempfile
import time
import types
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-confirm-"))
CFG = TMP / "config"
CFG.mkdir()
(CFG / "dynamic.yml").write_text("http:\n  routers: {}\n")
os.environ.update(
    TZ="UTC",
    SETTINGS_PATH=str(CFG / "manager.yml"),
    CONFIG_PATHS=str(CFG / "dynamic.yml"),
    BACKUP_DIR=str(TMP / "backups"),
    TRAEFIK_API_URL="http://traefik.invalid",
    STATIC_CONFIG_PATH=str(CFG / "traefik.yml"),
    GIT_CONFIG_GLOBAL=str(TMP / "gitconfig"),
    SECRET_KEY="confirm-corpus-secret-key-0123456789abcdef",
    OTP_ENCRYPTION_KEY="H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E=",
)
time.tzset()
for k in ("AUTH_ENABLED", "ADMIN_PASSWORD", "OIDC_ENABLED", "BASE_PATH", "COOKIE_SECURE"):
    os.environ.pop(k, None)
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
sys.path.insert(0, str(ROOT / "internal" / "localetest"))

import frozen  # noqa: E402

LOC = frozen.unpack(TMP / "locale")

from core import i18n  # noqa: E402

i18n.LOCALE_DIR = str(LOC)
i18n.available_tags.cache_clear()

import core.monitor as monitor  # noqa: E402

monitor.start = lambda: False

NOW = 1766100000.0
time.time = lambda: NOW


class _Frozen(_dt.datetime):
    @classmethod
    def now(cls, tz=None):
        return cls.fromtimestamp(NOW, tz)


import pyotp.totp  # noqa: E402

pyotp.totp.datetime = types.SimpleNamespace(datetime=_Frozen, timezone=_dt.timezone)

import app as tm  # noqa: E402
from flask import g, session  # noqa: E402
from flask_babel import get_locale  # noqa: E402

from core import auth as auth_mod  # noqa: E402
from core import confirm  # noqa: E402
from core import settings as settings_mod  # noqa: E402
from core.env import logger  # noqa: E402

records = []


class _Grab(logging.Handler):
    def emit(self, record):
        records.append([record.levelname, record.getMessage()])


for h in list(logger.handlers):
    logger.removeHandler(h)
logger.addHandler(_Grab())
logger.setLevel(logging.DEBUG)
logger.propagate = False

PW = "Confirm-Pass-1"
HASH = "$2b$04$UVymuUNyLo8EqbQuNqOVfOTcHlV0mmSsRgppGGOnSS08bB1kHDKBS"
SECRET = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
KEY = "tm_confirm_key_0123456789abcdef"
KEY_HASH = "sha256:" + hashlib.sha256(KEY.encode()).hexdigest()
TOTP = pyotp.TOTP(SECRET)
RIGHT = TOTP.at(NOW)
PREV = TOTP.at(NOW - 30)
OLD = TOTP.at(NOW - 90)
WRONG = "000000" if RIGHT != "000000" else "111111"
FULLWIDTH = "".join(chr(0xFF10 + int(c)) for c in RIGHT)
ADMIN = "admin-Pass-9"

BASE = f"setup_complete: true\napi_keys: [{{name: t, hash: '{KEY_HASH}', preview: tm_c}}]\n"
SETTINGS = {
    "password": BASE + f"auth_enabled: true\npassword_hash: '{HASH}'\n",
    "two_factor": BASE + f"auth_enabled: true\npassword_hash: '{HASH}'\notp_enabled: true\notp_secret: {SECRET}\n",
    "secret_unreadable": BASE + f"auth_enabled: true\npassword_hash: '{HASH}'\notp_enabled: true\n"
                                "otp_secret: gAAAAABnotarealtokenatall==\n",
    "secret_corrupt": BASE + f"auth_enabled: true\npassword_hash: '{HASH}'\notp_enabled: true\notp_secret: '0189!!'\n",
    "no_hash": BASE + "auth_enabled: true\npassword_hash: ''\n",
    "oidc_only": BASE + f"auth_enabled: false\noidc_enabled: true\npassword_hash: '{HASH}'\n",
    "oidc_local": BASE + f"auth_enabled: true\noidc_enabled: true\npassword_hash: '{HASH}'\n",
    "oidc_two_factor": BASE + f"auth_enabled: true\noidc_enabled: true\npassword_hash: '{HASH}'\n"
                              f"otp_enabled: true\notp_secret: {SECRET}\n",
    "off": BASE + f"auth_enabled: false\npassword_hash: '{HASH}'\n",
}
ENVS = {
    "plain": {},
    "admin": {"ADMIN_PASSWORD": f"  {ADMIN} "},
    "auth_false": {"AUTH_ENABLED": "false"},
    "auth_yes": {"AUTH_ENABLED": " YES "},
}


def iso(delta, aware=True):
    t = _dt.datetime.fromtimestamp(NOW + delta, _dt.timezone.utc)
    return t.isoformat() if aware else t.replace(tzinfo=None).isoformat()


CALLERS = {
    "anon": (False, {}),
    "password_session": (False, {"auth_method": "password", "login_time": iso(-10)}),
    "oidc_recent": (False, {"auth_method": "oidc", "login_time": iso(-60)}),
    "oidc_edge": (False, {"auth_method": "oidc", "login_time": iso(-300)}),
    "oidc_old": (False, {"auth_method": "oidc", "login_time": iso(-300.5)}),
    "oidc_future": (False, {"auth_method": "oidc", "login_time": iso(5)}),
    "oidc_silent": (False, {"auth_method": "oidc", "login_time": iso(-60), "oidc_silent": True}),
    "oidc_naive": (False, {"auth_method": "oidc", "login_time": iso(-60, False)}),
    "key": (True, {}),
    "key_oidc": (True, {"auth_method": "oidc", "login_time": iso(-60)}),
}
ODD_TIMES = [iso(-60).replace("+00:00", "Z"), iso(-60).replace("T", " "), "2025-12-18T23:19", "2025-12-18",
             iso(-60).replace("+00:00", "+01:00"), iso(-60).replace("+00:00", "-00:30"), "garbage", "",
             "2025-12-18T23:19:00.5+00:00", "2025-13-18T23:19:00+00:00", "2025-02-30T00:00:00",
             "2025-12-18T23:19:00+0000", "2025-12-18T24:00:00", 12345, None, True,
             "2025-12-18T23:19:00.1234567+00:00", "2025-12-18T231900+00:00", "2025-12-18T231900+0000",
             "2025-12-18T23:19:00+00", "2025-12-18T23:19:00+00:00:00", "2025-12-18T23:19:00+00:00:00.5",
             "2025-12-18T23:19:00,5Z", "2025-12-18T23:19:00.Z", "2025-12-18T23Z", "2025-12-18T2319",
             "2025-12-18T23:1900", "2025-12-18T23:19:0", "2025-12-18x23:19:00Z", "2025-12-18T23:19:00 ",
             "2025-12-18T23:19:00+24:00", "2025-12-18T23:19:00-23:59", "20251218T231900", "2025-W51-4",
             "2025-12-18T23:19:00\u00e9", "0000-01-01T00:00:00", "2025-12-18T23:19:60"]

J = "application/json"
BODIES = [
    ("none", J, b"", False),
    ("empty_object", J, b"{}", False),
    ("right", J, json.dumps({"confirm_password": PW}).encode(), False),
    ("wrong", J, json.dumps({"confirm_password": "Nope-nope-1"}).encode(), False),
    ("right_code", J, json.dumps({"confirm_password": PW, "confirm_otp": RIGHT}).encode(), False),
    ("previous_code", J, json.dumps({"confirm_password": PW, "confirm_otp": PREV}).encode(), False),
    ("old_code", J, json.dumps({"confirm_password": PW, "confirm_otp": OLD}).encode(), False),
    ("padded_code", J, json.dumps({"confirm_password": PW, "confirm_otp": f"　 {RIGHT}\t\n"}).encode(), False),
    ("fullwidth_code", J, json.dumps({"confirm_password": PW, "confirm_otp": FULLWIDTH}).encode(), False),
    ("wrong_code", J, json.dumps({"confirm_password": PW, "confirm_otp": WRONG}).encode(), False),
    ("blank_code", J, json.dumps({"confirm_password": PW, "confirm_otp": "   "}).encode(), False),
    ("wrong_pw_right_code", J, json.dumps({"confirm_password": "Nope-nope-1", "confirm_otp": RIGHT}).encode(), False),
    ("code_only", J, json.dumps({"confirm_otp": RIGHT}).encode(), False),
    ("admin", J, json.dumps({"confirm_password": ADMIN}).encode(), False),
    ("admin_spaced", J, json.dumps({"confirm_password": f"  {ADMIN} "}).encode(), False),
    ("admin_code", J, json.dumps({"confirm_password": ADMIN, "confirm_otp": RIGHT}).encode(), False),
    ("pw_int", J, b'{"confirm_password": 5}', False),
    ("pw_list", J, b'{"confirm_password": ["x"]}', False),
    ("pw_null", J, b'{"confirm_password": null, "confirm_otp": false}', False),
    ("long_right", J, json.dumps({"confirm_password": PW + "x" * 2000}).encode(), False),
    ("long_unicode", J, json.dumps({"confirm_password": "é" * 1100}, ensure_ascii=False).encode(), False),
    ("unicode", J, json.dumps({"confirm_password": "päss-wörd-\U0001F600"}, ensure_ascii=False).encode(), False),
    ("nul", J, json.dumps({"confirm_password": PW + "\x00"}).encode(), False),
    ("seventy_three", J, json.dumps({"confirm_password": PW + "a" * 59}).encode(), False),
    ("duplicate", J, b'{"confirm_password": "Nope-nope-1", "confirm_password": "' + PW.encode() + b'"}', False),
    ("form", "application/x-www-form-urlencoded", f"confirm_password={PW}".encode(), False),
    ("text", "text/plain", json.dumps({"confirm_password": PW}).encode(), False),
    ("vendor_json", "application/vnd.tm+json; charset=utf-8", json.dumps({"confirm_password": PW}).encode(), False),
    ("upper_ctype", "Application/JSON", json.dumps({"confirm_password": PW}).encode(), False),
    ("array", J, b'[{"confirm_password": "x"}]', False),
    ("string", J, b'"confirm_password"', False),
    ("whitespace", J, b" \n\t ", False),
    ("escaped", J, b'{"confirm_password": "\\u0043onfirm-Pass-1"}', False),
    ("pair_escape", J, b'{"confirm_password": "\\ud83d\\ude00"}', False),
    ("lone_surrogate", J, b'{"confirm_password": "\\ud800"}', True),
    ("bom", J, b"\xef\xbb\xbf" + json.dumps({"confirm_password": PW}).encode(), False),
    ("bad_json", J, b'{"confirm_password": ', False),
    ("nan", J, b'{"confirm_password": NaN}', True),
    ("trailing", J, b'{"confirm_password": "x"} {}', False),
    ("nan_text", J, b'{"confirm_password": "NaN-pass"} x', False),
    ("infinity", J, b'{"confirm_password": Infinity}', True),
    ("latin1", J, b'{"confirm_password": "\xe9"}', False),
]
LANGS = [None, "de", "fr-CA,fr;q=0.8"]


def load_case(settings_name, env):
    (CFG / "manager.yml").write_text(SETTINGS[settings_name])
    for k in ("AUTH_ENABLED", "ADMIN_PASSWORD"):
        os.environ.pop(k, None)
    os.environ.update(env)


def run(action, settings_name, env_name, caller, sess, body, lang=None):
    load_case(settings_name, ENVS[env_name])
    is_key_header, _ = CALLERS.get(caller, (False, None))
    name, ctype, raw, refused = body
    headers = {"Content-Type": ctype}
    if is_key_header:
        headers["X-Api-Key"] = KEY
    if lang:
        headers["Accept-Language"] = lang
    records.clear()
    with tm.app.test_request_context("/api/auth/otp/disable", method="POST", data=raw, headers=headers,
                                     environ_base={"REMOTE_ADDR": "203.0.113.7"}):
        session.update(sess)
        settings = settings_mod.load_settings()
        out = {
            "action": action, "settings": settings_name, "env": env_name, "caller": caller, "body": name,
            "lang": str(get_locale()), "session": sess, "ctype": ctype, "raw": raw.decode("latin-1"), "refused": refused,
            "auth_enabled": auth_mod._auth_enabled(), "oidc_active": auth_mod._oidc_active(),
            "is_key": auth_mod._check_api_key(),
            "admin_password": os.environ.get("ADMIN_PASSWORD", "").strip(),
            "loaded": {"password_hash": settings.get("password_hash"), "otp_enabled": settings.get("otp_enabled"),
                       "otp_secret": settings.get("otp_secret")},
            "sent": confirm.sent(),
            "capability": confirm.capability(),
        }
        records.clear()
        try:
            resp = confirm.check(action)
        except ValueError:
            out["error"] = "ValueError"
            resp = None
        if resp is not None:
            r, status = resp
            out["status"] = status
            out["answer"] = r.get_data(as_text=True)
        out["failure"] = g.get("confirm_failure")
        out["logs"] = list(records)
        limited = confirm.rate_limited()
        out["rate_limited"] = [limited.status_code, limited.get_data(as_text=True)]
        return out


cases = []
for s_name in SETTINGS:
    for e_name in ENVS:
        for c_name, (_, sess) in CALLERS.items():
            for body in BODIES:
                cases.append(run("otp_disable", s_name, e_name, c_name, sess, body))
for t in ODD_TIMES:
    for s_name in ("oidc_only", "oidc_local"):
        sess = {"auth_method": "oidc", "login_time": t}
        cases.append(run("agent_create", s_name, "plain", "oidc_odd_time", sess, BODIES[0]))
LONG_ADMIN = "A" * 1023 + "\u00e9"
ENVS["admin_long"] = {"ADMIN_PASSWORD": LONG_ADMIN}
for body in (("long_admin_extra", J, json.dumps({"confirm_password": LONG_ADMIN + "tail"}).encode(), False),
             ("long_admin_exact", J, json.dumps({"confirm_password": LONG_ADMIN}).encode(), False),
             ("long_admin_short", J, json.dumps({"confirm_password": LONG_ADMIN[:-1]}).encode(), False),
             ("long_code_extra", J, json.dumps({"confirm_password": LONG_ADMIN, "confirm_otp": " " * 1030 + RIGHT}).encode(), False)):
    for s_name in ("password", "two_factor"):
        for c_name in ("anon", "key"):
            cases.append(run("agent_delete", s_name, "admin_long", c_name, CALLERS[c_name][1], body))
for lang in LANGS[1:]:
    for s_name in SETTINGS:
        for c_name in ("anon", "oidc_old", "key"):
            for body in (BODIES[0], BODIES[2], BODIES[3], BODIES[10]):
                cases.append(run("apikey_create", s_name, "plain", c_name, CALLERS[c_name][1], body, lang))
for action in list(confirm.ACTIONS) + ["nope", "OTP_DISABLE"]:
    cases.append(run(action, "password", "plain", "anon", {}, BODIES[3]))
    cases.append(run(action, "off", "plain", "anon", {}, BODIES[3]))

ISO_EXTRA = ["2025-12-18T23", "2025-12-18T23:19:00.123", "2025-12-18T23:19:00.1234", "2025-12-18T23:19:00+05",
             "2025-12-18T23:19:00+0530", "2025-12-18T23:19:00-053045", "2025-12-18T23:19:00+05:30:45.123456",
             "2025-W51", "2025W514", "2025-352", "2025352", "2025-12-18T23:19:00+05:3", "2025-12-18T23:19:00z",
             "2025-12-18T23:19:00+00:00Z", "2025-12-18t23:19:00", "2025-12-18T23:19:00.000000+00:00",
             "2025-12-18T00:00:00-24:00", "1-01-01", "0001-01-01T00:00:00", "9999-12-31T23:59:59.999999",
             "2024-02-29T12:00:00", "2025-02-29T12:00:00", "2025-12-1823:19:00", "2025-12-18T23:19:00\uff10",
             "２０２５-12-18", "2025-12-18T23:19:00.123456789", "2025-12-18T23:19:00+00:00:00.123456",
             "2025-12-18T23:19:00-00:00:01", "2025-12-18T23:19:00+0000.5", "2025-12-18\u00e923:19:00",
             "2025-12-18\u300023:19:00", "2025-12-18T24:00:01", "2025-12-18T24:01", "2025-12-18T24:00:00.000001",
             "2025-12-18T24", "2025-12-31T24:00:00+00:00"]
iso_parse = []
for t in [x for x in ODD_TIMES if isinstance(x, str)] + ISO_EXTRA:
    try:
        iso_parse.append([t, _dt.datetime.fromisoformat(t).timestamp()])
    except ValueError:
        iso_parse.append([t, None])
meta = {"now": NOW, "iso_parse": iso_parse, "right": RIGHT, "actions": list(confirm.ACTIONS), "codes": list(confirm.CODES),
        "fields": list(confirm.FIELDS), "version": confirm.VERSION, "recent_seconds": confirm.RECENT_SECONDS,
        "max_field_length": confirm.MAX_FIELD_LENGTH, "api_keys_must_confirm": confirm.API_KEYS_MUST_CONFIRM,
        "strip": [[d, confirm.strip_fields(d)] for d in
                  ({"a": 1, "confirm_password": "x", "confirm_otp": "1", "Confirm_Password": "y"}, ["x"], None, "s", {})],
        "settings": SETTINGS}
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
target = HERE / "golden.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_bytes(gzip.compress(blob, mtime=0))
print(len(cases), "cases")
