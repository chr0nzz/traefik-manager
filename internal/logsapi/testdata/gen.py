import gzip
import io
import json
import os
import shutil
import sys
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-logsapi-"
os.environ["TM_VIEWS_SECRET_KEY"] = "logsapi-corpus-secret-key-0123456789abcd"
sys.path[:0] = [str(HERE.parents[1] / "viewtest"), str(HERE.parents[1] / "geoip" / "testdata")]

import harness  # noqa: E402
import mmdb  # noqa: E402
from harness import BASE, CFG, J, NOW, OTP_KEY, OUTBOUND, ROOT, SETTINGS, TMP, jb, run  # noqa: E402

from core import env, geoip, monitoring_paths  # noqa: E402
from core import settings as settings_mod  # noqa: E402

C = str(CFG)
STAMP = 1766000000
env.BACKUP_DIR = C + "/backups"
geoip.time = type("T", (), {"gmtime": staticmethod(lambda t=None: __import__("time").gmtime(NOW if t is None or t > STAMP else t)), "strftime": staticmethod(__import__("time").strftime)})
TREE = []
_orig_reset = harness.reset
DB = mmdb.build()
PEM = "-----BEGIN PRIVATE KEY-----\nc2VjcmV0\n-----END PRIVATE KEY-----\n"


def _reset(spec, rates=None):
    for p in CFG.iterdir():
        if p.is_symlink():
            p.unlink()
    _orig_reset(spec, rates)
    for e in TREE:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        if e.get("dir"):
            p.mkdir(exist_ok=True)
        elif e.get("link"):
            os.symlink(e["link"].replace("<CFG>", C), p)
        else:
            p.write_bytes(e["file"].encode("latin-1") if e.get("latin1") else e["file"].replace("<CFG>", C).encode())
            os.utime(p, (STAMP, STAMP))
    for e in TREE:
        if e.get("mode"):
            os.chmod(CFG / e["path"], e["mode"])
    env.CONFIG_PATHS = [C + "/dynamic.yml"]
    env.READ_PATHS = []
    for kind in ("acme", "log", "static"):
        env.set_settings_paths(kind, "")
    settings_mod._refused.clear()
    settings_mod._refused_logged.clear()
    monitoring_paths._named_cache.clear()
    monitoring_paths._database_cache.clear()
    geoip._geoip_state.update(reader=None, path=None, mtime=None)
    geoip._geoip_cache.clear()


harness.reset = _reset
LINE = '10.0.0.%d - - [22/Dec/2026:10:00:00 +0000] "GET /%d HTTP/1.1" 200 5 "-" "-" 1 "a@file" "http://b" 1ms\n'
LOG = "".join(LINE % (i % 250, i) for i in range(1300))
SETTINGS.clear()


def setting(name, yaml="", env_vars=None, base=BASE):
    e = {"ACCESS_LOG_PATH": "", "GEOIP_DB_PATH": "", "ACME_JSON_PATH": "", "STATIC_CONFIG_PATH": ""}
    e.update({k: v.replace("<CFG>", C) for k, v in (env_vars or {}).items()})
    SETTINGS[name] = {"yaml": base + yaml.replace("<CFG>", C), "env": e}


setting("log", "access_log_path: <CFG>/logs/access.log\n")
setting("log-spaces", "access_log_path: '  <CFG>/logs/access.log '\n")
setting("log-env", env_vars={"ACCESS_LOG_PATH": "<CFG>/logs/access.log"})
setting("log-env-rel", env_vars={"ACCESS_LOG_PATH": "nowhere/access.log"})
setting("log-unset")
setting("log-store", "access_log_path: <CFG>/data/store.json\n")
setting("log-own", "access_log_path: <CFG>/manager.yml\n")
setting("log-named", "access_log_path: <CFG>/certs/a.key\n")
setting("log-dir", "access_log_path: <CFG>/logs\n")
setting("log-env-dir", env_vars={"ACCESS_LOG_PATH": "<CFG>/logs"})
setting("log-env-store", "access_log_path: <CFG>/data/store.json\n", {"ACCESS_LOG_PATH": "<CFG>/data/store.json"})
setting("steps-small", "access_log_path: <CFG>/logs/access.log\nlog_line_steps: [1, 2, 3, 4]\n")
setting("steps-big", "access_log_path: <CFG>/logs/access.log\nlog_line_steps: [1, 2, 3, 1200]\n")
setting("steps-bad", "access_log_path: <CFG>/logs/access.log\nlog_line_steps: x\n")
setting("steps-env", "access_log_path: <CFG>/logs/access.log\n", {"LOG_LINE_STEPS": "1,2,3,1100"})
setting("log-off", "access_log_path: <CFG>/logs/access.log\n", base=BASE.replace("auth_enabled: true", "auth_enabled: false"))
setting("defaults", "access_log_path: <CFG>/logs/access.log\ngeoip_enabled: true\nroute_check_interval: .inf\n", {"AUTH_ENABLED": "false"})
setting("geo", "geoip_enabled: true\n")
setting("geo-path", "geoip_enabled: true\ngeoip_db_path: <CFG>/geo/db.mmdb\n")
setting("geo-env", "geoip_enabled: true\n", {"GEOIP_DB_PATH": " <CFG>/geo/db.mmdb "})
setting("geo-refused", "geoip_enabled: true\ngeoip_db_path: <CFG>/manager.yml\n")
setting("geo-refused-env", "geoip_enabled: true\ngeoip_db_path: <CFG>/.otp_key\n", {"GEOIP_DB_PATH": "<CFG>/geo/db.mmdb"})
setting("geo-off")
setting("geo-off-path", "geoip_db_path: <CFG>/geo/db.mmdb\n")
setting("geo-text", "geoip_enabled: true\n", {"GEOIP_DB_PATH": "<CFG>/geo/text.mmdb"})
setting("geo-dir", "geoip_enabled: true\n", {"GEOIP_DB_PATH": "<CFG>/geo"})
CALLERS = ("anon", "badkey", "session", "key", "session-nocsrf", "german")
STORE = json.dumps({"le": {"Account": {"PrivateKey": "c2VjcmV0"}}}, indent=1)
FILES = {
    "logs": [{"path": "logs/access.log", "file": LOG}],
    "none": [], "empty": [{"path": "logs/access.log", "file": ""}],
    "hostile": [{"path": "logs/access.log", "latin1": True, "file": '</script><img src=x>\n\x1b[31mred\n\x00nul\x07\n"q\\"\n\x7f\n\xff\xc3\x28 bad\n\xc3\xbc\xe2\x82\xac\xf0\x9f\x98\x80\n  left  \n\n\r\n'}],
    "locked": [{"path": "logs/access.log", "file": LOG, "mode": 0o200}],
    "link": [{"path": "real.log", "file": "linked\n"}, {"path": "logs", "dir": True}, {"path": "logs/access.log", "link": "<CFG>/real.log"}],
    "link-store": [{"path": "data/store.json", "file": STORE}, {"path": "logs", "dir": True}, {"path": "logs/access.log", "link": "<CFG>/data/store.json"}],
    "as-dir": [{"path": "logs/access.log", "dir": True}],
    "secrets": [{"path": "data/store.json", "file": STORE}, {"path": "certs/a.key", "file": "x"}, {"path": "logs", "dir": True},
                {"path": "dynamic.yml", "file": "tls:\n  certificates:\n    - keyFile: <CFG>/certs/a.key\n"}],
}
GEO = [{"path": "geo/db.mmdb", "file": DB.decode("latin-1"), "latin1": True}, {"path": "geoip/dbip-country-lite.mmdb", "file": mmdb.build({"8.8.8.0/24": mmdb.country("US", "Own")}).decode("latin-1"), "latin1": True},
       {"path": "geo/text.mmdb", "file": "hello"}, {"path": "logs/access.log", "file": "x\n"}, {"path": "data/key.pem", "file": PEM}]
L = "/api/traefik/logs"
CASES = []


def add(name, method, path, settings, tree, callers=("session",), body=None, ctype=None, rates=None):
    CASES.append((name, method, path, settings, tree, callers, body, ctype, rates))


add("callers", "GET", L + "?lines=3", ("log", "log-off"), FILES["logs"], CALLERS)
add("head", "HEAD", L, ("log",), FILES["logs"])
for q in ("", "?lines=", "?lines=1", "?lines=0", "?lines=-5", "?lines=abc", "?lines=2.5", "?lines=%202%20", "?lines=%2B2", "?lines=2&lines=3", "?lines=999999999", "?lines=99999999999999999999999",
          "?lines=-99999999999999999999999", "?lines=1_0", "?lines=%D9%A3", "?lines=0x5", "?other=1", "?lines=1200", "?lines=1000"):
    add(f"lines{q}", "GET", L + q, ("log",), FILES["logs"])
add("lines-bad-utf8", "GET", L + "?lines=%ff", ("log",), FILES["logs"])
add("lines-semicolon", "GET", L + "?a;lines=2", ("log",), FILES["logs"])
for s in ("steps-small", "steps-big", "steps-bad", "steps-env"):
    add("steps", "GET", L + "?lines=5000", (s,), FILES["logs"])
for n, tree in FILES.items():
    add(f"file-{n}", "GET", L + "?lines=4", ("log", "log-spaces", "log-env", "log-env-rel", "log-unset", "log-store", "log-own", "log-named", "log-dir", "log-env-dir", "log-env-store"), tree,
        ("session", "german") if n in ("none", "secrets", "logs") else ("session",))
add("defaults", "GET", L, ("defaults",), FILES["logs"])

GS, GL, GP = "/api/geoip/status", "/api/geoip/lookup", "/api/settings/geoip"
ALL_GEO = ("geo", "geo-path", "geo-env", "geo-refused", "geo-refused-env", "geo-off", "geo-off-path", "geo-text", "geo-dir")
add("status-callers", "GET", GS, ("geo-path",), GEO, CALLERS)
add("status", "GET", GS, ALL_GEO, GEO)
add("status-none", "GET", GS, ALL_GEO, [])
add("status-defaults", "GET", GS, ("defaults",), GEO)
IPS = ["8.8.8.8", " 1.1.1.1 ", "8.8.8.8", "", None, False, True, ["1.1.1.1"], {"a": 1}, "2001:db8::1", "192.0.2.1", "192.0.2.200", "198.51.100.1", "203.0.113.1", "203.0.113.200", "x", "10.0.0.1", "::ffff:8.8.8.8"]
for agg in ({}, {"aggregate": True}, {"aggregate": 0}, {"aggregate": "no"}):
    add(f"lookup-{jb(agg)}", "POST", GL, ALL_GEO, GEO, body=jb({"ips": IPS, **agg}), ctype=J)
    add(f"lookup-none-{jb(agg)}", "POST", GL, ("geo", "geo-off"), [], body=jb({"ips": IPS, **agg}), ctype=J)
add("lookup-callers", "POST", GL, ("geo-path",), GEO, CALLERS, body=jb({"ips": ["8.8.8.8"]}), ctype=J)
for n, (body, ctype, only_on) in {"empty": ("", J, False), "none": (None, None, False), "text": ("x", "text/plain", False), "broken": ("{", J, False), "null": ("null", J, False), "zero": ("0", J, False),
                              "empty-list": ("[]", J, False), "list": ("[1]", J, True), "string": ('"x"', J, True), "ips-text": ('{"ips": "8.8.8.8"}', J, False), "ips-dict": ('{"ips": {"8.8.8.8": 1}}', J, False),
                              "ips-null": ('{"ips": null}', J, False), "nan": ('{"ips": [NaN]}', J, True), "loose": ('{"ips": ["134744072"]}', J, True), "float": ('{"ips": [5.5]}', J, True), "zone": ('{"ips": ["2001:db8::1%x"]}', J, True)}.items():
    add(f"lookup-body-{n}", "POST", GL, ("geo-path",), GEO, body=body, ctype=ctype)
    if not only_on:
        add(f"lookup-off-{n}", "POST", GL, ("geo-off",), GEO, body=body, ctype=ctype)

add("save-callers", "POST", GP, ("geo-off",), GEO, CALLERS, body=jb({"geoip_enabled": True, "geoip_db_path": "<CFG>/geo/db.mmdb"}), ctype=J)
for n, data in {"on": {"geoip_enabled": True}, "off": {"geoip_enabled": False}, "text": {"geoip_enabled": "no"}, "null": {"geoip_enabled": None}, "nothing": {}, "clear": {"geoip_db_path": ""}, "spaces": {"geoip_db_path": "  "},
                "good": {"geoip_db_path": " <CFG>/geo/db.mmdb "}, "new": {"geoip_db_path": "<CFG>/geo/new.mmdb"}, "own-dir": {"geoip_db_path": "<CFG>/geoip/dbip-country-lite.mmdb"}, "own": {"geoip_db_path": "<CFG>/manager.yml"},
                "otp": {"geoip_db_path": "<CFG>/.otp_key"}, "log": {"geoip_db_path": "<CFG>/logs/access.log"}, "key": {"geoip_db_path": "<CFG>/data/key.pem"}, "text-db": {"geoip_db_path": "<CFG>/geo/text.mmdb"},
                "backup": {"geoip_db_path": "<CFG>/backups/x.mmdb"}, "etc": {"geoip_db_path": "/etc/x.mmdb"}, "proc": {"geoip_db_path": "/proc/x.mmdb"}, "dir": {"geoip_db_path": "<CFG>/geo"}, "int": {"geoip_db_path": 5},
                "path-null": {"geoip_db_path": None}, "both": {"geoip_enabled": 1, "geoip_db_path": "<CFG>/geo/db.mmdb", "x": 1}}.items():
    add(f"save-{n}", "POST", GP, ("geo-off", "geo-path", "geo-refused", "geo-env"), GEO, ("session", "german") if n in ("own", "text-db") else ("session",), body=jb(data), ctype=J)
add("save-nul", "POST", GP, ("geo",), GEO, body='{"geoip_db_path": "/x\\u0000.mmdb"}', ctype=J)
for n, (body, ctype, _) in {"empty": ("", J, False), "broken": ("{", J, False), "text": ("x", "text/plain", False), "list": ("[1]", J, False), "string": ('"x"', J, False), "number": ("5", J, False), "nan": ('{"a": NaN}', J, True)}.items():
    add(f"save-body-{n}", "POST", GP, ("geo-path",), GEO, body=body, ctype=ctype)

U = "/api/geoip/update"
OUT = {"now": "https://download.db-ip.com/free/dbip-country-lite-2025-12.mmdb.gz", "before": "https://download.db-ip.com/free/dbip-country-lite-2025-11.mmdb.gz"}
PACKED = gzip.compress(DB, mtime=0).decode("latin-1")
SCRIPTS = {"good": {"now": (200, PACKED)}, "before": {"now": (404, ""), "before": (200, PACKED)}, "none": {}, "e500": {"now": (500, "x"), "before": (503, "x")}, "empty": {"now": (404, ""), "before": (200, gzip.compress(b"", mtime=0).decode("latin-1"))}}


class _Stream:
    def __init__(self, status, body):
        self.status_code, self.body = status, body.encode("latin-1")

    def iter_content(self, chunk_size):
        for i in range(0, len(self.body), 1000):
            yield self.body[i:i + 1000]


def _fake_get(url, **kw):
    assert kw == {"timeout": 90, "stream": True}
    OUTBOUND["sent"].append(url)
    for k, target in OUT.items():
        if target == url and k in OUTBOUND["script"]:
            return _Stream(*OUTBOUND["script"][k])
    return _Stream(404, "")


geoip.http_ua = type("H", (), {"get": staticmethod(_fake_get)})
add("update-callers", "POST", U, ("geo-path",), GEO, CALLERS)
for s in SCRIPTS:
    add(f"update-{s}", "POST", U, ("geo", "geo-path", "geo-env", "geo-refused", "geo-off"), GEO if s != "good" else [e for e in GEO if e["path"] != "geoip/dbip-country-lite.mmdb"])
RATE = {"LIMITS:LIMITER/%s/api_geoip_update/6/1/hour": 6}

cases = []
for name, method, path, names, tree, callers, body, ctype, rates in CASES:
    for s in names:
        for caller in callers:
            TREE[:] = tree
            script = SCRIPTS[name.split("-", 1)[1]] if name.startswith("update-") and name != "update-callers" else SCRIPTS["good"]
            OUTBOUND["script"], OUTBOUND["sent"] = script, []
            real = body.replace("<CFG>", C) if isinstance(body, str) else body
            r = run(s, caller, (name, method, path, real, ctype))
            for e in tree:
                if e.get("mode"):
                    os.chmod(CFG / e["path"], 0o644)
            r["body"] = body
            r["body_cfg"] = isinstance(body, str)
            r["geo_tree"], r["downloads"] = tree, {"script": {OUT[k]: v for k, v in script.items()}, "sent": r.pop("sent")}
            r["outbound"] = None
            r["cfg"] = True
            r["database"] = {}
            for f in ("geo/db.mmdb", "geoip/dbip-country-lite.mmdb"):
                p = CFG / f
                r["database"][f] = None if not p.exists() else "new" if p.stat().st_mtime != STAMP else "same"
            r["resp_body"] = r["resp_body"].replace(C, "<CFG>")
            r["logs"] = [[lvl, msg.replace(C, "<CFG>")] for lvl, msg in r["logs"]]
            cases.append(r)
OUTBOUND.clear()
meta = {"dns": {}, "new_password": "", "env": {"TRAEFIK_API_URL": os.environ["TRAEFIK_API_URL"], "BACKUP_DIR": "<CFG>/backups", "CONFIG_PATHS": "<CFG>/dynamic.yml"}, "now": NOW, "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY,
        "settings": {k: {"yaml": v["yaml"].replace(C, "<TMP>/config"), "env": {a: b.replace(C, "<CFG>") for a, b in v["env"].items()}} for k, v in SETTINGS.items()}, "inactivity_minutes": 30,
        "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
if problems := harness.mark(cases, HERE, "views", draft=True):
    sys.exit("\n".join(problems[:20]))
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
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
