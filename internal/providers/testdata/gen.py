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
os.environ["SETTINGS_PATH"] = str(TMP / "manager.yml")
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
logging.disable(logging.CRITICAL)

from core import monitor, providers  # noqa: E402

rnd = random.Random(27)
KNOWN = list(providers.TAB_FOR_PROVIDER) + list(providers.SKIP)
NAMES = []
for n in KNOWN + ["KubernetesCRD", "KubernetesIngress", "KubernetesGateway", "ConsulCatalog", "plugin-foo", "something-new", "http_provider", "ZooKeeper", "Rest"]:
    NAMES += [n, n.upper(), n.title(), "@" + n, "@@" + n, " " + n + "\t", " @" + n, "@ " + n, n + "@", n + "x", "\u00a0" + n, "\u200b" + n, n[:-1]]
NAMES += ["", "@", " ", "\u0130nternal", "\u212aubernetes", "do\u017fker", "\x00docker", "docker\x00", "a" * 5000, "@" * 5000 + "docker", " " * 200 + "docker"]
ODD = [None, True, False, 0, 1, 1.5, [], ["docker"], {}, {"docker": 1}, 10 ** 30]
names = [{"in": n, "tab": providers.tab_for(n)} for n in NAMES + ODD]

def pick(n):
    return [rnd.choice(NAMES + ODD) for _ in range(rnd.randrange(n))]

overviews, routers, fresh = [], [], []
tops = [None, 0, 5, "x", "docker", [], ["docker"], True, {}] + [{"providers": v} for v in (None, "", "docker", {}, {"Docker": 1, "File": None}, 0, False, [])]
tops += [{"http": {}, "providers": pick(8)} for _ in range(300)]
for o in tops:
    overviews.append({"in": o, "tabs": sorted(providers.tabs_from_overview(o))})

def row():
    kind = rnd.randrange(10)
    if kind == 0:
        return rnd.choice(ODD + ["x@docker"])
    out = {}
    if kind % 2:
        out["name"] = rnd.choice(["r", "", "a@b"]) + rnd.choice(["", "@", "@@"]) + rnd.choice([n for n in NAMES if len(n) < 40])
    elif kind == 2:
        out["name"] = rnd.choice(ODD)
    if kind > 5:
        out["provider"] = rnd.choice(NAMES + ODD)
    return out

for i in range(400):
    rows = [row() for _ in range(rnd.randrange(5))]
    shape = rnd.randrange(4)
    payload = rows if shape == 0 else {"http": rows, "tcp": [row()] if shape == 1 else rnd.choice(ODD), "udp": [row()] if shape == 2 else None}
    routers.append({"in": payload, "tabs": sorted(providers.tabs_from_routers(payload))})
TABS = sorted(set(providers.TAB_FOR_PROVIDER.values()))
for i in range(300):
    detected = set(rnd.sample(TABS, rnd.randrange(6)))
    seen = rnd.choice([rnd.sample(TABS, rnd.randrange(6)), [], [None, 1, "docker", ["etcd"]], ["Docker"]])
    fresh.append({"detected": sorted(detected), "seen": seen, "new": providers.newly_seen(detected, seen)})


labels = {tab: monitor._i18n.to_stored(monitor.TAB_LABELS[tab]) for tab in TABS}
blob = json.dumps({"names": names, "overviews": overviews, "routers": routers, "fresh": fresh, "labels": labels}, indent=0).encode() + b"\n"
target = HERE / "vectors.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_bytes(gzip.compress(blob, mtime=0))
print(len(names), "names,", len(overviews), "overviews,", len(routers), "router lists,", len(fresh), "seen lists")
