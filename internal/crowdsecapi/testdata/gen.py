import gzip
import hashlib
import io
import json
import os
import shutil
import sys
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-crowdsec-"
os.environ["TM_VIEWS_SECRET_KEY"] = "crowdsec-corpus-secret-key-0123456789ab"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import BASE, CFG, J, NOW, OTP_KEY, OUTBOUND, ROOT, SETTINGS, TMP, jb, run  # noqa: E402

import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

from core import crowdsec as cs  # noqa: E402

cs.datetime = harness._Frozen
CACHES = {"crowdsec-decisions.json": None, "crowdsec-alerts.json": None}
_orig_reset = harness.reset


def _reset(spec, rates=None):
    _orig_reset(spec, rates)
    cs._cs_jwt_cache.update(token="", expiry=None, login=None)
    cs._cs_stream_cache.update({"fp": "", "items": {}, "expires": {}, "synced": None, "full_synced": None, "ready": False,
                                "streamable": True})
    for name, text in CACHES.items():
        if text is not None:
            (CFG / name).write_text(text)


harness.reset = _reset
HEADERS = {}


@harness.tm.app.after_request
def _headers(resp):
    HEADERS.clear()
    HEADERS.update({k: v for k, v in resp.headers.items() if k.startswith("X-CS-")})
    return resp


SENT_HEADERS = ("Content-Type", "Authorization", "X-Api-Key")
TEXTS = {"refused": "connection refused", "timeout": "connection timed out", "reset": "connection reset",
         "read_timeout": "timed out waiting for a response", "dns": "DNS name cs.test does not resolve"}


def _fake_send(self, request, **kw):
    body = request.body
    if isinstance(body, bytes):
        body = body.decode()
    timeout = kw.get("timeout")
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": kw.get("verify", True) is not False, "timeout": timeout[1]})
    script = OUTBOUND["script"]
    spec = script.get(f"{request.method} {request.url}", script.get(request.url))
    if spec and spec.get("raise"):
        raise requests.exceptions.ConnectionError(TEXTS[spec["raise"]])
    r = requests.Response()
    r.url, r.request = request.url, request
    if spec is None:
        r.status_code, r.reason, r._content, r.headers = 404, "Not Found", b"", CaseInsensitiveDict()
    else:
        r.status_code, r.reason = spec["status"], spec.get("reason", "OK")
        r.headers = CaseInsensitiveDict(spec.get("headers", {}))
        r._content = spec.get("body", "").encode()
    r.encoding = requests.utils.get_encoding_from_headers(r.headers)
    return r


requests.sessions.Session.send = _fake_send
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY"):
    os.environ.pop(k, None)

U = "http://cs.test:8080"
KEY = f"crowdsec_lapi_url: {U}\ncrowdsec_api_key: bouncer\n"
MACHINE = "crowdsec_machine_id: tm\ncrowdsec_machine_password: pw\n"
CERT = "crowdsec_client_cert: /c.pem\ncrowdsec_client_key: /k.pem\n"
SETTINGS.clear()
SETTINGS.update({
    "key": {"yaml": BASE + KEY, "env": {}},
    "both": {"yaml": BASE + KEY + MACHINE, "env": {}},
    "machine": {"yaml": BASE + f"crowdsec_lapi_url: {U}\n" + MACHINE, "env": {}},
    "cert": {"yaml": BASE + "crowdsec_lapi_url: https://cs.test:8080\n" + CERT + "crowdsec_ca_cert: /ca.pem\n", "env": {}},
    "half-cert": {"yaml": BASE + f"crowdsec_lapi_url: {U}\ncrowdsec_client_cert: /c.pem\n", "env": {}},
    "url": {"yaml": BASE + f"crowdsec_lapi_url: {U}\n", "env": {}},
    "unset": {"yaml": BASE + "crowdsec_api_key: bouncer\n" + MACHINE, "env": {}},
    "env": {"yaml": BASE, "env": {"CROWDSEC_LAPI_URL": f" {U}/ ", "CROWDSEC_API_KEY": " envkey ", "CROWDSEC_READ_TIMEOUT": "7",
                                  "CROWDSEC_ALERT_LIMIT": "2"}},
    "env-machine": {"yaml": BASE + f"crowdsec_lapi_url: {U}//\n", "env": {"CROWDSEC_MACHINE_ID": " tm ", "CROWDSEC_MACHINE_PASSWORD": " p\u00fcw "}},
    "slash": {"yaml": BASE + KEY.replace(U, U + "/lapi/") + MACHINE, "env": {}},
    "limit-2": {"yaml": BASE + KEY + "crowdsec_alert_limit: '2'\ncrowdsec_read_timeout: '3'\n", "env": {}},
    "limit-0": {"yaml": BASE + KEY + "crowdsec_alert_limit: 0\ncrowdsec_read_timeout: 900\n", "env": {}},
    "limit-bad": {"yaml": BASE + KEY + "crowdsec_alert_limit: x\ncrowdsec_read_timeout: soon\n",
                  "env": {"CROWDSEC_ALERT_LIMIT": "999999", "CROWDSEC_READ_TIMEOUT": "0"}},
    "nofresh": {"yaml": BASE + KEY, "env": {"CROWDSEC_STREAM_FRESH_SECONDS": "0"}},
    "authoff": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false") + KEY, "env": {}},
    "unreadable": {"yaml": BASE + KEY + "x: [\n", "env": {}},
    "defaults": {"yaml": BASE + KEY + "route_check_interval: .inf\n", "env": {"AUTH_ENABLED": "false", "CROWDSEC_LAPI_URL": U,
                                                                              "CROWDSEC_API_KEY": "k"}},
    "encrypted": {"yaml": BASE + f"crowdsec_lapi_url: {U}\ncrowdsec_api_key: gAAAAABnotarealtoken==\n", "env": {}},
})
ADDRESS = {"key": (U, "bouncer", "", ""), "both": (U, "bouncer", "", ""), "limit-2": (U, "bouncer", "", ""),
           "nofresh": (U, "bouncer", "", ""), "machine": (U, "", "", ""),
           "cert": ("https://cs.test:8080", "", "/c.pem", "/ca.pem")}
CTJ = {"Content-Type": "application/json"}


def fp(setting):
    return hashlib.sha256("|".join(ADDRESS[setting]).encode()).hexdigest()[:16]


def ok(obj, raw=False, status=200, headers=None, reason="OK"):
    return {"status": status, "reason": reason, "headers": CTJ if headers is None else headers, "body": obj if raw else json.dumps(obj)}


def dec(i, value, **over):
    d = {"id": i, "value": value, "origin": "crowdsec", "type": "ban", "scenario": "crowdsecurity/ssh-bf", "scope": "Ip",
         "duration": "3h59m30.5s"}
    d.update(over)
    return {k: v for k, v in d.items() if v is not ...}


def alert(i, ip, **over):
    a = {"id": i, "uuid": f"u{i}", "scenario": "crowdsecurity/http-probing", "events_count": 5, "events": [{"meta": []}],
         "message": f"alert {i}", "source": {"ip": ip, "value": ip, "scope": "Ip", "cn": "DE", "as_name": "Net \u00fc"},
         "created_at": "2025-12-18T10:00:00Z", "start_at": "2025-12-18T10:00:00Z", "decisions": [], "labels": None}
    a.update(over)
    return {k: v for k, v in a.items() if v is not ...}


MIX = [dec(5, "203.0.113.5"), dec(3, "203.0.113.3", origin="CAPI", type="Captcha"), dec(9, "198.51.100.0/24", scope="Range", origin="cscli"),
       dec(7, "203.0.113.7", origin="lists", scenario="firehol"), dec(8, "2001:db8::8", origin="manual", scenario="by hand \u2603"),
       dec(2, "DE", scope="Country", origin=" cscli-import "), dec(1, "203.0.113.1", duration="-5s"),
       dec(11, "203.0.113.11", until="2025-12-18T00:00:00Z"), dec(12, "203.0.113.12", until="2026-01-01T00:00:00.123456789+01:00"),
       dec(13, "203.0.113.13", until="soon", duration="bad"), dec(14, "203.0.113.14", duration=...), dec(15, None, origin=None, type=None, scenario=None, scope=None),
       dec(16, "203.0.113.16", ratio=0.5, big=10 ** 20, small=1e-7, flag=True, nested={"b": [1, {"z": None, "a": "\U0001f600<&>'"}], "a": 1.0}),
       dec(10 ** 20, "203.0.113.20"), "text", 5, None, {"value": "noid"}, dec(2.5, "203.0.113.25")]
MANY = [dec(i, f"10.0.{i // 256}.{i % 256}", origin=("cscli" if i % 2 else "lists")) for i in range(1, 1204)]
ALERTS = [alert(1, "203.0.113.5"), alert(3, "192.0.2.3", source={"value": "198.51.100.0/24", "scope": "Range"}), alert(2, "192.0.2.2"),
          alert(4, "x", source=None), alert(5, "x", source=...), {"id": 6}, {"noid": 1}, "text", alert(7, "203.0.113.7", scenario="\u00e9")]
FULL, DELTA = "/v1/decisions/stream?startup=true", "/v1/decisions/stream"
AFULL = "/v1/alerts?limit={limit}&with_decisions=false"
LOGIN = "POST {u}/v1/watchers/login"
TOKEN = ok({"code": 200, "expire": "2025-12-19T01:00:00Z", "token": "jwt.one"})


def script(u=U, full=None, delta=None, alerts=None, limit=500, login=TOKEN, since=None, extra=None):
    out = {f"POST {u}/v1/watchers/login": login}
    if full is not None:
        out[f"GET {u}{FULL}"] = full
    if delta is not None:
        out[f"GET {u}{DELTA}"] = delta
    if alerts is not None:
        out[f"GET {u}/v1/alerts?limit={limit}&with_decisions=false"] = alerts
        for s in since or ():
            out[f"GET {u}/v1/alerts?since={s}s&limit={limit}&with_decisions=false"] = alerts
    for k, v in (extra or {}).items():
        out[k.replace("<U>", u)] = v
    return out


def new(rows, deleted=None):
    return ok({"new": rows, "deleted": deleted})


D, S, A, Y = "/api/crowdsec/decisions", "/api/crowdsec/decisions/search", "/api/crowdsec/alerts", "/api/crowdsec/summary"
CASES = []


def add(name, method, path, out, settings=("key",), callers=("session",), body=None, ctype=None, decisions=None, alerts=None):
    CASES.append({"name": name, "method": method, "path": path, "script": out, "settings": settings, "callers": callers, "body": body,
                  "ctype": ctype, "decisions": decisions, "alerts": alerts})


GETS = (D, S, A, Y)
GOOD = script(full=new(MIX), delta=new([]), alerts=ok(ALERTS))
for p in GETS:
    add("callers", "GET", p, GOOD, settings=("key", "authoff"), callers=("anon", "badkey", "session", "key", "session-nocsrf", "german"))
    add("head", "HEAD", p, GOOD)
    add("config", "GET", p, GOOD, settings=("both", "machine", "half-cert", "url", "unset", "nofresh", "encrypted"), callers=("session", "german"))
    add("broken-settings", "GET", p, GOOD, settings=("unreadable", "defaults"), callers=("session", "anon"))
    add("cert", "GET", p, script(u="https://cs.test:8080", full=new(MIX), alerts=ok(ALERTS)), settings=("cert",))
    add("slash", "GET", p, script(u=U + "/lapi", full=new(MIX), alerts=ok(ALERTS)), settings=("slash",))
    add("env", "GET", p, script(full=new(MIX), alerts=ok(ALERTS), limit=2), settings=("env", "limit-2"))
    add("env-machine", "GET", p, script(full=new(MIX), alerts=ok(ALERTS)), settings=("env-machine",))
    add("limit-0", "GET", p, script(full=new(MIX), alerts=ok(ALERTS), limit=0), settings=("limit-0",))
    add("limit-bad", "GET", p, script(full=new(MIX), alerts=ok(ALERTS), limit=100000), settings=("limit-bad",))
    for v in ("1", "true", "yes", "0", "TRUE", ""):
        add(f"full-{v}", "GET", f"{p}?full={v}", GOOD)
    add("semicolon", "GET", f"{p}?a=1;full=1", GOOD)
    add("bad-utf8", "GET", f"{p}?q=%ff", GOOD)

BAD = {
    "e401": ok({"message": "access forbidden"}, status=401, reason="Unauthorized"),
    "e403": ok({"error": "no \u00fc"}, status=403, reason="Forbidden"),
    "e404": ok("404 page not found", raw=True, status=404, reason="Not Found", headers={"Content-Type": "text/plain"}),
    "e405": ok("", raw=True, status=405, reason="Method Not Allowed"),
    "e500": ok({"message": {"a": [1]}}, status=500, reason="Internal Server Error"),
    "e502": ok("<html>bad gateway</html>", raw=True, status=502, reason="Bad Gateway", headers={"Content-Type": "text/html"}),
    "e503-list": ok([1], status=503, reason="Service Unavailable"),
    "redirect": ok("", raw=True, status=302, reason="Found", headers={"Location": "http://evil.test/"}),
    "refused": {"raise": "refused"}, "timeout": {"raise": "timeout"}, "reset": {"raise": "reset"}, "dns": {"raise": "dns"},
    "read-timeout": {"raise": "read_timeout"},
    "empty": ok("", raw=True), "null": ok(None), "list": ok([]), "string": ok("x"), "html": ok("<html>", raw=True),
    "dict": ok({}), "odd-lists": ok({"new": {"a": 1}, "deleted": 5}), "nothing": ok({"new": None, "deleted": None}),
}
for n, answer in BAD.items():
    out = script(full=answer, delta=answer, alerts=answer, since=(70, 1060))
    for p in GETS:
        add(f"bad-{n}", "GET", p, out, settings=("key", "machine"))
    if n == "string":
        continue
    add(f"bad-login-{n}", "GET", A, script(alerts=ok(ALERTS), login=answer), settings=("machine",))
    add(f"bad-login-{n}", "GET", Y, script(full=new(MIX), alerts=ok(ALERTS), login=answer), settings=("both",))
    if n.startswith("e4") or n in ("refused", "e500"):
        add(f"alerts-only-{n}", "GET", Y, script(full=new(MIX), alerts=answer), settings=("key", "both"), callers=("session", "german") if n[0] == "e" else ("session",))
        add(f"decisions-only-{n}", "GET", Y, script(full=answer, alerts=ok(ALERTS)), callers=("session", "german") if n[0] == "e" else ("session",))
for n, text in (("nan", '{"new": [{"id": 1, "x": NaN}], "deleted": []}'), ("lone", '{"new": [{"id": 1, "x": "\\ud800"}]}'),
                ("cut", '{"new": [{"id": 1'), ("deep", '{"new": [' + "[" * 300 + "]" * 300 + "]}")):
    add(f"odd-{n}", "GET", D, script(full=ok(text, raw=True)))
    add(f"odd-{n}", "GET", Y, script(full=ok(text, raw=True), alerts=ok([])))
    add(f"odd-alerts-{n}", "GET", A, script(alerts=ok(text, raw=True)))

PAGE = [dec(i, f"10.1.{i // 256}.{i % 256}", origin="cscli") for i in range(1, 1001)]
WALK = {"<U>/v1/decisions?limit=1000&id_gt=0": ok(PAGE), "<U>/v1/decisions?limit=1000&id_gt=1000": ok([dec(1500, "10.2.0.1", until="2025-12-01T00:00:00Z"), dec(1400, "10.2.0.2")])}
for p in (D, S + "?per=3", Y):
    for n in ("e404", "e405"):
        add(f"walk-{n}", "GET", p, script(full=BAD[n], alerts=ok(ALERTS), extra=WALK))
    add("walk-short", "GET", p, script(full=BAD["e404"], alerts=ok(ALERTS), extra={"<U>/v1/decisions?limit=1000&id_gt=0": ok(MIX[:12])}))
    add("walk-breaks", "GET", p, script(full=BAD["e404"], alerts=ok(ALERTS), extra=dict(WALK, **{"<U>/v1/decisions?limit=1000&id_gt=1000": BAD["e500"]})))
    for n in ("e500", "null", "dict", "html", "refused"):
        add(f"walk-first-{n}", "GET", p, script(full=BAD["e404"], alerts=ok(ALERTS), extra={"<U>/v1/decisions?limit=1000&id_gt=0": BAD[n]}))

Q = ["q=SSH", "q=%20Hand%20", "q=203.0.113.5&origin=own", "q=nothing", "origin=subscribed", "origin=own", "origin=byhand", "origin=CAPI",
     "origin=%20lists%20", "origin=Own", "origin=x", "type=captcha", "type=%20BAN", "type=none", "ip=203.0.113.5", "ip=203.0.113", "ip=DE",
     "scenario=firehol", "scenario=Firehol", "scenario=crowdsecurity/ssh-bf&origin=own&type=ban&q=203", "per=1&page=2", "per=3&page=99",
     "per=abc&page=-4", "per=5000", "per=0", "per=-1", "per=1_0", "per=+2", "per=%202%20", "per=%D9%A3&page=%D9%A2", "per=2.5&page=2.5",
     "page=1&page=2", "per=", "page=", "page=99999999999999999999999999", "per=99999999999999999999999999", "q=%E2%98%83", "q=&origin=&type=",
     "version=x"]
for q in Q:
    add(f"search-{q}", "GET", f"{S}?{q}", GOOD)
for q in ("", "per=200&page=6", "per=200&page=7", "per=200&page=8", "origin=own&per=200&page=4", "q=10.0.4.&per=7&page=2", "type=x"):
    add(f"many-{q}", "GET", f"{S}?{q}", script(full=new(MANY)))
add("many", "GET", Y, script(full=new(MANY), alerts=ok([alert(i, f"10.0.0.{i % 250}") for i in range(1, 640)])))
add("many-version", "GET", Y + "?version=nope", script(full=new([dec(1, "a")]), alerts=ok([alert(4, "a")])))


WIDE = [dec(41, "198.51.100.0/24", origin="manual"), dec(42, "198.51.100.0/24", scope="Range", origin="cscli"), dec(43, "2001:db8::/32", origin="manual"),
        dec(44, "198.51.100.7/32", origin="manual"), dec(45, "198.51.100.7", origin="manual"), dec(46, "DE", scope="Country"), dec(47, "not/24"),
        dec(48, "198.51.100.0/24", scope="ip"), dec(49, "010.0.0.0/8"), dec(50, "fe80::%eth0/64"), dec(51, "10.0.0.0/255.0.0.0"), dec(52, "10.0.0.9/08"),
        dec(53, "0.0.0.0/0"), dec(54, "10.0.0.9/33"), dec(55, "10.0.0.\u0669/8"), dec(56, 5), dec(57, "10.0.0.9/8")]
HELD = [alert(61, "198.51.100.0/24", decisions=[dec(41, "198.51.100.0/24"), "x"]), alert(62, "198.51.100.7"), alert(63, "2001:db8::/32", decisions=5)]
for p in (D, Y, A, f"{S}?q=range", f"{S}?q=ip", f"{S}?ip=198.51.100.0/24", f"{S}?origin=byhand&per=2&page=2"):
    add("ranges", "GET", p, script(full=new(WIDE), alerts=ok(HELD)), callers=("session", "german"))
    add("ranges-walk", "GET", p, script(full=BAD["e404"], alerts=ok(HELD), extra={"<U>/v1/decisions?limit=1000&id_gt=0": ok(WIDE)}))


def doc(setting, items, age=0, full_age=None, owner=1, **over):
    d = {"fp": fp(setting), "synced": NOW - age, "owner": owner, "items": items}
    if full_age is not None:
        d["full_synced"] = NOW - full_age
    d.update(over)
    return json.dumps(d, separators=(",", ":"))


def keyed(rows):
    return {str(r["id"]): r for r in rows}


OLD = keyed([dec(21, "192.0.2.21"), dec(22, "192.0.2.22", origin="cscli"), dec(23, "192.0.2.23", type="captcha"), dec(24, "192.0.2.21", type="captcha")])
EXP = {"21": NOW + 100, "22": NOW + 1, "23": NOW, "24": NOW - 5}
DELTAS = {
    "none": new([]), "add": new([dec(30, "192.0.2.30"), dec(21, "192.0.2.21", scenario="again", duration="1m")]),
    "drop": new([], [dec(21, "x"), dec(99, "y")]), "drop-value": new([], [{"value": "192.0.2.21", "type": "ban"}, {"value": "", "type": "ban"}, {"value": 5}, "x"]),
    "drop-value-type": new([], [{"value": "192.0.2.21"}, {"value": "192.0.2.23", "type": "captcha"}]),
    "swap": new([dec(31, "192.0.2.21")], [{"value": "192.0.2.21", "type": "ban"}]),
    "bad": BAD["e500"], "gone": BAD["e404"], "refused": BAD["refused"], "text": BAD["string"], "html": BAD["html"],
}
for age, full_age in ((0, 10), (4, 10), (5, 10), (10, 100), (299, 400), (300, 400), (899, 1000), (900, 1000), (1000, 3600), (1000, 3601), (1000, None),
                      (7300, 100), (90000, 100), (200000, 100)):
    for n, delta in DELTAS.items():
        if age not in (10, 1000) and n not in ("none", "add", "bad", "refused"):
            continue
        out = script(full=(delta if n in ("bad", "gone", "refused", "text", "html") else new([dec(40, "192.0.2.40")])), delta=delta, alerts=ok([]))
        for p in (D, S, Y):
            add(f"cache-{age}-{full_age}-{n}", "GET", p, out, decisions=lambda s, a=age, f=full_age: doc(s, OLD, a, f, expires=EXP),
                callers=("session",) if n == "refused" or p == S else ("session", "german"))
for n, make in {
    "own-pid": lambda s: doc(s, OLD, 1, 10, owner=os.getpid(), expires=EXP), "owner-0": lambda s: doc(s, OLD, 1, 10, owner=0),
    "no-owner": lambda s: doc(s, OLD, 1, 10).replace('"owner":1,', ""), "other-fp": lambda s: doc(s, OLD, 1, 10, fp="0" * 16),
    "broken": lambda s: doc(s, OLD, 1, 10)[:-4], "empty": lambda s: "", "list": lambda s: "[1]", "items-list": lambda s: doc(s, [1], 1, 10),
    "nan": lambda s: doc(s, OLD, 10, 10, expires={"21": float("nan"), "22": float("inf"), "23": True, "24": "x"}),
    "exp-types": lambda s: doc(s, OLD, 10, 10, expires={"21": True, "23": "x", "24": None, "22": NOW + 5}),
    "exp-list": lambda s: doc(s, OLD, 10, 10, expires=[1]), "full-text": lambda s: doc(s, OLD, 10, None, full_synced="x"),
    "full-true": lambda s: doc(s, OLD, 10, None, full_synced=True), "full-neg": lambda s: doc(s, OLD, 10, None, full_synced=-1),
    "full-huge": lambda s: doc(s, OLD, 10, None, full_synced=1e300), "synced-null": lambda s: doc(s, OLD, 10, 10, synced=None),
    "synced-huge": lambda s: doc(s, OLD, 10, 10, synced=1e300), "synced-list": lambda s: doc(s, OLD, 10, 10, synced=[1]),
    "future": lambda s: doc(s, OLD, -100, 10), "unicode": lambda s: doc(s, keyed([dec(1, "\u00fc\u2028\U0001f600")]), 1, 10),
    "raw-utf8": lambda s: json.dumps(json.loads(doc(s, keyed([dec(1, "\u00fc")]), 1, 10)), ensure_ascii=False),
}.items():
    if n == "nan":
        continue
    for answer in ("add", "refused"):
        out = script(full=(new([dec(40, "192.0.2.40")]) if answer == "add" else DELTAS[answer]), delta=DELTAS[answer], alerts=ok([]))
        for p in (D, D + "?full=1"):
            add(f"file-{n}-{answer}", "GET", p, out, settings=("key", "nofresh"), decisions=make)
add("file-other-cert", "GET", D, script(u="https://cs.test:8080", full=new([]), delta=new([])), settings=("cert",), decisions=lambda s: doc(s, OLD, 10, 10))

AOLD = keyed([alert(21, "192.0.2.21"), alert(22, "192.0.2.22"), alert(9, "192.0.2.9")])


def adoc(setting, items, age, full_age, limit=500, machine="", **over):
    d = json.loads(doc(setting, items, age, full_age, fp=fp(setting) + "|" + machine))
    d["limit"] = limit
    d.update(over)
    return json.dumps(d, separators=(",", ":"))


ADELTAS = {"none": ok([]), "add": ok([alert(30, "192.0.2.30"), alert(21, "192.0.2.21", events_count=9), {"x": 1}, "y"]), "same": ok([alert(21, "192.0.2.21", events_count=9)]),
           "e500": BAD["e500"], "e401": BAD["e401"], "refused": BAD["refused"], "dict": BAD["dict"], "empty": BAD["empty"], "html": BAD["html"]}
for setting, limit, machine in (("key", 500, ""), ("machine", 500, "tm"), ("limit-2", 2, "")):
    for age, full_age in ((0, 5), (4, 5), (10, 100), (300, 400), (1000, 3000), (1000, 3601), (10, None)):
        for n, answer in ADELTAS.items():
            out = script(full=new([dec(1, "192.0.2.30")]), alerts=answer, limit=limit, since=(age + 60,))
            for p in (A, Y):
                add(f"acache-{age}-{full_age}-{n}", "GET", p, out, settings=(setting,),
                    alerts=lambda s, a=age, f=full_age, li=limit, m=machine: adoc(s, AOLD, a, f, li, m))
for n, over in {"limit-other": {"limit": 499}, "limit-float": {"limit": 500.0}, "limit-text": {"limit": "500"}, "limit-none": {"limit": None},
                "machine-other": {"fp": fp("key") + "|x"}, "own": {"owner": os.getpid()}}.items():
    for age in (1, 10):
        add(f"afile-{n}-{age}", "GET", A, script(alerts=ADELTAS["add"], since=(age + 60,)), alerts=lambda s, o=over, a=age: adoc(s, AOLD, a, 10, **o))

P = f"{U}/v1/alerts"
POSTED = ok(["12"], status=201, reason="Created")
for n, body in {
    "min": {"value": "203.0.113.50"}, "all": {"value": " 203.0.113.50 ", "type": " captcha ", "duration": " 4h ", "reason": " by \u00fc\u2603\U0001f600 \"q\" "},
    "bypass": {"value": "198.51.100.0/24", "type": "bypass"}, "range-6": {"value": "2001:db8::/32"}, "one-4": {"value": "203.0.113.50/32"}, "one-6": {"value": "2001:db8::5/128"},
    "host-bits": {"value": "10.0.0.9/8"}, "blank": {"value": "  "}, "missing": {"type": "ban"}, "bad-type": {"value": "x", "type": "allow"},
    "blank-type": {"value": "203.0.113.50", "type": ""}, "blank-both": {"value": "", "type": "x"}, "blank-duration": {"value": "203.0.113.50", "duration": ""},
    "reason-null": {"value": "203.0.113.50", "reason": None}, "reason-zero": {"value": "203.0.113.50", "reason": 0}, "reason-blank": {"value": "203.0.113.50", "reason": "  "}, "extra": {"value": "203.0.113.50", "scope": "Range"},
    **{f"not-{v}": {"value": v} for v in ("x", "DE", "AS64500", "64500", "203.0.113", "203.0.113.05", "203.0.113.5/33", "203.0.113.5/08", "10.0.0.0/255.0.0.0", "fe80::1%eth0", "203.0.113.5,203.0.113.6",
                                         "\u0661.1.1.1", "1.1.1.1/2/3", "/", "<b>", "203.0.113.5 - 203.0.113.9", "example.com")},
    "not-country": {"value": "DE", "scope": "Country"}, "not-as": {"value": "64500", "scope": "AS"},
}.items():
    add(f"add-{n}", "POST", D, {f"POST {P}": POSTED}, callers=("session", "german") if n == "not-x" else ("session",), body=jb(body), ctype=J, decisions=lambda s: doc(s, OLD, 1, 10), alerts=lambda s: adoc(s, AOLD, 1, 10))
for n, body in {"int": {"value": 1}, "null": {"value": None}, "type-null": {"value": "203.0.113.50", "type": None}, "duration-int": {"value": "203.0.113.50", "duration": 4},
                "reason-int": {"value": "203.0.113.50", "reason": 5}, "reason-list": {"value": "203.0.113.50", "reason": ["a"]}}.items():
    add(f"add-odd-{n}", "POST", D, {f"POST {P}": POSTED}, body=jb(body), ctype=J)
for n, (body, ctype, _) in {"empty": ("", J, False), "none": (None, None, False), "text": ("value=x", "text/plain", False), "broken": ("{", J, False),
                              "null": ("null", J, False), "list": ("[1]", J, True), "empty-list": ("[]", J, False), "string": ('"x"', J, True), "zero": ("0", J, False),
                              "vendor": ('{"value": "203.0.113.50"}', "application/x.tm+json", False), "nan": ('{"value": NaN}', J, True)}.items():
    add(f"add-body-{n}", "POST", D, {f"POST {P}": POSTED}, body=body, ctype=ctype)
WRITERS = ("anon", "badkey", "session-nocsrf", "session", "key", "german")
B = jb({"value": "203.0.113.50"})
add("add-callers", "POST", D, {f"POST {P}": POSTED}, body=B, ctype=J, callers=WRITERS, settings=("key", "authoff"))
ANSWERS = dict(BAD, ok=POSTED, zero=ok(0), false=ok(False))
for n, answer in ANSWERS.items():
    if n in ("html",):
        continue
    for setting in ("key", "machine"):
        login = {f"POST {U}/v1/watchers/login": TOKEN}
        caches = {"decisions": lambda s: doc(s, OLD, 1, 10), "alerts": lambda s: adoc(s, AOLD, 1, 10, machine="tm" if s == "machine" else "")}
        add(f"add-{n}", "POST", D, dict(login, **{f"POST {P}": answer}), body=B, ctype=J, settings=(setting,), **caches)
        add(f"unban-{n}", "DELETE", D + "/101", dict(login, **{f"DELETE {U}/v1/decisions/101": answer}), settings=(setting,), **caches)
for n in ("html",):
    add(f"add-{n}", "POST", D, {f"POST {P}": BAD[n]}, body=B, ctype=J)
    add(f"unban-{n}", "DELETE", D + "/101", {f"DELETE {U}/v1/decisions/101": BAD[n]})
for s in ("both", "cert", "url", "unset", "half-cert", "env", "env-machine", "slash", "unreadable"):
    u = {"cert": "https://cs.test:8080", "slash": U + "/lapi"}.get(s, U)
    login = {f"POST {u}/v1/watchers/login": TOKEN}
    add("add-config", "POST", D, dict(login, **{f"POST {u}/v1/alerts": POSTED}), body=B, ctype=J, settings=(s,))
    add("add-config-bad", "POST", D, dict(login, **{f"POST {u}/v1/alerts": POSTED}), body="{", ctype=J, settings=(s,))
    add("unban-config", "DELETE", D + "/7", dict(login, **{f"DELETE {u}/v1/decisions/7": ok({"nbDeleted": "1"})}), settings=(s,))
    add("add-login-refused", "POST", D, {f"POST {u}/v1/watchers/login": BAD["e401"]}, body=B, ctype=J, settings=(s,))
UNBAN = {f"DELETE {U}/v1/decisions/{i}": ok({"nbDeleted": "1"}) for i in (0, 7, 101, 10 ** 17, 10 ** 30)}
add("unban-callers", "DELETE", D + "/101", UNBAN, callers=WRITERS, settings=("key", "authoff"))
for i in ("0", "007", "101", "000", str(10 ** 17)):
    add(f"unban-id-{i}", "DELETE", f"{D}/{i}", UNBAN)
add("unban-id-huge", "DELETE", f"{D}/{10 ** 30}", UNBAN)
add("unban-body", "DELETE", D + "/7", UNBAN, body="{", ctype=J)

cases = []
for c in CASES:
    for setting in c["settings"]:
        CACHES["crowdsec-decisions.json"] = c["decisions"](setting) if c["decisions"] else None
        CACHES["crowdsec-alerts.json"] = c["alerts"](setting) if c["alerts"] else None
        before = dict(CACHES)
        for caller in c["callers"]:
            OUTBOUND["script"], OUTBOUND["sent"] = c["script"], []
            r = run(setting, caller, (c["name"], c["method"], c["path"], c["body"], c["ctype"]))
            r["tree"] = [{"path": k, "file": v.replace(f'"owner":{os.getpid()}', '"owner":"<PID>"')} for k, v in before.items() if v is not None]
            caches = {}
            for name in CACHES:
                p = CFG / name
                if not p.exists():
                    caches[name] = None
                    continue
                text = p.read_text()
                if text == before[name]:
                    caches[name] = "same"
                    continue
                d = json.loads(text)
                assert d.pop("owner") == os.getpid()
                caches[name] = "holds NaN" if "NaN" in json.dumps(d) else d
            r["caches"], r["cs_headers"] = caches, dict(HEADERS)
            cases.append(r)
OUTBOUND.clear()

meta = {"dns": {}, "new_password": "", "env": {}, "now": NOW, "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY,
        "settings": SETTINGS, "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
if problems := harness.mark(cases, HERE, "views", draft=True):
    sys.exit("\n".join(problems[:20]))
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode("utf-8", "surrogatepass") + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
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
print(len(cases), "cases,", sum(1 for c in cases if c["status"] == 500), "v1 500s")
