import json
import logging
import os
import sys
import tempfile
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
os.environ["SETTINGS_PATH"] = os.path.join(tempfile.mkdtemp(prefix="tm-trusted-"), "manager.yml")
os.environ["BACKUP_DIR"] = os.path.dirname(os.environ["SETTINGS_PATH"])
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
logging.disable(logging.CRITICAL)

from core import env  # noqa: E402

NARROW = "127.0.0.0/8,::1/128,172.16.0.0/12"
PARTS = ["10.0.0.0/8", "10.1.2.3/8", "10.1.2.3", "10.0.0.0/255.0.0.0", "10.1.2.3/255.255.0.0", "10.1.2.3/0.0.0.255", "10.1.2.3/255.0.255.0",
         "0.0.0.0/0", "0.0.0.0/0.0.0.0", "10.0.0.0/255.255.255.255", "1.2.3.4/08", "1.2.3.4/+8", "1.2.3.4/ 8", "1.2.3.4/", "1.2.3.4/33",
         "1.2.3.4/-1", "010.0.0.0/8", "1.2.3", "::1", "::1/128", "::/0", "2001:DB8::/32", "2001:db8::1/64", "2001:db8:0:0:0:0:0:1",
         "2001:db8::/ffff:ffff::", "2001:db8::/032", "2001:db8::/129", "fd00::/8/8", "10.0.0.0/8/8", "x", "/8", "*", "10.0.0.0/8 ", "\t::1",
         "10.0.0.0/255.0.0.0.0", "10.0.0.0/256.0.0.0", "10.0.0.0/0255.0.0.0", "1.2.3.4/0.0.0.0", "1.2.3.4/0.0.0.1", "1.2.3.4/128.0.0.0",
         "1.2.3.4/127.255.255.255", "1.2.3.4/0.0.255.0", "::ffff:10.1.2.3/104", "::ffff:0:0/96", "::ffff:a01:203", "::/90"]
PEERS = ["10.1.2.3", "10.9.9.9", "10.1.9.9", "1.2.3.4", "1.2.3.5", "1.99.0.1", "203.0.113.1", "::1", "2001:db8::1", "2001:db8:1::1",
         "fd00::1", "::ffff:10.1.2.3", "fe80::1%eth0", "", "x"]
cases = []
for mode in ("", "v1", "narrow"):
    for raw in [""] + PARTS + ["10.0.0.0/255.0.0.0, ::1, bad", ",,", "*,::1", "10.0.0.0/8,10.0.0.0/8"]:
        if mode and raw:
            continue
        os.environ["TRUSTED_PROXIES"] = raw or (NARROW if mode == "narrow" else "")
        env.TRUSTED_PROXIES = env.trusted_proxies()
        cases.append({"mode": mode, "raw": raw, "list": env.trusted_proxies_list(),
                      "trusted": {p: env.peer_is_trusted(p) for p in PEERS}})
text = json.dumps(cases, indent=0, ensure_ascii=False) + "\n"
target = HERE / "trusted.json"
if "--check" in sys.argv:
    if not target.exists() or target.read_text() != text:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_text(text)
    print(len(cases), "cases")
