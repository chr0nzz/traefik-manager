import gzip
import json
import os
import shutil
import sys
import time as _time
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-notifyapi-"
os.environ["TM_VIEWS_SECRET_KEY"] = "notifyapi-corpus-secret-key-0123456789abc"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import BASE, CFG, J, NOW, OTP_KEY, OUTBOUND, ROOT, SETTINGS, TMP, jb, run  # noqa: E402

import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

sys.path.insert(0, str(HERE.parents[1] / "ownfile" / "testdata"))

import ownform  # noqa: E402
from core import env as env_mod  # noqa: E402
from core import notifications as noti  # noqa: E402

os.umask(0o022)
C = str(CFG)
N = "/api/notifications"
START = {"files": {}}
_orig_reset = harness.reset


def _reset(spec, rates=None):
    _orig_reset(spec, rates)
    for name, text in START["files"].items():
        (CFG / name).write_text(text)


harness.reset = _reset
env_mod.NOTIFICATIONS_PATH = str(CFG / "notifications.yml")
_real_strftime = _time.strftime
_time.strftime = lambda fmt, t=None: _real_strftime(fmt, _time.gmtime(NOW) if t is None else t)
noti.threading.Thread = lambda target, args, daemon: type("T", (), {"start": lambda self: target(*args)})()
SENT_HEADERS = ("Content-Type", "Authorization", "X-Title", "X-Priority", "X-Tags", "X-Gotify-Key", "Access-Token")


def _fake_send(self, request, **kw):
    if kw.get("timeout") != 5 or kw.get("allow_redirects"):
        sys.exit(f"v1 sent {request.url} with {kw}")
    body = request.body.decode() if isinstance(request.body, bytes) else request.body
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": True, "timeout": 5})
    spec = OUTBOUND["script"].get(request.url, {"status": 200})
    if spec.get("raise"):
        raise requests.exceptions.ConnectTimeout("slow")
    r = requests.Response()
    r.url, r.request, r.status_code = request.url, request, spec["status"]
    r.headers = CaseInsensitiveDict(spec.get("headers", {}))
    r._content = spec.get("body", "").encode()
    r.encoding = "utf-8"
    return r


requests.sessions.Session.send = _fake_send
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY"):
    os.environ.pop(k, None)
SETTINGS.clear()
cases = []


def snapshot():
    skip = {".secret_key", ".otp_key", "notifications.yml", ".rate_limits.json", "manager.yml"}
    out = {}
    for p in sorted(CFG.iterdir()):
        if p.name in skip or p.name.endswith(".lock") or p.is_dir():
            continue
        out[p.name] = "%o:" % (p.stat().st_mode & 0o777) + p.read_text()
    return out


def setting(yaml=""):
    for name, spec in SETTINGS.items():
        if spec["yaml"] == BASE + yaml:
            return name
    name = f"s{len(SETTINGS)}"
    SETTINGS[name] = {"yaml": BASE + yaml, "env": {}}
    return name


def add(name, method, path, body=None, st=None, caller="session", files=None, script=None, ctype=J):
    START["files"] = dict(files or {})
    OUTBOUND["script"], OUTBOUND["sent"] = script or {}, []
    text = body if isinstance(body, str) or body is None else jb(body)
    got = run(st or setting(), caller, (name, method, path, text, ctype if text is not None else None))
    names = ("dynamic.yml", *[n for n in START["files"] if n != "notifications.yml"])
    tree = [{"path": n, "file": START["files"].get(n, "http:\n  routers: {}\n")} for n in names]
    got.update(tree=tree, after_tree=snapshot())
    cases.append(got)
    return got


def ts(ago):
    return _real_strftime("%Y-%m-%d %H:%M:%S", _time.gmtime(NOW - ago))


def entry(i, msg, ago=100, **kw):
    return {"ts": ts(ago), "type": "info", "msg": msg, "category": "config", "at": int(NOW - ago), "id": i, **kw}


def stored(entries, next_id=None):
    out = {"notifications.yml": ownform.dumps(entries)}
    if next_id is not None:
        out["notifications.yml.next_id"] = str(next_id)
    return out


SPECS = [
    {"id": "Login from %(ip)s", "params": {"ip": "10.0.0.1"}},
    {"id": "%(product)s v%(version)s is available - update now", "params": {"product": "Traefik", "version": "3.8.0"}},
    {"id": "Backup created (%(num)d file)", "plural": "Backup created (%(num)d files)", "n": 2},
    {"id": "Backup created (%(num)d file)", "plural": "Backup created (%(num)d files)", "n": 1},
    {"id": "Backup created (%(num)d file)", "plural": "Backup created (%(num)d files)"},
    {"id": "Git push failed: %(error)s", "params": {"error": {"id": "acme.json is mounted read only"}}},
    {"id": "Config", "ctx": "notification category"}, {"id": "missing %(x)s"}, {"id": "bad %(x)s", "params": {"y": 1}},
    {"id": "%(a)s %(b)s %(c)s %(d)s", "params": {"a": 1, "b": 1.5, "c": True, "d": None}}, {"id": 5}, "text", None, [], {},
]
HOSTILE = ["<script>alert(1)</script>", "a\nb\r\nc", "\U0001f389 \u5b57 \u00e9", "\u2028x\u0085y", "? x", ": x", "\\u0041 \"q\" 'q'", "{{ env }}", "\x00\x1b[31m", "%(x)s %s %"]
FILES = {
    "none": {}, "empty": {"notifications.yml": ""}, "empty-list": {"notifications.yml": "[]\n"},
    "three": stored([entry(1, "one", 300), entry(2, "two", 200, type="error"), entry(3, "three", 100, category="security")], 4),
    "same-ts": stored([entry(1, "a", 50), entry(2, "b", 50), entry(3, "c", 50)]),
    "specs": stored([entry(i + 1, f"stored {i}", 500 - i, i18n=s) for i, s in enumerate(SPECS)]),
    "hostile": stored([entry(i + 1, m, 500 - i, category=m) for i, m in enumerate(HOSTILE)]),
    "no-ids": {"notifications.yml": jb({"items": [{"ts": "2025-12-01 09:00:00", "type": "info", "msg": "old"}, {"ts": "bad", "msg": "x", "id": 0}, 5, {"id": 7, "at": 3, "msg": "y"}, {"msg": "no ts", "id": -3}]})},
    "bool-id": {"notifications.yml": '[{"id": true, "msg": "t", "ts": "x"}, {"id": "9", "msg": "s", "ts": "x"}, {"id": 2.0, "msg": "f"}]'},
    "extra": stored([{**entry(4, "odd"), "n": None, "f": 1.5, "l": [1, {"a": False}], "m": {"z": 1, "a": 2}}]),
    "full": stored([entry(i, f"m{i}", 5000 - i) for i in range(1, 201)], 201),
    "over": stored([entry(i, f"m{i}", 5000 - i) for i in range(1, 231)]),
    "recent": stored([entry(1, "Same", 20), entry(2, "Same", 7), entry(3, "Other", 1)], 9),
    "counter-ahead": stored([entry(1, "one")], 41), "counter-odd": {**stored([entry(1, "one")]), "notifications.yml.next_id": " x \n"},
}
READ = {"r0": "", "r2": "notifications_read_until: 2\n", "r-text": "notifications_read_until: '3'\n", "r-big": "notifications_read_until: 100000000000000000000\n",
        "r-neg": "notifications_read_until: -4\n", "de": "default_language: de\n"}
for fname, files in FILES.items():
    for caller in ("session", "german", "key"):
        add(f"list-{fname}", "GET", N, files=files, caller=caller)
    for rname, yaml in READ.items():
        add(f"state-{fname}-{rname}", "GET", N + "/state", st=setting(yaml), files=files)
    add(f"clear-{fname}", "POST", N + "/clear", files=files)
    for body in ({"id": 1}, {"id": 2}, {"id": 999}, {"ts": ts(50)}, {"ts": "2000-01-01 00:00:00"}):
        add(f"delete-{fname}", "POST", N + "/delete", body, files=files)
    add(f"read-{fname}", "POST", N + "/read", {"all": True}, files=files)
    add(f"log-{fname}", "POST", N + "/log", {"message": "Same", "type": "error"}, files=files)
add("list-de", "GET", "/de" + N, files=FILES["specs"])
add("list-setting-de", "GET", N, st=setting(READ["de"]), files=FILES["specs"])
add("list-spec-odd", "GET", N, files=stored([entry(1, "m", i18n={"id": "x", "params": {"a": [1]}})]))

IDS = [1, "2", " 3 ", "+1", "1_0", 1.9, True, False, None, "x", "", [1], {"a": 1}, -1, 0, 10 ** 30, "\u0663", "3.0"]
for v in IDS:
    add(f"delete-id-{v!r}", "POST", N + "/delete", {"id": v, "ts": ts(100)}, files=FILES["three"])
    add(f"read-id-{v!r}", "POST", N + "/read", {"id": v}, files=FILES["three"])
for v in (0, "", None, [], {}):
    add(f"delete-ts-{v!r}", "POST", N + "/delete", {"ts": v}, files=FILES["three"])
for v in (0, 1, "no", [], [0], None):
    add(f"read-all-{v!r}", "POST", N + "/read", {"all": v, "id": 2}, st=setting(READ["r2"]), files=FILES["three"])
for path in ("/delete", "/read"):
    add("inf", "POST", N + path, '{"id": 1e400}', files=FILES["three"])
add("read-all-inf", "POST", N + "/read", '{"id": 1e400, "all": 1}', files=FILES["three"])
BODIES = {"empty": ("", J), "null": ("null", J), "empty-list": ("[]", J), "zero": ("0", J), "text": ("x=1", "text/plain"), "broken": ("{", J), "obj": ("{}", J),
          "vendor": ('{"message": "v", "id": 1}', "application/x.tm+json"), "dup": ('{"message": "a", "message": "b", "id": 9, "id": 1}', J)}
ODD_BODIES = {"list": "[1]", "string": '"id"', "number": "5", "true": "true", "surrogate": '{"message": "a\\ud800", "id": 1}', "nan": '{"message": NaN, "id": NaN}'}
WRITES = ["/log", "/delete", "/read", "/add", "/update"]
ACTIONS = ["/clear"]
READS = ["", "/state", "/channels"]
MESSAGES = ["x", " padded ", "", "   ", None, 0, 5, 1.5, True, ["a", 1], {"a": None}, "x" * 299 + " yz", "x" * 300 + "y", "\u5b57" * 301, "\U0001f389" * 301, *HOSTILE]
TYPES = ["info", "success", "warning", "error", "ERROR", "Warning", "fatal", " error", "", None, 5, ["error"], {"a": 1}]
CATS = ["config", " Backup ", "SECURITY", "traefik", "certs", "crowdsec", "agent", "update", "nope", "", None, 5, ["config"]]
for m in MESSAGES:
    add(f"log-msg-{str(m)[:20]!r}", "POST", N + "/log", {"message": m}, files=FILES["three"])
for v in TYPES:
    add(f"log-type-{v!r}", "POST", N + "/log", {"message": "m", "type": v})
for v in CATS:
    add(f"log-cat-{v!r}", "POST", N + "/log", {"message": "m", "category": v})
ALL = list(harness.tm._settings.CHANNEL_CATEGORIES)
CH = [
    {"id": "d1", "name": "Disc", "kind": "discord", "url": "https://discord.test/api/webhooks/123456789/DISCORDSECRET"},
    {"id": "d2", "name": "Disc auth", "kind": "discord", "url": "https://discord.test/x", "username": " u ", "password": "discord-pass"},
    {"id": "s1", "name": "Slack", "kind": "slack", "url": "https://slack.test/T0/B0/SLACKSECRET1"},
    {"id": "n1", "name": "Ntfy", "kind": "ntfy", "url": "https://ntfy.test/topic-secret", "username": "u", "password": "ntfy-password"},
    {"id": "g1", "name": "Hook", "kind": "generic", "url": "https://hook.test/generic-secret?k=querysecret1"},
    {"id": "u1", "name": "Up", "kind": "unifiedpush", "url": "https://up.test/UPSECRET12"},
    {"id": "go", "name": "Gotify", "kind": "gotify", "url": "https://gotify.test/sub/", "token": "GOTIFYTOKEN1"},
    {"id": "po", "name": "Pushover", "kind": "pushover", "token": "POTOKEN12345", "token2": "POUSER123456"},
    {"id": "pb", "name": "Bullet", "kind": "pushbullet", "token": "o.PBTOKEN123"},
    {"id": "tg", "name": "Tele", "kind": "telegram", "token": "123456:TGTOKEN", "token2": "-1001234567"},
]
URLS = {"d1": CH[0]["url"], "d2": CH[1]["url"], "s1": CH[2]["url"], "n1": CH[3]["url"], "g1": CH[4]["url"], "u1": CH[5]["url"], "go": "https://gotify.test/sub/message",
        "po": "https://api.pushover.net/1/messages.json", "pb": "https://api.pushbullet.com/v2/pushes", "tg": "https://api.telegram.org/bot123456:TGTOKEN/sendMessage"}


def channels(*items, **over):
    return "notification_channels:\n" + "".join("- " + jb({**i, **over}) + "\n" for i in items)


EVERY = channels(*CH)
for m in MESSAGES + ["y" * 2000, "z" * 2001, "a" * 1999 + "  b", "\U0001f389" * 2001]:
    add(f"add-msg-{str(m)[:20]!r}-{len(str(m))}", "POST", N + "/add", {"message": m}, st=setting(EVERY))
for v in TYPES:
    add(f"add-type-{v!r}", "POST", N + "/add", {"message": "m", "type": v}, st=setting(EVERY))
for v in CATS:
    add(f"add-cat-{v!r}", "POST", N + "/add", {"message": "m", "category": v}, st=setting(EVERY))
for lang in ("", "default_language: de\n"):
    for caller in ("session", "german", "key"):
        for cat in ("security", "update"):
            add(f"add-lang-{cat}", "POST", N + "/add", {"message": "Hallo", "category": cat, "type": "error"}, st=setting(EVERY + lang), caller=caller)
        for body in ({"version": "3.8.0"}, {"version": "2.0", "product": "manager"}):
            add("update-lang", "POST", N + "/update", body, st=setting(EVERY + lang), caller=caller)
for v in ["", None, 0, 5, 1.5, 1e20, True, ["a"], {"a": 1}, " 1 ", "%(x)s", "9" * 400, 10 ** 30, *HOSTILE]:
    for product in ("manager", "traefik"):
        add(f"update-{str(v)[:20]!r}-{product}", "POST", N + "/update", {"version": v, "product": product}, st=setting(channels(CH[4])))
for product in (None, 5, "Manager", ["manager"]):
    add(f"update-product-{product!r}", "POST", N + "/update", {"version": "1", "product": product}, st=setting(channels(CH[4])))
RULES = {
    "off": {"enabled": False}, "cat": {"categories": ["security", "agent"]}, "min-warning": {"min_severity": "warning"}, "min-error": {"min_severity": "error"}, "min-success": {"min_severity": "success"},
    "hourly": {"digest": "hourly"}, "daily": {"digest": "daily"}, "quiet": {"quiet_hours": "23:00-07:00"}, "loud": {"quiet_hours": "07:00-23:00"}, "break": {"quiet_hours": "23:00-07:00", "break_through": True},
    "quiet-digest": {"quiet_hours": "23:00-07:00", "digest": "hourly", "break_through": True}, "same": {"quiet_hours": "23:20-23:20"}, "arabic": {"quiet_hours": "\u0662\u0663:00-07:00"}, "bad": {"quiet_hours": "x-y"}, "no-url": {"url": ""},
}
for rname, rule in RULES.items():
    st = setting(channels(CH[4], {**CH[6], **rule}))
    for typ in ("info", "success", "warning", "error"):
        for cat in ("security", "config"):
            add(f"rule-{rname}-{typ}-{cat}", "POST", N + "/add", {"message": "m", "type": typ, "category": cat}, st=st)
held = {"go": {"items": [{"type": "info", "msg": "old", "ts": ts(60), "category": "config", "at": NOW - 60.25}], "dropped": 0, "started": NOW - 60.25}, "zz": {"x": 1}}
full = {"go": {"items": [{"type": "info", "msg": f"m{i}", "ts": ts(60), "category": "config", "at": NOW - 60} for i in range(500)], "started": NOW - 60}}
for qname, queue in (("held", json.dumps(held)), ("full", json.dumps(full)), ("broken", "{"), ("list", "[]")):
    add(f"queue-{qname}", "POST", N + "/add", {"message": "next", "category": "security"}, st=setting(channels(CH[6], digest="hourly")), files={"notification_queue.json": queue})
ANSWERS = {"ok": {"status": 200}, "204": {"status": 204}, "302": {"status": 302, "headers": {"Location": "https://other.test/"}}, "404": {"status": 404, "body": " not here "}, "500-empty": {"status": 500},
           "errors": {"status": 400, "body": '{"errors": ["user is invalid", "", 5]}'}, "errors-odd": {"status": 400, "body": '{"errors": 0}'}, "timeout": {"raise": "timeout"}}
for aname, spec in ANSWERS.items():
    add(f"answer-{aname}", "POST", N + "/add", {"message": "m", "type": "error"}, st=setting(EVERY), script={u: spec for u in URLS.values()})
CP = N + "/channels"
for lang in ("", "default_language: de\n"):
    for st in (setting(lang), setting(EVERY + lang)):
        for caller in ("session", "german", "key"):
            add("channels", "GET", CP, st=st, caller=caller)
ODD_CH = [{"id": "c1", "kind": "Discord", "url": "nohost", "token": "t"}, {"id": 5, "kind": "ntfy", "url": "https://[::1/x"}, {"id": "c3", "kind": "gotify", "url": "https://u:p@g.test/m?k=v#f", "token2": "t2"},
          {"id": "c4", "kind": "generic", "url": "", "categories": ["nope"], "digest": "x", "min_severity": 5, "quiet_hours": "x" * 20, "enabled": 0, "break_through": "y"}, {"id": "c5", "kind": "email"}, {"id": "c6", "kind": "slack", "name": "n" * 80, "url": "HTTPS://S.test/x"}]
add("channels-odd", "GET", CP, st=setting(channels(*ODD_CH) + "- text\n"))
FIELDS = {
    "kind": [*harness.tm._settings.CHANNEL_KINDS, " NTFY ", "email", "", None, 5, ["ntfy"]],
    "name": ["Phone", " p ", "", None, 5, 1.5, True, ["a"], {"a": 1}, "n" * 61, "\u5b57" * 61, "<b>", "it's"],
    "url": ["https://new.test/x", " https://new.test/y ", "", None, 5, "u" * 501, "***", "https://hook.test/***", "https://discord.test/***", "https://gotify.test/sub/", "https://GOTIFY.test/sub", "https://hook.test/generic-secret?k=querysecret1", "x***"],
    "token": ["new-token-1", "***", "", None, 5, True, ["a"], " spaced ", "\u5b57"], "token2": ["new-token-2", "***", ""], "password": ["new-pass-12", "***", "", 7],
    "username": [" user ", "", None, 5, "u" * 101], "enabled": [True, False, 0, 1, "no", "", None, [], [0]], "break_through": [True, False, "x", None],
    "categories": [["config"], [], ["config", "config"], ["nope"], ["config", 5, None, True, ["x"], {"a": 1}], "config", None, {}, 5], "min_severity": ["error", " Warning ", "loud", "", None, 5],
    "digest": ["hourly", " DAILY ", "weekly", "", None], "quiet_hours": ["23:00-07:00", " 00:00-23:59 ", "", "24:00-07:00", "7:00-08:00", "23:00", "x", None, 5, "0\u0663:00-07:00", "23:00-07:00\n", "23:00-07:60"],
    "id": ["mine", None], "extra": [1],
}
ONE = setting(channels(CH[4]))
for field, values in FIELDS.items():
    for v in values:
        body = {"kind": "generic", "url": "https://new.test/hook", field: v}
        for caller in ("session", "german"):
            add(f"create-{field}-{str(v)[:12]!r}", "POST", CP, body, st=ONE, caller=caller)
        for cid in ("g1", "go", "tg", "d2"):
            add(f"put-{cid}-{field}-{str(v)[:12]!r}", "PUT", f"{CP}/{cid}", {field: v}, st=setting(EVERY))
add("create-only-kind", "POST", CP, {"kind": "telegram"})
add("create-two-problems", "POST", CP, {"kind": "generic", "digest": "x", "categories": 5})
MASKED = {"g1": "https://hook.test/***", "go": "https://gotify.test/sub/", "d2": "https://discord.test/***", "n1": "https://ntfy.test/***", "tg": "", "po": ""}
for cid, url in MASKED.items():
    stars = {"token": "***", "token2": "***", "password": "***"}
    kind = next(c["kind"] for c in CH if c["id"] == cid)
    for bname, body in {
        "same": {"kind": kind, "url": url, **stars}, "blank": {"kind": kind, "url": url, "token": "", "token2": "", "password": ""}, "moved": {"url": "https://evil.test/x"}, "moved-stars": {"url": "https://evil.test/x", **stars},
        "moved-new": {"url": "https://evil.test/x", "token": "NEWTOKEN12", "token2": "NEWTOKEN34", "password": "NEWPASS123"}, "moved-blank": {"url": "https://evil.test/x", "token": "", "token2": "", "password": ""},
        "moved-retyped": {"url": "https://evil.test/x", **{k: c[k] for c in CH if c["id"] == cid for k in ("token", "token2", "password") if c.get(k)}},
        "moved-user": {"username": "other"}, "kind": {"kind": "gotify"}, "kind-ntfy": {"kind": "ntfy"}, "kind-url": {"kind": "generic", "url": "https://evil.test/x"}, "kind-masked": {"kind": "generic", "url": url, **stars},
        "kind-new": {"kind": "slack", "url": "https://evil.test/x", "token": "NEWTOKEN12", "token2": "x", "password": "NEWPASS123"}, "case": {"kind": kind.upper()}, "edited": {"url": url + "x***"}, "nothing": {},
    }.items():
        add(f"move-{cid}-{bname}", "PUT", f"{CP}/{cid}", body, st=setting(EVERY))
for cid in ("nope", "%20g1", "g1%20", "G1", "%C3%A9", "a%2Fb", "g1/x", "***"):
    add(f"id-{cid}", "PUT", f"{CP}/{cid}", {"name": "x"}, st=ONE)
    add(f"id-{cid}", "DELETE", f"{CP}/{cid}", st=ONE)
    add(f"id-{cid}", "POST", f"{CP}/{cid}/test", st=ONE)
add("id-unknown-bad-field", "PUT", CP + "/nope", {"kind": "x"}, st=ONE)
for c in CH:
    add("drop", "DELETE", f"{CP}/{c['id']}", st=setting(EVERY))
    for lang in ("", "default_language: de\n"):
        add("test-missing", "POST", f"{CP}/{c['id']}/test", st=setting(channels({"id": c["id"], "kind": c["kind"]}) + lang))
add("drop-last", "DELETE", CP + "/g1", st=ONE)
add("drop-twice", "DELETE", CP + "/g1", st=setting(channels(CH[4], CH[4], CH[6])))
add("put-twice", "PUT", CP + "/g1", {"name": "x"}, st=setting(channels(CH[4], CH[4], CH[6])))
ANSWERS.update({"echo": {}, "long": {"status": 500, "body": "\u5b57" * 400}, "lines": {"status": 500, "body": "\n a\nb  c \n"}, "left": {"status": 200, "headers": {"X-Limit-App-Remaining": " 9999 "}},
                "left-blank": {"status": 200, "headers": {"X-Limit-App-Remaining": "  "}}, "errors-html": {"status": 400, "body": "<html>"}, "errors-list": {"status": 400, "body": "[1]"}})
for c in CH:
    for aname, spec in ANSWERS.items():
        if aname == "echo":
            own = [c.get(k, "") for k in ("url", "token", "token2", "password")]
            spec = {"status": 401, "body": "denied for " + " ".join(x for x in own if x)}
        add(f"test-{aname}", "POST", f"{CP}/{c['id']}/test", st=setting(EVERY), script={URLS[c["id"]]: spec})
    add("test-off", "POST", f"{CP}/{c['id']}/test", st=setting(channels(c, enabled=False, digest="daily", min_severity="error", quiet_hours="00:00-23:59")))
for caller in harness.CALLERS:
    add("caller-create", "POST", CP, {"kind": "generic"}, caller=caller)
    add("caller-put", "PUT", CP + "/g1", {"name": "x"}, st=ONE, caller=caller)
    add("caller-drop", "DELETE", CP + "/g1", st=ONE, caller=caller)
    add("caller-test", "POST", CP + "/g1/test", st=ONE, caller=caller)
for bname, (body, ctype) in BODIES.items():
    add(f"body-{bname}", "POST", CP, body, st=ONE, ctype=ctype)
    add(f"body-{bname}", "PUT", CP + "/g1", body, st=ONE, ctype=ctype)
for bname, body in ODD_BODIES.items():
    add(f"body-{bname}", "POST", CP, body, st=ONE)
    add(f"body-{bname}", "PUT", CP + "/g1", body, st=ONE)
for path in WRITES:
    for bname, (body, ctype) in BODIES.items():
        add(f"body-{bname}", "POST", N + path, body, files=FILES["three"], ctype=ctype)
    for bname, body in ODD_BODIES.items():
        add(f"body-{bname}", "POST", N + path, body, files=FILES["three"])
for path in ACTIONS:
    for body, ctype in ((None, None), ("[1]", J), ("x", "text/plain")):
        add(f"body-{body}", "POST", N + path, body, files=FILES["three"], ctype=ctype)
for caller in harness.CALLERS:
    for path in WRITES + ACTIONS:
        add("caller", "POST", N + path, {"id": 1, "message": "m", "version": "1"}, files=FILES["three"], caller=caller)
    for path in READS:
        add("caller", "GET", N + path, files=FILES["three"], caller=caller)

OUTBOUND.clear()
meta = {"dns": {}, "new_password": "", "env": {"TRAEFIK_API_URL": os.environ["TRAEFIK_API_URL"]}, "now": NOW, "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY,
        "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"], "settings": SETTINGS}
if problems := harness.mark(cases, HERE, "views", draft=True):
    sys.exit("\n".join(problems[:20]))
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode("utf-8", "surrogatepass") + b"\n"
blob = blob.replace(C.encode(), b"<TMP>/config").replace(str(TMP).encode(), b"<TMP>")
target = HERE / "views.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_bytes(gzip.compress(blob, mtime=0))
print(len(cases), "cases,")
