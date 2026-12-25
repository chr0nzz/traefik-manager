import gzip
import json
import os
import re
import shutil
import sys
import time as _time
from pathlib import Path
from urllib.parse import quote, urlencode

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
OUT = Path(os.environ.get("TM_EDIT_OUT") or HERE)
NAME = os.environ["TM_EDIT_VIEWS"]
os.environ["TM_VIEWS_PREFIX"] = f"tm-{NAME}-"
os.environ["TM_VIEWS_SECRET_KEY"] = f"{NAME}-corpus-secret-key-0123456789"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))
sys.path.insert(0, str(HERE.parents[1] / "routes" / "testdata"))

import harness  # noqa: E402
from harness import BASE, CALLERS, CFG, CSRF, KEY, NOW, OTP_KEY, OUTBOUND, ROOT, SETTINGS, TMP, V1, run  # noqa: E402

import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

from core import backups as _backups  # noqa: E402
from core import config as cfg_mod  # noqa: E402
from core import env as env_mod  # noqa: E402

tm = harness.tm
C = str(CFG)
ENV_SRC = (V1 / "core" / "env.py").read_text()
ENV_BLOCK = ENV_SRC[ENV_SRC.index("_config_dir = os.environ.get('CONFIG_DIR', '').strip()"):
                    ENV_SRC.index("MULTI_CONFIG = len(CONFIG_PATHS) > 1") + len("MULTI_CONFIG = len(CONFIG_PATHS) > 1")]
env_mod.BACKUP_DIR = str(CFG / "backups")
harness.record_pushes()
_backups._stamp = lambda: _time.strftime("%Y%m%d_%H%M%S", _time.gmtime(NOW))
TREE = []
_orig_reset = harness.reset
os.umask(0o022)


def _reset(spec, rates=None):
    for p in CFG.iterdir():
        if p.name in (".secret_key", ".otp_key"):
            continue
        if p.is_symlink() or p.is_file():
            p.unlink()
        else:
            shutil.rmtree(p)
    _orig_reset(spec, rates)
    for e in TREE:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(e["file"], newline="")
    exec(ENV_BLOCK, env_mod.__dict__)
    tm.ACTIVE_CONFIG_DIR = env_mod.ACTIVE_CONFIG_DIR
    env_mod._config_scan_at = 0.0
    env_mod._config_scan_mtime = 0
    cfg_mod.forget_parse()


harness.reset = _reset
SENT_HEADERS = ("Content-Type", "Authorization", "X-Api-Key")


def _fake_send(self, request, **kw):
    body = request.body.decode() if isinstance(request.body, bytes) else request.body
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": kw.get("verify", True) is not False, "timeout": kw.get("timeout")})
    spec = OUTBOUND["script"].get(request.method + " " + request.url, OUTBOUND["script"].get(request.url))
    if spec and spec.get("raise"):
        raise requests.exceptions.ConnectionError("refused")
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
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY",
          "CONFIG_DIR", "CONFIG_PATH", "BACKUP_KEEP_COUNT"):
    os.environ.pop(k, None)
CALLERS["fetch"] = ("auth", {"X-CSRF-Token": CSRF, "X-Requested-With": "fetch"})
CALLERS["fetch-key"] = ("none", {"X-Api-Key": KEY, "X-Requested-With": "fetch"})
CALLERS["fetch-nocsrf"] = ("auth", {"X-Requested-With": "fetch"})
CALLERS["fetch-german"] = ("auth", {"X-CSRF-Token": CSRF, "X-Requested-With": "fetch", "Accept-Language": "de"})
CALLERS["fetch-anon"] = ("none", {"X-Requested-With": "fetch"})
SKIP = {".secret_key", ".otp_key", "notifications.yml", ".rate_limits.json", "manager.yml"}
FORM = "application/x-www-form-urlencoded"
JSON = "application/json"
MP_B = "----WebKitFormBoundary7MA4YWxkTrZu0gW"
MP = "multipart/form-data; boundary=" + MP_B
AGENT = "http://agent.test:9000"
AGENTS_YML = "agents:\n- {id: a1, name: edge, url: 'http://agent.test:9000/', api_key: agent-key-1}\n"
LAYOUTS = {
    "single": {"CONFIG_PATHS": C + "/dynamic.yml"},
    "multi": {"CONFIG_PATHS": C + "/dynamic.yml," + C + "/b.yml"},
    "dir": {"CONFIG_DIR": C + "/tree"},
}
SETTINGS.clear()
cases, seen = [], set()


def snapshot():
    out = {}
    for p in sorted(CFG.rglob("*")):
        rel = str(p.relative_to(CFG))
        if rel.split("/")[0] == ".locks" or rel in SKIP or rel.endswith(".lock"):
            continue
        mode = p.stat().st_mode & 0o777
        if p.is_dir():
            out[rel + "/"] = "dir:%o" % mode
        else:
            out[rel] = "%o:" % mode + p.read_bytes().decode("utf-8", "replace").replace(C, "<CFG>")
    return out


def setting(layout="single", extra=""):
    spec = {"yaml": BASE + "traefik_api_url: http://traefik:8080\n" + extra, "env": LAYOUTS[layout]}
    for name, v in SETTINGS.items():
        if v == spec:
            return name
    name = f"s{len(SETTINGS)}@{layout}"
    SETTINGS[name] = spec
    return name


def tree(layout, text, other=None):
    top = "tree/" if layout == "dir" else ""
    out = [{"path": top + "dynamic.yml", "file": text}]
    if layout != "single":
        out.append({"path": top + "b.yml", "file": other if other is not None else "http:\n  routers: {}\n"})
    return out


def multipart(fields):
    parts = [f'--{MP_B}\r\nContent-Disposition: form-data; name="{k}"\r\n\r\n' + v.replace("\r\n", "\n").replace("\n", "\r\n") + "\r\n" for k, v in fields]
    return "".join(parts) + f"--{MP_B}--\r\n"


def listing(files, **more):
    body = {"files": [{"name": n, "content": c} for n, c in files], "single": False, **more}
    return {"status": 200, "headers": {"Content-Type": JSON}, "body": json.dumps(body, ensure_ascii=False)}


def answer(obj, **more):
    return {"status": 200, "headers": {"Content-Type": JSON}, "body": json.dumps(obj, ensure_ascii=False), **more}


def agent_script(files, more=None, **kw):
    return {f"GET {AGENT}/api/configs": listing(files, **kw), f"POST {AGENT}/api/configs": {"status": 200, "body": "{\"ok\": true}"}, **(more or {})}


def case(name, st, files, method, path, body=None, ctype=None, caller="fetch", script=None, agent=False):
    key = (st, caller, name, path)
    if key in seen:
        sys.exit(f"duplicate case {key}")
    seen.add(key)
    TREE[:] = files + ([{"path": "agents.yml", "file": AGENTS_YML}] if agent else [])
    OUTBOUND["script"], OUTBOUND["sent"] = script or {}, []
    c = run(st, caller, (name, method, path, body, ctype))
    harness.tag_session(c)
    c["tree"] = [dict(e) for e in TREE]
    c["after_tree"] = snapshot()
    c["cfg"] = True
    c["resp_body"] = c["resp_body"].replace(C, "<CFG>")
    c["logs"] = [[level, text.replace(C, "<CFG>")] for level, text in c["logs"]]
    if agent:
        c["sent_posts"] = True
    elif script is None:
        c.pop("sent", None)
    cases.append(c)
    return c


def finish():
    for c in cases:
        c["sent_any_order"], c["differs"] = False, False
    if problems := harness.mark(cases, OUT, f"views-{NAME}", draft=True):
        sys.exit("\n".join(problems[:20]))
    settings = {k: {"yaml": v["yaml"], "env": {e: t.replace(C, "<CFG>") for e, t in v["env"].items()}} for k, v in SETTINGS.items()}
    meta = {"dns": {}, "new_password": "", "env": {"BACKUP_DIR": "<CFG>/backups", "STATIC_CONFIG_PATH": "<CFG>/traefik.yml"}, "now": NOW, "secret_key": os.environ["SECRET_KEY"],
            "otp_key": OTP_KEY, "settings": settings, "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
    blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
    blob = re.sub(rb"\.tmp\.\d+\.\d+", b".tmp.<pid>.<thread>", blob).replace(str(TMP).encode(), b"<TMP>")
    target = OUT / f"views-{NAME}.json.gz"
    shutil.rmtree(TMP, ignore_errors=True)
    if "--check" in sys.argv:
        if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
            sys.exit(f"{target.name} is out of date")
        print(f"{target.name}: {len(cases)} cases, up to date")
        return
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases to {target.name}, {sum(c['differs'] for c in cases)} different on purpose")


def fixtures():
    root = ROOT / "contract" / "upgrade" / "fixtures"
    return {p.name: (p / "config" / "dynamic.yml").read_text() for p in sorted(root.iterdir())}


def section(text, *path):
    try:
        d = cfg_mod.yaml_safe.load(text)
    except Exception:
        return {}
    for k in path:
        d = d.get(k) if isinstance(d, dict) else None
    return d if isinstance(d, dict) else {}


__all__ = ["AGENT", "CSRF", "FORM", "JSON", "MP", "agent_script", "answer", "case", "cfg_mod", "finish", "fixtures", "multipart", "quote", "section",
           "setting", "tm", "tree", "urlencode"]
