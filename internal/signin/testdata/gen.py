import base64
import gzip
import html
import io
import json
import os
import re
import shutil
import sys
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-signin-"
os.environ["TM_VIEWS_SECRET_KEY"] = "signin-corpus-secret-key-0123456789abcdef"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import CALLERS, CFG, CSRF, HASH, KEY, KEYS, NOW, OTP_KEY, PW, ROOT, SECRET, SESSIONS, SETTINGS, TMP, pyotp  # noqa: E402
from flask.json.tag import TaggedJSONSerializer  # noqa: E402
from requests.compat import urlencode  # noqa: E402

from core import env as env_mod  # noqa: E402
from core import i18n  # noqa: E402

tm = harness.tm
tags = TaggedJSONSerializer()
C = str(CFG)
HEADERS = {}
DROP = {"set-cookie", "vary", "date", "content-type"}
_reset = harness.reset
inner = tm.app.wsgi_app


def reset(spec, rates=None):
    _reset(spec, rates)
    env_mod.BASE_PATH = env_mod.base_path()
    tm.app.config["APPLICATION_ROOT"] = env_mod.BASE_PATH or "/"
    tm.app.config["SESSION_COOKIE_SECURE"] = os.environ.get("COOKIE_SECURE", "false").lower() == "true"


def outer(environ, start_response):
    def start(status, headers, exc_info=None):
        HEADERS.clear()
        HEADERS.update({k: v for k, v in headers if k.lower() not in DROP})
        return start_response(status, headers, exc_info)
    app = tm._BasePathMiddleware(inner, env_mod.BASE_PATH) if env_mod.BASE_PATH else inner
    return app(environ, start)


harness.reset = reset
tm.app.wsgi_app = outer
for table in (SETTINGS, CALLERS, SESSIONS):
    table.clear()

FORM = "application/x-www-form-urlencoded"
NEW = "Brand-New-Pass-2"
BASE = f"setup_complete: true\nauth_enabled: true\npassword_hash: '{HASH}'\nsession_epoch: 2\notp_enabled: false\n" + KEYS
OPEN = BASE.replace("auth_enabled: true", "auth_enabled: false")
OTP = BASE.replace("otp_enabled: false", "otp_enabled: true") + f"otp_secret: {SECRET}\n"
BAD_OTP = BASE.replace("otp_enabled: false", "otp_enabled: true") + "otp_secret: gAAAAABnotarealtoken==\n"
OIDC = "oidc_enabled: true\noidc_provider_url: https://id.example.test/realm\noidc_client_id: tm\noidc_client_secret: s3cret\n"
AUTO = OIDC + "oidc_auto_login: true\n"
FORCED = "must_change_password: true\n"
RESET = "setup_password_reset: true\n"


def fresh(yaml):
    return yaml.replace("setup_complete: true", "setup_complete: false")


def setting(name, yaml, **env):
    SETTINGS[name] = {"yaml": yaml, "env": env}


setting("plain", BASE)
setting("otp", OTP)
setting("otp-unreadable", BAD_OTP)
setting("otp-corrupt", OTP.replace(SECRET, "'0189!!'"))
setting("otp-off-secret", OTP.replace("otp_enabled: true", "otp_enabled: false"))
setting("forced", BASE + FORCED)
setting("forced-fresh", fresh(BASE) + FORCED)
setting("forced-otp", OTP + FORCED)
setting("forced-otp-fresh", fresh(OTP) + FORCED)
setting("oidc", BASE + OIDC)
setting("oidc-auto", BASE + AUTO)
setting("oidc-only", OPEN + OIDC)
setting("oidc-only-auto", OPEN + AUTO)
setting("open", OPEN)
setting("env-open", BASE, AUTH_ENABLED="false")
setting("env-open-forced", BASE + FORCED, AUTH_ENABLED="false")
setting("env-on", OPEN, AUTH_ENABLED="true")
setting("admin", BASE, ADMIN_PASSWORD=" env-Pass-1 ")
setting("admin-otp", OTP, ADMIN_PASSWORD="env-Pass-1")
setting("admin-otp-unreadable", BAD_OTP, ADMIN_PASSWORD="env-Pass-1")
setting("admin-forced", BASE + FORCED, ADMIN_PASSWORD="env-Pass-1")
setting("admin-reset", BASE + FORCED + RESET, ADMIN_PASSWORD="env-Pass-1")
setting("no-password", BASE.replace(f"password_hash: '{HASH}'\n", ""))
setting("odd-password", BASE.replace(f"'{HASH}'", "12345"))
setting("bad-hash", BASE.replace(HASH, "$2b$12$short"))
setting("reset", BASE + FORCED + RESET)
setting("reset-otp", OTP + FORCED + RESET)
setting("reset-only", BASE + RESET)
setting("no-epoch", BASE.replace("session_epoch: 2\n", ""))
setting("text-epoch", OTP.replace("session_epoch: 2", "session_epoch: '7'"))
setting("german", BASE + "default_language: de\n")
setting("secure", BASE, COOKIE_SECURE="true")
setting("secure-otp", OTP, COOKIE_SECURE="true")
setting("base", BASE, BASE_PATH="/tm")
setting("base-otp", OTP, BASE_PATH="/tm")
setting("base-forced", BASE + FORCED, BASE_PATH="/tm")
setting("base-odd", BASE, BASE_PATH="/t'\"<m>/e")
setting("limit-off", BASE, LOGIN_FAILURE_LIMIT="off")
setting("limit-2", BASE, LOGIN_FAILURE_LIMIT="2 per minute")
setting("limit-bad", BASE, LOGIN_FAILURE_LIMIT="lots")
setting("otp-limit-off", OTP, OTP_FAILURE_LIMIT="none")
setting("otp-limit-2", OTP, OTP_FAILURE_LIMIT="2 per minute;3 per hour")

LOCKED = {"syntax": OTP + "x: [\n", "twice": OPEN + "auth_enabled: false\n", "value": BASE + "route_check_interval: .inf\n", "list": "- a\n"}
for name, text in LOCKED.items():
    setting(f"locked-{name}", text)
    setting(f"locked-{name}-admin", text, ADMIN_PASSWORD="env-Pass-1")
setting("locked-open", LOCKED["syntax"], AUTH_ENABLED="false")

AUTH = {"authenticated": True, "epoch": 2, "last_active": NOW - 60, "csrf_token": CSRF, "auth_method": "password",
        "login_time": "2025-12-18T23:15:00+00:00"}
VISITOR = {"csrf_token": CSRF}
PENDING = {"otp_pending": True, "otp_nonce": "nonce-1", "otp_started": int(NOW) - 5, "otp_epoch": 2, "otp_next": "/x?a=1", "otp_remember": False,
           "otp_must_change": False, "otp_setup_complete": True, "csrf_token": CSRF}


def caller(name, session, **headers):
    SESSIONS[name] = session
    CALLERS[name] = (name, {k.replace("_", "-"): v for k, v in headers.items()})


caller("anon", None)
caller("visitor", VISITOR)
caller("visitor-old", dict(VISITOR, left="over", otp_pending=True, otp_nonce="n", oidc_auto_tried=True))
caller("visitor-permanent", dict(VISITOR, _permanent=True))
caller("visitor-flashes", dict(VISITOR, _flashes=[("error", "One <b>"), ("success", "Two"), ("odd", "Three")]))
caller("visitor-tried", dict(VISITOR, oidc_auto_tried=True))
caller("visitor-fetch", VISITOR, X_Requested_With="fetch")
caller("visitor-key", VISITOR, X_Api_Key=KEY)
caller("visitor-badkey", VISITOR, X_Api_Key="tm_wrong")
caller("visitor-proxied", VISITOR, **{"X_Forwarded_For": "198.51.100.4"})
caller("visitor-french", VISITOR, Accept_Language="fr")
caller("visitor-header", VISITOR, X_CSRF_Token=CSRF)
caller("key", None, X_Api_Key=KEY)
caller("signed-in", AUTH)
caller("signed-in-permanent", dict(AUTH, _permanent=True))
caller("signed-in-oidc", dict(AUTH, auth_method="oidc"))
caller("signed-in-key", AUTH, X_Api_Key=KEY)
caller("stale", dict(AUTH, epoch=1))
caller("idle", dict(AUTH, last_active=NOW - 7200))
caller("pending", PENDING)
caller("pending-key", PENDING, X_Api_Key=KEY)
caller("pending-fetch", PENDING, X_Requested_With="fetch")

cases = []


def summary(page):
    def words(markup):
        return " ".join(html.unescape(re.sub(r"<[^>]*>", " ", markup)).split())
    return json.dumps([
        ["lang", *re.search(r'<html lang="([^"]*)" dir="([^"]*)"', page).groups()],
        *[["banner", kind, words(rest)] for kind, rest in re.findall(r'<div class="banner banner-(\w+)"[^>]*>(.*?)</div>', page, re.S)],
        *[["hidden", name, html.unescape(value).replace("\0", "\ufffd")] for name, value in re.findall(r'<input type="hidden" name="(\w+)" value="([^"]*)"', page)],
        *[["input", name] for name in re.findall(r'<input type="(?:password|text)"[^>]* name="(\w+)"', page)],
        *[["form", html.unescape(target)] for target in re.findall(r'<form[^>]* action="([^"]*)"', page)],
    ], ensure_ascii=False)


def case(name, setting, caller, path, form=None, method=None, body=None, ctype=None, rates=None, differs="", status=None):
    if form is not None:
        body, ctype = urlencode(form), FORM
    method = method or ("GET" if body is None else "POST")
    c = harness.run(setting, caller, (name, method, path, body, ctype), rates)
    if isinstance(body, bytes):
        c["body"], c["body_b64"] = None, base64.b64encode(body).decode()
    if status is not None and c["status"] != status:
        sys.exit(f"{name}: v1 answers {c['status']}, not {status}")
    if c["status"] == 500 and status != 500:
        sys.exit(f"{setting}/{caller}/{name}: v1 answers 500")
    for key in ("session", "cookie"):
        c[key] = tags.tag(c[key]) if c[key] is not None else None
    c["cfg"] = True
    c["resp_headers"] = dict(HEADERS)
    if "Allow" in HEADERS:
        c["resp_headers"]["Allow"] = ", ".join(sorted(HEADERS["Allow"].split(", ")))
    c["logs"] = [[level, text.replace(C, "<CFG>")] for level, text in c["logs"]]
    if c["resp_body"].startswith("<!DOCTYPE html>"):
        c["resp_body"] = summary(c["resp_body"])
        c["resp_headers"]["Content-Length"] = "*"
    elif method == "HEAD" and c["status"] == 200:
        c["resp_headers"]["Content-Length"] = "*"
    if c["status"] == 302 and setting != "otp-limit-off" and any("Failed OTP attempt" in text for _, text in c["logs"]):
        differs = "the wrong code that ends the password step counts as a failure too"
    if differs:
        c["differs"], c["why"] = True, differs
    cases.append(c)
    return c


def signin(password=PW, **more):
    return dict({"csrf_token": CSRF, "password": password}, **more)


def change(new=NEW, confirm=None):
    return {"csrf_token": CSRF, "new_password": new, "confirm_password": new if confirm is None else confirm}


def code(value, **more):
    return dict({"csrf_token": CSRF, "code": value}, **more)


RIGHT = pyotp.TOTP(SECRET).at(int(NOW))
EARLIER = pyotp.TOTP(SECRET).at(int(NOW) - 30)
LATER = pyotp.TOTP(SECRET).at(int(NOW) + 30)
TOO_OLD = pyotp.TOTP(SECRET).at(int(NOW) - 60)
LANGUAGES = i18n.available_tags()
if len(LANGUAGES) != 16:
    print(f"the languages changed: {len(LANGUAGES)}", file=sys.stderr)

PLAIN = [n for n in SETTINGS if not n.startswith(("base", "limit", "otp-limit", "locked"))]
EVERYBODY = list(CALLERS)
for s in PLAIN:
    for who in EVERYBODY:
        case("page", s, who, "/login?next=%2Fa")
        case("code-page", s, who, "/login/otp")
        case("change-page", s, who, "/force-change-password")
        case("right", s, who, "/login", signin(next="/x"))
        case("env", s, who, "/login", signin("env-Pass-1", remember="on"))
        case("wrong", s, who, "/login?next=/y", signin("wrong", next="/x"))
        case("code-right", s, who, "/login/otp", code(RIGHT))
        case("code-wrong", s, who, "/login/otp", code("000000"))
        case("change", s, who, "/force-change-password", change())
        case("logout", s, who, "/logout", {"csrf_token": CSRF})
    for path, form in (("/login", {"password": PW}), ("/login/otp", {"code": RIGHT}), ("/force-change-password", {"new_password": NEW, "confirm_password": NEW}),
                       ("/logout", {})):
        for who in ("anon", "visitor", "visitor-fetch", "visitor-header", "signed-in", "signed-in-key", "key", "pending", "pending-fetch"):
            case("no-token" + path, s, who, path, form)
            case("bad-token" + path, s, who, path, dict(form, csrf_token="d" * 64))

for s in [n for n in SETTINGS if n.startswith("locked")]:
    for who in EVERYBODY:
        case("page", s, who, "/login?next=%2Fa")
        case("code-page", s, who, "/login/otp")
        case("right", s, who, "/login", signin(next="/x"))
        case("empty", s, who, "/login", signin(""))
        case("env", s, who, "/login", signin("env-Pass-1", next="/x"))
        case("code-right", s, who, "/login/otp", code(RIGHT))
        case("no-token", s, who, "/login", {"password": "env-Pass-1"})
        case("logout", s, who, "/logout", {"csrf_token": CSRF})

for s in ("oidc", "oidc-auto", "oidc-only-auto"):
    for who in EVERYBODY:
        for path in ("/login?auto=0", "/login?auto=1", "/login?auto=", "/login?auto=1&auto=0", "/login?auto=0&auto=1", "/login?lang=fr"):
            case("ways", s, who, path)
        case("ways-head", s, who, "/login", method="HEAD")

for path in ("/login", "/login/otp", "/force-change-password", "/logout"):
    for method in ("GET", "HEAD", "PUT", "DELETE", "PATCH", "OPTIONS"):
        for s, who in (("plain", "visitor"), ("otp", "pending"), ("forced", "signed-in")):
            case("method", s, who, path, method=method)

HARD = ["", " ", PW + " ", " " + PW, PW.lower(), PW + "\0", PW + "\0x", "\0", "\u00e9" * 36, "\u00e9" * 37, "x" * 72, "x" * 73, "x" * 5000,
        "p\u00e4ss", "\U0001f600" * 8, "a&b=c;d", "%41", "+", "'\"<script>"]
for i, password in enumerate(HARD):
    for s in ("plain", "otp", "no-password"):
        case(f"password-{i}", s, "visitor", "/login", signin(password))
for s in ("plain", "otp", "forced"):
    for remember in ("on", "ON", "1", "", "off"):
        case(f"remember-{remember}", s, "visitor", "/login", signin(remember=remember, next="/x"))
    case("twice", s, "visitor", "/login", body=f"csrf_token={CSRF}&password=wrong&password={PW}", ctype=FORM)
    case("twice-right", s, "visitor", "/login", body=f"csrf_token={CSRF}&password={PW}&password=wrong", ctype=FORM)
    case("no-password-field", s, "visitor", "/login", {"csrf_token": CSRF})
    case("text", s, "visitor-header", "/login", body=f"password={PW}", ctype="text/plain")
    case("json", s, "visitor", "/login", body=json.dumps({"csrf_token": CSRF, "password": PW}), ctype="application/json")
    case("json-no-token", s, "visitor", "/login", body=json.dumps({"password": PW}), ctype="application/json")
    case("charset", s, "visitor", "/login", body=urlencode(signin()), ctype=FORM + "; charset=utf-8")
    case("empty", s, "visitor-header", "/login", body="", ctype=FORM)
    part = "".join(f'--b0\r\nContent-Disposition: form-data; name="{k}"\r\n\r\n{v}\r\n' for k, v in signin(next="/x").items()) + "--b0--\r\n"
    case("multipart", s, "visitor", "/login", body=part, ctype="multipart/form-data; boundary=b0")
    case("multipart-odd", s, "visitor", "/login", body="hello\r\n" + part, ctype="multipart/form-data; boundary=b0")
    case("large", s, "visitor", "/login", signin("x" * 70000))
    case("large-right", s, "visitor", "/login", signin(more="x" * 70000))
    case("bytes", s, "visitor", "/login", body=b"csrf_token=" + CSRF.encode() + b"&password=\xff", ctype=FORM)
    case("bytes-quoted", s, "visitor", "/login", body=f"csrf_token={CSRF}&password=%FF", ctype=FORM)
    case("many", s, "visitor", "/login", body=f"csrf_token={CSRF}&password={PW}" + "&a=1" * 1200, ctype=FORM)
    case("token-not-ascii", s, "visitor", "/login", dict(signin(), csrf_token="\u00e9"), status=500, differs="v1 answers 500")

NEXT = ["", "/", "/x", "/x/y?a=1&b=2#c", "x", "?a", "#a", "https://evil.test/", "HTTPS://evil.test", "http:/evil.test", "//evil.test", "///evil.test", "////",
        "/\\evil.test", "\\\\evil.test", "\\/evil.test", "/\t/evil.test", "/\n/evil.test", "/\r\n/evil.test", "\t//evil.test", "/\0/evil.test", "/\x7f/evil.test",
        "/\x1f\\evil.test", " /x ", "\u00a0/x\u3000", "\u2028//evil.test", " //evil.test", "/ /evil.test", "/\u00a0/evil.test", "/\u0085/evil.test",
        "/%2F/evil.test", "/%2Fevil.test", "/%5Cevil.test", "/%09/evil.test", "/x%0d%0aSet-Cookie: a=b", "/x\r\nSet-Cookie: a=b", "/.//evil.test",
        "/..//evil.test", "/x/..//evil.test", "/./\\evil.test", "/@evil.test", "/:80", "/a:b//c", "/[::1", "/x]", "/x?", "/x#", "/x?#", "/x??a", "/x##a",
        "/x?a=b#c?d", "/x\"<>'`{}|^~\\", "/\u00e9?\u00e9#\u00e9", "/\U0001f600", "/%zz%4", "/%C3%A9", "/a b+c", "/x;y=1,2", "/x*!$&()", "javascript:alert(1)",
        "data:text/html,x", "/javascript:alert(1)", "/tm", "/tm/", "/tm/x", "/tmx", "/tm//evil.test", "/tm?a", "/tm#a", "/de", "/de/x", "/tm/de/x", "/dex",
        "\uff0f/evil.test", "/\uff0fevil.test", "/\u2215evil.test", "\ufeff//evil.test", "/\ufeff/evil.test", "/login", "/logout", "x" * 300, "/" + "x" * 2000]
for i, target in enumerate(NEXT):
    for s, prefix in (("plain", ""), ("plain", "/de"), ("base", "/tm"), ("base", "/tm/de"), ("base", "")):
        case(f"next-{i}", s, "visitor", prefix + "/login", signin(next=target))
    SESSIONS["next"] = dict(PENDING, otp_next=target)
    CALLERS["next"] = ("next", {})
    case(f"next-{i}-page", "plain", "visitor", "/login?" + urlencode({"next": target}))
    for s, prefix in (("otp", ""), ("otp", "/de"), ("base-otp", "/tm")):
        case(f"next-{i}-code", s, "next", prefix + "/login/otp", code(RIGHT))
case("no-next", "plain", "visitor", "/login", signin())
case("next-twice", "plain", "visitor", "/login", body=f"csrf_token={CSRF}&password={PW}&next=/a&next=//evil.test", ctype=FORM)
for who in ("visitor", "signed-in", "pending"):
    for prefix in ("", "/t'\"<m>/e", "/t'\"<m>/e/de"):
        case("odd-base", "base-odd", who, prefix + "/login", signin(next="/x"))
        case("odd-base-code", "base-odd", who, prefix + "/login/otp", code(RIGHT))

for i, value in enumerate([RIGHT, f" {RIGHT}\n", EARLIER, LATER, TOO_OLD, "", "abcdef", RIGHT[:5], RIGHT + "0", "\uff10" * 6,
                           "".join(chr(0xFF10 + int(d)) for d in RIGHT), "\u0663" * 6, "x" * 3000, RIGHT[:3] + " " + RIGHT[3:]]):
    for s in ("otp", "otp-corrupt", "otp-unreadable", "text-epoch"):
        case(f"code-{i}", s, "pending", "/login/otp", code(value))
STATES = {
    "remember": {"otp_remember": True}, "no-remember": {"otp_remember": None}, "change": {"otp_must_change": True},
    "change-fresh": {"otp_must_change": True, "otp_setup_complete": False}, "epoch-1": {"otp_epoch": 1}, "epoch-none": {"otp_epoch": None},
    "epoch-7": {"otp_epoch": 7}, "not-pending": {"otp_pending": False}, "no-nonce": {"otp_nonce": ""}, "no-start": {"otp_started": None},
    "start-float": {"otp_started": NOW - 5}, "start-text": {"otp_started": "5"}, "start-true": {"otp_started": True}, "start-0": {"otp_started": 0},
    "start-600": {"otp_started": int(NOW) - 600}, "start-601": {"otp_started": int(NOW) - 601}, "start-ahead": {"otp_started": int(NOW) + 5000},
    "also-in": {"authenticated": True, "epoch": 2, "last_active": NOW}, "left-over": {"left": "over", "_permanent": True},
}
for name, more in STATES.items():
    caller("pending-" + name, dict(PENDING, **more))
SESSIONS["pending-bare"] = {k: v for k, v in PENDING.items() if k not in ("otp_remember", "otp_next", "otp_must_change", "otp_setup_complete", "otp_epoch")}
CALLERS["pending-bare"] = ("pending-bare", {})
for who in ["pending-" + n for n in STATES] + ["pending-bare"]:
    for s in ("otp", "text-epoch", "reset-otp", "secure-otp", "no-epoch"):
        case("state-page", s, who, "/login/otp")
        case("state-right", s, who, "/login/otp", code(RIGHT))
        case("state-wrong", s, who, "/login/otp", code("000000"))

for i, form in enumerate([change("short"), change("\u00e9" * 7), change("1234567"), change("12345678"), change("x" * 72), change("x" * 73), change("\u00e9" * 36),
                          change("\u00e9" * 37), change(NEW, "other"), change(NEW, ""), change(PW), {"csrf_token": CSRF}, change(" " * 8),
                          change("short", "other"), change("x" * 3000)]):
    for s in ("forced", "forced-fresh", "reset", "no-epoch", "admin-forced", "env-open-forced"):
        case(f"change-{i}", s, "signed-in", "/force-change-password", form)

EXP = NOW + 30


def counts(**n):
    names = {"a": "LIMITER/127.0.0.1/login/5/1/minute", "b": "LIMITER/198.51.100.4/login/5/1/minute", "c": "LIMITER/127.0.0.1/login_otp/5/1/minute",
             "l": "LIMITER/account/login-failures/30/1/minute", "h": "LIMITER/account/login-failures/200/1/hour", "t": "LIMITER/account/login-failures/2/1/minute",
             "o": "LIMITER/account/otp-failures/10/1/minute", "p": "LIMITER/account/otp-failures/30/1/hour", "q": "LIMITER/account/otp-failures/2/1/minute",
             "r": "LIMITER/account/otp-failures/3/1/hour", "n": "otp-attempts/nonce-1", "m": "otp-attempts/nonce-2"}
    return json.dumps({names[k]: [v, EXP] for k, v in n.items()})


RATES = [dict(a=4), dict(a=5), dict(a=9), dict(b=5), dict(l=29), dict(l=30), dict(h=199), dict(h=200), dict(t=1), dict(t=2), dict(a=5, l=30), dict(l=30, h=200),
         dict(c=4), dict(c=5), dict(o=9), dict(o=10), dict(p=29), dict(p=30), dict(q=1), dict(q=2), dict(r=2), dict(r=3), dict(n=1), dict(n=4), dict(n=5), dict(m=5),
         dict(n=4, o=9), dict(n=4, c=5)]
for i, n in enumerate(RATES):
    rates = counts(**n)
    for s in ("plain", "limit-off", "limit-2", "limit-bad", "forced", "otp", "oidc-only"):
        for who in ("visitor", "visitor-proxied", "visitor-key", "signed-in", "anon"):
            case(f"rate-{i}-right", s, who, "/login", signin(), rates=rates)
            case(f"rate-{i}-wrong", s, who, "/login", signin("wrong"), rates=rates)
        case(f"rate-{i}-no-token", s, "visitor", "/login", {"password": PW}, rates=rates)
        case(f"rate-{i}-page", s, "visitor", "/login", rates=rates)
    for s in ("otp", "otp-limit-off", "otp-limit-2"):
        for who in ("pending", "pending-epoch-1", "pending-key", "visitor"):
            case(f"rate-{i}-code", s, who, "/login/otp", code(RIGHT), rates=rates)
            case(f"rate-{i}-code-wrong", s, who, "/login/otp", code("000000"), rates=rates)
        case(f"rate-{i}-code-no-token", s, "pending", "/login/otp", {"code": RIGHT}, rates=rates)
        case(f"rate-{i}-code-page", s, "pending", "/login/otp", rates=rates)
case("rate-odd", "plain", "visitor", "/login", signin("x" * 70000), rates=counts(a=2, l=3))

for tag in LANGUAGES:
    for s, who, path, form, rates in (
            ("plain", "visitor", "/login", signin("wrong"), None),
            ("oidc-only", "visitor", "/login", signin(), None),
            ("otp-unreadable", "visitor", "/login", signin(), None),
            ("plain", "visitor", "/login", signin(), counts(l=30)),
            ("plain", "visitor", "/login", signin(), counts(a=5)),
            ("plain", "visitor-fetch", "/login", {"password": PW}, None),
            ("plain", "visitor", "/login", signin(), None),
            ("otp", "pending", "/login/otp", code("000000"), None),
            ("otp", "pending", "/login/otp", code("000000"), counts(n=4)),
            ("otp", "pending", "/login/otp", code(RIGHT), counts(o=10)),
            ("otp", "pending-start-601", "/login/otp", None, None),
            ("otp", "pending-epoch-1", "/login/otp", code(RIGHT), None),
            ("otp", "pending", "/login/otp", code(RIGHT), None),
            ("forced", "signed-in", "/force-change-password", change("short"), None),
            ("forced", "signed-in", "/force-change-password", change("x" * 73), None),
            ("forced", "signed-in", "/force-change-password", change(NEW, "x"), None),
            ("forced", "signed-in", "/force-change-password", change(), None),
            ("forced", "signed-in-key", "/force-change-password", None, None),
            ("plain", "signed-in", "/logout", {"csrf_token": CSRF}, None)):
        case("language", s, who, f"/{tag}{path}", form, rates=rates)
for s in ("base", "base-otp", "base-forced"):
    for prefix in ("", "/tm", "/tm/fr", "/fr"):
        for who in ("visitor", "signed-in", "pending", "pending-start-601", "anon"):
            case("base", s, who, prefix + "/login", signin(next="/x"))
            case("base-page", s, who, prefix + "/login")
            case("base-code", s, who, prefix + "/login/otp", code(RIGHT))
            case("base-change", s, who, prefix + "/force-change-password", change())
            case("base-logout", s, who, prefix + "/logout", {"csrf_token": CSRF})

for password in ("p\u00e4ss", PW):
    for admin in ("env-Pass-1", "p\u00e4ss"):
        SETTINGS["refused"] = {"yaml": BASE, "env": {"ADMIN_PASSWORD": admin}}
        if password.isascii() and admin.isascii():
            continue
        harness.records.clear()
        if case("not-ascii", "refused", "visitor", "/login", signin(password), status=500):
            cases.pop()
del SETTINGS["refused"]

ENV_KEYS = ("TRAEFIK_API_URL", "CONFIG_PATHS", "BACKUP_DIR", "STATIC_CONFIG_PATH")
meta = {"dns": {}, "new_password": NEW, "env": {k: os.environ[k] for k in ENV_KEYS}, "now": NOW, "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY,
        "settings": SETTINGS, "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, separators=(",", ":")).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "views.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    print(f"{target.name}: {len(cases)} cases, up to date")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(blob)
target.write_bytes(buf.getvalue())
print(f"{len(cases)} cases, {sum(c.get('differs', False) for c in cases)} differ, {len(buf.getvalue()) >> 10} KB")
