import itertools
import json
import re
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import policy  # noqa: E402

app = policy.load_app()

from urllib.parse import unquote  # noqa: E402

from werkzeug.exceptions import MethodNotAllowed, NotFound  # noqa: E402
from werkzeug.routing import RequestRedirect  # noqa: E402

VALUES = ["x", "123", "a/b", "proxy", "routes", "raw", "search", "manifest.json",
          "\u0661\u0662", "..", "a/b/raw", "-1"]
METHODS = ["GET", "POST", "PUT", "HEAD", "OPTIONS", "DELETE", "TRACE"]

rules = [r.rule for r in app.app.url_map.iter_rules()]
statics = sorted({p for r in rules for p in r.strip("/").split("/") if p and "<" not in p})
paths = {"/", "", "//", "/api/", "/api//routes", "/static/", "/static//x", "/login/", "/LOGIN", "/api/routes/",
         "/api/agents/proxy/a", "/api/agents/proxy/a/", "/api/agents/proxy//b", "/api/routes//raw",
         "/api/routes/a//b/raw", "/api/crowdsec/decisions/", "/api/backup/delete/a/b", "/static/a/../b",
         "/static/a\nb", "/api/agents/x\ny", "/api/agents/proxy/a/b\nc", "/static/a//b", "//static//a", "/api//agents//proxy//a//b",
         "//api///save", "/save//", "/login//otp", "/login/otp//", "/setup//test-git", "/static//manifest.json", "/%2F", "/a b", "/\u00e9",
         "/static/\u00e9//x", "/api/agents//x", "/api/backup/git//repo"}
conv = re.compile(r"<[^>]+>")
for r in rules:
    slots = len(conv.findall(r))
    for combo in itertools.product(VALUES, repeat=slots) if slots <= 2 else [tuple(VALUES[:slots])]:
        it = iter(combo)
        paths.add(conv.sub(lambda m: next(it), r))
for a in statics:
    paths.add(f"/api/{a}")
    paths.add(f"/{a}")
    for b in ("x", "routes", "raw", "search", "proxy"):
        paths.add(f"/api/{a}/{b}")
        paths.add(f"/api/agents/{a}/{b}")

adapter = app.app.url_map.bind("localhost")


def redirect_path(e):
    return unquote(e.new_url[len("http://localhost"):])


lines = []
for path in sorted(paths):
    for method in METHODS:
        try:
            rule, args = adapter.match(path, method, return_rule=True)
            res = ["match", rule.rule, json.dumps({k: path.split("/")[-1] if isinstance(v, int) else v for k, v in sorted(args.items())}, ensure_ascii=False)]
            if method == "OPTIONS":
                exempt = rule.endpoint in app._PASSWORD_CHANGE_EXEMPT
                res = ["options", ",".join(sorted(adapter.allowed_methods(path))), str(exempt).lower()]
        except RequestRedirect as e:
            res = ["redirect", json.dumps(redirect_path(e), ensure_ascii=False), "-"]
        except MethodNotAllowed as e:
            res = ["method", ",".join(sorted(e.valid_methods)), "-"]
        except NotFound:
            res = ["none", "-", "-"]
        lines.append("\t".join([method, json.dumps(path, ensure_ascii=False)] + res))

text = "\n".join(lines) + "\n"
target = HERE / "werkzeug.tsv"
if "--check" in sys.argv:
    if not target.exists() or target.read_text() != text:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_text(text)
if "--check" not in sys.argv:
    print(len(lines), "cases")
