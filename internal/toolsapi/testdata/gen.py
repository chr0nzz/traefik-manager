import gzip
import json
import os
import random
import re
import shutil
import string
import subprocess
import sys
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-toolsapi-"
os.environ["TM_VIEWS_SECRET_KEY"] = "toolsapi-corpus-secret-key-0123456789abcd"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import BASE, CALLERS, CFG, J, NOW, OTP_KEY, RANDOM, SETTINGS, TMP, run  # noqa: E402

from core import env as env_mod  # noqa: E402

tm = harness.tm
os.umask(0o022)
SALT_CHARS = string.ascii_letters + string.digits + "./"
rnd = random.Random(5)
SALTS = [SALT_CHARS[i:i + 8] for i in range(0, 64, 8)] + ["".join(rnd.choice(SALT_CHARS) for _ in range(8)) for _ in range(24)]
USED = [0]


def _choices(population, k=1):
    if population != SALT_CHARS or k != 8:
        raise AssertionError("salt alphabet changed")
    value = SALTS[USED[0] % len(SALTS)]
    USED[0] += 1
    RANDOM.append(["salt", k, value])
    return list(value)


random.choices = _choices

PEER = [""]
SEEN = {}
inner = tm.app.wsgi_app
DROP = {"set-cookie", "vary", "date", "content-type"}


def outer(environ, start_response):
    if PEER[0]:
        environ["REMOTE_ADDR"] = PEER[0]

    def start(status, headers, exc_info=None):
        SEEN.clear()
        SEEN.update({k: v for k, v in headers if k.lower() not in DROP})
        return start_response(status, headers, exc_info)
    return inner(environ, start)


tm.app.wsgi_app = outer
SETTINGS.clear()
cases = []


def setting(env=None, extra=""):
    spec = {"yaml": BASE + extra, "env": env or {}}
    for name, v in SETTINGS.items():
        if v == spec:
            return name
    name = f"s{len(SETTINGS)}"
    SETTINGS[name] = spec
    return name


def case(name, method, path, body=None, ctype=J, caller="session", st=None, peer="", tree=(), headers=False):
    st = st or setting()
    PEER[0] = peer
    spec = SETTINGS[st]["env"]
    for k in ("TRUSTED_PROXIES", "PROXY_FIX_HOPS", "TM_TRUSTED_PROXIES_DEFAULT"):
        os.environ.pop(k, None)
    os.environ["TRUSTED_PROXIES"] = "127.0.0.1"
    os.environ.update(spec)
    env_mod.TRUSTED_PROXIES = env_mod.trusted_proxies()
    tm.PROXY_FIX_HOPS = env_mod.proxy_fix_hops()
    inner.fixed.x_for = tm.PROXY_FIX_HOPS
    inner.warned, inner.peer_warned = False, set()
    text = json.dumps(body, ensure_ascii=False) if not isinstance(body, (str, type(None))) else body
    orig = harness.reset

    def reset(s, rates=None):
        orig(s, rates)
        for e in tree:
            p = CFG / e["path"]
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_bytes(e["file"].encode())
            os.utime(p, (1766000000.25, 1766000000.25))
    harness.reset = reset
    try:
        c = run(st, caller, (name, method, path, text, ctype if text is not None else None))
    finally:
        harness.reset = orig
    c["tree"] = [dict(e) for e in tree]
    c["peer"] = peer
    if headers:
        c["resp_headers"] = {k: (re.sub(r'-\d+"$', '-*', v) if k == "ETag" else v) for k, v in SEEN.items()}
    cases.append(c)


CALLERS["fetch-nocsrf"] = ("auth", {"X-Requested-With": "fetch"})
ALL = ("anon", "key", "badkey", "session", "session-nocsrf", "stale", "permanent", "german", "fetch-nocsrf")
HT, DG = "/api/tools/htpasswd", "/api/tools/digestauth"
for caller in ALL:
    case(f"ht-{caller}", "POST", HT, {"username": "alice", "password": "hunter2"}, caller=caller)
    case(f"dg-{caller}", "POST", DG, {"username": "alice", "realm": "traefik", "password": "hunter2"}, caller=caller)
    case(f"ht-empty-{caller}", "POST", HT, {}, caller=caller)
    case(f"dg-empty-{caller}", "POST", DG, {}, caller=caller)
NAMES = ["alice", " bob ", "\tbob\n", "caf\u00e9", "\u4f60", "a b", "a@b.c", "a\"b\\c", "<x>", "", "   ", "\u00a0", "x" * 300, "\U0001f600", "a\u200bb", "a\x00b", "a\tb"]
for n in NAMES:
    case(f"ht-name-{n!r}", "POST", HT, {"username": n, "password": "p"})
    case(f"dg-name-{n!r}", "POST", DG, {"username": n, "realm": "r", "password": "p"})
    case(f"dg-realm-{n!r}", "POST", DG, {"username": "u", "realm": n, "password": "p"})
for n in range(0, 201):
    case(f"ht-len-{n}", "POST", HT, {"username": "u", "password": "".join(chr(33 + (i * 7 + n) % 94) for i in range(n))})
case("ht-len-1024", "POST", HT, {"username": "u", "password": "z" * 1024})
for i in range(len(SALTS)):
    case(f"ht-salt-{i}", "POST", HT, {"username": "u", "password": "salted"})
for p in (" p ", "p\n", "a:b", "\t", "p\x00q", "~!@#$%^&*()"):
    case(f"ht-pass-{p!r}", "POST", HT, {"username": "u", "password": p})
for p in (" p ", "a:b", "\u00e9\u4f60\U0001f600", "p\nq", "\u2028", "x" * 5000):
    case(f"dg-pass-{p[:9]!r}", "POST", DG, {"username": "u", "realm": "r", "password": p})
FALSY, TRUTHY = [None, 0, False, [], {}, 0.0], [5, True, [1], {"a": 1}, 1.5]
for v in FALSY:
    case(f"ht-pass-{v!r}", "POST", HT, {"username": "u", "password": v})
    case(f"dg-pass-{v!r}", "POST", DG, {"username": "u", "realm": "r", "password": v})
for v in TRUTHY:
    case(f"ht-pass-{v!r}", "POST", HT, {"username": "u", "password": v})
    case(f"dg-pass-{v!r}", "POST", DG, {"username": "u", "realm": "r", "password": v})
    case(f"ht-noname-pass-{v!r}", "POST", HT, {"password": v})
    case(f"dg-noname-pass-{v!r}", "POST", DG, {"username": "u", "password": v})
for v in FALSY + TRUTHY:
    case(f"ht-name-{v!r}", "POST", HT, {"username": v, "password": "p"})
    case(f"dg-name-{v!r}", "POST", DG, {"username": v, "realm": "r", "password": "p"})
    case(f"dg-realm-{v!r}", "POST", DG, {"username": "u", "realm": v, "password": "p"})
RAWS = {"broken": "{", "null": "null", "empty-list": "[]", "zero": "0", "empty-string": '""', "false": "false", "blank": "  ",
        "dup": '{"username": "a", "username": "b", "password": "p", "realm": "r"}', "trailing": '{"username": "a"} x'}
for n, raw in RAWS.items():
    for path in (HT, DG):
        case(f"raw-{n}", "POST", path, raw)
        case(f"raw-{n}-text", "POST", path, raw, "text/plain")
for n, raw in {"list": "[1]", "string": '"x"', "number": "5", "true": "true", "nan": '{"username": "u", "password": NaN}',
               "surrogate": '{"username": "\\ud800", "password": "p", "realm": "r"}'}.items():
    for path in (HT, DG):
        case(f"raw-{n}", "POST", path, raw)
case("ht-form", "POST", HT, "username=u&password=p", "application/x-www-form-urlencoded")
case("ht-json-suffix", "POST", HT, {"username": "u", "password": "p"}, "application/x+json; charset=utf-8")

IPS = ["127.0.0.1", "127.9.9.9", "10.1.2.3", "172.16.0.1", "172.32.0.1", "192.168.1.1", "100.64.0.1", "100.127.255.255", "100.128.0.0",
       "169.254.1.1", "8.8.8.8", "0.0.0.0", "255.255.255.255", "224.0.0.1", "240.0.0.1", "192.0.0.1", "192.0.0.8", "192.0.0.9",
       "192.0.0.10", "192.0.0.170", "192.0.2.1", "198.18.0.1", "198.20.0.1", "198.51.100.7", "203.0.113.5", "192.88.99.1",
       "::1", "::", "::2", "fe80::1", "fe80::1%eth0", "febf::1", "fec0::1", "fc00::1", "fdff::1", "2001:db8::1", "2001::1", "2001:1::1",
       "2001:1::2", "2001:1::3", "2001:3::1", "2001:4:112::1", "2001:20::1", "2001:30::1", "2001:40::1", "2001:200::1", "2002::1", "3fff::1",
       "3fff:1000::1", "64:ff9b::1", "64:ff9b:1::1", "100::1", "100:0:0:1::1", "2606:4700::1111", "ff02::1", "::ffff:127.0.0.1",
       "::ffff:10.0.0.1", "::ffff:8.8.8.8", "::ffff:100.64.0.1", "::ffff:169.254.0.1", "::FFFF:0808:0808", "2001:DB8::A"]
TEXTS = ["1.2.3.4:80", "[::1]", "[::1]:80", "unknown", "1.2.3", "01.2.3.4", "1.2.3.256", "::1%", "::1%a%b", "1.2.3.4%eth0", ":::", "1:2:3:4:5:6:7:8:9",
         "::1.2.3.4", "::ffff:1.2.3.04", "a\"b", "<b>", "12345::", "1::2::3", "%eth0", "0x7f.1", "::1/128", "fe80::1%25eth0"]
DIAG = "/api/diagnostics/client-ip"
n = [0]


def diag(headers=None, peer="127.0.0.1", env=None, caller="session"):
    n[0] += 1
    who, base = CALLERS[caller]
    key = f"{caller}-h{n[0]}"
    CALLERS[key] = (who, {**base, **(headers or {})})
    case(f"diag-{n[0]}", "GET", DIAG, caller=key, st=setting(env), peer=peer)


for caller in ("anon", "key", "badkey", "session", "stale", "permanent", "german"):
    diag(caller=caller)
for ip in IPS:
    diag(peer=ip)
    diag({"X-Forwarded-For": ip})
    diag({"X-Forwarded-For": f"9.9.9.9, {ip}"}, env={"TRUSTED_PROXIES": "*"}, peer=ip)
diag({"X-Forwarded-For": ", ".join(IPS)})
diag({"X-Forwarded-For": ",".join(TEXTS)})
diag({"X-Forwarded-For": "1.1.1.1," * 400 + "2.2.2.2"})
for t in TEXTS + ["", ",", " , ", "1.1.1.1,", ",1.1.1.1", "1.1.1.1,,1.1.1.1"]:
    diag({"X-Forwarded-For": t})
for h in ("X-Real-IP", "CF-Connecting-IP", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Client-IP", "Forwarded"):
    diag({h: "203.0.113.9"})
    diag({h: "ev\"il<x>"})
diag({"X-Real-IP": "a", "CF-Connecting-IP": "b", "X-Forwarded-Proto": "https", "X-Forwarded-Host": "tm.example.com", "X-Forwarded-For": "1.1.1.1, 10.0.0.1"})
diag({"X-Real-IP": "caf\u00e9"})
diag({"X-Forwarded-For": "1.1.1.1, caf\u00e9"})
diag(peer="not-an-ip")
TRUST = ["", "*", "10.0.0.0/8, ::1", "10.0.0.0/255.0.0.0", "bad", "2001:DB8::/32,10.1.2.3/16", "::ffff:10.0.0.0/104"]
for raw in TRUST:
    for hops in ("0", "1", "2", "x", "-1"):
        for peer in ("10.1.2.3", "203.0.113.1", "::1", "2001:db8::9"):
            diag({"X-Forwarded-For": "1.1.1.1, 2.2.2.2"}, peer=peer, env={"TRUSTED_PROXIES": raw, "PROXY_FIX_HOPS": hops})
diag(env={"TRUSTED_PROXIES": "fe80::1%eth0"})

API_HTML = "<!doctype html>\n<title>API \u00e9</title>\n"
SPEC = "openapi: 3.1.0\ninfo:\n  title: T\n  version: 0.0.1\n  description: |\n    version: keep\npaths:\n  /x:\n    version: 9\n"
real_root = tm.app.root_path
tm.app.root_path = str(CFG / "app")


def page(name, path, files, caller="session", method="GET", headers=True, extra=None):
    key = caller
    if extra:
        n[0] += 1
        key = f"{caller}-p{n[0]}"
        who, base = CALLERS[caller]
        CALLERS[key] = (who, {**base, **extra})
    tree = [{"path": "app/static/" + k, "file": v} for k, v in files.items()]
    case(name, method, path, caller=key, tree=tree, headers=headers)


for caller in ("anon", "key", "badkey", "session", "stale", "german"):
    page(f"docs-{caller}", "/api", {"api.html": API_HTML}, caller)
    page(f"spec-{caller}", "/openapi.yaml", {"openapi.yaml": SPEC}, caller)
for extra in ({"If-None-Match": "*"}, {"If-None-Match": '"x"'}, {"If-Match": '"x"'}, {"Range": "bytes=0-3"}, {"Range": "bytes=900-"},
              {"If-Modified-Since": "Wed, 17 Dec 2025 19:33:20 GMT"}, {"If-Modified-Since": "Wed, 17 Dec 2025 19:33:19 GMT"}):
    page(f"docs-{extra}", "/api", {"api.html": API_HTML}, "anon", extra=extra)
    page(f"docs-head-{extra}", "/api", {"api.html": API_HTML}, "anon", "HEAD", extra=extra)
    page(f"spec-{extra}", "/openapi.yaml", {"openapi.yaml": SPEC}, "anon", extra=extra)
page("docs-odd-range", "/api", {"api.html": API_HTML}, "anon", extra={"Range": "bytes=x"})
page("docs-head", "/api", {"api.html": API_HTML}, "anon", "HEAD")
page("spec-head", "/openapi.yaml", {"openapi.yaml": SPEC}, "anon", "HEAD")
page("docs-missing", "/api", {}, "anon")
page("spec-missing", "/openapi.yaml", {}, "anon")
for name, text in {"none": "a: 1\n", "empty": "", "crlf": SPEC.replace("\n", "\r\n"), "cr": SPEC.replace("\n", "\r"), "first": "version: 1\n",
                   "last": "a: 1\nversion:", "next-line": "a: 1\n\n\n  version:\n    5\n", "quoted": "version: '1' # c\\1\n",
                   "tail": "version: 1", "unicode": "x: \u00e9\nversion: \u4f60\n"}.items():
    page(f"spec-{name}", "/openapi.yaml", {"openapi.yaml": text}, "anon")
tm.app.root_path = real_root

vectors = []


def openssl(password, salt):
    out = subprocess.run(["openssl", "passwd", "-apr1", "-salt", salt, "-stdin"], input=password + b"\n", capture_output=True, check=True)
    return out.stdout.decode().strip()


for size in range(1, 201):
    data = bytes(rnd.randrange(1, 256) for _ in range(size)).replace(b"\n", b"x").replace(b"\r", b"y")
    salt = SALTS[size % len(SALTS)]
    got = tm._apr1_hash(data.decode("latin-1"), salt)
    if openssl(data, salt) != got:
        sys.exit(f"openssl and v1 differ for {data!r} {salt}")
    vectors.append([data.hex(), salt, got])
for text in ("\u00e9", "p\u00e4ssw\u00f6rd", "\u4f60\u597d", "\U0001f600", "\u00ff" * 30):
    data = text.encode()
    vectors.append([data.hex(), "abcdefgh", openssl(data, "abcdefgh")])

meta = {"new_password": "", "env": {}, "now": NOW, "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY, "settings": SETTINGS,
        "inactivity_minutes": 30, "trusted_proxies": "127.0.0.1"}
if problems := harness.mark(cases, HERE, "views", draft=True):
    sys.exit("\n".join(problems[:20]))
blob = json.dumps({"meta": meta, "cases": cases, "apr1": vectors}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "views.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, {len(vectors)} hashes, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases and {len(vectors)} hashes to {target.name}")
