import base64
import gzip
import json
import os
import re
import shutil
import sys
import time as _time
import uuid
from pathlib import Path
from urllib.parse import quote

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-pytests-"
os.environ["TM_VIEWS_SECRET_KEY"] = "pytests-corpus-secret-key-0123456789abcdef"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import BASE, CALLERS, CFG, NOW, OTP_KEY, OUTBOUND, ROOT, SESSIONS, SETTINGS, TMP, V1  # noqa: E402

import requests  # noqa: E402
from flask.json.tag import TaggedJSONSerializer  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

from core import backups as backups_mod  # noqa: E402
from core import config as cfg_mod  # noqa: E402
from core import env as env_mod  # noqa: E402
from core import notifications  # noqa: E402
from core import settings as settings_mod  # noqa: E402

tm = harness.tm
os.umask(0o022)
C = str(CFG)
ENV_SRC = (V1 / "core" / "env.py").read_text()
ENV_BLOCK = ENV_SRC[ENV_SRC.index("_config_dir = os.environ.get('CONFIG_DIR', '').strip()"):
                    ENV_SRC.index("MULTI_CONFIG = len(CONFIG_PATHS) > 1") + len("MULTI_CONFIG = len(CONFIG_PATHS) > 1")]
env_mod.BACKUP_DIR = tm.BACKUP_DIR = str(CFG / "backups")
env_mod.RESTART_METHOD = "proxy"
harness.record_pushes()
backups_mod._stamp = lambda: _time.strftime("%Y%m%d_%H%M%S", _time.gmtime(NOW))
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY", "CONFIG_DIR", "CONFIG_PATH", "BACKUP_KEEP_COUNT"):
    os.environ.pop(k, None)
source = json.loads(gzip.decompress((HERE / "requests.json.gz").read_bytes()))
TEXTS, TREE = source["texts"], []
SKIP = {".secret_key", ".otp_key", "notifications.yml", ".rate_limits.json", "manager.yml"}
_orig_reset = harness.reset


def clear():
    for p in CFG.iterdir():
        if p.name in (".secret_key", ".otp_key"):
            continue
        shutil.rmtree(p) if p.is_dir() and not p.is_symlink() else p.unlink()


def _reset(spec, rates=None):
    clear()
    _orig_reset(spec, rates)
    if spec.get("missing"):
        (CFG / "manager.yml").unlink()
    for e in TREE:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        if e.get("dir"):
            p.mkdir(exist_ok=True)
        elif "link" in e:
            os.symlink(e["link"].replace("<CFG>", C), p)
        elif "bytes" in e:
            p.write_bytes(e["bytes"].encode("latin-1"))
        else:
            p.write_text(e["file"].replace("<CFG>", C), newline="")
        if "mtime" in e:
            os.utime(p, ns=(e["mtime"], e["mtime"]))
    exec(ENV_BLOCK, env_mod.__dict__)
    tm.ACTIVE_CONFIG_DIR = env_mod.ACTIVE_CONFIG_DIR
    env_mod._config_scan_at = 0.0
    env_mod._config_scan_mtime = 0
    cfg_mod.forget_parse()
    settings_mod._refused_logged.clear()


harness.reset = _reset
SENT_HEADERS = ("Content-Type", "Authorization", "X-Title", "X-Priority", "X-Tags", "X-Api-Key", "X-Gotify-Key")


def _fake_send(self, request, **kw):
    body = request.body.decode() if isinstance(request.body, bytes) else request.body
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": kw.get("verify", True) is not False, "timeout": kw.get("timeout")})
    r = requests.Response()
    r.url, r.request = request.url, request
    r.status_code, r.reason, r._content, r.headers = 404, "Not Found", b"", CaseInsensitiveDict()
    r.encoding = requests.utils.get_encoding_from_headers(r.headers)
    return r


requests.sessions.Session.send = _fake_send


class _Finished(tm.ThreadPoolExecutor):
    def shutdown(self, wait=True, *, cancel_futures=False):
        super().shutdown(wait=True)


tm.ThreadPoolExecutor = _Finished
notifications.threading = harness._Threads()


def fixed_uuid():
    b = bytearray.fromhex(harness._take("hex", 16))
    b[6], b[8] = b[6] & 0x0F | 0x40, b[8] & 0x3F | 0x80
    return uuid.UUID(bytes=bytes(b))


uuid.uuid4 = fixed_uuid
_time.monotonic = lambda: 1000.0
PEER, WAIT = [""], [""]
inner = tm.app.wsgi_app


def outer(environ, start_response):
    environ["REMOTE_ADDR"] = PEER[0]

    def start(status, headers, exc_info=None):
        WAIT[0] = dict(headers).get("Retry-After", "")
        return start_response(status, headers, exc_info)
    return inner(environ, start)


tm.app.wsgi_app = outer
for table in (SETTINGS, CALLERS, SESSIONS):
    table.clear()


def register(table, prefix, value):
    for name, known in table.items():
        if known == value:
            return name
    table[f"{prefix}{len(table)}"] = value
    return f"{prefix}{len(table) - 1}"


def snapshot():
    out = {}
    for p in sorted(CFG.rglob("*")):
        rel = str(p.relative_to(CFG))
        if rel.split("/")[0] == ".locks" or rel in SKIP or rel.endswith(".lock"):
            continue
        if p.is_symlink():
            out[rel] = "link:" + os.readlink(p).replace(C, "<CFG>")
        elif p.is_dir():
            out[rel + "/"] = "dir:%o" % (p.stat().st_mode & 0o777)
        else:
            out[rel] = "%o:" % (p.stat().st_mode & 0o777) + p.read_bytes().decode("utf-8", "replace").replace(C, "<CFG>")
    return out


tags = TaggedJSONSerializer()
cases, pages = [], 0
OWN_CORPUS = ("/api/backup/git", "/setup/test-git", "/api/tools/", "/api/storage/", "/static/")
for n, q in enumerate(source["requests"]):
    if q["path"].startswith(OWN_CORPUS):
        continue
    TREE[:] = [{"path": path, **({"dir": True} if kind == "dir" else {"link": TEXTS[i]} if kind == "link" else
                                 {"bytes": base64.b64decode(TEXTS[i]).decode("latin-1")} if kind == "b64" else {"file": TEXTS[i]})}
               for path, kind, i in q.get("tree", [])]
    for e in TREE:
        if "file" in e or "bytes" in e:
            e["mtime"] = int(NOW - 60) * 10**9
    env = {"CONFIG_PATHS": ",".join(q["paths"]).replace("<CFG>", C)}
    yaml = TEXTS[q["manager"]].replace("<CFG>", C) if "manager" in q else BASE
    setting = register(SETTINGS, "s", {"yaml": yaml, "env": env})
    session = tags.untag(q["session"]) if "session" in q else None
    headers = dict(q.get("headers", {}))
    if q.get("host", "localhost") != "localhost":
        headers["Host"] = q["host"]
    caller = register(CALLERS, "c", (register(SESSIONS, "v", session), headers))
    PEER[0] = q["peer"]
    path = quote(q["path"].encode("latin-1"), safe="/:@!$&'()*+,;=~") + ("?" + q["query"] if "query" in q else "")
    body = base64.b64decode(q["body64"]) if "body64" in q else q.get("body", "").replace("<CFG>", C).encode()
    OUTBOUND["script"], OUTBOUND["sent"] = {}, []
    c = harness.run(setting, caller, (f"{n:04d} {' '.join(q['tests'])}", q["method"], path, body, q.get("ctype", "")), q.get("rates"))
    if c["resp_body"].lstrip().lower().startswith("<!doctype html") and c["status"] != 404:
        pages += 1
        continue
    harness.tag_session(c)
    if "body64" in q:
        c["body"], c["body_b64"] = None, q["body64"]
    else:
        c["body"], c["body_cfg"] = q.get("body", ""), True
    c.update(tree=[dict(e) for e in TREE], after_tree=snapshot(), cfg=True, peer=q["peer"], outbound={}, sent_posts=True, sent_any_order=True, retry_after=WAIT[0])
    if q["path"].startswith(("/api/static", "/api/plugins", "/api/tls-options")):
        del c["git_pushes"]
    c["resp_body"] = c["resp_body"].replace(C, "<CFG>")
    c["sent"] = sorted((m for m in c["sent"] if m["method"] != "GET"), key=lambda m: json.dumps(m, sort_keys=True))
    c["logs"] = [[level, re.sub(r"^(Docker restart failed|Signal file write failed): .*", r"\1", text.replace(C, "<CFG>"))] for level, text in c["logs"]]
    cases.append(c)

if problems := harness.mark(cases, HERE, "views", draft=True):
    sys.exit("\n".join(problems[:20]))
settings = {k: {"yaml": v["yaml"].replace(C, "<CFG>"), "env": {e: t.replace(C, "<CFG>") for e, t in v["env"].items()}} for k, v in SETTINGS.items()}
meta = {"dns": {}, "new_password": "", "env": {"BACKUP_DIR": "<CFG>/backups", "STATIC_CONFIG_PATH": "<CFG>/traefik.yml"}, "now": NOW, "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY,
        "settings": settings, "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "views.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"{len(cases)} cases, {pages} pages left to internal/pagecorpus, {target.stat().st_size >> 10} KB")
