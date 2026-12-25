import gzip
import json
import logging
import os
import random
import shutil
import sys
import tempfile
import time
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-monitor-"))
os.environ["SETTINGS_PATH"] = str(TMP / "manager.yml")
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
logging.disable(logging.CRITICAL)

from core import env, monitor  # noqa: E402

env.CONFIG_DIR = str(TMP)
FILE = TMP / "monitor.json"
NOW = 1797700000.123457
monitor._now = lambda: NOW
monitor._notify = lambda *a: None
KNOWN = {"host", "a1"}


def fresh(text):
    monitor._state.clear()
    monitor._memory_state.clear()
    monitor._persist_ok = True
    if text is None:
        FILE.unlink(missing_ok=True)
    else:
        FILE.write_bytes(text)


rnd = random.Random(26)
WORDS = ["host|web@file", "web@file", "a1|x", "a2|y", "a|b|c", "", "\u00e9 \u5b57", "\U0001f389", "it's \"q\" \\ /", "\x00\x1f\x7f\u2028", "|", "host|", "up"]
NUMS = [0, 1, -1, 1.0, 0.5, -0.0, 1e16, 1e-5, 1.5e300, 123456789012345678901234567890, 1797693158.599354, 2 ** 53 + 1, 5e-324, 100000.0, 1e22, 0.1 + 0.2]


def value(depth=0):
    kind = rnd.randrange(8 if depth < 3 else 5)
    if kind == 0:
        return rnd.choice(NUMS)
    if kind == 1:
        return rnd.choice(WORDS)
    if kind == 2:
        return rnd.choice([None, True, False])
    if kind in (3, 4):
        return rnd.uniform(-1e6, 2e9)
    if kind == 5:
        return [value(depth + 1) for _ in range(rnd.randrange(4))]
    return {rnd.choice(WORDS): value(depth + 1) for _ in range(rnd.randrange(5))}


texts = {}
for f in sorted((ROOT / "contract" / "upgrade" / "fixtures").glob("*/config/monitor.json")):
    texts["fixture " + f.parts[-3]] = f.read_bytes()
SPEC = {"id": "HTTP %(code)s", "params": {"code": 502}}
texts["routes"] = json.dumps({"due": {"routes": NOW - 30}, "routes": {"web@file": {"state": "down", "fails": 2, "last": {"error": SPEC, "latency_ms": 12, "at": NOW - 31}}, "a1|x@file": {"state": "up"}}, "routes_meta": {"checked_at": NOW - 31}, "later": {"x": [1]}}).encode()
for i in range(400):
    state = {k: value() for k in rnd.sample(["due", "agents", "certs", "traefik", "crowdsec", "geoip", "updates", "routes", "new section"], rnd.randrange(1, 8))}
    texts[f"random {i}"] = json.dumps(state, ensure_ascii=rnd.random() < .5, indent=rnd.choice([None, None, 2])).encode()
texts["same key twice"] = b'{"a": {"x": 1, "y": 2, "x": 3}, "b": 1, "a": {"z": 0}}'
texts["numbers"] = b'{"a": [1E5, 1.50, -0, -0.0, 12345678901234567890123, 1e400, 0.1e1, 1e-400]}'.replace(b", 1e400", b"")
texts["escapes"] = b'{"a": "\\u00e9\\/\\n\\ud83c\\udf89", "\\u0062": 1}'
texts["spaces"] = b' \r\n\t{ "a" : { } , "b" : [ ] }\n\n'
round_trips = []
for name, raw in texts.items():
    fresh(raw)
    monitor._state.update(monitor._read_state())
    monitor._write_state()
    plain = FILE.read_text()
    for section in ("traefik", "routes", "certs", "agents"):
        monitor._prune(monitor._migrate_host_keys(monitor._section(section)), KNOWN)
    monitor._section("due")["new"] = NOW
    monitor._write_state()
    round_trips.append({"name": name, "text": raw.decode(), "plain": plain, "edited": FILE.read_text()})

cycles = []
CHECKS = [("fast", 60, "ok"), ("slow", 86400, "ok"), ("fails", 60, "fails"), ("quiet", 120, "none")]


def make(name, kind):
    def run():
        ran.append(name)
        section = monitor._section(name)
        section["runs"] = section.get("runs", 0) + 1
        if kind == "fails":
            raise RuntimeError("no")
        return [("info", f"{name} says", "config"), ("error", f"{name} again", "agent")] if kind == "ok" else None
    return run


for i, dues in enumerate([None, {}, {"fast": NOW}, {"fast": NOW - 59.9, "slow": NOW - 86399}, {"fast": NOW - 60, "slow": NOW - 86400}, {"fast": NOW - 61, "slow": 5}, {"fast": "x", "slow": None}, {"fast": True, "slow": [1]},
                          {"fast": NOW + 500}, {n: NOW for n, _s, _k in CHECKS}, {n: NOW - 10 for n, _s, _k in CHECKS}, "text", [1]]):
    for force in (False, True):
        ran = []
        text = json.dumps({"other": {"kept": 1.5}, **({} if dues is None else {"due": dues}), "fast": {"runs": 4}}).encode()
        fresh(text)
        monitor._checks[:] = [(n, s, make(n, k)) for n, s, k in CHECKS]
        raised = monitor.run_checks_once(force=force)
        cycles.append({"text": text.decode(), "force": force, "ran": ran, "raised": [list(r) for r in raised], "after": FILE.read_text()})
blob = json.dumps({"now": NOW, "round_trips": round_trips, "cycles": cycles}, ensure_ascii=True, indent=0).encode() + b"\n"
target = HERE / "state.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_bytes(gzip.compress(blob, mtime=0))
print(len(round_trips), "states,", len(cycles), "cycles")
