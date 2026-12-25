import http.client
import json
import os
import socket
import sys
import uuid
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import BASE, CALLERS, CFG, CSRF, NOW, OTP_KEY, OUTBOUND, PW, ROOT, SETTINGS, TMP, run  # noqa: E402,F401

import cryptography.fernet as fernet  # noqa: E402
import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402
from urllib3.exceptions import ProtocolError  # noqa: E402

from core import config as cfg_mod  # noqa: E402
from core import env as env_mod  # noqa: E402

sys.path.insert(0, str(HERE.parents[1] / "ownfile" / "testdata"))

import ownform as ownfile  # noqa: E402

env_mod.BACKUP_DIR = str(CFG / "backups")
PUSHED = []
harness.tm._git_push_if_enabled = lambda *a, **k: None
harness.tm._git_push_agent_if_enabled = lambda agent, action: PUSHED.append([agent.get("id"), action])


class _Now:
    def __init__(self, target, daemon=None):
        self.target = target

    def start(self):
        self.target()


def _uuid4():
    b = bytearray.fromhex(harness._take("hex", 16))
    b[6], b[8] = b[6] & 0x0F | 0x40, b[8] & 0x3F | 0x80
    return uuid.UUID(bytes=bytes(b))


uuid.uuid4 = _uuid4
F = fernet.Fernet(OTP_KEY)
AG = "http://agent.test:9000"
AG2 = "http://agent2.test:9000"
CALLERS["de"] = CALLERS["german"]


def seal(text):
    return F.encrypt(text.encode()).decode()


def record(i, **kw):
    out = {"id": f"a{i}", "name": f"edge{i}", "url": AG if i == 1 else AG2, "api_key": seal(f"agent-key-{i}")}
    out.update(kw)
    return out


def store(*records):
    return [{"path": "agents.yml", "file": ownfile.dumps({"agents": list(records)})}]


RAISE = {
    "refused": lambda: requests.exceptions.ConnectionError(ConnectionRefusedError(111, "Connection refused")),
    "reset": lambda: requests.exceptions.ConnectionError(ConnectionResetError(104, "Connection reset by peer")),
    "closed": lambda: requests.exceptions.ConnectionError(ProtocolError(
        "Connection aborted.", http.client.RemoteDisconnected("Remote end closed connection without response"))),
    "timeout": lambda: requests.exceptions.ConnectTimeout("timed out"),
    "read_timeout": lambda: requests.exceptions.ReadTimeout("Read timed out."),
    "dns": lambda: requests.exceptions.ConnectionError(socket.gaierror(-2, "Name or service not known")),
}
SENT = ("Content-Type", "Authorization", "X-Api-Key")


def _send(self, request, **kw):
    body = request.body.decode("latin-1") if isinstance(request.body, bytes) else request.body
    OUTBOUND["sent"].append({"method": request.method, "url": request.url.split("#", 1)[0], "body": body,
                             "headers": {k: request.headers[k] for k in SENT if k in request.headers},
                             "verify": kw.get("verify", True) is not False, "timeout": kw.get("timeout")})
    script = OUTBOUND["script"]
    spec = script.get(request.method + " " + request.url, script.get(request.url))
    if spec and spec.get("raise"):
        raise RAISE[spec["raise"]]()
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


requests.sessions.Session.send = _send
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY"):
    os.environ.pop(k, None)
TREE = []
RETRY = []


@harness.tm.app.after_request
def _retry_after(resp):
    RETRY.append(resp.headers.get("Retry-After") or "")
    return resp


_reset = harness.reset


def reset(spec, rates=None):
    import shutil
    shutil.rmtree(CFG / "backups", ignore_errors=True)
    _reset(spec, rates)
    for e in TREE:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        if "dir" in e:
            p.mkdir(parents=True, exist_ok=True)
        else:
            p.write_text(e["file"])
    for e in reversed(TREE):
        if e.get("mode"):
            os.chmod(CFG / e["path"], e["mode"])
    cfg_mod.forget_parse()


harness.reset = reset


def setting(extra, env=None):
    for k, v in SETTINGS.items():
        if v["yaml"] == BASE + extra and v["env"] == (env or {}):
            return k
    name = f"g{len(SETTINGS)}"
    SETTINGS[name] = {"yaml": BASE + extra, "env": env or {}}
    return name


def snapshot():
    out = {}
    skip = {"dynamic.yml", ".secret_key", ".otp_key", "notifications.yml", ".rate_limits.json", "manager.yml"}
    for p in sorted(CFG.rglob("*")):
        rel = str(p.relative_to(CFG))
        if rel.split("/")[0] == ".locks":
            continue
        mode = oct(p.lstat().st_mode & 0o777)[2:]
        if p.is_dir():
            out[rel + "/"] = "dir:" + mode
        elif rel in skip or rel.endswith(".lock"):
            continue
        else:
            out[rel] = mode + ":" + p.read_text().replace(str(CFG), "<CFG>")
    return out


def ok(body="", status=200, ctype="application/json", reason="OK", **headers):
    h = {"Content-Type": ctype} if ctype else {}
    h.update(headers)
    return {"status": status, "body": body if isinstance(body, str) else json.dumps(body, ensure_ascii=False), "headers": h, "reason": reason}


cases, seen = [], set()


def case(name, method, path, body=None, tree=None, s="normal", caller="session", script=None, ctype=None, rates=None, any_order=False, files=True):
    if (name, caller) in seen:
        raise SystemExit(f"duplicate case {name}/{caller}")
    seen.add((name, caller))
    TREE[:] = tree if tree is not None else store(record(1), record(2))
    OUTBOUND["script"] = script or {}
    OUTBOUND["sent"] = []
    PUSHED.clear()
    RETRY.clear()
    raw = body if body is None or isinstance(body, str) else json.dumps(body)
    c = run(s, caller, (name, method, path, raw, ctype or ("application/json" if raw is not None else None)), rates)
    for e in TREE:
        if e.get("mode"):
            os.chmod(CFG / e["path"], 0o644)
    if rates is not None:
        c["before"][".rate_limits.json"] = rates
    c["tree"] = [dict(e) for e in TREE]
    if files:
        c["after_tree"] = snapshot()
    c["cfg"] = True
    c["retry_after"] = RETRY[-1] if RETRY else ""
    c["sent_any_order"] = any_order
    if any_order and c["status"] != 200:
        c.pop("sent")
    elif any_order:
        c["sent"] = sorted((r for i, r in enumerate(c["sent"]) if r not in c["sent"][:i]), key=lambda r: r["url"])
    c["resp_body"] = c["resp_body"].replace(str(CFG), "<CFG>")
    c["pushed"] = [list(p) for p in PUSHED]
    if c["status"] == 500 and "--draft" not in sys.argv:
        print(f"note: {name}/{caller} is a 500: {c['resp_body'][:100]}")
    cases.append(c)
    return c


def finish(filename):
    import gzip
    import shutil
    meta = {"dns": {}, "new_password": "", "env": {"BACKUP_DIR": "<CFG>/backups", "TRAEFIK_API_URL": os.environ["TRAEFIK_API_URL"],
                                                 "CONFIG_PATHS": "<CFG>/dynamic.yml"}, "now": NOW,
            "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY, "settings": SETTINGS, "inactivity_minutes": 30,
            "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
    if problems := harness.mark(cases, HERE, filename.split(".")[0], draft=True):
        sys.exit("\n".join(problems[:20]))
    blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
    blob = blob.replace(str(TMP).encode(), b"<TMP>")
    target = HERE / filename
    shutil.rmtree(TMP, ignore_errors=True)
    if "--check" in sys.argv:
        if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
            sys.exit(f"{target.name} is out of date")
        print(f"{target.name}: {len(cases)} cases, up to date")
    else:
        target.write_bytes(gzip.compress(blob, mtime=0))
        print(f"wrote {len(cases)} cases, to {target.name}")
