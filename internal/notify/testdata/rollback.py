import json
import logging
import os
import sys
from pathlib import Path

sys.dont_write_bytecode = True
target = Path(sys.argv[1])
os.environ["SETTINGS_PATH"] = str(target.parent / "manager.yml")
sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "contract" / "tools"))

import host_v1  # noqa: E402

host_v1.use()
logging.disable(logging.CRITICAL)

from core import notifications as noti  # noqa: E402

noti.env.NOTIFICATIONS_PATH = str(target)
entries = noti.get_notifications()
if "--add" in sys.argv:
    if not noti.add_notification("info", "written by v1 : ? x", "config", webhook=False):
        sys.exit("v1 could not write")
print(json.dumps(entries))
