import json
import os
import sys

sys.dont_write_bytecode = True
os.environ["TM_VIEWS_PREFIX"] = "tm-agentproxy-"
os.environ["TM_VIEWS_SECRET_KEY"] = "agentproxy-corpus-secret-key-0123456789"
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import common  # noqa: E402
from common import AG, CSRF, PW, case, finish, ok, record, seal, store  # noqa: E402

common.harness.tm.threading.Thread = common._Now
P = "/api/agents/proxy/a1/"
MET = ("GET", "POST", "PUT", "DELETE", "PATCH")
CONF = {"confirm_password": PW}


def px(name, method, path, body=None, spec=None, url=None, **kw):
    target = url or AG + "/api/" + path
    return case(name, method, P + path, body, script={f"{method} {target}": spec or ok({"ok": True})}, **kw)


for who in ("anon", "badkey", "key", "session", "session-nocsrf", "oidc", "de", "stale"):
    for m in MET:
        px(f"caller-{m}", m, "traefik/routers", {"a": 1} if m != "GET" else None, caller=who)
    px("caller-keys-get", "GET", "keys", caller=who)
    px("caller-keys-post", "POST", "keys", {"name": "x", **CONF}, caller=who)
    px("caller-keys-delete", "DELETE", "keys/abc", caller=who)
for s in ("authoff", "otp", "oidc"):
    px(f"set-{s}-get", "GET", "traefik/routers", s=s)
    px(f"set-{s}-key", "POST", "keys", {"name": "x"}, s=s)
    px(f"set-{s}-key-conf", "POST", "keys", {"name": "x", **CONF}, s=s)

BODIES = {
    "object": ('{"b": 1, "a": [1.0, 2, null, true], "n": 1e3, "caf\u00e9": "\u00e9\u0001\u007f"}', None), "empty-object": ("{}", None), "list": ("[1, 2]", None), "list-empty": ("[]", None),
    "null": ("null", None), "text": ('"x"', None), "zero": ("0", None), "false": ("false", None), "broken": ("{x", None), "empty": ("", None), "spaces": ("  ", None),
    "confirm": (json.dumps({"a": 1, "confirm_password": "s3", "confirm_otp": "1", "confirm_code": "2"}), None), "big-int": ('{"n": 123456789012345678901234567890}', None),
    "dup": ('{"a": 1, "a": 2}', None), "charset": ('{"a": 1}', "application/json; charset=utf-8"), "problem": ('{"a": 1}', "application/problem+json"), "vnd": ('{"a": 1}', "application/vnd.api+json"),
    "json-text": ('{"a": 1}', "text/json"), "plain": ("plain body", "text/plain"), "octets": ("raw", "application/octet-stream"), "form": ("a=1&b=2", "application/x-www-form-urlencoded"),
    "yaml": ("http: {}\n", "application/yaml"),
}
for bname, (raw, ctype) in BODIES.items():
    for m in ("POST", "PUT", "PATCH", "DELETE", "GET"):
        px(f"body-{bname}-{m}", m, "probe", raw, ctype=ctype)

ANSWERS = {
    "ok": ok({"ok": True}), "odd-spacing": ok('{"b": 1,  "a": [1, null]}\n'), "charset": ok("{}", ctype="application/json; charset=utf-8"), "upper": ok("{}", ctype="APPLICATION/JSON"),
    "html": ok("<h1>x</h1>", ctype="text/html"), "html-json": ok('{"a": 1}', ctype="text/html"), "plain-json": ok('{"a": 1}', ctype="text/plain"), "svg": ok("<svg/>", ctype="image/svg+xml"),
    "no-type": ok("x", ctype=None), "no-type-json": ok("[1]", ctype=None), "two-types": ok("x", ctype="application/json, text/html"), "json-text": ok("not found\n", 404), "empty": ok(""), "empty-html": ok("", ctype="text/html"),
    "s204": ok("", 204, None), "s201": ok({"id": 1}, 201), "s400": ok({"error": "bad"}, 400), "s401": ok({"error": "unauthorized", "code": "unauthorized"}, 401), "s404-html": ok("<p>", 404, "text/html"),
    "s413": ok({"error": "x", "code": "body_too_large", "params": {"limit": 10}}, 413), "s500": ok({"error": "e"}, 500), "s502-html": ok("<p>", 502, "text/html"), "s503-empty": ok("", 503, None),
    "s301": ok("", 301, None, Location="https://x"), "s302-json": ok({"ok": True}, 302), "s304": ok("", 304, None),
    "code-unknown": ok({"error": "x", "code": "nope"}, 400), "code-params": ok({"error": "x", "code": "proxy_error", "params": {"detail": "caf\u00e9"}, "z": 1, "a": 2}, 502),
    "code-missing-param": ok({"error": "x", "code": "proxy_error"}, 502), "code-list": ok([{"code": "x"}]), "code-not-first": ok('{"a":1,"code":"not_found","error":"not found"}', 404),
    "code-broken": ok('{"code": ', 200), "reason": ok({"reason": "r", "reason_code": "acme_read_only"}), "code-number": ok({"error": 5, "code": "not_found"}),
    "headers": ok({}, **{"X-CS-Stale": "lapi down", "X-CS-Alert-Limit": "50", "X-CS-Alert-Capped": "1", "X-Accel-Redirect": "/x", "Set-Cookie": "a=1", "X-Other": "1", "Content-Security-Policy": "x", "Refresh": "0"}),
    "unicode": ok({"a": "caf\u00e9"}), **{k: {"raise": k} for k in common.RAISE},
}
for aname, spec in ANSWERS.items():
    for m in MET:
        px(f"answer-{aname}-{m}", m, "probe", {} if m in ("POST", "PUT") else None, spec)
        px(f"answer-{aname}-{m}", m, "probe", {} if m in ("POST", "PUT") else None, spec, caller="de")

case("unknown", "GET", "/api/agents/proxy/zz/probe")
case("unknown-post", "POST", "/api/agents/proxy/zz/configs", {})
case("no-path", "GET", "/api/agents/proxy/a1/")
case("no-slash", "GET", "/api/agents/proxy/a1")
for m in ("GET", "POST"):
    for q in ("a=1", "a=1&b=two%20x", "a[]=1", "q=%22x%22", "x=%2Fy"):
        case(f"query-{q}-{m}", m, P + "probe?" + q, {} if m == "POST" else None, script={f"{m} {AG}/api/probe?{q}": ok({"q": True}), f"{m} {AG}/api/probe?a%5B%5D=1": ok({"q": 1})})
PATHS = {
    "dots": "a/%2e%2e/keys", "enc-dots": "%252e%252e/keys", "enc-slash": "a%252Fkeys", "back": "a%5C..%5Ckeys", "semi": "keys%3Bx", "upper": "KEYS", "space": "keys%20", "nul": "ke%00ys", "query": "keys%3Fx",
    "hash": "probe%23x", "unicode": "routes/caf%C3%A9/raw", "spaces": "routes/dynamic.yml%3A%3Amy%20route/raw", "percent": "routes/100%25/raw", "enc-percent": "routes/a%2520b/raw", "restart-case": "static/RESTART",
    "restart-enc": "static%252Frestart", "cert": "traefik/certs/delete", "restore-acme": "restore/acme.json.20250101_120000.bak", "restore-yml": "restore/dynamic.yml.20250101_120000.bak",
    "tilde": "probe/~a", "chars": "probe/!$&'()*+,;=:@", "newline": "probe/a%0Ab",
    "slashes": "probe//x", "absolute": "http://10.0.0.1/x", "lead": "/probe", "lead-two": "//10.0.0.1/x", "keys-lead": "/keys", "keys-slashes": "/keys//x", "restart-lead": "/static/restart",
    "restart-slashes": "static//restart", "only": "/", "end": "probe/",
}
for pname, path in PATHS.items():
    for m in ("GET", "POST", "DELETE"):
        for who in ("session", "key"):
            case(f"path-{pname}-{m}", m, P + path, {} if m == "POST" else None, caller=who, script={})
for aname, d in {"none": {}, "wrong": {"confirm_password": "no"}, "right": CONF, "number": {"confirm_password": 5}}.items():
    for m in ("POST", "PUT", "PATCH", "DELETE"):
        px(f"keys-{aname}-{m}", m, "keys", {"name": "x", **d})
for path in ("configs", "routes/x/raw", "middlewares", "restore/a.yml", "backup/create", "backup/git/push", "backup/git", "traefik/routers", "crowdsec/decisions", "static/restart", "static/x", "Configs"):
    for m in MET:
        for st in (200, 400):
            px(f"push-{path}-{m}-{st}", m, path, {} if m != "GET" else None, ok({"ok": st == 200}, st))

CLASH = "entryPoints:\n  websecure:\n    address: ':443'\n    http3: {}\n  dns:\n    address: ':443/udp'\n"
STATICS = {
    "clash": CLASH, "two": CLASH + "  alt:\n    address: 10.0.0.1:443/udp\n", "fine": "entryPoints:\n  web:\n    address: ':80'\n", "empty": "", "null": "null", "list": "- a\n", "text": "hello", "broken": "a: [", "tab": "a:\n\tb: 1\n",
    "twice": "log: {}\nlog: {}\n", "anchor": "x: &e\n  address: ':443'\n  http3: {}\nentryPoints:\n  a: *e\n  u:\n    address: ':443/udp'\n", "tag": "a: !x 1\n", "other-case": CLASH.replace("entryPoints", "entrypoints"), "merge": "a: &a {b: 1}\nc:\n  <<: *a\n", "documents": "a: 1\n---\nb: 2\n",
    "templates": "log: {{ x }}\n", "comment": "# only\n", "unicode": CLASH.replace("dns", "d\u00e9"), "bom": "\ufeff" + CLASH, "hosts": "entryPoints:\n  a:\n    address: 10.0.0.1:443\n    http3: {}\n  b:\n    address: 10.0.0.2:443/udp\n",
}
for sname, text in STATICS.items():
    for who in ("session", "de"):
        px(f"static-{sname}", "POST", "static", {"content": text}, caller=who)
for bname, body in {"none": {}, "number": {"content": 5}, "null": {"content": None}, "list": [CLASH], "more": {"content": CLASH, "x": 1, "confirm_password": "s"}}.items():
    px(f"static-body-{bname}", "POST", "static", body)
for aname, spec in {"refused": ok({"error": "bad"}, 400), "not-ok": ok({"ok": False}), "text": ok("x", ctype="text/plain"), "list": ok([1]), "own": ok({"ok": True, "warnings": ["from the agent"], "z": 1}), "redirect": ok("", 302), "down": {"raise": "refused"}}.items():
    px(f"static-answer-{aname}", "POST", "static", {"content": CLASH}, spec)
for m in ("GET", "PUT", "DELETE"):
    px(f"static-method-{m}", m, "static", {"content": CLASH} if m != "GET" else None)
for who in ("anon", "key", "session-nocsrf"):
    px("static-caller", "POST", "static", {"content": CLASH}, caller=who)

for rname, path in {"restart": "static/restart", "certs": "traefik/certs/delete", "restore": "restore/acme.json.bak", "other": "probe"}.items():
    for aname, spec in {"ok": ok({"ok": True}), "restarted": ok({"ok": True, "restarted": True}), "failed": ok({"error": "x"}, 500), "refused": {"raise": "refused"}, "s301": ok("", 301), "text": ok("x", ctype="text/plain"),
                        "restarted-text": ok({"restarted": "yes"}), "restarted-500": ok({"restarted": True}, 500)}.items():
        first = px(f"limit-{rname}-{aname}-1", "POST", path, {}, spec)
        rates = first["files"].get(".rate_limits.json")
        for n in (2, 3, 4):
            c = px(f"limit-{rname}-{aname}-{n}", "POST", path, {}, spec, rates=rates or "{}")
            rates = c["files"].get(".rate_limits.json") or rates
        px(f"limit-{rname}-{aname}-de", "POST", path, {}, spec, rates=rates or "{}", caller="de")
        px(f"limit-{rname}-{aname}-get", "GET", path, None, spec, rates=rates or "{}")

LOST = store(record(1, api_key="gAAAAABpRJ4gAQEBAQEBAQEBAQEBAQEBAZ1mAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=="))
px("lost-key", "GET", "probe", tree=LOST)
px("padded-key", "GET", "probe", tree=store(record(1, api_key=seal(" k "))))
px("base-path", "GET", "probe", tree=store(record(1, url="https://h.test/tma/")), url="https://h.test/tma/api/probe")
case("bad-store", "GET", P + "probe", tree=[{"path": "agents.yml", "file": "x\n"}])
case("form-token", "POST", P + "probe", f"csrf_token={CSRF}&a=1", ctype="application/x-www-form-urlencoded", caller="session-nocsrf", script={f"POST {AG}/api/probe": ok({"ok": True})})


def v2_reads_the_agent_files_before_a_write(c):
    return c["method"] == "POST" and any(r["method"] == "POST" and r["url"].lower() == AG + "/api/configs" for r in c.get("sent") or [])


for c in common.cases:
    if v2_reads_the_agent_files_before_a_write(c):
        c["sent_posts"] = True
finish("proxy.json.gz")
