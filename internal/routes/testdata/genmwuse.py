import atexit
import copy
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
TMP = Path(tempfile.mkdtemp(prefix="tm-mwuse-"))
atexit.register(shutil.rmtree, TMP, True)
(TMP / "dynamic.yml").write_text("http: {}\n")
for k in ("CONFIG_DIR", "STATIC_CONFIG_PATH", "ADMIN_PASSWORD"):
    os.environ.pop(k, None)
os.environ.update(SETTINGS_PATH=str(TMP / "manager.yml"), CONFIG_PATHS=str(TMP / "dynamic.yml"), BACKUP_DIR=str(TMP / "backups"), TRAEFIK_API_URL="http://traefik.invalid",
                  SECRET_KEY="mwuse-corpus-secret-key-0123456789abcdef", GIT_CONFIG_GLOBAL=str(TMP / "gitconfig"), DOCKER_HOST="tcp://127.0.0.1:1")
sys.path.insert(0, str(HERE.parents[2] / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
logging.disable(logging.CRITICAL)

import core.monitor as monitor  # noqa: E402

monitor.start = lambda: False
import app as tm  # noqa: E402

rng = random.Random(20261223)
NAMES = ["auth", "allow", "compress", "Auth", "auth-2", "5", "true", "caf\u00e9", "a.b", "a b", "1.5"]
REFS = NAMES + [n + "@file" for n in NAMES[:5]] + [5, True, 1.5]


def routers(depth=4):
    out = {}
    for i in range(rng.randint(0, depth)):
        r = {"rule": "Host(`x`)", "service": f"s{i}"}
        pick = rng.random()
        if pick < 0.75:
            r["middlewares"] = [rng.choice(REFS) for _ in range(rng.randint(1, 4))]
        elif pick < 0.85:
            r["middlewares"] = rng.choice([[], None])
        out[f"{rng.choice('abcdef')}{i}"] = r if rng.random() < 0.95 else rng.choice([None, "text", 5])
    return out


def config(proto):
    c = {proto: {"routers": routers(), "middlewares": {n: {"compress": {}} for n in rng.sample(NAMES, 3)}}}
    if rng.random() < 0.1:
        c[proto].pop("routers")
    if rng.random() < 0.05:
        c = rng.choice([{}, {proto: None}, {proto: {}}, {proto: {"routers": None}}])
    return c


uses = []
for _ in range(3000):
    proto = rng.choice(["http", "http", "tcp"])
    configs = [config(proto) for _ in range(rng.randint(1, 3))]
    name = rng.choice(NAMES)
    new = rng.choice(["", "fresh", "auth"])
    after, changed = copy.deepcopy(configs), []
    for c in after:
        changed.append(tm._retarget_middleware(c, name, new))
    uses.append({"proto": proto, "configs": configs, "name": name, "new": new, "users": tm._middleware_routers_using(configs, name), "after": after, "changed": changed})

ANSWERS = [None, [], {}, "x", 5, [None, "x", 5, []], [{"name": "auth@file"}], [{"name": "auth@file", "usedBy": None}], [{"usedBy": ["a@docker"]}],
           [{"name": "auth@docker", "usedBy": ["a@docker"]}, {"name": "auth", "usedBy": ["b@docker"]}, {"name": "auth@file", "usedBy": ["z@docker", "web@file", "plain", "a@kubernetescrd", "z@docker", 5, "x@file@docker", "n@FILE", "@", "caf\u00e9@docker"]}],
           [{"name": "auth@file", "usedBy": ["b@docker"]}, {"name": "auth@file", "usedBy": ["a@docker"]}]]
live = []
for a in ANSWERS:
    tm.traefik_api_get_all = lambda path, complete=None, _a=a: _a if path == "/api/http/middlewares" else None
    live.append({"answer": a, "users": tm._live_middleware_users("auth")})

blob = json.dumps({"uses": uses, "live": live}, ensure_ascii=False, indent=0).encode() + b"\n"
target = HERE / "mwuse.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(uses)} walks, {len(live)} live answers, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(uses)} walks ({sum(1 for u in uses if u['users'])} with users), {len(live)} live answers, {target.stat().st_size} bytes")
