import gzip
import json
import os
import shutil
import sys
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-agenterrors-"
os.environ["TM_VIEWS_SECRET_KEY"] = "agenterrors-corpus-secret-key-0123456789"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from core import agent_errors as ae  # noqa: E402


class Seen(dict):
    def __missing__(self, key):
        self[key] = f"\0{key}"
        return self[key]


table = {}
real = ae.gettext, ae.ngettext, getattr(ae, "int", None)
for code, fn in sorted(ae.MESSAGES.items()):
    got = {}
    ae.gettext = lambda msgid, **kw: got.update(id=msgid, params={k: v[1:] for k, v in kw.items()})
    ae.int = lambda v: v
    ae.ngettext = lambda one, many, n, **kw: got.update(id=one, plural=many, n=n[1:], params={k: v[1:] for k, v in kw.items()})
    fn(Seen())
    table[code] = {k: v for k, v in got.items() if v}
ae.gettext, ae.ngettext = real[:2]
del ae.int

FULL = {"detail": "why %s 100%", "url": "http://x", "limit": 5, "name": "n<b>", "users": "a, b", "seconds": 12, "file": "acme.json", "path": "/p", "removed": 2, "status": 403}
PARAMS = {"full": FULL, "none": None, "empty": {}, "list": [1], "one": {**FULL, "removed": 1}, "text": {**FULL, "removed": "3", "seconds": "9", "limit": 1.5},
          "odd": {**FULL, "removed": "x", "detail": None, "file": True, "name": 5}}
cases = []
for lang in ("en", "de", "pl", "ja"):
    with harness.tm.app.test_request_context("/", headers={"Accept-Language": lang}):
        for code in [*sorted(ae.MESSAGES), "nope", "", None, 5, ["unauthorized"]]:
            for pname, params in PARAMS.items():
                if pname != "full" and lang not in ("en", "de"):
                    continue
                body = {"ok": False, "error": "agent text", "code": code, "params": params}
                cases.append({"lang": lang, "in": dict(body), "out": ae.localize(body)})
            body = {"reason": "agent reason", "reason_code": code, "error": "plain"}
            cases.append({"lang": lang, "in": dict(body), "out": ae.localize(body)})
        for body in ({"error": 5, "code": "unauthorized"}, {"error": "x"}, {"reason": None, "reason_code": "acme_read_only"}, {}):
            cases.append({"lang": lang, "in": dict(body), "out": ae.localize(dict(body))})
shutil.rmtree(harness.TMP, ignore_errors=True)
known = json.loads((HERE.parent / "messages.json").read_text())
if other := [code for code in table if known.get(code) != table[code]]:
    sys.exit(f"messages.json has another text than v1 for {', '.join(other)}")
blob = json.dumps(cases, sort_keys=True, ensure_ascii=False, separators=(",", ":")).encode() + b"\n"
target = HERE / "vectors.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"{target.name}: {len(cases)} cases")
