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
TMP = Path(tempfile.mkdtemp(prefix="tm-providers-"))
KEY = "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="
os.environ.update(SETTINGS_PATH=str(TMP / "manager.yml"), CONFIG_PATH=str(TMP / "dynamic.yml"), BACKUP_DIR=str(TMP / "b"), OTP_ENCRYPTION_KEY=KEY)
for k in ("CONFIG_PATHS", "CONFIG_DIR"):
    os.environ.pop(k, None)
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
logging.disable(logging.CRITICAL)

from core import env, monitor, providers  # noqa: E402

env.CONFIG_DIR = str(TMP)
FILES = {"host": TMP / "manager.yml", "agent": TMP / "agents.yml"}
rnd = random.Random(272)
TABS = sorted(set(providers.TAB_FOR_PROVIDER.values()))
NAMES = ["Docker", "Swarm", "KubernetesCRD", "KubernetesIngress", "Nomad", "ECS", "ConsulCatalog", "Consul", "Etcd", "Redis", "ZooKeeper", "HTTP", "Internal", "File", "ACME", "x"]
AGENT = "  - id: {id}\n    name: edge {id}\n    url: http://{id}:8090\n    created_at: '2026-01-01'\n    domains: [a.com]\n"


def tabs(pad):
    out = ""
    kind = rnd.randrange(5)
    if kind:
        chosen = rnd.sample(TABS + ["certs", "logs", "unknown"], rnd.randrange(1, 6))
        out += f"{pad}visible_tabs:" + "".join(f"\n{pad}  {t}: {rnd.choice(['true', 'false', '1', '0'])}" for t in chosen) + "\n"
    if kind > 1:
        seen = rnd.sample(TABS + ["certs", "unknown"], rnd.randrange(6))
        out += f"{pad}provider_tabs_seen: [{', '.join(seen)}]\n"
    return out


def text(kind):
    if kind == "host":
        return rnd.choice([None, ""] + 6 * ["domains: [example.com]\ncert_resolver: le\nsetup_complete: true\n"]), True
    return "agents:\n" + "".join(AGENT.format(id=i) + tabs("    ") for i in rnd.choice([["a1"], ["a1", "a2"], ["a2"]])), False


cases = []
for i in range(400):
    kind = rnd.choice(["host", "agent"])
    before, plain = text(kind)
    if plain and before:
        before += tabs("")
    for f in FILES.values():
        f.unlink(missing_ok=True)
    if before is not None:
        FILES[kind].write_text(before)
    monitor._provider_seen.clear()
    steps = []
    for _ in range(3):
        overview = {"providers": rnd.sample(NAMES, rnd.randrange(5))}
        raised = monitor._apply_provider_tabs("host" if kind == "host" else "a1", "", overview)
        after = FILES[kind].read_text() if FILES[kind].exists() else None
        steps.append({"overview": overview, "turned": [str(m).split(" routers found")[0] for _t, m, _c in raised], "types": sorted({(t, c) for t, _m, c in raised}), "after": after})
    cases.append({"kind": kind, "before": before, "steps": steps})
blob = json.dumps({"key": KEY, "cases": cases}, indent=0).encode() + b"\n"
target = HERE / "write.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_bytes(gzip.compress(blob, mtime=0))
print(len(cases), "files, 3 overviews each")
