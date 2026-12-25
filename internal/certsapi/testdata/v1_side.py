import os
import sys
from pathlib import Path

sys.dont_write_bytecode = True
os.environ["DOCKER_HOST"] = "tcp://127.0.0.1:1"
sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

import core.monitor as monitor  # noqa: E402

monitor.start = lambda: False
from core.env import logger  # noqa: E402

logger.disabled = True
import app as tm  # noqa: E402
from core import acme_store  # noqa: E402

taken = []
print("ready", flush=True)
for line in sys.stdin:
    cmd, *args = line.split()
    if cmd == "remove":
        path, name, count = args
        done = 0
        for i in range(int(count)):
            done += acme_store.remove(path, [("le", f"{name}{i}")])[0]
        print("removed", done, flush=True)
    elif cmd == "take":
        with tm.app.test_request_context(environ_base={"REMOTE_ADDR": args[0]}):
            got, wait = tm._restart_take(args[1])
        if got:
            taken.append(got)
        print("take", "refused" if wait else "ok", flush=True)
    elif cmd == "release":
        tm._restart_release(taken.pop())
        print("released", flush=True)
