import os
import sys
import time
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

from core import config, locks  # noqa: E402
from core import settings as settings_mod  # noqa: E402

path, count = sys.argv[1], int(sys.argv[2])
ledger = len(sys.argv) > 3 and sys.argv[3] == "ledger"
print("ready", flush=True)
sys.stdin.readline()
for i in range(count):
    with locks.config_edit_lock("config:local"):
        cfg = config.load_config(path)
        time.sleep(0.004)
        cfg["http"]["routers"][f"py{i}"] = {"rule": f"Host(`p{i}`)", "service": "s"}
        config.save_config(cfg, path)
        if ledger:
            base = dict(settings_mod.load_settings().get("managed_middlewares") or {})
            after = dict(base)
            after[f"py{i}-headers"] = {"kind": "route-headers", "route": f"py{i}"}
            settings_mod.merge_settings_dicts({"managed_middlewares": base}, managed_middlewares=after)
print("done", os.getpid(), flush=True)
