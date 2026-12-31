import datetime as _dt
import hashlib
import json
import logging
import os
import secrets
import shutil
import sys
import tempfile
import threading as _threading
import time
import types
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
TMP = Path(tempfile.mkdtemp(prefix=os.environ.pop("TM_VIEWS_PREFIX", "tm-views-")))
CFG = TMP / "config"
CFG.mkdir()
(CFG / "dynamic.yml").write_text("http:\n  routers: {}\n")
OTP_KEY = "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="
os.environ.update(
    TZ="UTC",
    SETTINGS_PATH=str(CFG / "manager.yml"),
    CONFIG_PATHS=str(CFG / "dynamic.yml"),
    BACKUP_DIR=str(TMP / "backups"),
    TRAEFIK_API_URL="http://traefik.invalid",
    STATIC_CONFIG_PATH=str(CFG / "traefik.yml"),
    GIT_CONFIG_GLOBAL=str(TMP / "gitconfig"),
    INACTIVITY_TIMEOUT_MINUTES="30",
    SECRET_KEY=os.environ.pop("TM_VIEWS_SECRET_KEY"),
    OTP_ENCRYPTION_KEY=OTP_KEY,
    TRUSTED_PROXIES="127.0.0.1",
    DOCKER_HOST="tcp://127.0.0.1:1",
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


import pyotp  # noqa: E402
import pyotp.totp  # noqa: E402

pyotp.totp.datetime = types.SimpleNamespace(datetime=_Frozen, timezone=_dt.timezone)

import app as tm  # noqa: E402
from core import config as _config_mod  # noqa: E402
from itsdangerous import TimestampSigner  # noqa: E402

_config_mod._TEMPLATE_NONCE = "5eed5eed5eed5eed"
_config_mod.secrets = types.SimpleNamespace(token_hex=lambda n=None: "6e" * (n or 32))

TimestampSigner.get_timestamp = lambda self: int(NOW)
tm.datetime = _Frozen
import flask.sessions  # noqa: E402

flask.sessions.datetime = _Frozen

from core.env import logger  # noqa: E402

RANDOM = []


def _take(kind, n=None):
    value = {"urlsafe": f"tok{len(RANDOM):02d}" + "A" * 40, "hex": f"{len(RANDOM):02d}" + "ab" * 15,
             "base32": "JBSWY3DPEHPK3PXP" + "ABCDEFGHIJKLMNOP"[len(RANDOM) % 16] * 16}[kind]
    RANDOM.append([kind, n, value])
    return value


import bcrypt  # noqa: E402
import cryptography.fernet as _fernet  # noqa: E402

bcrypt.gensalt = lambda rounds=12, prefix=b"2b": b"$2b$%02d$" % rounds + b"abcdefghijklmnopqrstuu"
_fernet.os = types.SimpleNamespace(urandom=lambda n: b"\x01" * n)
secrets.token_urlsafe = lambda n=None: _take("urlsafe", n)
secrets.token_hex = lambda n=None: _take("hex", n)
pyotp.random_base32 = lambda *a, **k: _take("base32")

records = []


class _Grab(logging.Handler):
    def emit(self, record):
        msg = record.getMessage()
        if msg.startswith("Failed to decrypt a stored secret"):
            msg = "Failed to decrypt a stored secret"
        records.append([record.levelname, msg])


for h in list(logger.handlers):
    logger.removeHandler(h)
logger.addHandler(_Grab())
logger.setLevel(logging.INFO)
logger.propagate = False
logging.getLogger("flask-limiter").disabled = True
flask_log = tm.app.logger
for h in list(flask_log.handlers):
    flask_log.removeHandler(h)
flask_log.addHandler(_Grab())
flask_log.propagate = False
tm.limiter.enabled = True

PW = "Confirm-Pass-1"
HASH = "$2b$04$UVymuUNyLo8EqbQuNqOVfOTcHlV0mmSsRgppGGOnSS08bB1kHDKBS"
SECRET = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
KEY = "tm_views_key_0123456789abcdef"
KEY_HASH = "sha256:" + hashlib.sha256(KEY.encode()).hexdigest()
CSRF = "c" * 64
KEYS = (f"api_keys:\n- {{id: k1, name: phone, hash: '{KEY_HASH}', preview: tm_views...cdef, created_at: '2025-12-01 10:00'}}\n"
        "- {name: legacy, hash: 'sha256:00', preview: old...0000}\n")
BASE = f"setup_complete: true\nauth_enabled: true\npassword_hash: '{HASH}'\nsession_epoch: 2\n" + KEYS
SETTINGS = {
    "normal": {"yaml": BASE, "env": {}},
    "otp": {"yaml": BASE + f"otp_enabled: true\notp_secret: {SECRET}\n", "env": {}},
    "otp-unreadable": {"yaml": BASE + "otp_enabled: true\notp_secret: gAAAAABnotarealtoken==\n", "env": {}},
    "oidc": {"yaml": BASE + "oidc_enabled: true\noidc_provider_url: https://id.example.test/realm\noidc_client_id: tm\n"
                     "oidc_client_secret: s3cret\noidc_display_name: Example ID\noidc_allowed_emails: a@x.test, b@x.test\n"
                     "oidc_allowed_groups: admins\noidc_groups_claim: roles\noidc_allow_any_authenticated: true\n"
                     "oidc_auto_login: true\n", "env": {}},
    "oidc-only": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false") + "oidc_enabled: true\n", "env": {}},
    "odd-types": {"yaml": BASE + "oidc_provider_url: 123\noidc_display_name: ''\noidc_groups_claim: null\n"
                          "oidc_auto_login: 'yes'\nother: x\n", "env": {}},
    "no-keys": {"yaml": BASE.replace(KEYS, ""), "env": {}},
    "authoff": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false"), "env": {}},
    "admin-env": {"yaml": BASE + f"otp_enabled: true\notp_secret: {SECRET}\n", "env": {"ADMIN_PASSWORD": " env-Pass-1 "}},
    "german": {"yaml": BASE + "default_language: de\n", "env": {}},
}
SESSIONS = {
    "none": None,
    "auth": {"authenticated": True, "epoch": 2, "last_active": NOW - 60, "csrf_token": CSRF, "auth_method": "password",
             "login_time": "2025-12-18T23:15:00+00:00"},
    "oidc": {"authenticated": True, "epoch": 2, "last_active": NOW - 60, "csrf_token": CSRF, "auth_method": "oidc",
             "login_time": "2025-12-18T23:19:00+00:00"},
    "stale": {"authenticated": True, "epoch": 1, "last_active": NOW - 60, "csrf_token": CSRF},
    "permanent": {"authenticated": True, "epoch": 2, "last_active": NOW - 60, "csrf_token": CSRF, "_permanent": True},
}
CALLERS = {
    "anon": ("none", {}),
    "key": ("none", {"X-Api-Key": KEY}),
    "badkey": ("none", {"X-Api-Key": "tm_wrong"}),
    "session": ("auth", {"X-CSRF-Token": CSRF}),
    "session-nocsrf": ("auth", {}),
    "oidc": ("oidc", {"X-CSRF-Token": CSRF}),
    "stale": ("stale", {"X-CSRF-Token": CSRF}),
    "permanent": ("permanent", {"X-CSRF-Token": CSRF}),
    "german": ("auth", {"X-CSRF-Token": CSRF, "Accept-Language": "de"}),
    "proxied": ("auth", {"X-CSRF-Token": CSRF, "X-Forwarded-For": "198.51.100.4"}),
}
J = "application/json"
OUTBOUND = {}
PUSHED = []
RECORD = {"pushes": False}


class _Now:
    def __init__(self, target, args=(), kwargs=None, daemon=None):
        self.start = lambda: target(*args, **(kwargs or {}))


class _Threads:
    Thread = _Now

    def __getattr__(self, name):
        return getattr(_threading, name)


def record_pushes():
    RECORD["pushes"] = True
    tm.threading = _Threads()
    tm._git_push_if_enabled = lambda action: PUSHED.append(["", action])
    tm._git_push_agent_if_enabled = lambda agent, action: PUSHED.append([agent.get("id"), action])


def serializer():
    return tm.app.session_interface.get_signing_serializer(tm.app)


def cookie(data):
    with tm.app.app_context():
        return serializer().dumps(data)


def files():
    out = {}
    for name in ("manager.yml", "notifications.yml", ".rate_limits.json"):
        p = CFG / name
        out[name] = p.read_text() if p.exists() else None
    return out


def reset(spec, rates=None):
    for p in CFG.iterdir():
        if p.name not in ("dynamic.yml", ".secret_key", ".otp_key"):
            if p.is_dir():
                shutil.rmtree(p)
            else:
                p.unlink()
    (CFG / "manager.yml").write_text(spec["yaml"])
    if rates is not None:
        (CFG / ".rate_limits.json").write_text(rates)
    for k in {"ADMIN_PASSWORD", "AUTH_ENABLED", "LOGIN_FAILURE_LIMIT", "OTP_FAILURE_LIMIT"} | {
            k for spec in SETTINGS.values() for k in spec["env"]}:
        os.environ.pop(k, None)
    os.environ.update(spec["env"])
    from core import env as _env
    _env.LOGIN_FAILURE_LIMIT = _env.failure_limit("LOGIN_FAILURE_LIMIT", _env.DEFAULT_LOGIN_FAILURE_LIMIT)
    _env.OTP_FAILURE_LIMIT = _env.failure_limit("OTP_FAILURE_LIMIT", _env.DEFAULT_OTP_FAILURE_LIMIT)


def run(setting, caller, req, rates=None):
    reset(SETTINGS[setting], rates)
    before = files()
    sess_name, headers = CALLERS[caller]
    name, method, path, body, ctype = req
    client = tm.app.test_client()
    raw_cookie = cookie(SESSIONS[sess_name]) if SESSIONS[sess_name] else None
    if raw_cookie:
        client.set_cookie("session", raw_cookie)
    kwargs = {}
    if body is not None:
        kwargs["data"] = body.encode() if isinstance(body, str) else body
        kwargs["content_type"] = ctype or J
    RANDOM.clear()
    records.clear()
    if "sent" in OUTBOUND:
        OUTBOUND["sent"] = []
    PUSHED.clear()
    resp = client.open(path, method=method, headers=headers, environ_base={"REMOTE_ADDR": "127.0.0.1"}, **kwargs)
    payload = None
    sc = resp.headers.getlist("Set-Cookie")
    if sc:
        value = sc[0].split(";", 1)[0].split("=", 1)[1]
        if value:
            with tm.app.app_context():
                payload = serializer().loads(value)
        else:
            payload = {}
    after = files()
    extra = {"sent": list(OUTBOUND["sent"])} if "sent" in OUTBOUND else {}
    if RECORD["pushes"]:
        extra["git_pushes"] = list(PUSHED)
    return {**extra,
        "outbound": OUTBOUND.get("script"), "setting": setting, "caller": caller, "request": name, "method": method, "path": path,
        "body": body, "ctype": ctype, "session": SESSIONS[sess_name], "headers": headers,
        "status": resp.status_code, "resp_ctype": resp.headers.get("Content-Type"),
        "resp_body": resp.get_data(as_text=True), "vary": resp.headers.get("Vary") or "",
        "cookie": payload, "cookie_attrs": sc[0].split(";", 1)[1].strip() if sc else None,
        "files": {k: v for k, v in after.items() if v != before[k]},
        "before": before, "random": list(RANDOM), "logs": list(records),
    }


def jb(v):
    return json.dumps(v, ensure_ascii=False)


def tag_session(c):
    from flask.json.tag import TaggedJSONSerializer
    tags = TaggedJSONSerializer()
    for k in ("session", "cookie"):
        if c[k] is not None:
            c[k] = tags.tag(c[k])


def v2_reads_the_agent_files_before_a_switch(c):
    return (c["path"].endswith("/toggle") and "::" in c["path"] and "agent_id" in str(c.get("body")) and c["status"] == 200
            and c.get("sent") == [] and not c.get("differs"))


def mark(cases, folder, name, draft=False):
    def listed(kind):
        f = folder / f"{name}-{kind}.txt"
        return [line.split("\t") for line in f.read_text().splitlines() if line.strip()] if f.exists() else []

    differs = {tuple(k[:4]): "\t".join(k[4:]) for k in listed("differs")}
    seen, problems, times = set(), [], {}
    for c in cases:
        key = (c["setting"], c["caller"], c["request"], c["path"])
        times[key] = times.get(key, 0) + 1
        if times[key] > 1:
            c["request"] += f"#{times[key]}"
            key = (c["setting"], c["caller"], c["request"], c["path"])
        seen.add(key)
        if key in differs:
            c["differs"], c["why"] = True, differs[key]
        if c["status"] == 500 and key not in differs and not draft:
            problems.append(f"{key}: 500 not listed")
    return problems + [f"{key}: listed but not a case" for key in sorted(set(differs) - seen)]
