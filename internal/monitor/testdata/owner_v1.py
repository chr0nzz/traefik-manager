import json
import logging
import os
import signal
import sys
import time
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

from core import monitor  # noqa: E402

logging.disable(logging.CRITICAL)
FOLDER = Path(os.environ["SETTINGS_PATH"]).parent
log = os.open(FOLDER / "cycles.log", os.O_WRONLY | os.O_APPEND | os.O_CREAT, 0o644)


def note(what):
    os.write(log, f"v1 {os.getpid()} {what}\n".encode())


def count():
    note("begin")
    mine = monitor._section("count")
    mine["n"] = mine.get("n", 0) + 1
    time.sleep(0.003)
    note("end")


def alternate():
    names = os.environ["TM_CHECKS"].split(",")
    raised = []
    monitor._notify = lambda kind, text, category: raised.append(f"{kind} {category} {text}")
    monitor._checks = [c for c in monitor._checks if c[0] in names]
    print("ready", flush=True)
    for line in sys.stdin:
        monitor._now = lambda now=float(line): now
        raised.clear()
        monitor._persist_ok = True
        monitor._state.clear()
        monitor.run_checks_once()
        print(json.dumps(raised), flush=True)


if os.environ.get("TM_CHECKS"):
    alternate()
    sys.exit(0)
monitor.LOOP_TICK = 0.004
release = monitor._release_lock
monitor._release_lock = lambda: (note("released"), release())
monitor._checks = [("count", 0, count)]
signal.signal(signal.SIGTERM, lambda *_: (monitor.stop(), os._exit(0)))
note("owns" if monitor.start() else "waits")
while True:
    time.sleep(0.05)
