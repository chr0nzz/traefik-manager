import gzip
import json
import os
import random
import shutil
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-notify-params-"))
CFG = TMP / "config"
CFG.mkdir()
os.environ["SETTINGS_PATH"] = str(CFG / "manager.yml")
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
sys.dont_write_bytecode = True

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

from ruamel.yaml import YAML  # noqa: E402

from core import env  # noqa: E402
from core import notifications as noti  # noqa: E402

env.NOTIFICATIONS_PATH = str(CFG / "notifications.yml")
noti.env.NOTIFICATIONS_PATH = env.NOTIFICATIONS_PATH


def names():
    out = set()
    chars = [chr(c) for c in range(0x20, 0x7f)] + ["\u00a0", "\u0085", "\u2028", "\u2029", "\ufeff", "\u3000", "\u00e9",
                                                   "\U0001f600", "\u200b", "\ue000", "\t", "\x0b", "\x0c", "\x1c"]
    tails = ["", "x", " x", ":", " #", "#", ": x", "?", "-", " ", "x:", "x?", "x ?", ", x", "x,", "x]", "x}"]
    for c in chars:
        for t in tails:
            for mid in ("", "a", " a "):
                out.add(c + mid + t)
        for w in ("a{}b", "a {} b", "a{}", "a {}", " {}", "{} ", "\t{}"):
            out.add(w.format(c))
    rnd = random.Random(7)
    while len(out) < 30000:
        out.add("".join(rnd.choice(chars) for _ in range(rnd.randint(1, 7))))
    out.discard("")
    return sorted(out)


def v1_write(entries):
    noti._write_file(entries, 2)
    with open(env.NOTIFICATIONS_PATH, encoding="utf-8") as f:
        return f.read()


def v1_same(name):
    entry = {"ts": "2025-01-01 00:00:00", "type": "success", "msg": f"Route {name} created", "category": "config", "at": 1,
             "i18n": {"id": "Route %(name)s created", "params": {"name": name}}, "id": 1}
    text = v1_write([entry])
    try:
        back = YAML(typ="safe").load(text)
    except Exception:
        return False, text
    try:
        got = back[0]
        return got["i18n"]["params"]["name"] == name and got["msg"] == entry["msg"], text
    except Exception:
        return False, text


def rand_value(rnd, depth=0):
    kind = rnd.randrange(9 if depth < 3 else 6)
    if kind == 0:
        return None
    if kind == 1:
        return rnd.choice([True, False])
    if kind == 2:
        return rnd.randint(-10**12, 10**12)
    if kind == 3:
        return rnd.choice([0.0, 1.5, -2.25, 1e16, 1.5e-7, 123456.789, 1e300])
    if kind in (4, 5):
        return "".join(rnd.choice("ab :#-'\"\\\t\n\x85\u2028\u2029\u00a0\ufeff\u00e9\U0001f600x{}[],&*!|>%@`?") for _ in range(rnd.randint(0, 12)))
    if kind in (6, 7):
        return {"".join(rnd.choice("abk: -") for _ in range(rnd.randint(1, 5))): rand_value(rnd, depth + 1) for _ in range(rnd.randint(0, 4))}
    return [rand_value(rnd, depth + 1) for _ in range(rnd.randint(0, 4))]


def values():
    rnd = random.Random(11)
    out = []
    for _ in range(400):
        v = [rand_value(rnd) for _ in range(rnd.randint(0, 3))]
        out.append([v, v1_write(v)])
    return out


rows = [[n, *v1_same(n)] for n in names()]
vals = values()
shutil.rmtree(TMP, ignore_errors=True)
blob = json.dumps({"names": rows, "values": vals}, ensure_ascii=False, separators=(",", ":")).encode() + b"\n"
target = HERE / "params.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(rows)} names, {len(vals)} values, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(rows)} names to {target.name} ({sum(1 for r in rows if not r[1])} v1 writes differently)")
