import json
import os
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-reach-"))
os.environ.update(SETTINGS_PATH=str(TMP / "manager.yml"), GIT_CONFIG_GLOBAL=str(TMP / "gitconfig"))
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

from core import reachability as reach  # noqa: E402

BASES = ["https://app.test/", "http://app.test:8080/a/b?c=1", "https://[2001:db8::1]/", "http://10.0.0.5"]
HOSTS = ["auth.test", "AUTH.test", "app.test", "APP.TEST", "app.test.", "[::1]", "[2001:db8::1]", "10.0.0.5", "\u212auth.test",
         "\u0130.test", "auth.test:8443", "user@auth.test", "user:pw@auth.test", "a@b@auth.test", "", "[bad", "bad]",
         "[fe80::1%25eth0]", "auth.test\u00e4", "xn--auth.test", "%41uth.test", "auth.test%2f", "[v1.x]", "[vx]", "[1.2.3.4]",
         "\uff41uth.test", "auth\u3002test", "a\u2100b.test", "a b.test", "\tauth.test"]
SCHEMES = ["https://", "http://", "HTTPS://", "Http://", "//", "ftp://", "https:", "http:", "javascript:", "", "  https://",
           "\x00https://", "h\nttps://", "https:///", "git+ssh://", "1http://"]
PATHS = ["", "/", "/x?y=1#z", "?q", "#f", "\\x", "/a b"]
locations = set()
for s in SCHEMES:
    for h in HOSTS:
        for p in PATHS[:3]:
            locations.add(s + h + p)
for p in PATHS + ["login", "../x", "./y", "///x", "\\\\auth.test", "//", "/", "%2f%2fauth.test", "data:text/html,x",
                  "mailto:a@auth.test", "about:blank", "https://auth.test:99999/", "https://auth.test:x/", "https://[::1]:x/"]:
    locations.add(p)
cases = []
for base in BASES:
    for loc in sorted(locations):
        for code in (301, 302, 303, 307, 308, 200, 304):
            if code not in (302, 200) and loc not in ("//auth.test", "https://auth.test/"):
                continue
            cases.append({"base": base, "code": code, "location": loc, "host": reach.redirect_target_host(base, code, loc)})

text = json.dumps(cases, indent=0, ensure_ascii=False) + "\n"
target = HERE / "redirect.json"
if "--check" in sys.argv:
    if not target.exists() or target.read_text() != text:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_text(text)
print(len(cases))
