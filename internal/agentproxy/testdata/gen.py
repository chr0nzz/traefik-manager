import gzip
import json
import os
import random
import shutil
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
HERE = Path(__file__).resolve().parent
TMP = Path(tempfile.mkdtemp(prefix="tm-agentproxy-"))
os.environ.update(SETTINGS_PATH=str(TMP / "manager.yml"), CONFIG_PATH=str(TMP / "dynamic.yml"), BACKUP_DIR=str(TMP / "b"))
for k in ("CONFIG_PATHS", "CONFIG_DIR"):
    os.environ.pop(k, None)
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

import requests  # noqa: E402

from core import agents_http as http  # noqa: E402

BASES = ["http://agent.test:9000", "https://a/base", "http://a/one/two", "http://[::1]:8090"]
FIXED = ["configs", "a%253Fx/api/k%2565ys", "a%253Fx/%252e%252e/y", "keys", "keys/abc", "KEYS", "static/restart", "static", "traefik/certs/delete", "restore/acme.json.20250101_120000.bak", "restore/dynamic.yml.20250101_120000.bak",
         "restore/acme.json", "restore/x.toml", "routes/dynamic.yml::web/raw", "routes/a b/raw", "routes/caf\u00e9", "../health", "..", ".", "a/../keys", "a/./b", "%2e%2e/x", "%252e%252e/x",
         "%25252525252525252e", "a%2Fkeys", "a\\..\\keys", "..;/x", "keys;x", "a;/../keys", "k%65ys", "k%2565ys", "keys%3Fx", "configs?x=1", "configs#f", "configs?../keys", "a//b", "//keys", "",
         "/", " keys", "keys ", "ke\nys", "\tkeys", "ke\u0000ys", "%zz", "100%", "100%25", "%C3%A9", "%c3%a9", "%FF", "a%20b", "a+b", "[x]", "{x}", "a|b", "\"q\"", "<x>", "`t`", "^", "~a", "!$&'()*+,;=:@",
         "\u212aeys", "ke\u200bys", "api/keys", "static%2Frestart", "static//restart", "STATIC/RESTART", "restore/", "restore/a/b", "restore/x.yml%00", "restore/%2e%2e%2facme.json", "x\u007fy", "\uff0e\uff0e/x"]
PIECES = ["keys", "KEYS", "static", "restart", "restore", "acme.json", "a.yml", "traefik", "certs", "delete", "..", ".", "/", "/", "/", "%2e", "%2E", "%2f", "%252e", "%25", "%", ";", "\\", "?", "#", " ", "\n",
          "\t", "x", "\u00e9", "%c3%a9", "%zz", "&", "=", "+", "k%65ys", ".20250101_120000.bak", "\u0000", "\u007f", "[", "`"]
QUERIES = ["", "a=1", "a=1&b=two", "a b", "x=%2F", "%zz", "a[]=1", "q=\"x\"", "../keys", "a=%41", "#x", "a?b"]


def one(base, path, query):
    agent = {"url": base}
    ap = "/api/" + path.lstrip("/")
    full = base.rstrip("/") + "/" + ap.lstrip("/")
    prepared = requests.Request("GET", full, params=query.encode() if query else None).prepare().url
    return {"base": base, "path": ap, "query": query, "url": prepared.split("#", 1)[0], "leaves": http.leaves_api(agent, ap), "keys": http.targets_agent_keys(agent, ap),
            "restart": http.targets_restart(agent, ap), "certs": http.targets_cert_change(agent, ap)}


cases = [one(b, p, "") for b in BASES for p in FIXED]
cases += [one(BASES[0], p, q) for p in ("configs", "a?b=1", "a#b") for q in QUERIES if "#" not in q]
r = random.Random(7)
for _ in range(20000):
    path = "".join(r.choice(PIECES) for _ in range(r.randint(1, 9)))
    query = r.choice(QUERIES) if r.random() < 0.2 else ""
    cases.append(one(r.choice(BASES), path, "" if "#" in query else query))
blob = json.dumps(cases, ensure_ascii=False, indent=0).encode() + b"\n"
target = HERE / "paths.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases to {target.name}")
