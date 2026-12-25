import datetime
import gzip
import json
import logging
import os
import random
import shutil
import sys
import tempfile
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-monitor-"))
KEY = "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="
for k in ("CONFIG_PATHS", "CONFIG_DIR", "CONFIG_PATH", "TRAEFIK_INSECURE_SKIP_VERIFY"):
    os.environ.pop(k, None)
os.environ.update(ACME_JSON_PATH=str(TMP / "data" / "acme.json"), SETTINGS_PATH=str(TMP / "manager.yml"), CONFIG_PATH=str(TMP / "dynamic.yml"), BACKUP_DIR=str(TMP / "b"), OTP_ENCRYPTION_KEY=KEY)
sys.path.insert(0, str(ROOT / "internal" / "acmestore" / "testdata"))
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
logging.disable(logging.CRITICAL)

import requests  # noqa: E402
from certgen import cert, entry, store  # noqa: E402

from core import env, geoip, i18n, monitor, reachability, route_health, updates  # noqa: E402

env.CONFIG_DIR = str(TMP)
NOW = 1797700000.123457
clock = [NOW]
monitor._now = lambda: clock[0]
monitor._notify = lambda *a: None
answers = {}


def fake(method, url, **kwargs):
    a = answers.get(url, answers.get(url.split("?")[0], "refused"))
    if a == "refused":
        raise requests.exceptions.ConnectionError("connection refused")
    if a == "timeout":
        raise requests.exceptions.ReadTimeout("read timed out")
    r = requests.models.Response()
    r.status_code, r.url = a["status"], url
    r._content = a.get("body", "").encode()
    r.headers["Content-Type"] = "application/json"
    r.headers.update(a.get("headers", {}))
    r.reason = "x"
    return r


requests.request = fake
requests.get = lambda url, **kw: fake("GET", url, **kw)
requests.head = lambda url, **kw: fake("HEAD", url, **kw)
rnd = random.Random(263)
CHECKS = {c[0]: c for c in monitor._checks}
CHECKS["updates"] = ("updates", updates.UPDATE_INTERVAL, updates.check_updates)
cases = []
(TMP / "data").mkdir()


def js(v):
    return v if isinstance(v, str) else json.dumps(v)


def ok(body, status=200, **headers):
    return {"status": status, "body": js(body), **({"headers": headers} if headers else {})}


def run(name, check, state, replies, settings="", agents=(), files=None, **more):
    for f in list(TMP.glob("*")) + list((TMP / "data").glob("*")):
        if f.is_file():
            f.unlink()
    for path, text in (files or {}).items():
        (TMP / path).write_text(text.replace("DIR", str(TMP)))
    (TMP / "manager.yml").write_text(settings or "domains: [example.com]\n")
    if agents:
        (TMP / "agents.yml").write_text(json.dumps({"agents": list(agents)}))
    (TMP / "monitor.json").write_text(json.dumps(state))
    for m in (monitor._state, monitor._memory_state, monitor._provider_seen, updates._release_cache, answers):
        m.clear()
    monitor._persist_ok = True
    answers.update(replies)
    monitor._checks[:] = [CHECKS[check]]
    raised = monitor.run_checks_once(force=True)
    cases.append({"name": name, "check": check, "settings": (settings or "domains: [example.com]\n"), "agents": list(agents), "state": json.dumps(state), "answers": dict(replies), "files": files or {}, **({"routes": more.pop("routes")()} if "routes" in more else {}),
                  "after": (TMP / "monitor.json").read_text(), "raised": [[t, i18n.to_stored(m), c] for t, m, c in raised], **more})


NAMES = ["edge", "\u00c9cole \u5b57", "a %(x)s b", "two  words"]
IDS = ["a1", "b-2", "c3"]


def fleet(n=None):
    n = rnd.randrange(4) if n is None else n
    return [{"id": i, "name": rnd.choice(NAMES), "url": f"http://{i}:8090", "api_key": "k"} for i in IDS[:n]]


def pick(*pairs):
    return rnd.choices([p[0] for p in pairs], [p[1] for p in pairs])[0]


def base(agents, version=None):
    out = {}
    for a in agents:
        u = a["url"]
        out[u + "/health"] = pick((ok({"ok": True}), 12), ("refused", 2), ("timeout", 1), (ok("x", 500), 1), (ok("", 301, Location="/x"), 1))
        out[u + "/api/traefik/version"] = version() if version else pick((ok({"Version": "3.1.0"}), 12), (ok({"error": "no"}, 401), 2), (ok("", 500), 1), ("timeout", 1), (ok("", 302), 1))
    return out


OVERVIEWS = [({"http": {}, "providers": ["File"]}, 8), ({"providers": ["Docker", "File"]}, 2), ({"providers": ["KubernetesCRD", "Internal", "HTTP"]}, 2), (None, 1), ([], 1), ({}, 1), (5, 1), ("bad json", 1), ("", 1), (False, 1)]


def overview():
    return pick((ok(pick(*OVERVIEWS)), 12), ("refused", 2), ("timeout", 1), (ok("", 404), 1), (ok("", 307), 1))


def flags(suffix):
    out = {}
    for s in ["host"] + IDS + ["gone"]:
        if rnd.random() < .6:
            out[s + suffix] = pick((True, 5), (False, 5), (None, 1), (1, 1), (0, 1), ("x", 1), (1.0, 1))
    if rnd.random() < .2:
        out["up"] = rnd.random() < .5
    return out


for i in range(500):
    agents = fleet()
    replies = base(agents)
    replies["http://traefik:8080/api/overview"] = overview()
    for a in agents:
        replies[a["url"] + "/api/traefik/overview"] = overview()
    settings = pick(("domains: [example.com]\n", 6), ("domains: [example.com]\nvisible_tabs: {docker: false}\nprovider_tabs_seen: [docker]\n", 2), ("traefik_api_url: 'file:///etc/passwd'\n", 1),
                    ("traefik_api_url: 'http://traefik:8080'\ntraefik_api_user: u\ntraefik_api_password: ''\n", 1))
    state = {"traefik": flags("|up")} if rnd.random() < .9 else rnd.choice([{}, {"traefik": 5}, {"traefik": None}])
    run(f"traefik {i}", "traefik", state, replies, settings, agents)

TAGS = ["v99.0.0", "99.0.1", "v0.0.1", "V98.2", "", None, "v3.5.0", "3.4", "3.4.0-rc1", "v3.10.0", "x", "v", "99", 5]
VERSIONS = ["3.4.0", "v3.4", "3.5.0", "3.9", "2.11.0", "", None, "dev", "3.4.0-rc.2", "03.4", "99.0.0", 3.4]


def release():
    return pick((ok({"tag_name": rnd.choice(TAGS), "html_url": "https://github.com/x", "body": "n"}), 12), ("refused", 1), (ok("", 403), 1), (ok("", 500), 1), (ok("[]"), 1), (ok("null"), 1))


def running():
    return pick((ok({"Version": rnd.choice(VERSIONS)}), 12), ("refused", 1), (ok({"error": 1}, 401), 1), (ok([]), 1), (ok("x"), 1), (ok({}), 1))


for i in range(500):
    agents = fleet()
    replies = base(agents, running)
    replies["http://traefik:8080/api/version"] = running()
    replies["https://api.github.com/repos/chr0nzz/traefik-manager/releases/latest"] = release()
    replies["https://api.github.com/repos/traefik/traefik/releases/latest"] = release()
    seen = {k: rnd.choice(["99.0.0", "3.5.0", "3.4", "x", 5, None]) for k in ["manager", "traefik", "traefik:a1", "traefik:b-2", "traefik:gone"] if rnd.random() < .5}
    run(f"updates {i}", "updates", {"updates": seen}, replies, "", agents)

LABELS = [("Configuration", "/app/config"), ("Backups", "/app/backups"), ("Dynamic config", "/etc/traefik/d"), ("Static config", "/etc/traefik/traefik.yml"), ("Other", "/o")]
for i in range(200):
    found = [(label, path, rnd.choice(["[Errno 30] Read-only file system: '/x'", "no write permission on " + path])) for label, path in rnd.sample(LABELS, rnd.randrange(5))]
    env.unwritable_storage = lambda found=found: found
    before = {p: rnd.choice(["old", "old", "", None]) for p in [x[1] for x in LABELS] + ["/gone"] if rnd.random() < .4}
    run(f"storage {i}", "storage", {"storage": before}, {}, storage=found)

DB = TMP / "sub" / "geo.mmdb"
DB.parent.mkdir()
geoip._geoip_db_path = lambda: str(DB)
PACKED = gzip.compress(b"x", mtime=0)
geoip.http_ua.get = lambda url, **kw: fake("GET", url)
for i in range(120):
    age = rnd.choice([None, 0, 34 * 86400, 35 * 86400 - 5, 35 * 86400 + 5, 90 * 86400, -500])
    DB.unlink(missing_ok=True)
    if age is not None:
        DB.write_bytes(b"old")
        os.utime(DB, (NOW - age, NOW - age))
    result = pick(((True, "MONTH"), 3), ((False, "HTTP 404"), 3), ((False, "HTTP 503"), 1))
    geoip._geoip_download = lambda result=result: result
    enabled = rnd.random() < .85
    run(f"geoip {i}", "geoip", rnd.choice([{}, {"geoip": {"stale": True}}, {"geoip": {"stale": False}}, {"geoip": {"stale": 1, "x": 2}}, {"geoip": 5}]), {}, f"geoip_enabled: {str(enabled).lower()}\n",
        age=age, download=None if result[0] else int(result[1][5:]))

STATES = ["up", "down", "badkey", True, False, "x", 1]
for i in range(300):
    agents = fleet()
    state = {k: rnd.choice(STATES) for k in IDS + ["gone"] if rnd.random() < .6}
    run(f"agents {i}", "agents", {"agents": state}, base(agents), "", agents)

DAYS = [-400, -31, -1.5, -1, -0.5, 0, 0.2, 0.99, 1, 1.5, 2.9, 3, 3.9, 4, 9, 14, 14.9, 15, 15.1, 60, 89]
DOMAINS = ["a.example.com", "*.b.example.com", "c.test", "b\u00fccher.test"]


def until(days):
    return datetime.datetime.fromtimestamp(int(NOW + days * 86400), datetime.timezone.utc).replace(tzinfo=None)


def stamp(days):
    return until(days).strftime("%Y-%m-%dT%H:%M:%SZ")


def pem(main, days, **more):
    return cert((main,), (), until(days).isoformat(), **more)


for i in range(400):
    agents = fleet()
    replies = base(agents)
    rows = {}
    chosen = {}
    acme = {}
    for resolver in rnd.sample(["le", "zero ssl"], rnd.randrange(3)):
        acme[resolver] = []
        for main in rnd.sample(DOMAINS[:3], rnd.randrange(4)):
            chosen[f"host|{resolver}:{main}"] = days = rnd.choice(DAYS)
            acme[resolver].append(entry(main, pem=pem(main, days)))
    files = {}
    if rnd.random() < .9:
        files["data/acme.json"] = json.dumps(store(**acme)) if rnd.random() < .95 else ""
    if rnd.random() < .5:
        days = rnd.choice(DAYS)
        chosen["host|file:own.test"] = days
        files["data/own.pem"] = cert(("cn.test",), ("own.test", "www.own.test"), until(days).isoformat())
        files["data/bad.pem"] = "nothing"
        files["dynamic.yml"] = "tls:\n  certificates:\n    - {certFile: DIR/data/own.pem, keyFile: x}\n    - {certFile: DIR/data/gone.pem}\n    - {certFile: DIR/data/bad.pem}\n"
    for a in agents:
        certs = []
        for main in rnd.sample(DOMAINS, rnd.randrange(4)):
            resolver = rnd.choice(["le", "", None])
            days = rnd.choice(DAYS)
            chosen[f"{a['id']}|{resolver or ''}:{main}"] = days
            certs.append({"resolver": resolver, "main": main, "not_after": pick((stamp(days), 9), (stamp(days)[:-1], 1), ("", 1), (None, 1), ("2026-13-01T00:00:00Z", 1), ("soon", 1))})
        replies[a["url"] + "/api/traefik/certs"] = pick((ok({"certs": certs + rnd.choice([[], ["x", None], [{}]])}), 9), (ok({"certs": None}), 1), (ok("null"), 1), (ok("[1]"), 1), (ok("", 500), 1), ("timeout", 1), (ok("{"), 1))
    state = {}
    for key in list(chosen) + ["host|le:gone.test", "a1|le:gone.test", "gone|le:x", "le:old.test"]:
        if rnd.random() < .5:
            same = stamp(chosen.get(key, 5)) if rnd.random() < .75 else stamp(-7)
            state[key[5:] if key.startswith("host|") and rnd.random() < .2 else key] = pick(({"not_after": same, "fired": rnd.choice([[], [14], [14, 3], [14, 3, 0], [3], [14, "x"]])}, 12), (5, 1), ({}, 1))
    run(f"certs {i}", "certs", {"certs": state}, replies, "", agents, files)

SOURCES = [{"ip": "192.0.2.1", "scope": "Ip", "cn": "US", "as_name": "EXAMPLE", "as_number": "64500"}, {"ip": "192.0.2.2"}, {"value": "192.0.2.0/24"}, {}, None, {"ip": "2001:db8::1", "cn": "x"}, {"ip": "192.0.2.3", "as_number": 64501}]


def attack(n):
    return {"id": rnd.choice([n, n, n, str(n), n + 0.5]), "scenario": rnd.choice(["crowdsecurity/ssh-bf", "crowdsecurity/http-probing", "own/x", "", None, 5]), "events_count": rnd.choice([1, 5, "7", None, "x", -3, 12.9]),
            "source": rnd.choice(SOURCES), "created_at": "2026-12-19T00:00:00Z", "decisions": [{"id": 1}]}


for i in range(400):
    agents = fleet()
    replies = base(agents)
    state = {}
    for a in agents:
        top = rnd.randrange(1, 60)
        alerts = [attack(n) for n in rnd.sample(range(1, top + 1), rnd.randrange(min(top, 6)))] + [attack(top)]
        rnd.shuffle(alerts)
        if rnd.random() < .2:
            alerts = []
        extra = rnd.choice([[], [], ["x", None, 5], [{"id": None}, {"id": "x"}, {}]])
        replies[a["url"] + "/api/crowdsec/alerts"] = pick((ok(alerts + (extra if alerts else [])), 9), (ok({"error": "x"}, 404), 1), (ok("", 502), 1), ("timeout", 1), (ok("null"), 1), (ok({"a": 1}), 1), (ok("[{"), 1), (ok("", 302), 1))
        if rnd.random() < .75:
            state[a["id"] + "|lapi"] = pick(({"up": True, "last_id": rnd.randrange(top + 1)}, 8), ({"up": False}, 1), ({"up": False, "last_id": 1}, 1), ({}, 1), (5, 1), ({"up": True, "last_id": "4"}, 1), ({"last_id": None}, 1))
    if rnd.random() < .3:
        state["gone|lapi"] = {"up": True}
    run(f"crowdsec {i}", "crowdsec_agents", {"crowdsec": state}, replies, "", agents)

BOOTS = ["b1", "b2", "", None, "a b/\u00e9?&", 7]


def event():
    return {"id": 1, "kind": rnd.choice(["git", "restart", "backup", "storage", "certs", "", None]), "message": rnd.choice(["push failed", " spaces ", "", None, "disk \u5b57", 5])}


def reply():
    return pick((ok({"events": pick(([event() for _ in range(rnd.choice([0, 1, 2, 10, 11, 12, 25]))], 9), (None, 1)), "latest": rnd.choice([0, 1, 3, 9, 40, "6", None, "x", -2]), "boot": rnd.choice(BOOTS)}), 12),
                ("timeout", 1), (ok("", 404), 1), (ok("[]"), 1), (ok("{"), 1), (ok({}), 1))


for i in range(600):
    agents = fleet()
    replies = base(agents)
    for a in agents:
        replies[a["url"] + "/api/events"] = reply()
        replies[a["url"] + "/api/events?since=0"] = reply()
    state = {k: rnd.choice([0, 3, 7, "5", {"boot": "b1", "id": 3}, {"boot": None, "id": 5}, {"boot": "a b/\u00e9?&", "id": 2}, {"id": "x"}, {"boot": 7, "id": 1}]) for k in IDS + ["gone"] if rnd.random() < .7}
    run(f"events {i}", "agent_events", {"agent_events": state}, replies, "", agents)

RULES = ["Host(`a.example.com`)", "Host(`*.x.test`) || Host(`b.example.com`)", "!Host(`no.test`) && Host(`c.example.com`)", "HostRegexp(`.+`)", "PathPrefix(`/x`)", "Host(`{sub}.test`)", "Host(`tm.example.com`)", "", None]
RESULTS = [{"ok": True, "latency_ms": 12, "status_code": 200}, {"ok": True, "latency_ms": 0, "status_code": 302, "unverified": True, "note": i18n.lazy_gettext("The proxy redirected to %(host)s before reaching the backend, and the backend has no address to check", host="login.test")},
           {"ok": True, "latency_ms": 3, "status_code": 200, "via_target": True}, {"ok": False, "error": i18n.lazy_pgettext("check failure", "connection refused"), "latency_ms": None},
           {"ok": False, "latency_ms": 9, "status_code": 502, "error": i18n.lazy_gettext("The proxy answered %(code)s, the backend is not reachable", code=502)}, {"ok": False, "error": "odd text", "latency_ms": None}, {"ok": False, "error": "", "latency_ms": None}]
STATUS = [{"http://1": "UP", "http://2": "UP"}, {"http://1": "UP", "http://2": "DOWN"}, {"http://1": "DOWN"}, {}, None, {"http://1": "up"}]


def route(n):
    out = {"id": rnd.choice([f"r{n}", f"dyn.yml::r{n}", f"r{n}@docker"]), "name": rnd.choice([f"r{n}", f"r{n}", "", f"r{n}@docker", "\u00e9 %(x)s"]), "protocol": rnd.choice(["http"] * 8 + ["tcp"]), "rule": rnd.choice(RULES[:3] * 4 + RULES),
           "tls": rnd.choice([True, False, None, {"certResolver": "le"}]), "service_name": rnd.choice(["s1", "s2@file", "s3@docker", "api@internal", "", None]),
           "target": rnd.choice(["http://10.0.0.1:80", "h2c://x", "", None, "10.0.0.2:22"])}
    if rnd.random() < .2:
        out["liveRule"] = rnd.choice(RULES)
    if rnd.random() < .15:
        out["enabled"] = rnd.random() < .5
    if rnd.random() < .25:
        out["servers"] = rnd.choice([["http://10.0.0.1", "http://10.0.0.2"], ["http://10.0.0.1"], ["http://10.0.0.3", "http://10.0.0.4", "tcp://x"], [], ["http://10.0.0.5", "http://10.0.0.6", "http://10.0.0.7"]])
    if rnd.random() < .05:
        del out[rnd.choice(["id", "protocol", "name"])]
    return out


for i in range(900):
    agents = fleet()
    down = rnd.random() < .25
    scripts, verdicts = {}, {f"http://10.0.0.{n}": rnd.choice(["up", "up", "down", "unknown"] if n > 2 else ["up", "down"]) for n in range(1, 8)}
    refused = [u for u in ("https://b.example.com", "http://b.example.com") if rnd.random() < .1]
    sources = []
    for a in [None] + agents:
        if rnd.random() < .1:
            continue
        rows = [route(n) for n in range(rnd.choice([0, 1, 2, 3, 6, 8, 14, 20]))] + rnd.choice([[], [], [None, "x", {}]])
        svcs = [{"name": n, "loadBalancer": rnd.choice([{"healthCheck": {"path": "/"}}, {"healthCheck": {"path": "/"}}, {}, None]), "serverStatus": rnd.choice(STATUS)} for n in ("s1@file", "s2@file", "s3@docker") if rnd.random() < .4]
        links = {r["id"]: rnd.choice([{"url": "https://link.test/x"}, {"url": "https://link.test", "link_disabled": True}, {"url": "HTTP://Up.test"}, {}]) for r in rows if isinstance(r, dict) and "id" in r and rnd.random() < .15}
        sources.append({"id": a["id"] if a else "host", "name": a["name"] if a else "", "apps": rows, "services": rnd.choice([svcs, {"http": svcs}]) if a else {"http": svcs}, "links": links})

    def probe(url, fallback, verify_backend=True):
        key = f"{url}|{fallback}|{verify_backend}"
        if key not in scripts:
            scripts[key] = rnd.choice(RESULTS[3:] if down else RESULTS)
        return scripts[key]

    reachability.ssrf_ok = lambda url: url not in refused
    reachability.backend_state = lambda url: verdicts[url]

    class Serial:
        def __init__(self, max_workers=None):
            pass

        def __enter__(self):
            return self

        def __exit__(self, *a):
            return False

        map = staticmethod(map)

    route_health.ThreadPoolExecutor = reachability.ThreadPoolExecutor = Serial
    CHECKS["routes"] = ("routes", 60, lambda: route_health.check(lambda: [(s["id"], s["name"], s["apps"], s["services"]) for s in sources], now=NOW, probe=probe, overrides_for=lambda server: next(s["links"] for s in sources if s["id"] == server)))
    before = {}
    crowd, flood = rnd.random() < .3, rnd.random() < .2
    if flood:
        crowd = True
        for s in sources:
            s["apps"] = [{"id": f"f{n}", "name": rnd.choice(["Zoo", "alpha", "\u00e9"]) + str(n), "protocol": "http", "rule": "Host(`a.example.com`)"} for n in range(rnd.choice([5, 6, 9]))] + ([route(50)] if rnd.random() < .4 else [])
            s["services"], s["links"] = {"http": []}, {}
    for s in sources + [{"id": "gone", "apps": [{"id": "x"}]}, {"id": "a1", "apps": [{"id": "old"}]}]:
        for r in s["apps"]:
            if isinstance(r, dict) and r.get("id") and (flood or rnd.random() < .6):
                before[f"{s['id']}|{r['id']}"] = {"state": rnd.choice(["pending", "down"]), "fails": 1} if crowd and not (flood and i % 3 == 0) else {"state": "down"} if flood else rnd.choice([{"state": "down", "fails": 2, "name": "n", "last": {"at": 5}}, {"state": "down", "fails": 7}, {"state": "up", "fails": 0, "last": {"state": "up", "at": 7}}, {"state": "pending", "fails": 1}, {"state": "pending", "fails": 1},
                                                             {"state": "degraded", "fails": 0}, {"state": "up"}, 5, None, {}])
    meta = rnd.choice([{}, {}, {"last_run": NOW - 300}, {"last_run": NOW - 900, "enabled": False}, {"last_run": NOW - 299}, {"last_run": NOW - 59}, {"last_run": "x", "checked_at": 5}, 7])
    settings = pick(("domains: [example.com]\n", 8), ("route_check_enabled: false\n", 1), ("route_check_interval: 60\n", 1), ("route_check_interval: 900\n", 1), ("route_check_interval: 77\n", 1)) + rnd.choice(["", "", "self_route: {domain: TM.example.com, service_url: x}\n"])
    run(f"routes {i}", "routes", {"routes": before, "routes_meta": meta}, {}, settings, agents,
        routes=lambda: {"sources": sources, "probes": {k: {f: i18n.to_stored(v) for f, v in r.items()} for k, r in scripts.items()}, "servers": verdicts, "refused": refused})

blob = json.dumps({"now": NOW, "cases": cases}, indent=0).encode() + b"\n"
target = HERE / "checks.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_bytes(gzip.compress(blob, mtime=0))
print(len(cases), "checks,", sum(len(c["raised"]) for c in cases), "notifications")
