import json
import os
import sys
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

import core.monitor as monitor  # noqa: E402

monitor.start = lambda: False

from core import crowdsec as cs  # noqa: E402

print("ready", os.getpid(), flush=True)
for line in sys.stdin:
    what = line.strip()
    try:
        if what == "decisions":
            rows, mode = cs.cs_decisions_stream()
        elif what == "alerts":
            rows, mode = cs.cs_alerts(cs.cs_alert_limit())
        elif what == "reset":
            cs.cs_stream_reset()
            cs.cs_alerts_reset()
            rows, mode = [], "reset"
        out = {"ids": sorted(r["id"] for r in rows), "mode": str(mode)}
    except Exception as e:
        out = {"error": str(e)}
    print(json.dumps(out), flush=True)
