import base64
import gzip
import hashlib
import hmac
import io
import json
import os
import random
import re
import shutil
import sys
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-oidc-"
os.environ["TM_VIEWS_SECRET_KEY"] = "oidc-corpus-secret-key-0123456789abcdefg"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import CALLERS, CSRF, HASH, KEY, KEYS, NOW, OTP_KEY, OUTBOUND, ROOT, SESSIONS, SETTINGS, TMP  # noqa: E402

import jwt.api_jwt  # noqa: E402
import requests  # noqa: E402
from cryptography.hazmat.primitives import hashes  # noqa: E402
from cryptography.hazmat.primitives.asymmetric import ec, utils  # noqa: E402
from flask.json.tag import TaggedJSONSerializer  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402
from urllib.parse import urlencode  # noqa: E402

from core import env as env_mod  # noqa: E402
from core import i18n, oidc_tokens  # noqa: E402

tm = harness.tm
jwt.api_jwt.datetime = harness._Frozen
tags = TaggedJSONSerializer()
HEADERS = {}
DROP = {"set-cookie", "vary", "date", "content-type"}
SENT_HEADERS = ("Content-Type", "Authorization")
CUT = re.compile(r"^(OIDC discovery failed(?: in callback)?|OIDC token exchange failed|OIDC userinfo fetch failed|OIDC login refused from \S+ - the "
                 r"(?:id_token (?:failed verification|is not a readable JWT)|keys at \S+ could not be read)).*", re.S)
_reset = harness.reset
inner = tm.app.wsgi_app
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY", "all_proxy"):
    os.environ.pop(k, None)


def reset(spec, rates=None):
    _reset(spec, rates)
    env_mod.BASE_PATH = env_mod.base_path()
    env_mod.OIDC_REDIRECT_URI = os.environ.get("OIDC_REDIRECT_URI", "").strip()
    tm.app.config["APPLICATION_ROOT"] = env_mod.BASE_PATH or "/"
    tm.app.config["SESSION_COOKIE_SECURE"] = os.environ.get("COOKIE_SECURE", "false").lower() == "true"
    oidc_tokens.reset_cache()


def outer(environ, start_response):
    def start(status, headers, exc_info=None):
        HEADERS.clear()
        HEADERS.update({k: v for k, v in headers if k.lower() not in DROP})
        return start_response(status, headers, exc_info)
    app = tm._BasePathMiddleware(inner, env_mod.BASE_PATH) if env_mod.BASE_PATH else inner
    return app(environ, start)


def answer(self, request, timeout=None, **kw):
    body = request.body.decode() if isinstance(request.body, bytes) else request.body
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": True, "timeout": timeout[1] if isinstance(timeout, tuple) else timeout})
    nth = sum(1 for s in OUTBOUND["sent"] if (s["method"], s["url"]) == (request.method, request.url))
    script = OUTBOUND["script"]
    spec = next((script[k] for k in (f"{request.method} {request.url} #{nth}", f"{request.method} {request.url}", request.url) if k in script), {"status": 404})
    if spec.get("raise"):
        raise requests.exceptions.ConnectionError(spec["raise"])
    r = requests.Response()
    r.url, r.request, r.status_code, r.reason = request.url, request, spec["status"], "Some Reason"
    r.headers = CaseInsensitiveDict(spec.get("headers", {}))
    r._content, r._content_consumed, r.encoding = spec.get("body", "").encode(), True, "utf-8"
    return r


harness.reset = reset
tm.app.wsgi_app = outer
requests.adapters.HTTPAdapter.send = answer
for table in (SETTINGS, CALLERS, SESSIONS):
    table.clear()

P = "https://id.example.test/realm"
CLIENT, SECRET = "tm client+1", "s3cret/+ %\u00e9"
STATE, NONCE, VERIFIER = "state-1-" + "s" * 30, "nonce-1-" + "n" * 30, "verifier-1-" + "v" * 60
ADMIN = "admin@example.com"


def b64(raw):
    return base64.urlsafe_b64encode(raw).rstrip(b"=").decode()


def number(n):
    return b64(n.to_bytes((n.bit_length() + 7) // 8, "big"))


def prime(rng, bits):
    while True:
        n = rng.getrandbits(bits) | (3 << (bits - 2)) | 1
        if any(n % p == 0 for p in (3, 5, 7, 11, 13, 17, 19, 23)) or (n - 1) % 65537 == 0:
            continue
        d, s = n - 1, 0
        while d % 2 == 0:
            d, s = d // 2, s + 1
        for _ in range(24):
            x = pow(rng.randrange(2, n - 1), d, n)
            if x in (1, n - 1):
                continue
            if not any((x := pow(x, 2, n)) == n - 1 for _ in range(s - 1)):
                break
        else:
            return n


class RSA:
    def __init__(self, seed, bits):
        rng = random.Random(seed)
        p, q = prime(rng, bits // 2), prime(rng, bits // 2)
        self.n, self.d, self.size = p * q, pow(65537, -1, (p - 1) * (q - 1)), bits // 8

    def raw(self, block):
        return pow(int.from_bytes(block, "big"), self.d, self.n).to_bytes(self.size, "big")

    def jwk(self, kid="r1", **more):
        return {"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256", "n": number(self.n), "e": "AQAB", **more}


class EC:
    def __init__(self, curve, name, secret):
        self.key, self.name = ec.derive_private_key(secret, curve), name
        self.size = (curve.key_size + 7) // 8

    def jwk(self, kid, **more):
        at = self.key.public_key().public_numbers()
        return {"kty": "EC", "kid": kid, "use": "sig", "crv": self.name, "x": b64(at.x.to_bytes(self.size, "big")), "y": b64(at.y.to_bytes(self.size, "big")), **more}


R1, R2, R1024 = RSA("one", 2048), RSA("two", 2048), RSA("short", 1024)
E256, E384, E521 = EC(ec.SECP256R1(), "P-256", 7 ** 60), EC(ec.SECP384R1(), "P-384", 7 ** 100), EC(ec.SECP521R1(), "P-521", 7 ** 150)
PREFIX = {256: "3031300d060960864801650304020105000420", 384: "3041300d060960864801650304020205000430", 512: "3051300d060960864801650304020305000440"}
ALL = [f + str(n) for f in ("RS", "PS", "ES", "HS") for n in (256, 384, 512)]


def sign(alg, key, message):
    bits = int(alg[2:])
    digest = getattr(hashlib, f"sha{bits}")
    if alg.startswith("HS"):
        return hmac.new(key.encode() if isinstance(key, str) else key, message, digest).digest()
    if alg.startswith("RS"):
        info = bytes.fromhex(PREFIX[bits]) + digest(message).digest()
        return key.raw(b"\0\1" + b"\xff" * (key.size - len(info) - 3) + b"\0" + info)
    if alg.startswith("PS"):
        salt = b"\5" * (bits // 8)
        h = digest(b"\0" * 8 + digest(message).digest() + salt).digest()
        room = key.size - len(h) - 1
        block = b"\0" * (room - len(salt) - 1) + b"\1" + salt
        mask = b"".join(digest(h + i.to_bytes(4, "big")).digest() for i in range(room // len(h) + 1))[:room]
        masked = bytes(a ^ b for a, b in zip(block, mask))
        return key.raw(bytes([masked[0] & 0x7f]) + masked[1:] + h + b"\xbc")
    algorithm = getattr(hashes, f"SHA{bits}")()
    r, s = utils.decode_dss_signature(key.key.sign(message, ec.ECDSA(algorithm, deterministic_signing=True)))
    return r.to_bytes(key.size, "big") + s.to_bytes(key.size, "big")


def compact(v):
    return json.dumps(v, separators=(",", ":")).encode()


def token(alg="RS256", key=R1, kid="r1", header=None, payload=None, drop=(), **claims):
    head = {"alg": alg, "typ": "JWT"}
    if kid is not None:
        head["kid"] = kid
    head.update(header or {})
    body = {"iss": P, "aud": CLIENT, "sub": "u1", "exp": int(NOW) + 300, "iat": int(NOW), "nonce": NONCE, "email": ADMIN, "email_verified": True,
            "name": "Ada Admin", "groups": ["users", "admins"], **claims}
    for name in drop:
        body.pop(name)
    message = b64(compact(head)) + "." + b64(compact(body) if payload is None else payload)
    return message + "." + b64(sign(alg, key, message.encode()) if alg in ALL else b"")


def js(v, status=200, **headers):
    return {"status": status, "body": v if isinstance(v, str) else json.dumps(v), "headers": {k.replace("_", "-"): x for k, x in headers.items()}}


JWKS = {"keys": [R1.jwk(), E256.jwk("e256"), E384.jwk("e384"), E521.jwk("e521"), R2.jwk("enc", use="enc"), {"kty": "OKP", "crv": "X25519", "x": "AA", "kid": "x"}, 5]}


def doc(**more):
    d = {"issuer": P, "authorization_endpoint": P + "/authorize", "token_endpoint": P + "/token", "userinfo_endpoint": P + "/userinfo", "jwks_uri": P + "/jwks",
         "id_token_signing_alg_values_supported": ALL, **more}
    return {k: v for k, v in d.items() if v != "-"}


def world(id_token=None, *, disc=None, keys=None, tokens=None, info=None, **more):
    out = {P + "/.well-known/openid-configuration": js(doc()) if disc is None else disc, P + "/jwks": js(JWKS) if keys is None else keys,
           P + "/token": js({"access_token": "access-1", "token_type": "Bearer", "id_token": token() if id_token is None else id_token}) if tokens is None else tokens,
           P + "/userinfo": js({"sub": "u1"}) if info is None else info}
    out.update({k.replace("_", " "): v for k, v in more.items()})
    return out


BASE = f"setup_complete: true\nauth_enabled: true\npassword_hash: '{HASH}'\nsession_epoch: 2\notp_enabled: false\n" + KEYS


def oidc(provider=P, client=CLIENT, secret=SECRET, emails=ADMIN, groups="", more=""):
    q = json.dumps
    return (f"oidc_enabled: true\noidc_provider_url: {q(provider)}\noidc_client_id: {q(client)}\noidc_client_secret: {q(secret)}\n"
            f"oidc_allowed_emails: {q(emails)}\noidc_allowed_groups: {q(groups)}\n" + more)


def setting(name, yaml, **env):
    SETTINGS[name] = {"yaml": yaml, "env": env}


ANY = "oidc_allow_any_authenticated: true\n"
setting("emails", BASE + oidc())
setting("groups", BASE + oidc(emails="", groups="admins"))
setting("both", BASE + oidc(groups="Other, admins ,"))
setting("nobody", BASE + oidc(emails=""))
setting("commas", BASE + oidc(emails=" , ,", groups=","))
setting("any", BASE + oidc(emails="", more=ANY))
setting("any-groups", BASE + oidc(emails="", groups="admins", more=ANY))
setting("mixed-case", BASE + oidc(emails=" x@y.test , Admin@Example.COM "))
setting("roles", BASE + oidc(emails="", groups="admins", more="oidc_groups_claim: roles\n"))
setting("email-claim", BASE + oidc(emails="", groups=ADMIN, more="oidc_groups_claim: email\n"))
setting("no-claim", BASE + oidc(emails="", groups="admins", more="oidc_groups_claim: ''\n"))
setting("public", BASE + oidc(secret=""))
setting("slash", BASE + oidc(provider=P + "//"))
setting("off", BASE + oidc().replace("oidc_enabled: true", "oidc_enabled: false"))
setting("no-provider", BASE + oidc(provider=""))
setting("only", BASE.replace("auth_enabled: true", "auth_enabled: false") + oidc())
setting("env-open", BASE + oidc(), AUTH_ENABLED="false")
setting("admin", BASE + oidc(), ADMIN_PASSWORD="env-Pass-1")
setting("forced", BASE + oidc() + "must_change_password: true\n")
setting("reset", BASE + oidc() + "must_change_password: true\nsetup_password_reset: true\n")
setting("no-epoch", BASE.replace("session_epoch: 2\n", "") + oidc())
setting("german", BASE + oidc() + "default_language: de\n")
setting("secure", BASE + oidc(), COOKIE_SECURE="true")
setting("base", BASE + oidc(), BASE_PATH="/tm")
setting("fixed", BASE + oidc(), OIDC_REDIRECT_URI=" https://tm.example.test/auth/oidc/callback?a=b ")
setting("fixed-base", BASE + oidc(), OIDC_REDIRECT_URI="https://tm.example.test/x", BASE_PATH="/tm")

FLOW = {"oidc_state": STATE, "oidc_nonce": NONCE, "oidc_verifier": VERIFIER, "oidc_silent": False, "csrf_token": CSRF}
AUTH = {"authenticated": True, "epoch": 2, "last_active": NOW - 60, "csrf_token": CSRF, "auth_method": "password", "login_time": "2025-12-18T23:15:00+00:00"}


def caller(name, session, **headers):
    SESSIONS[name] = session
    CALLERS[name] = (name, {k.replace("_", "-"): v for k, v in headers.items()})


caller("anon", None)
caller("visitor", {"csrf_token": CSRF})
caller("signed-in", AUTH)
caller("signed-in-flow", {**AUTH, **FLOW})
caller("stale-flow", {**AUTH, **FLOW, "epoch": 1})
caller("permanent-flow", {**FLOW, "_permanent": True})
caller("key", None, X_Api_Key=KEY)
caller("badkey", None, X_Api_Key="tm_wrong")
caller("flow", FLOW)
caller("flow-key", FLOW, X_Api_Key=KEY)
caller("flow-silent", {**FLOW, "oidc_silent": True, "oidc_auto_tried": True, "left": "over"})
caller("flow-proxied", FLOW, X_Forwarded_For="198.51.100.4", X_Forwarded_Proto="https", X_Forwarded_Host="tm.example.test")
caller("flow-french", FLOW, Accept_Language="fr")
caller("flow-flashes", {**FLOW, "_flashes": [("error", "One")]})
caller("flow-no-nonce", {k: v for k, v in FLOW.items() if k != "oidc_nonce"})
caller("flow-empty-nonce", {**FLOW, "oidc_nonce": ""})
caller("flow-no-verifier", {k: v for k, v in FLOW.items() if k != "oidc_verifier"})
caller("flow-empty-state", {**FLOW, "oidc_state": ""})
caller("proxied", None, X_Forwarded_For="198.51.100.4", X_Forwarded_Proto="https", X_Forwarded_Host="TM.example.test:443")
caller("proxied-port", None, X_Forwarded_Proto="https", X_Forwarded_Host="a.test, tm.example.test:8443")
caller("proxied-http", None, X_Forwarded_Proto="http", X_Forwarded_Host="tm.example.test:80")
caller("host", None, Host="tm.lan:5000")
caller("host-v6", None, Host="[2001:db8::1]:5000")

cases = []


def case(name, setting, caller, path, script=None, method="GET", rates=None, differs=None):
    OUTBOUND["script"], OUTBOUND["sent"] = script or {}, []
    c = harness.run(setting, caller, (name, method, path, None, None), rates)
    if c["status"] == 500 and not differs:
        sys.exit(f"{setting}/{caller}/{name}: v1 answers 500 {c['logs']}")
    for key in ("session", "cookie"):
        c[key] = tags.tag(c[key]) if c[key] is not None else None
    c["cfg"], c["resp_headers"] = True, dict(HEADERS)
    if "Allow" in HEADERS:
        c["resp_headers"]["Allow"] = ", ".join(sorted(HEADERS["Allow"].split(", ")))
    c["logs"] = [[level, CUT.sub(r"\1", text)] for level, text in c["logs"]]
    if differs:
        c["differs"], c["why"] = True, differs
    cases.append(c)
    return c


BACK = "/auth/oidc/callback?"
GOOD = BACK + urlencode({"code": "code-1", "state": STATE})
OK = world()


def back(name, script, settings=("emails",), caller="flow", path=GOOD, **more):
    for s in settings:
        case(name, s, caller, path, script, **more)


for s in SETTINGS:
    for who in ("anon", "visitor", "signed-in", "key", "badkey", "flow", "proxied", "proxied-port", "proxied-http", "host", "host-v6", "flow-french"):
        for path in ("", "?silent=1", "?reauth=1", "?silent=1&reauth=1", "?silent=0", "?next=//evil.test/&state=x"):
            case("start", s, who, "/auth/oidc/login" + path, OK)
    for who in [n for n in CALLERS if not n.startswith(("proxied", "host"))]:
        case("back", s, who, GOOD, OK)
        case("back-wrong", s, who, BACK + "code=code-1&state=wrong", OK)
    for method in ("HEAD", "POST", "PUT", "OPTIONS"):
        case("method", s, "flow", "/auth/oidc/login", OK, method=method)
        case("method", s, "flow", GOOD, OK, method=method)

DISCOVERY = {
    "down": {"raise": "refused"}, "slow": {"raise": "timeout"}, "404": js({}, 404), "500": js("oops", 500), "redirect": js("", 302, Location=P + "/other"),
    "text": js("<html>"), "empty": js(""), "list": js([doc()]), "null": js("null"), "other-issuer": js(doc(issuer="https://evil.test")),
    "issuer-slash": js(doc(issuer=P + "/")), "issuer-case": js(doc(issuer=P.upper())), "no-issuer": js(doc(issuer="-")), "issuer-null": js(doc(issuer=None)),
    "issuer-list": js(doc(issuer=[P])), "201": js(doc(), 201),
}
for name, d in DISCOVERY.items():
    for path in ("/auth/oidc/login", "/auth/oidc/login?silent=1"):
        back("discovery-" + name, world(disc=d), ("emails", "slash"), "visitor", path)
    if name != "issuer-slash":
        back("discovery-" + name, world(disc=d), ("emails", "slash"))
back("discovery-issuer-slash", world(token(iss=P + "/"), disc=js(doc(issuer=P + "/"))))
back("discovery-issuer-slash-token", world(disc=js(doc(issuer=P + "/"))))

GUID = "9188040d-6c67-4c5b-b112-36a304b66dad"
MS = "https://login.microsoftonline.com"
for i, (provider, issuer) in enumerate([(MS + "/contoso.com/v2.0", f"{MS}/{GUID}/v2.0"), (MS + "/contoso.com", f"https://sts.windows.net/{GUID}/"),
                                        (MS + "/common/v2.0", MS + "/{tenantid}/v2.0"), (f"{MS}:8443/contoso.com", f"{MS}/{GUID}/v2.0"),
                                        ("http://login.microsoftonline.com/contoso.com", f"{MS}/{GUID}/v2.0"), (MS + "/contoso.com", f"{MS}/{GUID.upper()}/v2.0")]):
    setting(f"entra-{i}", BASE + oidc(provider=provider))
    script = world(token(iss=issuer), **{f"GET_{provider}/.well-known/openid-configuration": js(doc(issuer=issuer))})
    case("entra", f"entra-{i}", "visitor", "/auth/oidc/login", script)
    case("entra", f"entra-{i}", "flow", GOOD, script)

for i, endpoint in enumerate(["https://id.example.test/a", "https://id.example.test:8443/a/b", "http://id.example.test/a", "https://id.example.test/a%2Fb/%7Ex",
                              "https://id.example.test/a;b=c,d", "https://id.example.test"]):
    back(f"endpoint-{i}", world(disc=js(doc(authorization_endpoint=endpoint))), caller="visitor", path="/auth/oidc/login",
         differs="the log names the http address of an https provider" if endpoint.startswith("http:") else None)
for i, endpoint in enumerate(["https://id.example.test/a?p=1", "https://id.example.test/\u00e9", "javascript:alert(1)", "https://id.example.test/#a", "", "/a", 5, "-"]):
    back(f"endpoint-odd-{i}", world(disc=js(doc(authorization_endpoint=endpoint))), caller="visitor", path="/auth/oidc/login",
         differs="the provider's address is encoded, joined with & when it has a query, and refused when it is no web address")

SENT = {"state": STATE, "code": "code-1"}
for name, query in {
    "no-state": {"code": "code-1"}, "empty-state": {"state": "", "code": "code-1"}, "state-case": {"state": STATE.upper(), "code": "c"},
    "state-part": {"state": STATE[:-1], "code": "c"}, "state-longer": {"state": STATE + "x", "code": "c"}, "no-code": {"state": STATE}, "empty-code": {"state": STATE, "code": ""},
    "denied": {"state": STATE, "error": "access_denied"}, "denied-text": {"state": STATE, "error": "access_denied", "error_description": "<b>No</b> 'way' \"x\""},
    "denied-lines": {"state": STATE, "error": "a\nb\x1b[31m", "error_description": "x\r\ny\u2028\u00e9"},
    "denied-code": {"state": STATE, "error": "access_denied", "code": "code-1"}, "login-required": {"state": STATE, "error": "login_required"},
    "login-required-code": {"state": STATE, "error": "login_required", "code": "code-1"}, "interaction": {"state": STATE, "error": "interaction_required"},
    "consent": {"state": STATE, "error": "consent_required"}, "select": {"state": STATE, "error": "account_selection_required"},
    "error-no-state": {"error": "login_required"}, "error-wrong-state": {"error": "x\ny<b>", "state": "wrong"}, "code-odd": {"state": STATE, "code": "a b&c=\u00e9+%"},
}.items():
    for who in ("flow", "flow-silent", "anon", "flow-empty-state"):
        back("query-" + name, OK, caller=who, path=BACK + urlencode(query))
back("query-twice", OK, path=BACK + urlencode([("state", STATE), ("state", "x"), ("code", "code-1"), ("code", "x")]))
back("query-twice-wrong", OK, path=BACK + urlencode([("state", "x"), ("state", STATE), ("code", "code-1")]))
back("query-not-ascii", OK, path=BACK + urlencode({"state": "\u00e9", "code": "c"}), differs="v1 answers 500 for a state that is not ASCII")

TOKENS = {
    "none": js({"access_token": "a"}), "empty": js({"id_token": "", "access_token": "a"}), "null": js({"id_token": None}), "number": js({"id_token": 5}),
    "list-token": js({"id_token": [token()]}), "text": js("x"), "nothing": js(""), "down": {"raise": "reset"}, "slow": {"raise": "timeout"}, "redirect": js("", 302, Location="https://evil.test/token"),
    "307": js("", 307, Location="https://evil.test/token"), "invalid-grant": js({"error": "invalid_grant", "error_description": "used"}, 400),
    "429": js({"error": "slow_down"}, 429), "500": js("<h1>oops</h1>", 500), "500-empty": js("", 500), "400-both": js({"error": "invalid_client"}, 400),
    "401-empty": js("", 401), "400-list": js([1], 400), "403-text": js("<script>alert(1)</script> & 'x'", 403), "400-dict": js({"error": {"a": "b"}}, 400),
    "400-empty": js({}, 400), "400-number": js({"error_description": 5, "error": "x"}, 400), "201": js({"id_token": token()}, 201),
}
for name, t in TOKENS.items():
    back("token-" + name, world(tokens=t), ("emails", "public"))
for name, t in {"array": js([]), "null": js("null"), "string": js('"x"')}.items():
    back("token-body-" + name, world(tokens=t), differs="v1 answers 500 when the token answer is not an object")
back("token-long-text", world(tokens=js({"error_description": "x\ny " + "z" * 5000}, 400)), differs="the text of the provider is one line of at most 300 characters")
back("token-echo", world(tokens=js({"error_description": f"bad secret {SECRET} code-1"}, 400)), differs="secret, code and verifier in the text of the provider are hidden")
for name, first in {"400": js({"error": "invalid_client"}, 400), "401": js("", 401), "499": js("x", 499), "429": js({}, 429), "grant": js({"error": "invalid_grant"}, 400), "500": js({}, 500),
                    "302": js("", 302, Location=P)}.items():
    for methods in ("-", [], ["client_secret_basic"], ["client_secret_post"], ["client_secret_basic", "client_secret_post"], ["private_key_jwt"]):
        d = js(doc(token_endpoint_auth_methods_supported=methods))
        good = js({"access_token": "access-1", "id_token": token()})
        back(f"second-{name}", world(disc=d, tokens=good, **{f"POST_{P}/token_#1": first}), ("emails", "public"))
        back(f"second-{name}-fails", world(disc=d, tokens=js({"error": "invalid_grant", "error_description": "second"}, 400), **{f"POST_{P}/token_#1": first}))
    back(f"second-{name}-down", world(tokens={"raise": "reset"}, **{f"POST_{P}/token_#1": first}))
back("no-token-endpoint", world(disc=js(doc(token_endpoint="-"))))

KEYFOR = {"RS": (R1, "r1"), "PS": (R1, "r1"), "ES256": (E256, "e256"), "ES384": (E384, "e384"), "ES512": (E521, "e521"), "HS": (SECRET, None)}
for alg in ALL:
    key, kid = KEYFOR.get(alg) or KEYFOR[alg[:2]]
    back("alg-" + alg, world(token(alg, key, kid)), ("emails", "public"))
    back("alg-only-" + alg, world(token(alg, key, kid), disc=js(doc(id_token_signing_alg_values_supported=[alg]))))
    back("alg-not-" + alg, world(token(alg, key, kid), disc=js(doc(id_token_signing_alg_values_supported=[a for a in ALL if a != alg]))))
    for name, listed in {"missing": "-", "empty": [], "unknown": ["EdDSA", "none"], "text": alg}.items():
        back(f"alg-list-{name}-{alg}", world(token(alg, key, kid), disc=js(doc(id_token_signing_alg_values_supported=listed))))
    good = token(alg, key, kid)
    back("sig-short-" + alg, world(good[:-8]))
    back("sig-none-" + alg, world(good.rsplit(".", 1)[0] + "."))
    head, body, sig = good.split(".")
    back("sig-other-" + alg, world(".".join([head, token(email="evil@example.com").split(".")[1], sig])))
    back("other-kid-" + alg, world(token(alg, key, "missing")))
    back("no-kid-" + alg, world(token(alg, key, None)))
    for wrong in ("r1", "e256", "e384", "e521"):
        if alg[:2] != "HS" and wrong != kid:
            back(f"kid-{wrong}-{alg}", world(token(alg, key, wrong)))
for name, t in {
    "none": token("none"), "None": token("None"), "no-alg": token("RS256", header={"alg": ""}), "alg-number": token("RS256", header={"alg": 5}), "ES256K": token("ES256K"), "EdDSA": token("EdDSA"),
    "kid-number": token(header={"kid": 5}), "kid-null": token(header={"kid": None}), "crit": token(header={"crit": ["x"], "x": 1}), "crit-empty": token(header={"crit": []}),
    "b64": token(header={"b64": False, "crit": ["b64"]}), "one": "x", "two": "x.y", "four": token() + ".x", "spaces": " " + token(), "padding": token() + "=",
    "not-json": b64(b"x") + "." + token().split(".", 1)[1], "header-list": b64(b"[]") + "." + token().split(".", 1)[1], "payload-text": token(payload=b"x"), "payload-list": token(payload=b"[]"),
    "enc-key": token("RS256", R2, "enc"), "other-key": token("RS256", R2), "typ": token(header={"typ": "at+jwt"}), "hs-pem": token("HS256", "-----BEGIN PUBLIC KEY-----", None),
    "hs-n": token("HS256", R1.jwk()["n"], "r1"), "deep": token(payload=b'{"a":' * 30000 + b"1" + b"}" * 30000),
}.items():
    back("jwt-" + name, world(t))
back("rs-as-hs", world(token("HS256", number(R1.n), "r1"), disc=js(doc(id_token_signing_alg_values_supported=["RS256"]))))

for name, keys in {
    "one-no-kid": {"keys": [R1.jwk(kid=None)]}, "two-no-kid": {"keys": [R1.jwk(kid=None), R2.jwk(kid=None)]}, "sig-and-enc": {"keys": [R1.jwk(), R2.jwk("k", use="enc")]},
    "empty": {"keys": []}, "no-keys": {}, "list": [], "text": "x", "keys-dict": {"keys": {"a": 1}}, "only-odd": {"keys": [5, {}, {"kty": "?"}]}, "only-enc": {"keys": [R2.jwk("r1", use="enc")]},
    "no-use": {"keys": [{k: v for k, v in R1.jwk().items() if k != "use"}]}, "no-alg": {"keys": [{k: v for k, v in R1.jwk().items() if k != "alg"}]},
    "alg-ps": {"keys": [R1.jwk(alg="PS512")]}, "alg-es": {"keys": [R1.jwk(alg="ES256")]}, "alg-enc": {"keys": [R1.jwk(alg="RSA-OAEP")]}, "e-even": {"keys": [R1.jwk(e="AQAA")]}, "e-one": {"keys": [R1.jwk(e="AQ")]},
    "no-n": {"keys": [{k: v for k, v in R1.jwk().items() if k != "n"}]}, "n-padded": {"keys": [R1.jwk(n=R1.jwk()["n"] + "==")]}, "kid-number": {"keys": [R1.jwk(kid=1)]},
    "same-kid": {"keys": [R2.jwk(), R1.jwk()]}, "same-kid-right-first": {"keys": [R1.jwk(), R2.jwk()]}, "okp": {"keys": [{"kty": "OKP", "crv": "Ed25519", "x": b64(b"\3" * 32), "kid": "r1"}]},
    "oct": {"keys": [{"kty": "oct", "k": "c2VjcmV0", "kid": "r1"}]}, "okp-and-rsa": {"keys": [{"kty": "OKP", "crv": "Ed25519", "x": b64(b"\3" * 32)}, R1.jwk(kid=None)]},
}.items():
    for t, kid in ((token(), ""), (token(kid=None), "-token-without")):
        back(f"keys-{name}{kid}", world(t, keys=js(keys)))
for name, k in {"off-curve": E256.jwk("e256", y=b64(b"\1" * 32)), "short-x": E256.jwk("e256", x=b64(b"\1" * 31)), "wrong-curve": E256.jwk("e256", crv="P-384"), "no-curve": E256.jwk("e256", crv=None)}.items():
    back("keys-ec-" + name, world(token("ES256", E256, "e256"), keys=js({"keys": [k]})))
back("keys-1024", world(token("RS256", R1024), keys=js({"keys": [R1024.jwk()]})))
for name, k in {"down": {"raise": "refused"}, "404": js({}, 404), "500": js(JWKS, 500), "redirect": js("", 302, Location="/moved"), "redirect-far": js("", 301, Location="https://keys.example.test/k")}.items():
    back("keys-" + name, world(keys=k, **{f"GET_{P.rsplit('/', 1)[0]}/moved": js(JWKS), "GET_https://keys.example.test/k": js(JWKS)}))
back("keys-rotated", world(token("RS256", R2, "r2"), **{f"GET_{P}/jwks_#2": js({"keys": [R2.jwk("r2")]})}))
back("no-jwks-uri", world(disc=js(doc(jwks_uri="-"))))
back("no-jwks-uri-hs", world(token("HS256", SECRET, None), disc=js(doc(jwks_uri="-"))))

T = int(NOW)
CLAIMS = {
    "exp-59": dict(exp=T - 59), "exp-60": dict(exp=T - 60), "exp-61": dict(exp=T - 61), "exp-text": dict(exp=str(T + 5)), "exp-words": dict(exp="soon"), "exp-null": dict(exp=None),
    "exp-float": dict(exp=T + 0.5), "exp-true": dict(exp=True), "exp-list": dict(exp=[T]), "exp-huge": dict(exp=10 ** 40), "exp-negative": dict(exp=-10 ** 40),
    "iat-60": dict(iat=T + 60), "iat-61": dict(iat=T + 61), "iat-old": dict(iat=0), "iat-null": dict(iat=None), "iat-text": dict(iat="x"), "nbf-60": dict(nbf=T + 60), "nbf-61": dict(nbf=T + 61),
    "nbf-null": dict(nbf=None), "iss-other": dict(iss="https://evil.test"), "iss-slash": dict(iss=P + "/"), "iss-list": dict(iss=[P]), "iss-null": dict(iss=None), "aud-other": dict(aud="x"),
    "aud-case": dict(aud=CLIENT.upper()), "aud-list": dict(aud=[CLIENT]), "aud-two": dict(aud=["x", CLIENT]), "aud-two-azp": dict(aud=["x", CLIENT], azp=CLIENT), "aud-two-azp-other": dict(aud=["x", CLIENT], azp="x"),
    "aud-two-azp-empty": dict(aud=["x", CLIENT], azp=""), "azp-other": dict(azp="x"), "aud-list-azp-other": dict(aud=[CLIENT], azp="x"), "aud-empty": dict(aud=""), "aud-empty-list": dict(aud=[]),
    "aud-odd": dict(aud=[CLIENT, 5]), "aud-dict": dict(aud={CLIENT: 1}), "sub-number": dict(sub=5), "sub-null": dict(sub=None), "jti-number": dict(jti=5), "jti": dict(jti="x"),
    "nonce-other": dict(nonce="x"), "nonce-null": dict(nonce=None), "nonce-empty": dict(nonce=""), "nonce-longer": dict(nonce=NONCE + "x"),
}
for name, claims in CLAIMS.items():
    back("claim-" + name, world(token(**claims)))
for name in ("exp", "iat", "iss", "aud", "sub", "nonce", "email", "email_verified", "groups", "name"):
    back("claim-no-" + name, world(token(drop=[name])), ("emails", "groups", "both", "any"))
back("claim-nonce-not-ascii", world(token(nonce="\u00e9")), differs="v1 answers 500 for a nonce that is not ASCII")
for who in ("flow-no-nonce", "flow-empty-nonce"):
    back("claim-nonce-both-empty", world(token(nonce="")), caller=who)
    back("claim-nonce-missing", world(token(drop=["nonce"])), caller=who)

WHO = [s for s in ("emails", "groups", "both", "nobody", "commas", "any", "any-groups", "mixed-case", "roles", "email-claim", "no-claim")]
PEOPLE = {
    "upper": dict(email="ADMIN@EXAMPLE.COM"), "spaces": dict(email=" admin@example.com\t"), "other": dict(email="b@example.com"), "empty": dict(email=""), "number": dict(email=5),
    "part": dict(email="admin@example.co"), "list": dict(email=[ADMIN]), "verified-false": dict(email_verified=False), "verified-null": dict(email_verified=None), "verified-text": dict(email_verified="true"),
    "verified-Yes": dict(email_verified=" Yes "), "verified-1": dict(email_verified="1"), "verified-one": dict(email_verified=1), "verified-no": dict(email_verified="no"), "verified-list": dict(email_verified=[True]),
    "group-none": dict(groups=[]), "group-null-list": dict(groups=[None]), "group-other": dict(groups=["users"]), "group-case": dict(groups=["Admins"]), "group-space": dict(groups=["admins "]),
    "group-text": dict(groups="admins"), "group-commas": dict(groups="users,admins"), "group-number": dict(groups=[5, True, "admins"]), "group-dict": dict(groups={"admins": 1}), "roles": dict(roles=["admins"], groups=["x"]),
    "name-empty-user": dict(name="  Ada  "), "user-name": dict(preferred_username="ada"), "quotes": dict(email="a'\"<b>@example.com", name="<b>'\""),
}
for name, claims in PEOPLE.items():
    back("who-" + name, world(token(**claims)), WHO)
back("who-no-name", world(token(drop=["name"], preferred_username="ada")), WHO)

INFO = {
    "all": js({"sub": "u1", "email": ADMIN, "email_verified": True, "groups": ["admins"], "name": "Info"}), "other-sub": js({"sub": "u2", "email": ADMIN, "email_verified": True, "groups": ["admins"]}),
    "no-sub": js({"email": ADMIN, "email_verified": True, "groups": ["admins"]}), "unverified": js({"sub": "u1", "email": ADMIN, "groups": ["admins"]}), "other-email": js({"sub": "u1", "email": "b@example.com", "email_verified": True, "groups": ["admins"]}),
    "empty": js({}), "text": js("x"), "401": js({}, 401), "500": js({"sub": "u1", "email": ADMIN}, 500), "down": {"raise": "refused"}, "roles": js({"sub": "u1", "roles": ["admins"]}), "sub-number": js({"sub": 1, "groups": ["admins"]}),
}
for name, info in INFO.items():
    for left, t in {"nothing": token(drop=["email", "email_verified", "groups"]), "email": token(drop=["groups"]), "groups": token(drop=["email", "email_verified"]), "all": token(), "flag": token(drop=["email", "groups"])}.items():
        for s in ("emails", "groups", "both", "any", "roles", "no-claim"):
            alone = (name, left) == ("unverified", "flag") and s in ("emails", "both")
            back(f"info-{name}-{left}", world(t, info=info), (s,), differs="email_verified counts only from an answer that names the address" if alone else None)
back("info-list", world(token(drop=["email"]), info=js([1])), differs="v1 answers 500 when the userinfo answer is not an object")
back("info-no-sub-anywhere", world(token(drop=["email", "sub"]), info=js({"email": ADMIN, "email_verified": True})))
back("info-no-access", world(tokens=js({"id_token": token(drop=["email"])})))
back("info-no-endpoint", world(token(drop=["email"]), disc=js(doc(userinfo_endpoint="-"))))
back("info-redirect", world(token(drop=["email"]), info=js("", 302, Location="/moved"), **{"GET_https://id.example.test/moved": js({"sub": "u1", "email": ADMIN, "email_verified": True})}),
     differs="the access token is never sent on after a redirect")
back("info-null-email", world(token(email=None), info=js({"sub": "u1", "email": ADMIN, "email_verified": True})), differs="an email of null counts as missing, so the userinfo is asked")
back("info-other-flag", world(token(email="b@example.com", drop=["groups"]), info=js({"sub": "u1", "email": ADMIN, "groups": ["admins"]})), ("both",),
     differs="an address of the userinfo is not verified by the flag of another address")


def counts(n, address="127.0.0.1", end=30):
    return json.dumps({f"LIMITER/{address}/oidc_login/10/1/minute": [n, NOW + end]})


for n in (1, 9, 10, 11):
    for who in ("visitor", "proxied", "key", "signed-in"):
        for s in ("emails", "off"):
            case(f"rate-{n}", s, who, "/auth/oidc/login", OK, rates=counts(n))
            case(f"rate-{n}-back", s, who, GOOD, OK, rates=counts(n))
    case(f"rate-{n}-proxied", "emails", "proxied", "/auth/oidc/login", OK, rates=counts(n, "198.51.100.4"))

LANGUAGES = i18n.available_tags()
MESSAGES = {"state": (OK, BACK + "state=x&code=y", "emails"), "code": (OK, BACK + "state=" + STATE, "emails"), "down": (world(disc={"raise": "refused"}), GOOD, "emails"),
            "detail": (world(tokens=js({"error": "bad <b>%(x)s</b>"}, 500)), GOOD, "emails"), "rejected": (world(tokens=js("", 500)), GOOD, "emails"), "exchange": (world(tokens=js("x")), GOOD, "emails"),
            "none": (world(tokens=js({})), GOOD, "emails"), "verify": (world("x"), GOOD, "emails"), "nonce": (world(token(nonce="x")), GOOD, "emails"), "list": (OK, GOOD, "nobody"), "account": (world(token(email="x@y.test")), GOOD, "emails"),
            "start": (world(disc={"raise": "refused"}), "/auth/oidc/login", "emails"), "welcome": (OK, GOOD, "emails")}
for tag in LANGUAGES:
    caller("speaks-" + tag, FLOW, Accept_Language=tag)
    for name, (script, path, s) in MESSAGES.items():
        case("language-" + name, s, "speaks-" + tag, path, script)
        if tag in ("de", "fr", "pt_BR") and name != "start":
            case("prefix-" + name, s, "flow", f"/{tag}{path}", script, differs="the callback address never has a language, so the token request names the plain one" if name not in ("state", "code", "down") else None)
for prefix in ("/de", "/tm/de"):
    for path in ("", "?silent=1"):
        case("prefix-start", "base" if prefix.startswith("/tm") else "emails", "visitor", f"{prefix}/auth/oidc/login{path}", OK,
             differs="the callback address never has a language, because the provider knows only one address. The language is kept in the session")
    case("prefix-start-fixed", "fixed-base" if prefix.startswith("/tm") else "fixed", "visitor", f"{prefix}/auth/oidc/login", OK, differs="the language is kept in the session")
for path in ("/auth/oidc/login", "/tm/auth/oidc/login", GOOD, "/tm" + GOOD):
    for who in ("flow", "flow-proxied"):
        for s in ("base", "fixed-base"):
            case("base", s, who, path, OK)

ENV_KEYS = ("TRAEFIK_API_URL", "CONFIG_PATHS", "BACKUP_DIR", "STATIC_CONFIG_PATH")
meta = {"dns": {h: ["10.0.0.9"] for h in ("id.example.test", "keys.example.test", "evil.test", "login.microsoftonline.com")}, "new_password": "", "env": {k: os.environ[k] for k in ENV_KEYS}, "now": NOW,
        "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY, "settings": SETTINGS, "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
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
print(f"{len(cases)} cases, {sum(1 for c in cases if c.get('differs'))} differ, {len(buf.getvalue()) >> 10} KB")
