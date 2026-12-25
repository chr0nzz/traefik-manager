import gzip
import json
import os
import random
import re
import shutil
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
HERE = Path(__file__).resolve().parent
TMP = Path(tempfile.mkdtemp(prefix="tm-agenttext-"))
os.environ.update(SETTINGS_PATH=str(TMP / "manager.yml"), CONFIG_PATH=str(TMP / "dynamic.yml"), BACKUP_DIR=str(TMP / "b"))
os.environ.pop("CONFIG_PATHS", None)
os.environ.pop("CONFIG_DIR", None)
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

from flask import Flask  # noqa: E402
from flask_babel import Babel  # noqa: E402

from core import config  # noqa: E402

MARK = re.compile("__TM_TPL_[0-9a-f]{16}_")
app = Flask("vectors")
Babel(app)

TPL = ['{{ env "HOST" }}', "{{ .Port }}", "{{x}}", '{{ index .L "a@b" }}', "{{- if true -}}", "{{ `raw` }}", "{{ caf\u00e9 }}",
       "{{}}", '{{ printf "%s:%d" .A 5 }}', "{{ 'q' }}", "{{ a | b }}", "{{ #c }}"]
LIT = ["__TM_TPL_", "__TM_TPL_00_7b7b2078207d7d__", "__TM_TEMPLATE_0__", "__TM_TPL__TM_TPL_", "__TM_USER_1__", "TM_TEMPLATE_x"]
HEAD = "http:\n  routers:\n"
SHAPES = {
    "empty": "", "blank": "\n\n", "map": "{}\n", "null": "null\n", "dash": "---\n", "comment-only": "# {{ a }}\n",
    "list": "- a\n- {{ b }}\n", "text": "just text\n", "template-text": "{{ all }}\n", "zero": "0\n", "false": "false\n", "empty-list": "[]\n",
    "empty-text": "''\n", "number": "5\n",
    "dup": HEAD + "    a: {rule: x}\n    a: {rule: y}\n", "dup-template": HEAD + "    {{ a }}: {rule: x}\n    {{ a }}: {rule: y}\n",
    "same-template-two-spellings": HEAD + "    {{ a }}: {rule: x}\n    \"\\x7b{ a }}\": {rule: y}\n",
    "broken": "http: [\n", "broken-tab": "http:\n\trouters: {}\n", "control": HEAD + "{{ range .R }}\n    a: 1\n{{ end }}\n",
    "crlf": "http:\r\n  routers:\r\n    a:\r\n      rule: \"{{ x }}\"\r\n", "cr": "http:\r  routers: {}\r",
    "crlf-comment": "http: # c\r\n  # d\r\n  routers: {}\r\ntls: {}\r\n", "cr-in-template": "http:\n  a: \"{{ x\r\n y }}\"\n",
    "bom": "\ufeffhttp: {}\n", "null-sections": "http:\n  routers:\n  services:\ntcp:\nudp:\ntls:\n  options:\n",
    "nel": "http:\n  a: \"x\u0085y\"\n", "ls": "http:\n  a: \"{{ x }}\u2028\"\n", "two-docs": "http: {}\n---\ntcp: {}\n",
    "anchor": HEAD + "    a: &x {rule: \"{{ r }}\"}\n    b: *x\n", "merge": "x: &x {a: 1}\nhttp:\n  <<: *x\n", "tag": "http:\n  a: !!str {{ x }}\n",
    "escaped": 'http:\n  a: "\\x7b{ x }}"\n  b: "{{ \\"x\\" }}"\n  c: \'{{ "it\'\'s" }}\'\n',
    "nested": "http:\n  a: {{ {{ x }} }}\n  b: '{{{ x }}}'\n  c: '{ { x } }'\n  d: '{{ x } }}'\n",
    "multi-line": 'http:\n  a: "{{ x\n    y }}"\n  b: foo {{ x }}\n    bar\n  c: 1\n',
    "long": "http:\n  a: " + "w " * 900 + "{{ x }}\n", "wide": "http:\n  a: {{ " + "x" * 2100 + " }} b c d\n",
}


def rnd_text(r):
    parts = []
    for _ in range(r.randint(1, 3)):
        parts.append(r.choice([r.choice(TPL), r.choice(TPL), "Host(`", "`)", "a", "b c", "1", ":80", "http://", "true", " ", r.choice(LIT), "x#y", ", ", "@file"]))
    return "".join(parts).strip() or "t"


def rnd_scalar(r, flow=False):
    t = rnd_text(r)
    style = r.randint(0, 5)
    if style <= 1:
        return "'" + t.replace("'", "''") + "'"
    if style == 2:
        return '"' + t.replace("\\", "\\\\") + '"' if '"' not in t else "'" + t.replace("'", "''") + "'"
    if style == 3:
        return str(r.choice([1, 0, 80, "true", "false", "null", "1.5", "text", "10s", "''"]))
    if flow and any(c in t for c in ",[]"):
        return "z"
    return t


def rnd_node(r, depth, pad):
    kind = r.randint(0, 9)
    if depth > 0 and kind <= 4:
        out = []
        for i in range(r.randint(1, 4)):
            key = f"k{i}" if r.random() < 0.8 else r.choice(["{{ k%d }}", "a{{ k%d }}", "'{{ k%d }}'", '"{{ k%d }}-x"']) % i
            note = r.choice(["", "", "", "", "  # note", " # {{ c }}"])
            if r.random() < 0.08:
                out.append(pad + "# " + r.choice(["plain", "see {{ x }}", "__TM_TPL_ here"]))
            if r.random() < 0.05:
                out.append("")
            child = rnd_node(r, depth - 1, pad + "  ")
            if child.startswith("\n"):
                out.append(pad + key + ":" + note + child)
            else:
                out.append(pad + key + ": " + child + ("" if child.startswith(("|", ">")) else note))
        return "\n" + "\n".join(out)
    if depth > 0 and kind <= 6:
        return "\n" + "\n".join(pad + "- " + rnd_scalar(r) for _ in range(r.randint(1, 3)))
    if kind == 7:
        return "[" + ", ".join(rnd_scalar(r, True) for _ in range(r.randint(0, 3))) + "]"
    if kind == 8:
        return "{" + ", ".join(f"f{i}: " + rnd_scalar(r, True) for i in range(r.randint(0, 3))) + "}"
    if kind == 9:
        head = r.choice(["|", ">", "|-", ">-"])
        return head + "\n" + "\n".join(pad + "  " + r.choice(["one", "two {{ x }}", "{{ y }}", "three four"]) for _ in range(r.randint(1, 3)))
    return rnd_scalar(r)


def documents():
    for k, v in SHAPES.items():
        yield k, v
    for i, t in enumerate(TPL + LIT):
        for form, wrap in (("plain", "{}"), ("dq", '"{}"'), ("sq", "'{}'"), ("mid", "Host(`{}`) && x"), ("dqmid", '"a {} b"')):
            yield f"value-{i}-{form}", "http:\n  a: " + wrap.replace("{}", t) + "\n  b: 1\n"
            yield f"key-{i}-{form}", "http:\n  " + wrap.replace("{}", t) + ": 1\n  b: 2 # c\n"
            yield f"flow-{i}-{form}", "http: {a: " + wrap.replace("{}", t) + ", l: [" + wrap.replace("{}", t) + ", x]}\n"
    for n in range(int(os.environ.get("TM_AGENTTEXT_RANDOM", "3000"))):
        r = random.Random(n)
        yield f"random-{n}", "http:" + rnd_node(r, 3, "  ") + "\n" + ("tcp:" + rnd_node(r, 2, "  ") + "\n" if r.random() < 0.4 else "")


def plain(v):
    if isinstance(v, dict):
        return {"m": [[k if isinstance(k, str) else {"odd": repr(k)}, plain(x)] for k, x in v.items()]}
    if isinstance(v, list):
        return {"l": [plain(x) for x in v]}
    if isinstance(v, bool) or v is None:
        return v
    if isinstance(v, int):
        return {"i": str(int(v))}
    if isinstance(v, float):
        return {"f": repr(float(v))}
    if isinstance(v, str):
        return str(v)
    return {"odd": type(v).__name__}


cases = []
with app.test_request_context("/"):
    for name, text in documents():
        case = {"name": name, "text": text}
        try:
            data = config.load_config_text(text, "f.yml")
            case["value"] = plain(data)
            out = config.dump_config_text(data)
            case["dump"] = out
            case["leak"] = len(MARK.findall(out)) != len(MARK.findall(text))
        except config.ConfigUnreadable as e:
            case["error"] = str(e.detail) or "it is not a map of sections"
        cases.append(case)

blob = json.dumps({"cases": cases}, ensure_ascii=False, indent=0).encode("utf-8", "surrogatepass") + b"\n"
blob = re.sub(rb"__TM_TPL_[0-9a-f]{16}_", b"__TM_TPL_5eed5eed5eed5eed_", blob)
target = HERE / "agenttext.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if os.environ.get("TM_AGENTTEXT_OUT"):
    target = Path(os.environ["TM_AGENTTEXT_OUT"])
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases to {target.name}")
