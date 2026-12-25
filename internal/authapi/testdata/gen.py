import gzip
import io
import json
import os
import shutil
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-authapi-"
os.environ["TM_VIEWS_SECRET_KEY"] = "authapi-corpus-secret-key-0123456789abcdef"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import (  # noqa: E402
    BASE,
    CALLERS,
    CFG,
    CSRF,
    J,
    NOW,
    OTP_KEY,
    OUTBOUND,
    PW,
    ROOT,
    SECRET,
    SESSIONS,
    SETTINGS,
    TMP,
    cookie,
    jb,
    os,
    pyotp,
    reset,
    run,
    tm,
)

REQUESTS = [
    ("otp-status", "GET", "/api/auth/otp/status", None, None),
    ("otp-status-head", "HEAD", "/api/auth/otp/status", None, None),
    ("apikey-status", "GET", "/api/auth/apikey/status", None, None),
    ("oidc-get", "GET", "/api/auth/oidc", None, None),
    ("oidc-get-de", "GET", "/de/api/auth/oidc", None, None),
]

cases = []
for setting in SETTINGS:
    for caller in CALLERS:
        for req in REQUESTS:
            cases.append(run(setting, caller, req))

NEW = "Brand-New-Pass-2"


WRITES = [
    ("ack-true", "POST", "/api/auth/external-ack", jb({"auth_external_ack": True}), J),
    ("ack-false", "POST", "/api/auth/external-ack", jb({"auth_external_ack": False}), J),
    ("ack-one", "POST", "/api/auth/external-ack", jb({"auth_external_ack": 1}), J),
    ("ack-string", "POST", "/api/auth/external-ack", jb({"auth_external_ack": "no"}), J),
    ("ack-empty", "POST", "/api/auth/external-ack", "", J),
    ("ack-list", "POST", "/api/auth/external-ack", jb([1]), J),
    ("ack-text", "POST", "/api/auth/external-ack", "auth_external_ack=1", "text/plain"),
    ("ack-broken", "POST", "/api/auth/external-ack", "{", J),
    ("revoke-sessions", "POST", "/api/auth/sessions/revoke", "", J),
    ("otp-setup", "POST", "/api/auth/otp/setup", "", J),
    ("otp-enable-nothing", "POST", "/api/auth/otp/enable", jb({"code": "123456"}), J),
    ("otp-enable-text", "POST", "/api/auth/otp/enable", "code=1", "text/plain"),
    ("otp-enable-broken", "POST", "/api/auth/otp/enable", "{", J),
    ("otp-enable-empty", "POST", "/api/auth/otp/enable", "", J),
    ("otp-enable-int", "POST", "/api/auth/otp/enable", jb({"code": 123456}), J),
    ("otp-enable-list", "POST", "/api/auth/otp/enable", jb(["x"]), J),
    ("otp-enable-null", "POST", "/api/auth/otp/enable", "null", J),
    ("key-revoke-id", "POST", "/api/auth/apikey/revoke", jb({"id": "k656990782c7cd99a"}), J),
    ("key-revoke-id-missing", "POST", "/api/auth/apikey/revoke", jb({"id": "nope"}), J),
    ("key-revoke-preview", "POST", "/api/auth/apikey/revoke", jb({"preview": " old...0000 "}), J),
    ("key-revoke-preview-missing", "POST", "/api/auth/apikey/revoke", jb({"preview": "zzz"}), J),
    ("key-revoke-none", "POST", "/api/auth/apikey/revoke", jb({"id": "", "preview": None}), J),
    ("key-revoke-int", "POST", "/api/auth/apikey/revoke", jb({"id": 0, "preview": 5}), J),
    ("key-revoke-list", "POST", "/api/auth/apikey/revoke", jb(["k1"]), J),
    ("key-revoke-text", "POST", "/api/auth/apikey/revoke", "id=k1", "text/plain"),
    ("key-revoke-dup", "POST", "/api/auth/apikey/revoke", '{"id": "nope", "id": "k656990782c7cd99a"}', J),
    ("pw-short", "POST", "/api/auth/change-password", jb({"current_password": PW, "new_password": "short", "confirm_password": "short"}), J),
    ("pw-long", "POST", "/api/auth/change-password", jb({"current_password": PW, "new_password": "\u00e9" * 40, "confirm_password": "\u00e9" * 40}), J),
    ("pw-mismatch", "POST", "/api/auth/change-password", jb({"current_password": PW, "new_password": NEW, "confirm_password": NEW + "x"}), J),
    ("pw-wrong", "POST", "/api/auth/change-password", jb({"current_password": "Wrong-Pass-9", "new_password": NEW, "confirm_password": NEW}), J),
    ("pw-right", "POST", "/api/auth/change-password", jb({"current_password": PW, "new_password": NEW, "confirm_password": NEW}), J),
    ("pw-admin", "POST", "/api/auth/change-password", jb({"current_password": "env-Pass-1", "new_password": NEW, "confirm_password": NEW}), J),
    ("pw-unicode-current", "POST", "/api/auth/change-password", jb({"current_password": "p\u00e4ss", "new_password": NEW, "confirm_password": NEW}), J),
    ("pw-int-current", "POST", "/api/auth/change-password", jb({"current_password": 5, "new_password": NEW, "confirm_password": NEW}), J),
    ("pw-null-new", "POST", "/api/auth/change-password", jb({"current_password": PW, "new_password": None}), J),
    ("pw-list-short", "POST", "/api/auth/change-password", jb({"current_password": PW, "new_password": [1, 2]}), J),
    ("pw-list-long", "POST", "/api/auth/change-password", jb({"current_password": PW, "new_password": list(range(9))}), J),
    ("pw-dict-new", "POST", "/api/auth/change-password", jb({"current_password": PW, "new_password": {"a": 1}}), J),
    ("pw-empty", "POST", "/api/auth/change-password", "{}", J),
    ("pw-text", "POST", "/api/auth/change-password", "x", "text/plain"),
    ("pw-broken", "POST", "/api/auth/change-password", "{", J),
    ("pw-array", "POST", "/api/auth/change-password", "[1]", J),
    ("pw-falsy-array", "POST", "/api/auth/change-password", "[]", J),
    ("pw-vendor", "POST", "/api/auth/change-password", jb({"current_password": "Wrong-Pass-9", "new_password": NEW, "confirm_password": NEW}), "application/x.tm+json"),
    ("pw-nan", "POST", "/api/auth/change-password", '{"current_password": NaN}', J),
    ("pw-trailing", "POST", "/api/auth/change-password", '{"current_password": "x"} {}', J),
    ("pw-escaped-backslash", "POST", "/api/auth/change-password", '{"current_password": "\\\\ud800-pass-1", "new_password": "x"}', J),
    ("pw-lone-surrogate", "POST", "/api/auth/change-password", '{"current_password": "\\ud800"}', J),
]
EXPENSIVE = {"pw-right", "pw-admin"}
WRITE_SETTINGS = ["normal", "otp", "oidc-only", "authoff", "admin-env", "german", "no-keys"]
WRITE_CALLERS = ["anon", "key", "session", "session-nocsrf", "oidc", "german", "proxied", "permanent"]
for setting in WRITE_SETTINGS:
    for caller in WRITE_CALLERS:
        for req in WRITES:
            if req[0] in EXPENSIVE and caller not in ("session", "key"):
                continue
            cases.append(run(setting, caller, req))

SESSIONS["odd-csrf"] = dict(SESSIONS["auth"], csrf_token=5)
CALLERS["odd-csrf"] = ("odd-csrf", {"X-CSRF-Token": "5"})
for req in WRITES[:3] + WRITES[8:11] + WRITES[17:18] + WRITES[29:31]:
    cases.append(run("normal", "odd-csrf", req))

SETTINGS["dup-preview"] = {"yaml": BASE + "- {name: twin, hash: 'sha256:01', preview: old...0000}\n", "env": {}}
for req in WRITES[17:26]:
    for caller in ("session", "key"):
        cases.append(run("dup-preview", caller, req))

PENDING = dict(SESSIONS["auth"], otp_pending_secret=SECRET)
SESSIONS["pending"] = PENDING
CALLERS["pending"] = ("pending", {"X-CSRF-Token": CSRF})
SESSIONS["pending-int"] = dict(SESSIONS["auth"], otp_pending_secret=5)
SESSIONS["pending-bad"] = dict(SESSIONS["auth"], otp_pending_secret="0189!!")
CALLERS["pending-bad"] = ("pending-bad", {"X-CSRF-Token": CSRF})
SESSIONS["pending-zero"] = dict(SESSIONS["auth"], otp_pending_secret=0)
CALLERS["pending-zero"] = ("pending-zero", {"X-CSRF-Token": CSRF})
CALLERS["pending-int"] = ("pending-int", {"X-CSRF-Token": CSRF})
right = pyotp.TOTP(SECRET).at(NOW)
for code in (right, " " + right + "\n", "000000", "", "\uff10" * 6, pyotp.TOTP(SECRET).at(NOW - 30)):
    for caller in ("pending", "session", "pending-int", "pending-bad", "pending-zero"):
        for setting in ("normal", "otp"):
            cases.append(run(setting, caller, ("otp-enable-code", "POST", "/api/auth/otp/enable", jb({"code": code}), J)))

reset(SETTINGS["normal"])
client = tm.app.test_client()
client.set_cookie("session", cookie(SESSIONS["auth"]))
client.post("/api/auth/change-password", json={}, headers={"X-CSRF-Token": CSRF}, environ_base={"REMOTE_ADDR": "127.0.0.1"})
sample = (CFG / ".rate_limits.json").read_text()
def with_count(n, key=None):
    data = json.loads(sample)
    out = {}
    for k, v in data.items():
        out[key or k] = [n, v[1]]
    return json.dumps(out)


nine, ten = with_count(9), with_count(10)
other = with_count(10, "LIMITER/198.51.100.4/api_change_password/10/1/minute")
for rates_name, rates in (("rate-9", nine), ("rate-10", ten), ("rate-other-ip", other)):
    for caller in ("session", "session-nocsrf", "anon", "proxied"):
        c = run("normal", caller, ("pw-wrong-" + rates_name, "POST", "/api/auth/change-password",
                                   jb({"current_password": "Wrong-Pass-9", "new_password": NEW, "confirm_password": NEW}), J),
                rates=rates)
        cases.append(c)
SAMPLE_RATES = sample

RIGHT = pyotp.TOTP(SECRET).at(NOW)
OIDC_ON = {"oidc_enabled": True, "oidc_provider_url": "https://id.example.test/realm", "oidc_client_id": "tm",
           "oidc_allowed_emails": "a@x.test, b@x.test", "oidc_allowed_groups": "admins", "oidc_groups_claim": "roles",
           "oidc_allow_any_authenticated": True, "oidc_display_name": "Example ID", "oidc_auto_login": True}


def conf(extra=None, pw=PW, code=None):
    out = dict(extra or {})
    if pw is not None:
        out["confirm_password"] = pw
    if code is not None:
        out["confirm_otp"] = code
    return jb(out)


CONFIRMED = [
    ("otpd-none", "POST", "/api/auth/otp/disable", "{}", J),
    ("otpd-right", "POST", "/api/auth/otp/disable", conf(), J),
    ("otpd-wrong", "POST", "/api/auth/otp/disable", conf(pw="Wrong-Pass-9"), J),
    ("otpd-code", "POST", "/api/auth/otp/disable", conf(code=RIGHT), J),
    ("otpd-badcode", "POST", "/api/auth/otp/disable", conf(code="000000"), J),
    ("otpd-admin", "POST", "/api/auth/otp/disable", conf(pw="env-Pass-1"), J),
    ("otpd-text", "POST", "/api/auth/otp/disable", "confirm_password=x", "text/plain"),
    ("otpd-broken", "POST", "/api/auth/otp/disable", "{", J),
    ("toggle-off", "POST", "/api/auth/toggle", jb({"auth_enabled": False}), J),
    ("toggle-off-right", "POST", "/api/auth/toggle", conf({"auth_enabled": False}), J),
    ("toggle-off-wrong", "POST", "/api/auth/toggle", conf({"auth_enabled": 0}, pw="Wrong-Pass-9"), J),
    ("toggle-off-code", "POST", "/api/auth/toggle", conf({"auth_enabled": ""}, code=RIGHT), J),
    ("toggle-on", "POST", "/api/auth/toggle", jb({"auth_enabled": True}), J),
    ("toggle-default", "POST", "/api/auth/toggle", "{}", J),
    ("toggle-text", "POST", "/api/auth/toggle", "x", "text/plain"),
    ("toggle-broken", "POST", "/api/auth/toggle", "{", J),
    ("toggle-list", "POST", "/api/auth/toggle", "[1]", J),
    ("toggle-empty-list", "POST", "/api/auth/toggle", "[]", J),
    ("gen-none", "POST", "/api/auth/apikey/generate", jb({"device_name": "phone"}), J),
    ("gen-right", "POST", "/api/auth/apikey/generate", conf({"device_name": " my phone "}), J),
    ("gen-wrong", "POST", "/api/auth/apikey/generate", conf({"device_name": "phone"}, pw="Wrong-Pass-9"), J),
    ("gen-code", "POST", "/api/auth/apikey/generate", conf({"device_name": "phone"}, code=RIGHT), J),
    ("gen-noname", "POST", "/api/auth/apikey/generate", conf({"device_name": "  "}), J),
    ("gen-long", "POST", "/api/auth/apikey/generate", conf({"device_name": "\u00e9" * 60}), J),
    ("gen-int", "POST", "/api/auth/apikey/generate", conf({"device_name": 5.0}), J),
    ("gen-dict", "POST", "/api/auth/apikey/generate", conf({"device_name": {"a": [1, None]}}), J),
    ("gen-list", "POST", "/api/auth/apikey/generate", "[1]", J),
    ("gen-text", "POST", "/api/auth/apikey/generate", "device_name=x", "text/plain"),
    ("oidc-enable", "POST", "/api/auth/oidc", jb(OIDC_ON), J),
    ("oidc-enable-right", "POST", "/api/auth/oidc", conf(OIDC_ON), J),
    ("oidc-enable-wrong", "POST", "/api/auth/oidc", conf(OIDC_ON, pw="Wrong-Pass-9"), J),
    ("oidc-cosmetic", "POST", "/api/auth/oidc", jb(dict(OIDC_ON, oidc_display_name="New name", oidc_auto_login=False)), J),
    ("oidc-same-secret", "POST", "/api/auth/oidc", jb(dict(OIDC_ON, oidc_client_secret="s3cret")), J),
    ("oidc-new-secret", "POST", "/api/auth/oidc", jb(dict(OIDC_ON, oidc_client_secret="other")), J),
    ("oidc-emails", "POST", "/api/auth/oidc", jb(dict(OIDC_ON, oidc_allowed_emails="c@x.test")), J),
    ("oidc-spaces", "POST", "/api/auth/oidc", jb(dict(OIDC_ON, oidc_provider_url=" https://id.example.test/realm ")), J),
    ("oidc-claim-default", "POST", "/api/auth/oidc", jb(dict(OIDC_ON, oidc_groups_claim="")), J),
    ("oidc-any", "POST", "/api/auth/oidc", jb(dict(OIDC_ON, oidc_allow_any_authenticated=False)), J),
    ("oidc-disable", "POST", "/api/auth/oidc", jb({"oidc_enabled": False}), J),
    ("oidc-draft", "POST", "/api/auth/oidc", jb({"oidc_enabled": False, "oidc_provider_url": "https://draft.test"}), J),
    ("oidc-odd", "POST", "/api/auth/oidc", jb({"oidc_enabled": 1, "oidc_provider_url": 5, "oidc_client_id": None,
                                               "oidc_display_name": "  ", "oidc_groups_claim": [1]}), J),
    ("oidc-list", "POST", "/api/auth/oidc", "[1]", J),
    ("oidc-text", "POST", "/api/auth/oidc", "x", "text/plain"),
]
CONF_SETTINGS = ["normal", "otp", "oidc", "oidc-only", "admin-env", "authoff", "german", "otp-unreadable"]
CONF_CALLERS = ["anon", "key", "session", "session-nocsrf", "oidc", "proxied"]
for setting in CONF_SETTINGS:
    for caller in CONF_CALLERS:
        for req in CONFIRMED:
            cases.append(run(setting, caller, req))

def extra_keys(n):
    return "".join(f"- {{id: k{i:02d}, name: n{i}, hash: 'sha256:{i:02d}', preview: p{i}}}\n" for i in range(n))


SETTINGS["ten-keys"] = {"yaml": BASE + extra_keys(8), "env": {}}
SETTINGS["nine-keys"] = {"yaml": BASE + extra_keys(7), "env": {}}
SETTINGS["otp-limit-off"] = {"yaml": BASE + f"otp_enabled: true\notp_secret: {SECRET}\n",
                             "env": {"OTP_FAILURE_LIMIT": "none"}}
SETTINGS["login-limit-off"] = {"yaml": BASE + f"otp_enabled: true\notp_secret: {SECRET}\n",
                               "env": {"LOGIN_FAILURE_LIMIT": "off", "OTP_FAILURE_LIMIT": "2 per minute"}}
SETTINGS["login-limit-bad"] = {"yaml": BASE, "env": {"LOGIN_FAILURE_LIMIT": "lots"}}
for setting in ("ten-keys", "nine-keys", "login-limit-off", "login-limit-bad"):
    for caller in ("session", "key"):
        for req in CONFIRMED[:6] + CONFIRMED[18:22]:
            cases.append(run(setting, caller, req))

SESSIONS["csrfonly"] = {"csrf_token": CSRF}
CALLERS["csrfonly"] = ("csrfonly", {"X-CSRF-Token": CSRF})
for setting in ("authoff", "oidc-only", "normal"):
    for req in CONFIRMED[8:18] + CONFIRMED[28:41]:
        cases.append(run(setting, "csrfonly", req))

SETTINGS["oidc-cred"] = {"yaml": BASE + "oidc_enabled: true\noidc_provider_url: https://u:OIDCSECRET@id.example.test/realm\n"
                                        "oidc_client_id: tm\noidc_client_secret: s3cret\noidc_allowed_emails: a@x.test\n",
                         "env": {}}
SETTINGS["oidc-cred-off"] = {"yaml": BASE + "oidc_provider_url: https://id.example.test/realm\noidc_client_secret: s3cret\n",
                             "env": {}}
CRED_ON = {"oidc_enabled": True, "oidc_provider_url": "https://***@id.example.test/realm", "oidc_client_id": "tm",
           "oidc_allowed_emails": "a@x.test"}
CRED_REQ = [
    ("cred-get", "GET", "/api/auth/oidc", None, None),
    ("cred-same", "POST", "/api/auth/oidc", jb(CRED_ON), J),
    ("cred-edited", "POST", "/api/auth/oidc", jb(dict(CRED_ON, oidc_provider_url="https://***@evil.test/realm")), J),
    ("cred-moved", "POST", "/api/auth/oidc", jb(dict(CRED_ON, oidc_provider_url="https://evil.test/realm")), J),
    ("cred-moved-conf", "POST", "/api/auth/oidc", conf(dict(CRED_ON, oidc_provider_url="https://evil.test/realm")), J),
    ("cred-moved-secret", "POST", "/api/auth/oidc", conf(dict(CRED_ON, oidc_provider_url="https://evil.test/realm",
                                                              oidc_client_secret="new")), J),
    ("cred-draft", "POST", "/api/auth/oidc", conf({"oidc_enabled": False, "oidc_provider_url": "https://evil.test/r"}), J),
    ("cred-draft-same", "POST", "/api/auth/oidc", jb({"oidc_enabled": False,
                                                      "oidc_provider_url": "https://ID.example.test/realm/"}), J),
    ("cred-blank", "POST", "/api/auth/oidc", conf({"oidc_enabled": False, "oidc_provider_url": ""}), J),
    ("cred-int", "POST", "/api/auth/oidc", conf({"oidc_enabled": False, "oidc_provider_url": 0}), J),
    ("cred-ctrl", "POST", "/api/auth/oidc", conf({"oidc_enabled": False, "oidc_provider_url": "https://id.example.test/realm\u0001"}), J),
]
for setting in ("oidc-cred", "oidc-cred-off", "normal"):
    for caller in ("session", "key", "oidc"):
        for req in CRED_REQ:
            cases.append(run(setting, caller, req))

import requests  # noqa: E402
import socket  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

from core import http_ua  # noqa: E402

OIDC_DNS = {"idp.example.test": ["203.0.113.10"], "meta.example.test": ["169.254.169.254"],
            "login.microsoftonline.com": ["203.0.113.20"], "lan.example.test": ["10.0.0.5"],
            "loop.example.test": ["127.0.0.1", "::1"]}
_real_gai = socket.getaddrinfo


def _fake_gai(host, port, *args, **kwargs):
    if host in OIDC_DNS:
        ips = OIDC_DNS[host]
    else:
        try:
            socket.inet_pton(socket.AF_INET6 if ":" in host else socket.AF_INET, host)
            ips = [host]
        except OSError:
            raise socket.gaierror(-2, "Name or service not known")
    return [(socket.AF_INET6 if ":" in ip else socket.AF_INET, socket.SOCK_STREAM, 6, "", (ip, 0)) for ip in ips]


def _fake_get(url, **kwargs):
    spec = OUTBOUND["script"].get(url)
    r = requests.Response()
    r.url = url
    if spec is None:
        r.status_code, r.reason, r._content = 404, "Not Found", b""
        r.headers = CaseInsensitiveDict()
        return r
    r.status_code = spec["status"]
    r.reason = spec.get("reason", "OK")
    r.headers = CaseInsensitiveDict(spec.get("headers", {}))
    r._content = spec.get("body", "").encode()
    return r


GUID = "0b3e4c8a-1f2d-4e5a-9b6c-7d8e9f0a1b2c"
DISC = "/.well-known/openid-configuration"
CTJ = {"Content-Type": "application/json"}


def doc(**kw):
    return {"status": 200, "headers": CTJ, "body": json.dumps(kw)}


OIDC_CASES = [
    ("ok", "https://idp.example.test/realm", {"https://idp.example.test/realm" + DISC: doc(issuer="https://idp.example.test/realm")}),
    ("ok-slash", "https://idp.example.test/realm//", {"https://idp.example.test/realm" + DISC: doc(issuer="https://idp.example.test/realm/")}),
    ("ok-port", "http://idp.example.test:8080", {"http://idp.example.test:8080" + DISC: doc(issuer="http://idp.example.test:8080")}),
    ("mismatch", "https://idp.example.test/realm", {"https://idp.example.test/realm" + DISC: doc(issuer="https://other.test")}),
    ("no-issuer", "https://idp.example.test/realm", {"https://idp.example.test/realm" + DISC: doc(authorization_endpoint="x")}),
    ("null-issuer", "https://idp.example.test/realm", {"https://idp.example.test/realm" + DISC: doc(issuer=None)}),
    ("num-issuer", "https://idp.example.test/realm", {"https://idp.example.test/realm" + DISC: doc(issuer=5.5)}),
    ("list-doc", "https://idp.example.test/realm", {"https://idp.example.test/realm" + DISC: {"status": 200, "body": "[1]"}}),
    ("html", "https://idp.example.test/realm", {"https://idp.example.test/realm" + DISC: {"status": 200, "headers": {"Content-Type": "text/html"}, "body": "<html>hi</html>"}}),
    ("empty", "https://idp.example.test/realm", {"https://idp.example.test/realm" + DISC: {"status": 200, "body": ""}}),
    ("spaces", "https://idp.example.test/realm", {"https://idp.example.test/realm" + DISC: {"status": 200, "body": "  \n  oops"}}),
    ("e404", "https://idp.example.test/realm", {"https://idp.example.test/realm" + DISC: {"status": 404, "reason": "Not Found", "body": "x"}}),
    ("e502", "https://idp.example.test/realm", {"https://idp.example.test/realm" + DISC: {"status": 502, "reason": "Bad Gateway"}}),
    ("e600", "https://idp.example.test/realm", {"https://idp.example.test/realm" + DISC: {"status": 600, "reason": "Odd", "body": "{}"}}),
    ("redirect-ok", "https://idp.example.test/a", {"https://idp.example.test/a" + DISC: {"status": 302, "headers": {"Location": "/b" + DISC}},
                                                    "https://idp.example.test/b" + DISC: doc(issuer="https://idp.example.test/a")}),
    ("redirect-meta", "https://idp.example.test/a", {"https://idp.example.test/a" + DISC: {"status": 302, "headers": {"Location": "https://meta.example.test/x"}}}),
    ("redirect-ftp", "https://idp.example.test/a", {"https://idp.example.test/a" + DISC: {"status": 302, "headers": {"Location": "ftp://idp.example.test/x"}}}),
    ("redirect-loop", "https://idp.example.test/a", {"https://idp.example.test/a" + DISC: {"status": 302, "headers": {"Location": "/a" + DISC}}}),
    ("redirect-nolocation", "https://idp.example.test/a", {"https://idp.example.test/a" + DISC: {"status": 302, "body": "{}"}}),
    ("entra", "https://login.microsoftonline.com/common/v2.0", {"https://login.microsoftonline.com/common/v2.0" + DISC: doc(issuer=f"https://login.microsoftonline.com/{GUID}/v2.0")}),
    ("entra-sts", "https://login.microsoftonline.com/organizations", {"https://login.microsoftonline.com/organizations" + DISC: doc(issuer=f"https://sts.windows.net/{GUID}/")}),
    ("entra-bad", "https://login.microsoftonline.com/common/v2.0", {"https://login.microsoftonline.com/common/v2.0" + DISC: doc(issuer="https://login.microsoftonline.com/{tenantid}/v2.0")}),
    ("entra-redirected", "https://login.microsoftonline.com/common", {"https://login.microsoftonline.com/common" + DISC: {"status": 302, "headers": {"Location": "/c" + DISC}},
                                                                    "https://login.microsoftonline.com/c" + DISC: doc(issuer=f"https://login.microsoftonline.com/{GUID}/v2.0")}),
    ("meta", "http://169.254.169.254", {}),
    ("meta-name", "https://meta.example.test", {}),
    ("loopback-name", "http://loop.example.test", {}),
    ("lan", "http://lan.example.test", {"http://lan.example.test" + DISC: doc(issuer="http://lan.example.test")}),
    ("unknown-host", "https://nowhere.example.test", {}),
    ("not-http", "ftp://idp.example.test", {}),
    ("no-url", "", {}),
    ("upper-host", "https://IDP.example.test/realm", {}),
    ("octal", "http://0177.0.0.1", {}),
    ("userinfo", "http://u@idp.example.test", {}),
]

socket.getaddrinfo = _fake_gai
_real_http_get = http_ua.get
http_ua.get = _fake_get
for name, url, script in OIDC_CASES:
    OUTBOUND["script"] = script
    for setting, caller in (("normal", "session"), ("normal", "key"), ("german", "session"), ("normal", "anon"),
                            ("normal", "session-nocsrf")):
        if caller in ("anon", "session-nocsrf") and name not in ("ok", "meta"):
            continue
        cases.append(run(setting, caller, ("oidc-test-" + name, "POST", "/api/auth/oidc/test", jb({"provider_url": url}), J)))
OUTBOUND["script"] = {}
for name, body in (("oidc-test-int", jb({"provider_url": 5})), ("oidc-test-list", "[1]"), ("oidc-test-text", "x"),
                   ("oidc-test-none", "{}")):
    cases.append(run("normal", "session", (name, "POST", "/api/auth/oidc/test", body, J)))
OUTBOUND.clear()
socket.getaddrinfo = _real_gai
http_ua.get = _real_http_get

EXP = NOW + 30


def rates(entries):
    return json.dumps({k: [n, EXP] for k, n in entries.items()})


RATES = {
    "attempts-4": {"LIMITER/127.0.0.1/confirm-failures/5/1/minute": 4},
    "attempts-5": {"LIMITER/127.0.0.1/confirm-failures/5/1/minute": 5},
    "attempts-5-other": {"LIMITER/198.51.100.4/confirm-failures/5/1/minute": 5},
    "login-30": {"LIMITER/account/login-failures/30/1/minute": 30},
    "login-29": {"LIMITER/account/login-failures/30/1/minute": 29},
    "otp-10": {"LIMITER/account/otp-failures/10/1/minute": 10},
    "otp-2": {"LIMITER/account/otp-failures/2/1/minute": 2},
    "gen-5": {"LIMITER/127.0.0.1/api_apikey_generate/5/1/hour": 5},
    "gen-4": {"LIMITER/127.0.0.1/api_apikey_generate/5/1/hour": 4},
}
for rname, entries in RATES.items():
    for setting in ("otp", "login-limit-off", "otp-limit-off"):
        for caller in ("session", "proxied", "anon"):
            for req in (CONFIRMED[0], CONFIRMED[1], CONFIRMED[2], CONFIRMED[4], CONFIRMED[19], CONFIRMED[20], CONFIRMED[22]):
                c = run(setting, caller, (req[0] + "-" + rname,) + req[1:], rates=rates(entries))
                cases.append(c)

ENV_KEYS = ("TRAEFIK_API_URL", "CONFIG_PATHS", "BACKUP_DIR", "STATIC_CONFIG_PATH")
meta = {"dns": OIDC_DNS, "new_password": NEW, "env": {k: os.environ[k].replace(str(TMP), "<TMP>") for k in ENV_KEYS}, "sample_rates": SAMPLE_RATES, "now": NOW, "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY, "settings": SETTINGS,
        "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
if problems := harness.mark(cases, HERE, "views", draft=True):
    sys.exit("\n".join(problems[:20]))
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
target = HERE / "views.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(blob)
target.write_bytes(buf.getvalue())
print(len(cases), "cases")
