import gzip
import inspect
import json
import logging
import os
import shutil
import sys
import tempfile
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-staticedit-"))
os.environ.update(SETTINGS_PATH=str(TMP / "manager.yml"), CONFIG_PATHS=str(TMP / "dynamic.yml"), BACKUP_DIR=str(TMP / "backups"), STATIC_CONFIG_PATH="",
                  DOCKER_HOST="tcp://127.0.0.1:9", GIT_CONFIG_GLOBAL=str(TMP / "gitconfig"), SECRET_KEY="staticedit-corpus-secret-key-0123456789", TZ="UTC")
(TMP / "manager.yml").write_text("setup_complete: true\nauth_enabled: false\n")
(TMP / "dynamic.yml").write_text("http: {}\n")
sys.path[:0] = [str(HERE), str(ROOT / "contract" / "tools")]

import host_v1  # noqa: E402

V1 = host_v1.use()

import docs  # noqa: E402
import edits  # noqa: E402

import core.monitor as monitor  # noqa: E402

monitor.start = lambda: False
logging.disable(logging.CRITICAL)
import app as tm  # noqa: E402
from core.config import yaml_safe  # noqa: E402

SECTION = inspect.unwrap(tm.api_static_section_update)
PREVIEW = inspect.unwrap(tm.api_static_trusted_ips_preview)
SOME = ("full", "minimal", "compact-lists", "types")


def call(view, body):
    with tm.app.test_request_context("/", method="POST", json=body):
        try:
            resp = tm.app.make_response(view())
        except Exception as e:
            return 500, {"error": type(e).__name__}
    return resp.status_code, json.loads(resp.get_data(as_text=True))


def content(name):
    try:
        return yaml_safe.load(DOCS[name]) or {}
    except Exception:
        return None


def own_rule(doc, req):
    if doc in docs.NOT_MAPPING:
        return "not-mapping"
    data = LOADED[doc]
    section = req.get("section")
    if section == "entrypoints" and doc == "lower":
        return "lower-case"
    name, old = str(req.get("name", "")).strip(), str(req.get("old_name", req.get("name", ""))).strip()
    if req.get("action") == "edit" and old != name and isinstance(data, dict):
        for outer, sec in edits.SECTIONS.items():
            block = data.get(outer)
            blocks = [block.get("plugins"), block.get("localPlugins")] if sec == "plugins" and isinstance(block, dict) else [block]
            if sec == section and any(isinstance(b, dict) and name in b for b in blocks):
                return "rename"
    payload = req.get("data") if isinstance(req.get("data"), dict) else {}
    if section == "providers" and payload.get("yaml_config") in edits.ODD_PROVIDERS:
        return "provider-yaml"
    if section == "entrypoints" and doc == "redirect-odd" and "web" in (name, old) and payload.get("redirect_to") and req["action"] in ("add", "edit"):
        return "redirect"
    if doc == "null-blocks" and section in edits.SECTIONS.values():
        return "null-block"
    return ""


def add(kind, view, doc, req):
    status, body = call(view, {**req, "current_raw": DOCS[doc]})
    rule = own_rule(doc, req) if kind == "section" else ""
    cases.append({"kind": kind, "doc": doc, "req": req, "status": status, "body": body, "rule": rule})


DOCS = docs.load()
LOADED = {k: content(k) for k in DOCS}
cases = []
names = [n for n in DOCS if DOCS[n]]
for doc in names:
    for req in edits.EVERYWHERE + (edits.ON_SOME if doc in SOME else []):
        add("section", SECTION, doc, req)
IPS = [{}, {"entrypoint": "web"}, {"entrypoint": " web ", "cloudflare": True}, {"entrypoint": "web", "private": True, "cloudflare": 1}, {"entrypoint": "websecure", "private": True},
       {"entrypoint": "websecure", "custom_cidrs": "10.0.0.0/8, 10.1.2.3/8 192.168.1.1/32 FD00::/8 fd00:0::/8 bad 1.2.3.4"}, {"entrypoint": "web", "custom_cidrs": ["1.2.3.0/255.255.255.0", " 5.6.7.8 ", "x", 5, None]},
       {"entrypoint": "gone"}, {"entrypoint": None}, {"entrypoint": "web", "custom_cidrs": None}, {"entrypoint": "web", "custom_cidrs": {"a": 1}, "cloudflare": "no"}, {"entrypoint": 80}, {"entrypoint": "dns", "private": True},
       {"entrypoint": "web", "custom_cidrs": ["::ffff:1.2.3.4", "::ffff:102:304", "0.0.0.0/0", "::/0", "1.2.3.4/0"]}]
for doc in names:
    for req in IPS:
        add("preview", PREVIEW, doc, req)

blob = json.dumps({"docs": DOCS, "v1_only": sorted(docs.V1_ONLY), "cases": cases}, ensure_ascii=False, indent=0, sort_keys=True).encode() + b"\n"
shutil.rmtree(TMP, ignore_errors=True)
if str(TMP).encode() in blob:
    sys.exit("a temp path is in the corpus")
target = HERE / "vectors.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases, {len(blob)} bytes, on {len(names)} files; own rules {sum(1 for c in cases if c['rule'])}, 500s {sum(1 for c in cases if c['status'] == 500)}")
