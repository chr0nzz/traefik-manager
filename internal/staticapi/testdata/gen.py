import gzip
import json
import os
import re
import shutil
import sys
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-staticapi-"
os.environ["TM_VIEWS_SECRET_KEY"] = "staticapi-corpus-secret-key-0123456789abc"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import BASE, CFG, J, NOW, OTP_KEY, OUTBOUND, SETTINGS, TMP, run  # noqa: E402

import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

from core import docker_api, env as env_mod, settings as settings_mod  # noqa: E402

C = str(CFG)
env_mod.BACKUP_DIR = str(CFG / "backups")
os.umask(0o022)
TREE = []
VARS = ("RESTART_METHOD", "TRAEFIK_CONTAINER", "SIGNAL_FILE_PATH", "DOCKER_HOST", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH",
        "STATIC_CONFIG_PATH", "RESTART_LIMIT", "RESTART_TOTAL_LIMIT", "TM_TRAEFIK_LABELS")
_orig_reset = harness.reset


def _clear(path):
    for p in path.iterdir():
        if p.name in (".secret_key", ".otp_key"):
            continue
        if p.is_symlink() or p.is_file():
            p.unlink()
        else:
            os.chmod(p, 0o755)
            shutil.rmtree(p)


def _reset(spec, rates=None):
    _clear(CFG)
    (CFG / "dynamic.yml").write_text("http:\n  routers: {}\n")
    for k in VARS:
        os.environ.pop(k, None)
    _orig_reset(spec, rates)
    for e in TREE:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        if e.get("dir"):
            p.mkdir(parents=True, exist_ok=True)
        elif e.get("link") is not None:
            os.symlink(e["link"].replace("<CFG>", C), p)
        elif "file" in e:
            p.write_text(e["file"])
    for e in reversed(TREE):
        if e.get("mode"):
            os.chmod(CFG / e["path"], e["mode"])
    env_mod.RESTART_LIMIT = env_mod.failure_limit("RESTART_LIMIT", env_mod.DEFAULT_RESTART_LIMIT)
    env_mod.RESTART_TOTAL_LIMIT = env_mod.failure_limit("RESTART_TOTAL_LIMIT", env_mod.DEFAULT_RESTART_TOTAL_LIMIT)
    docker_api._open_proxy.update(at=0.0, host="", open=False)
    settings_mod._refused.clear()
    settings_mod._refused_logged.clear()


harness.reset = _reset
RAISE = {"refused": lambda: requests.exceptions.ConnectionError("refused"),
         "timeout": lambda: requests.exceptions.ReadTimeout("timed out")}
SENT_HEADERS = ("Content-Type", "Authorization")


def _fake_send(self, request, **kw):
    docker = "/containers/" in request.url or request.url.endswith("/version")
    url = request.url.replace("http+docker://", "http://")
    OUTBOUND["sent"].append({"method": request.method, "url": url, "body": None,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": True, "timeout": 0 if docker else kw.get("timeout")})
    spec = OUTBOUND["script"].get(f"{request.method} {url}", OUTBOUND["script"].get(url))
    if spec and spec.get("raise"):
        raise RAISE[spec["raise"]]()
    r = requests.Response()
    r.url, r.request = url, request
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
RETRY = {}


@harness.tm.app.after_request
def _keep_retry(resp):
    RETRY["after"] = resp.headers.get("Retry-After") or ""
    return resp


URL = "http://traefik:8080"
OVERVIEW = URL + "/api/overview"
PROXY = "tcp://docker-proxy:2375"
D = "http://docker-proxy:2375"
L = "http://localhost"
SETTINGS.clear()
ENVS = {}


def setting(yaml="", **env):
    key = json.dumps([yaml, sorted(env.items())])
    if key not in ENVS:
        ENVS[key] = f"s{len(ENVS)}"
        SETTINGS[ENVS[key]] = {"yaml": BASE + f"traefik_api_url: {URL}\n" + yaml.replace("<CFG>", C),
                               "env": {k: v.replace("<CFG>", C) for k, v in env.items()}}
    return ENVS[key]


def ok(body="", status=200, **kw):
    return {"status": status, "body": body, "headers": {"Content-Type": "application/json"}, **kw}


def docker(base=D, name="traefik", version=None, restart=None, inspect=None, listing=None, api="1.44"):
    out = {f"GET {base}/version": version or ok(json.dumps({"ApiVersion": api}))}
    if restart is not None:
        out[f"POST {base}/v{api}/containers/{name}/restart?t=10"] = restart
    if inspect is not None:
        out[f"GET {base}/v{api}/containers/{name}/json"] = inspect
    if listing is not None:
        out[f"GET {base}/v{api}/containers/json?limit=1&all=0&size=0&trunc_cmd=0"] = listing
    return out


REFUSED = ok('{"message": "refused"}', 403, reason="Forbidden")
MISSING = ok('{"message": "No such container"}', 404, reason="Not Found")
BROKEN = ok('{"message": "boom"}', 500, reason="Internal Server Error")
DONE = ok("", 204, reason="No Content")
UP = {OVERVIEW: ok('{"http": {}}')}
cases = []
GO_LEAVES = set()


def add(name, path, st, method="GET", caller="session", script=None, tree=(), rates=None, body=None):
    TREE[:] = tree
    OUTBOUND["script"], OUTBOUND["sent"] = script or {}, []
    RETRY.clear()
    got = run(st, caller, (name, method, path, body, J if body is not None else None), rates)
    got["tree"] = [dict(e) for e in tree]
    got["cfg"] = True
    got["retry_after"] = RETRY.get("after", "")
    got["resp_body"] = got["resp_body"].replace(C, "<CFG>")
    got["logs"] = [[lv, re.sub(r"(?s)^(Docker restart failed|Signal file write failed): .*", r"\1", m).replace(C, "<CFG>")]
                   for lv, m in got["logs"]]
    sig = CFG / "signals"
    got["after_tree"] = snapshot() if sig.exists() or any("signals" in e["path"] for e in tree) else None
    for e in tree:
        if e.get("mode"):
            os.chmod(CFG / e["path"], 0o755)
    cases.append(got)
    return got


def snapshot():
    out = {}
    skip = {".secret_key", ".otp_key", "notifications.yml", ".rate_limits.json", "manager.yml"}
    for root, dirs, names in os.walk(C):
        rel = os.path.relpath(root, C)
        rel = "" if rel == "." else rel + "/"
        if rel == "":
            dirs[:] = [d for d in dirs if d != ".locks"]
        for d in dirs:
            out[rel + d + "/"] = "dir:%o" % (os.lstat(os.path.join(root, d)).st_mode & 0o777)
        for n in names:
            if (rel == "" and (n in skip or n == "dynamic.yml")) or n.endswith(".lock"):
                continue
            p = os.path.join(root, n)
            with open(p, encoding="utf-8") as fh:
                out[rel + n] = "%o:" % (os.lstat(p).st_mode & 0o777) + fh.read().replace(C, "<CFG>")
    return out


RESTART = "/api/static/restart"
ANSWERS = {"done": DONE, "ok": ok("{}"), "refused": REFUSED, "missing": MISSING, "broken": BROKEN, "down": {"raise": "refused"},
           "slow": {"raise": "timeout"}, "conflict": ok("", 409, reason="Conflict"), "empty403": ok("", 403)}
VERSIONS = {"refused": REFUSED, "broken": BROKEN, "down": {"raise": "refused"}, "no-key": ok("{}"), "list": ok("[]"),
            "text": ok("<html>"), "old": ok('{"ApiVersion": "1.12"}'), "number": ok('{"ApiVersion": 1.44}'), "empty": ok("")}
for method in (None, "proxy", "PROXY", "socket"):
    env = {"DOCKER_HOST": PROXY}
    if method is not None:
        env["RESTART_METHOD"] = method
    for aname, answer in ANSWERS.items():
        add(f"restart-{aname}", RESTART, setting(**env), "POST", script=docker(restart=answer))
    for vname, answer in VERSIONS.items():
        add(f"restart-version-{vname}", RESTART, setting(**env), "POST", script=docker(version=answer, restart=DONE))
for api in ("1.24", "1.41", "1.52"):
    add(f"restart-api-{api}", RESTART, setting(DOCKER_HOST=PROXY), "POST", script=docker(api=api, restart=DONE))
for host, base in ((None, L), ("", L), ("unix:///var/run/docker.sock", L), ("unix:///run/podman/podman.sock", L), ("unix://", L),
                   ("unix://var/run/docker.sock", L), ("http+unix:///a/b.sock", L), (" " + PROXY + " ", D), (PROXY + "/", D),
                   ("http://docker-proxy:2375", D), ("tcp://10.9.8.7:2375", "http://10.9.8.7:2375"),
                   ("tcp://docker-proxy:2375/sub", D + "/sub"), ("TCP://docker-proxy:2375", D), ("docker-proxy:2375", D),
                   ("10.0.0.1:2375", "http://10.0.0.1:2375"), ("[::1]:2375", "http://[::1]:2375"), ("https://h:2376", "https://h:2376"),
                   ("https://docker-proxy:2376/sub/", "https://docker-proxy:2376/sub")):
    env = {} if host is None else {"DOCKER_HOST": host}
    for method in ("proxy", "socket"):
        for aname in ("done", "refused", "missing"):
            add(f"restart-host-{aname}", RESTART, setting(RESTART_METHOD=method, **env), "POST",
                script=docker(base=base, restart=ANSWERS[aname]))
        add("status-host", "/api/static/status", setting(RESTART_METHOD=method, **env), script={**UP, **docker(base=base, listing=ok("[]"))})
    add("runtime-host", "/api/traefik/runtime", setting(RESTART_METHOD="poison-pill", **env), script=docker(base=base, inspect=ok("{}")))
for i, host in enumerate(("ssh://u@h", "https://h", "tcp://h", "tcp://u:p@h:1", "fd://", "tcp://h:1/?q")):
    if host.startswith("ssh"):
        continue
    for path, m in ((RESTART, "POST"), ("/api/static/status", "GET"), ("/api/traefik/runtime", "GET")):
        add(f"left-host-{i}", path, setting(DOCKER_HOST=host), m, script=UP)
for name in ("edge", "traefik.1", "a b", "tr\u00e4fik", "x?y", "it's", 'say "hi"', "back\\slash"):
    quoted = requests.utils.quote(name, safe="/:")
    for aname in ("done", "missing"):
        add(f"restart-name-{aname}", RESTART, setting(DOCKER_HOST=PROXY, TRAEFIK_CONTAINER=name), "POST",
            script=docker(name=quoted, restart=ANSWERS[aname]))
    add("status-name", "/api/static/status", setting(DOCKER_HOST=PROXY, TRAEFIK_CONTAINER=name), script={**UP, **docker()})
    add("runtime-name", "/api/traefik/runtime", setting(DOCKER_HOST=PROXY, TRAEFIK_CONTAINER=name, RESTART_METHOD="poison-pill"),
        script=docker(name=quoted, inspect=ok("{}")))
add("restart-name-empty", RESTART, setting(DOCKER_HOST=PROXY, TRAEFIK_CONTAINER=""), "POST", script=docker(restart=DONE))
for method in ("", "Magic", "it's", " proxy", "none"):
    add("restart-unknown", RESTART, setting(DOCKER_HOST=PROXY, RESTART_METHOD=method), "POST")
    add("status-unknown", "/api/static/status", setting(DOCKER_HOST=PROXY, RESTART_METHOD=method), script=UP)
    add("runtime-unknown", "/api/traefik/runtime", setting(DOCKER_HOST=PROXY, RESTART_METHOD=method))

SIG = {"RESTART_METHOD": "poison-pill", "DOCKER_HOST": PROXY, "SIGNAL_FILE_PATH": "<CFG>/signals/restart.sig"}
for tname, tree in (("new", []), ("dir", [{"path": "signals", "dir": True}]),
                    ("old", [{"path": "signals/restart.sig", "file": "restart"}]),
                    ("is-dir", [{"path": "signals/restart.sig", "dir": True}]),
                    ("file-parent", [{"path": "signals", "file": "x"}]),
                    ("locked", [{"path": "signals", "dir": True}, {"path": "signals", "mode": 0o555}])):
    for caller in ("session", "german"):
        add(f"signal-{tname}", RESTART, setting(**SIG), "POST", caller=caller, tree=tree)
add("signal-deep", RESTART, setting(**{**SIG, "SIGNAL_FILE_PATH": "<CFG>/signals/a/b/r.sig"}), "POST")
add("signal-bare", RESTART, setting(**{**SIG, "SIGNAL_FILE_PATH": "restart.sig"}), "POST")
add("signal-empty", RESTART, setting(**{**SIG, "SIGNAL_FILE_PATH": ""}), "POST")

LISTS = {"open": ok("[]"), "closed": REFUSED, "missing": MISSING, "down": {"raise": "refused"}, "text": ok("<html>"), "empty": ok("")}
for method in ("proxy", "socket", "poison-pill"):
    for lname, listing in LISTS.items():
        add(f"status-list-{lname}", "/api/static/status", setting(DOCKER_HOST=PROXY, RESTART_METHOD=method),
            script={**UP, **docker(listing=listing)})
        add(f"runtime-list-{lname}", "/api/traefik/runtime", setting(DOCKER_HOST=PROXY, RESTART_METHOD=method),
            script=docker(listing=listing, inspect=MISSING))
for iname, answer in {**ANSWERS, "text": ok("<html>")}.items():
    add(f"runtime-inspect-{iname}", "/api/traefik/runtime", setting(DOCKER_HOST=PROXY, RESTART_METHOD="poison-pill"),
        script=docker(inspect=answer))
for vname, answer in VERSIONS.items():
    add(f"runtime-version-{vname}", "/api/traefik/runtime", setting(DOCKER_HOST=PROXY, RESTART_METHOD="poison-pill"),
        script=docker(version=answer, inspect=ok("{}")))
    add(f"status-version-{vname}", "/api/static/status", setting(DOCKER_HOST=PROXY), script={**UP, **docker(version=answer, listing=ok("[]"))})
for oname, answer in {"down": {"raise": "refused"}, "e500": ok("", 500), "null": ok("null"), "text": ok("x"), "list": ok("[]"),
                      "moved": ok("", 302), "false": ok("false")}.items():
    add(f"status-overview-{oname}", "/api/static/status", setting(DOCKER_HOST=PROXY), script={OVERVIEW: answer, **docker()})
add("status-overview-nan", "/api/static/status", setting(DOCKER_HOST=PROXY), script={OVERVIEW: ok("[NaN]"), **docker()})

T = [{"path": "traefik.yml", "file": "api: {}\n"}]
PATHS = {
    "env": ("", {"STATIC_CONFIG_PATH": "<CFG>/traefik.yml"}, T),
    "env-missing": ("", {"STATIC_CONFIG_PATH": "<CFG>/traefik.yml"}, []),
    "env-dir": ("", {"STATIC_CONFIG_PATH": "<CFG>/st"}, [{"path": "st", "dir": True}]),
    "env-link": ("", {"STATIC_CONFIG_PATH": "<CFG>/l.yml"}, T + [{"path": "l.yml", "link": "<CFG>/traefik.yml"}]),
    "env-dangling": ("", {"STATIC_CONFIG_PATH": "<CFG>/l.yml"}, [{"path": "l.yml", "link": "<CFG>/gone.yml"}]),
    "env-empty": ("", {"STATIC_CONFIG_PATH": ""}, []),
    "unset": ("", {}, []),
    "saved": ("static_config_path: <CFG>/traefik.yml\n", {}, T),
    "saved-spaces": ("static_config_path: '  <CFG>/traefik.yml '\n", {}, T),
    "saved-wins": ("static_config_path: <CFG>/traefik.yml\n", {"STATIC_CONFIG_PATH": "<CFG>/other.yml"}, T),
    "saved-is-env": ("static_config_path: <CFG>/gone.yml\n", {"STATIC_CONFIG_PATH": "<CFG>/gone.yml"}, []),
    "saved-missing": ("static_config_path: <CFG>/gone.yml\n", {"STATIC_CONFIG_PATH": "<CFG>/traefik.yml"}, T),
    "saved-own": ("static_config_path: <CFG>/manager.yml\n", {}, []),
    "saved-kernel": ("static_config_path: /proc/self/x.yml\n", {}, []),
    "saved-ext": ("static_config_path: <CFG>/traefik.txt\n", {}, [{"path": "traefik.txt", "file": ""}]),
    "saved-toml": ("static_config_path: <CFG>/traefik.toml\n", {}, [{"path": "traefik.toml", "file": ""}]),
    "saved-null": ("static_config_path: null\n", {"STATIC_CONFIG_PATH": "<CFG>/traefik.yml"}, T),
}
for pname, (yaml, env, tree) in PATHS.items():
    for path in ("/api/static/available", "/api/static/status"):
        add(f"path-{pname}", path, setting(yaml, DOCKER_HOST=PROXY, **env), tree=tree, script={**UP, **docker()})
for pname, yaml, env in (("relative", "", {"STATIC_CONFIG_PATH": "traefik.yml"}), ("broken-settings", "x: [\n", {})):
    for path in ("/api/static/available", "/api/static/status"):
        add(f"left-{pname}", path, setting(yaml, DOCKER_HOST=PROXY, **env), tree=T, script=UP)

for caller in ("anon", "key", "badkey", "session", "session-nocsrf", "stale", "german", "proxied", "permanent"):
    st = setting(DOCKER_HOST=PROXY)
    add("caller", RESTART, st, "POST", caller=caller, script=docker(restart=DONE))
    add("caller-refused", RESTART, st, "POST", caller=caller, script=docker(restart=REFUSED))
    for path in ("/api/static/available", "/api/static/status", "/api/traefik/runtime"):
        add("caller", path, st, caller=caller, script={**UP, **docker(listing=ok("[]"))})
for body in ("{}", "{", "[1]", '{"server": "a1"}'):
    add("body", RESTART, setting(DOCKER_HOST=PROXY), "POST", script=docker(restart=DONE), body=body)
for path in ("/de/api/static/restart", "/api/static/restart?server=a1"):
    add("url", path, setting(DOCKER_HOST=PROXY), "POST", script=docker(restart=MISSING))


def key(who, n, m="minute", mult=1):
    return f"LIMITER/traefik-restart/{who}/host/{n}/{mult}/{m}"


for rname, rates in {
    "one-left": {key("127.0.0.1", 3): [2, NOW + 30]},
    "full": {key("127.0.0.1", 3): [3, NOW + 30.4]},
    "full-other": {key("198.51.100.4", 3): [3, NOW + 30]},
    "over": {key("127.0.0.1", 3): [9, NOW + 0.2]},
    "expired": {key("127.0.0.1", 3): [3, NOW - 1]},
    "total-left": {key("all", 10): [9, NOW + 12]},
    "total-full": {key("all", 10): [10, NOW + 12]},
    "both-full": {key("127.0.0.1", 3): [3, NOW + 10], key("all", 10): [10, NOW + 50]},
    "agent-full": {"LIMITER/traefik-restart/all/agent/a1/10/1/minute": [10, NOW + 50]},
    "login": {"LIMITER/account/login-failures/30/1/minute": [4, NOW + 50], key("127.0.0.1", 3): [1, NOW + 5]},
}.items():
    text = json.dumps(rates, separators=(",", ":"))
    for caller in ("session", "german", "proxied", "key"):
        add(f"rate-{rname}", RESTART, setting(DOCKER_HOST=PROXY), "POST", caller=caller, script=docker(restart=DONE), rates=text)
    add(f"rate-{rname}-failed", RESTART, setting(DOCKER_HOST=PROXY), "POST", script=docker(restart=BROKEN), rates=text)
for lname, env in {"off": {"RESTART_LIMIT": "off"}, "both-off": {"RESTART_LIMIT": "0", "RESTART_TOTAL_LIMIT": ""},
                   "bad": {"RESTART_LIMIT": "often"}, "one": {"RESTART_LIMIT": "1 per hour"},
                   "many": {"RESTART_LIMIT": "2 per minute; 3 per 2 hours", "RESTART_TOTAL_LIMIT": "5/day"}}.items():
    for rates in (None, json.dumps({key("127.0.0.1", 3): [3, NOW + 30], key("127.0.0.1", 1, "hour"): [1, NOW + 1800.5],
                                    key("127.0.0.1", 3, "hour", 2): [3, NOW + 7000], key("all", 10): [10, NOW + 9]})):
        add(f"limit-{lname}", RESTART, setting(DOCKER_HOST=PROXY, **env), "POST", script=docker(restart=DONE), rates=rates)
        add(f"limit-{lname}-failed", RESTART, setting(DOCKER_HOST=PROXY, **env), "POST", script=docker(restart=MISSING), rates=rates)

OUTBOUND.clear()
meta = {"dns": {}, "new_password": "", "env": {"BACKUP_DIR": "<CFG>/backups"}, "now": NOW, "secret_key": os.environ["SECRET_KEY"],
        "otp_key": OTP_KEY, "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"],
        "settings": {k: {"yaml": v["yaml"].replace(C, "<CFG>"), "env": {a: b.replace(C, "<CFG>") for a, b in v["env"].items()}}
                     for k, v in SETTINGS.items()}}
if problems := harness.mark(cases, HERE, "views", draft=True):
    sys.exit("\n".join(problems[:20]))
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "views.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases to {target.name}")
