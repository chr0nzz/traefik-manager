import os
import sys
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

from core import agents_store, monitor, settings  # noqa: E402

print("ready", os.getpid(), flush=True)
for line in sys.stdin:
    what, _, name = line.strip().partition(" ")
    if what == "host":
        settings.modify_settings(lambda s: {"domains": list(s["domains"]) + [name]})
    elif what == "agent":
        def rename(agents, name=name):
            agents[1]["domains"] = list(agents[1]["domains"]) + [name]
        agents_store.modify_agents(rename)
    elif what == "tabs":
        monitor._provider_seen.clear()
        monitor._apply_provider_tabs("a1", "", {"providers": name.split(",")})
    print("done", flush=True)
