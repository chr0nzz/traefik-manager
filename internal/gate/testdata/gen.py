import gzip
import hashlib
import io
import json
import os
import re
import sys
import tempfile
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-gate-"))
CFG = TMP / "config"
CFG.mkdir()
(CFG / "dynamic.yml").write_text("http:\n  routers: {}\n")
os.environ.update(
    SETTINGS_PATH=str(CFG / "manager.yml"),
    CONFIG_PATHS=str(CFG / "dynamic.yml"),
    BACKUP_DIR=str(TMP / "backups"),
    TRAEFIK_API_URL="http://traefik.invalid",
    STATIC_CONFIG_PATH=str(CFG / "traefik.yml"),
    GIT_CONFIG_GLOBAL=str(TMP / "gitconfig"),
    INACTIVITY_TIMEOUT_MINUTES="30",
    SECRET_KEY="gate-corpus-secret-key-0123456789abcdef",
)
for k in ("AUTH_ENABLED", "ADMIN_PASSWORD", "OIDC_ENABLED", "BASE_PATH", "COOKIE_SECURE"):
    os.environ.pop(k, None)
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
sys.path.insert(0, str(ROOT / "internal" / "localetest"))

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

import frozen  # noqa: E402

LOC = frozen.unpack(TMP / "locale")

from core import i18n  # noqa: E402

i18n.LOCALE_DIR = str(LOC)
i18n.available_tags.cache_clear()

import core.monitor as monitor  # noqa: E402

monitor.start = lambda: False

NOW = 1766100000.0
time.time = lambda: NOW

import app as tm  # noqa: E402
from itsdangerous import TimestampSigner  # noqa: E402

TimestampSigner.get_timestamp = lambda self: int(NOW)

KEY = "tm_gate_key_0123456789abcdef"
KEY_HASH = "sha256:" + hashlib.sha256(KEY.encode()).hexdigest()
BASE = ("setup_complete: true\nauth_enabled: true\npassword_hash: 'x'\nsession_epoch: 2\n"
        f"api_keys: [{{name: t, hash: '{KEY_HASH}', preview: tm_g}}]\n")
SETTINGS = {
    "normal": {"yaml": BASE, "env": {}},
    "mustchange": {"yaml": BASE + "must_change_password: true\n", "env": {}},
    "mustchange-setup": {"yaml": BASE.replace("setup_complete: true", "setup_complete: false")
                         + "must_change_password: true\notp_enabled: false\n", "env": {}},
    "mustchange-adminpw": {"yaml": BASE + "must_change_password: true\n", "env": {"ADMIN_PASSWORD": "x"}},
    "authoff": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false"), "env": {}},
    "authenv-off": {"yaml": BASE, "env": {"AUTH_ENABLED": " False "}},
    "authenv-on": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false"), "env": {"AUTH_ENABLED": "yes"}},
    "german": {"yaml": BASE + "default_language: de\n", "env": {}},
    "oidc-only": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false") + "oidc_enabled: true\n", "env": {}},
    "authenv-no": {"yaml": BASE, "env": {"AUTH_ENABLED": "NO"}},
    "fallback-interval": {"yaml": BASE + "route_check_interval: .inf\n", "env": {}, "fallback": True},
    "fallback-authoff": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false")
                         + "notifications_read_until: -.inf\n", "env": {}, "fallback": True},
    "fallback-bigint": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false")
                        + "cert_resolver: 0x" + "f" * 3600 + "\n", "env": {}, "fallback": True},
    "fallback-epoch": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false") + "session_epoch: 1e400\n",
                       "env": {}, "fallback": True},
    "fallback-authenv-off": {"yaml": BASE + "route_check_interval: 1e400\n", "env": {"AUTH_ENABLED": "false"},
                             "fallback": True},
    "fallback-oidc": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false")
                      + "ui_prefs: {routeViewMode: 0o" + "7" * 4800 + "}\n", "env": {"OIDC_ENABLED": "true"},
                      "fallback": True},
    "fallback-unparsable": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false") + "setup_complete: true\n",
                            "env": {}, "fallback": True},
    "handoff-syntax": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false") + "- x\n", "env": {},
                       "fallback": True, "handoff": True},
    "handoff-tab": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false") + "# hand\tedited\n", "env": {},
                    "handoff": True},
    "handoff-tag": {"yaml": BASE.replace("session_epoch: 2", "session_epoch: !!int 2"), "env": {}, "handoff": True},
    "handoff-oidc": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false") + "oidc_enabled: true\n"
                     + "x: 2001-02-30\n", "env": {}, "fallback": True, "handoff": True},
    "handoff-authenv-off": {"yaml": "%YAML 1.1\n---\n" + BASE, "env": {"AUTH_ENABLED": "false"}, "handoff": True},
}


def stub_views():
    for ep, view in list(tm.app.view_functions.items()):
        if getattr(view, "__wrapped__", None) is None:
            tm.app.view_functions[ep] = lambda *a, **k: ("VIEW", 299)
            continue
        fn = view
        while getattr(fn.__wrapped__, "__wrapped__", None) is not None:
            fn = fn.__wrapped__
        inner = fn.__wrapped__
        done = False
        for cell in fn.__closure__ or ():
            if cell.cell_contents is inner:
                cell.cell_contents = lambda *a, **k: ("VIEW", 299)
                done = True
        if not done:
            raise SystemExit(f"cannot stub {ep}")


stub_views()
tm.limiter.enabled = True


def serializer():
    return tm.app.session_interface.get_signing_serializer(tm.app)


def cookie(data):
    with tm.app.app_context():
        return serializer().dumps(data)


def fill(rule):
    def sub(m):
        conv = m.group(1) or "string"
        return {"int": "1", "path": "a/b"}.get(conv, "x")
    return re.sub(r"<(?:(\w+):)?\w+>", sub, rule)


CSRF = "c" * 64
SESSIONS = {
    "none": None,
    "auth": {"authenticated": True, "epoch": 2, "last_active": NOW - 60, "csrf_token": CSRF},
    "stale": {"authenticated": True, "epoch": 1, "last_active": NOW - 60, "csrf_token": CSRF},
    "idle": {"authenticated": True, "epoch": 2, "last_active": NOW - 3600, "csrf_token": CSRF},
    "permanent": {"authenticated": True, "epoch": 2, "last_active": NOW - 3600, "csrf_token": CSRF, "_permanent": True},
    "csrfonly": {"csrf_token": CSRF},
    "oidc": {"authenticated": True, "epoch": 2, "last_active": NOW - 60, "csrf_token": CSRF, "auth_method": "oidc"},
    "int-auth": {"authenticated": 1, "epoch": 2, "last_active": NOW - 60, "csrf_token": CSRF},
    "auth0": {"authenticated": True, "epoch": 0, "last_active": NOW - 60, "csrf_token": CSRF},
}
CALLERS = [
    ("anon", "none", {}, "json"),
    ("badkey", "none", {"X-Api-Key": "tm_wrong"}, "json"),
    ("key", "none", {"X-Api-Key": KEY}, "json"),
    ("session", "auth", {"X-CSRF-Token": CSRF}, "json"),
    ("session-nocsrf", "auth", {}, "json"),
    ("session-nocsrf-fetch", "auth", {"X-Requested-With": "fetch"}, "plain"),
    ("session-nocsrf-plain", "auth", {}, "plain"),
    ("session-form", "auth", {}, "form"),
    ("session-badform", "auth", {}, "badform"),
    ("stale", "stale", {"X-CSRF-Token": CSRF}, "json"),
    ("idle", "idle", {"X-CSRF-Token": CSRF}, "json"),
    ("permanent", "permanent", {"X-CSRF-Token": CSRF}, "json"),
    ("csrfonly", "csrfonly", {"X-CSRF-Token": CSRF}, "json"),
    ("oidc", "oidc", {"X-CSRF-Token": CSRF}, "json"),
    ("int-auth", "int-auth", {"X-CSRF-Token": CSRF}, "json"),
    ("german-anon", "none", {"Accept-Language": "de"}, "json"),
    ("key-german", "none", {"X-Api-Key": KEY, "Accept-Language": "de"}, "json"),
    ("badkey-german", "none", {"X-Api-Key": "tm_wrong", "Accept-Language": "de"}, "json"),
    ("session0", "auth0", {"X-CSRF-Token": CSRF}, "json"),
    ("session0-nocsrf", "auth0", {}, "json"),
]


def body_for(kind, method):
    if method in ("GET", "HEAD"):
        return {}
    if kind == "json":
        return {"json": {}}
    if kind == "form":
        return {"data": {"csrf_token": CSRF, "a": "b"}}
    if kind == "badform":
        return {"data": {"csrf_token": "nope"}}
    return {"data": "raw", "content_type": "text/plain"}


BODIES = []


def intern(text):
    if text not in BODIES:
        BODIES.append(text)
    return BODIES.index(text)


COOKIES = {}
lines = [line.split("\t") for line in (ROOT / "internal" / "policy" / "policy.txt").read_text().splitlines()]
in_v1 = {(method, rule.rule) for rule in tm.app.url_map.iter_rules() for method in rule.methods}
lines = [line for line in lines if (line[0], line[1]) in in_v1]
cases = []
for setting, spec in SETTINGS.items():
    (CFG / "manager.yml").write_text(spec["yaml"])
    for k in ("ADMIN_PASSWORD", "AUTH_ENABLED", "OIDC_ENABLED"):
        os.environ.pop(k, None)
    os.environ.update(spec["env"])
    for method, rule, endpoint, checks, flags in lines:
        if endpoint == "static":
            continue
        path = fill(rule)
        for name, sess, headers, kind in CALLERS:
            if setting != "normal" and name not in ("anon", "key", "session", "session-nocsrf", "permanent", "oidc",
                                                    "german-anon", "badkey-german"):
                if not ((spec.get("fallback") or spec.get("handoff")) and name in ("session0", "session0-nocsrf", "badkey")):
                    continue
            for prefix in ([""] if setting != "normal" or name not in ("anon", "session-nocsrf") else ["", "/de", "/fr"]):
                rate_file = CFG / ".rate_limits.json"
                if rate_file.exists():
                    rate_file.unlink()
                client = tm.app.test_client()
                raw_cookie = cookie(SESSIONS[sess]) if SESSIONS[sess] else None
                if raw_cookie:
                    COOKIES[sess] = raw_cookie
                if raw_cookie:
                    client.set_cookie("session", raw_cookie)
                url = prefix + path + ("?lang=fr" if name == "german-anon" and method == "GET" else "")
                resp = client.open(url, method=method, headers=headers, **body_for(kind, method))
                set_cookies = resp.headers.getlist("Set-Cookie")
                cookie_out = None
                if set_cookies:
                    sc = set_cookies[0]
                    value = sc.split(";", 1)[0].split("=", 1)[1]
                    data = None
                    if value:
                        with tm.app.app_context():
                            data = tm.app.session_interface.serializer.dumps(serializer().loads(value))
                    cookie_out = {"attrs": [p.strip().split("=", 1)[0] for p in sc.split(";")[1:]],
                                  "path": next((p.strip()[5:] for p in sc.split(";") if p.strip().startswith("Path=")), ""),
                                  "payload": data}
                req_body = body_for(kind, method)
                sc_out = None
                if cookie_out:
                    sc_out = [";".join(cookie_out["attrs"]), cookie_out["path"],
                              intern(cookie_out["payload"]) if cookie_out["payload"] is not None else -1]
                cases.append([setting, name, method, rule, prefix, resp.status_code,
                              resp.headers.get("Location") or "",
                              intern(resp.get_data(as_text=True) if resp.status_code != 299 else ""),
                              intern(resp.headers.get("Content-Type") or ""), sc_out,
                              resp.headers.get("Vary") or ""])

secret = tm.app.secret_key.decode() if isinstance(tm.app.secret_key, bytes) else tm.app.secret_key
compiled = sorted(p.parent.parent.name for p in LOC.glob("*/LC_MESSAGES/messages.mo"))
callers = {n: {"session": se, "headers": h, "kind": k} for n, se, h, k in CALLERS}
out = {"callers": callers, "now": NOW, "secret_key": secret, "key": KEY, "csrf": CSRF, "settings": SETTINGS, "compiled": compiled,
       "inactivity_minutes": 30, "cookies": COOKIES, "bodies": BODIES, "cases": cases}
text = json.dumps({k: v for k, v in out.items() if k != "cases"}, ensure_ascii=False, separators=(",", ":"))
rows = "\n".join(json.dumps(c, ensure_ascii=False, separators=(",", ":")) for c in cases)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write((text + "\n" + rows + "\n").encode())
target = HERE / "requests.jsonl.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != gzip.decompress(buf.getvalue()):
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_bytes(buf.getvalue())
if "--check" not in sys.argv:
    print(len(cases), "cases", sum(1 for c in cases if c[5] == 299), "reached the view")
