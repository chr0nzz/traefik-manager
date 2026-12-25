import ast
import atexit
import datetime
import gzip
import json
import logging
import os
import random
import shutil
import sys
import tempfile
import threading
import warnings
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
TMP = Path(tempfile.mkdtemp(prefix="tm-mwtemplates-"))
atexit.register(shutil.rmtree, TMP, True)
os.environ["SETTINGS_PATH"] = str(TMP / "manager.yml")

from core import config  # noqa: E402

sys.path.insert(0, str(HERE.parents[1] / "ownfile" / "testdata"))

import ownform as ownfile  # noqa: E402

warnings.warn = lambda *a, **k: None
SOURCE = (V1 / "app.py").read_text()
WANTED = {"load_templates", "save_templates_file"}
FUNCTIONS = ast.Module([n for n in ast.parse(SOURCE).body if isinstance(n, ast.FunctionDef) and n.name in WANTED], [])
FILE = TMP / "templates.yml"
FAILED = []


class _Seen(logging.Handler):
    def emit(self, record):
        FAILED.append(record.getMessage())


log = logging.getLogger("v1-templates")
log.addHandler(_Seen())
log.propagate = False
v1 = {"os": os, "threading": threading, "TEMPLATES_PATH": str(FILE), "_yaml_safe": config.yaml_safe, "yaml": config.yaml, "logger": log}
exec(compile(FUNCTIONS, "app.py", "exec"), v1)

rng = random.Random(20261223)
texts = ["", "\n", "# x\n", "{}\n", "[]\n", "null\n", "0\n", "5\n", "text\n", "- id: a\n  name: b\n", "templates:\n", "templates: []\n", "templates: {}\n", "templates: {id: a, name: b}\n",
         "templates: 5\n", "templates: text\n", "templates: [text, 5, null, [a], {}]\n", "templates: [\n", "templates:\n- id: a\n name: b\n", "other: 1\n",
         "templates:\n- {id: a, name: b}\n", "templates:\n- {id: a, yaml: b}\n", "templates:\n- {name: a, yaml: b}\n", "templates:\n- {id: a, name: '', yaml: b}\n", "templates:\n- {id: a, name: '  ', yaml: b}\n",
         "templates:\n- {id: a, name: b, yaml: c, more: 1}\nother: x\n", "templates:\n- {id: a, name: b, yaml: 1}\n- {id: a, name: c, yaml: 2}\n",
         "templates:\n- &t {id: a, name: b, yaml: c}\n- *t\n- {<<: *t, id: d}\n", "templates:\n- id: a\n  name: b\n  yaml: |\n    headers:\n      x: y\n  \n", "templates:\n- id: a\n  name: b\n  yaml: >-\n    one\n    two\n",
         "templates:\n- id: a\n  name: b\n  id: c\n", "templates: [{id: a, name: [b, 1, {c: d}], yaml: {e: [f, null, true, 1.5]}}]\n", "\ufefftemplates:\n- {id: a, name: b}\n", "templates:\r\n- id: a\r\n  name: b\r\n",
         json.dumps({"templates": [{"id": "a", "name": "b", "yaml": "c: d"}]}), "templates:\n- {id: a, name: '" + "\u00e9" * 150 + "'}\n", "templates:\n- {id: a, name: '" + "\U0001f389" * 101 + "'}\n"]
FORMS = [t for t, _ in json.loads(gzip.decompress((HERE.parents[1] / "ownfile/testdata/load.json.gz").read_bytes()))]
KNOWN = set(FORMS)
for t in FORMS:
    if t and "\n" not in t and f"- a: {t}\n  b: {t}\n" in KNOWN:
        texts += [f"templates:\n- id: {t}\n  name: x\n  yaml: a\n", f"templates:\n- id: a\n  name: {t}\n  yaml: {t}\n", f"templates: [{{id: a, name: b, yaml: {t}}}]\n"]

POOL = [chr(c) for c in list(range(0, 0x250)) + [0x85, 0x2028, 0x2029, 0xfeff, 0xd800, 0xdc00, 0x1f389, 0xffff]] + [" ", "\n"] * 60 + list(":,[]{}#-?'\"&*!|>%@`\\") * 4
BODIES = ["headers:\n  frameDeny: true\n  customResponseHeaders:\n    X-A: \"b\"\n", "basicAuth:\n  users:\n    - \"admin:$2y$05$abc/def.\"\n", "rateLimit:\r\n  average: 10\r\n", "{{ env \"X\" }}", "a: 1  \nb:\t2\n\n\n", " lead", "trail ", "\n", "null", "5"]
BODIES += ["".join(rng.choice(POOL) for _ in range(rng.randint(1, 60))) for _ in range(800)]
for i, b in enumerate(BODIES):
    FILE.unlink(missing_ok=True)
    try:
        v1["save_templates_file"]([{"id": f"id-{i}", "name": b[:100], "yaml": b}, {"id": b, "name": "n", "yaml": "x"}])
        texts.append(FILE.read_text(encoding="utf-8", errors="strict"))
    except (UnicodeError, ValueError):
        continue


def odd(v, nested=False):
    if isinstance(v, bytes) or v != v:
        return True
    if isinstance(v, datetime.date) or isinstance(v, str) and v != ownfile._join(v):
        return nested
    if isinstance(v, dict):
        return any(odd(x, True) for kv in v.items() for x in kv) or any(not isinstance(k, str) for k in v)
    return isinstance(v, (list, tuple, set)) and any(odd(x, True) for x in v)


def read(text):
    with open(FILE, "w", encoding="utf-8", newline="") as f:
        f.write(text)
    FAILED.clear()
    return [[ownfile._join(t[k]) for k in ("id", "name", "yaml")] for t in v1["load_templates"]()]


cases, skipped = [], 0
for t in dict.fromkeys(texts):
    try:
        t.encode()
    except UnicodeEncodeError:
        continue
    want = read(t)
    if want:
        raw = config.yaml_safe.load(t)
        if any(odd(v) for e in raw["templates"] if isinstance(e, dict) for k, v in e.items() if k in ("id", "name", "yaml")):
            skipped += 1
            continue
        stored = ownfile.dumps(raw)
        back = read(stored)
        if back != want:
            sys.exit(f"v1 reads the JSON form of {t[:300]!r} differently:\n{back!r}\n{want!r}")
        cases.append([t, want, stored])
    else:
        cases.append([t, None if FAILED else want, None])
blob = json.dumps(cases, ensure_ascii=False, indent=0).encode() + b"\n"
target = HERE / "v1.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases, {sum(1 for c in cases if c[1])} with templates, {sum(1 for c in cases if c[1] is None)} v1 cannot read, {skipped} with bytes, nan or nested dates and surrogates left out, {target.stat().st_size} bytes")
