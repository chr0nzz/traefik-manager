import atexit
import gzip
import json
import os
import random
import shutil
import sys
import tempfile
import warnings
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
TMP = tempfile.mkdtemp(prefix="tm-ownfile-")
atexit.register(shutil.rmtree, TMP, True)
os.environ["SETTINGS_PATH"] = os.path.join(TMP, "manager.yml")

from ruamel.yaml import YAML  # noqa: E402
from core.config import state_yaml  # noqa: E402

sys.path.insert(0, str(HERE))

import ownform as ownfile  # noqa: E402

warnings.simplefilter("ignore")
warnings.warn = lambda *a, **k: None

rng = random.Random(20261222)
texts = []


def add(*items):
    texts.extend(items)


SCALARS = [
    "", "~", "null", "Null", "NULL", "nUll", "true", "True", "TRUE", "tRue", "false", "yes", "no", "on", "off", "y", "n", "0", "-0", "+0",
    "1", "-1", "+1", "007", "017", "0o17", "0O17", "0b101", "0x1F", "0xfg", "1_000", "_1", "1_", "+_", "123456789012345678901234567890",
    "0xffffffffffffffffffff", "-0b11", "1.0", "1.", ".5", "-.5", "+.5", "._", "1e3", "1e+3", "1E-3", "1.5e10", ".5e3", ".5e+3", "1e400",
    "-1e400", "1e16", "1e-5", "123456789.123456789", "1.0e+300", ".inf", "-.inf", "+.INF", ".Inf", ".iNf", ".nan", ".NaN", "NaN", "Infinity",
    "0.1", "1:30", "12:30:45", "190:20:30.15", "2026-12-22", "2026-1-2", "2026-13-01", "2026-02-30", "0000-01-01", "2026-12-22 10:00:00",
    "2026-12-22T10:00:00Z", "2026-1-2 3:04:05", "2026-12-22 10:00:00.5", "2026-12-22 10:00:00.1234567", "2026-12-22 23:59:59.9999999",
    "2026-12-22 10:00:00 +02:00", "2026-12-22 10:00:00-05", "2026-12-22 10:00:00 +25:00", "2026-12-22 24:00:00", "2026-12-22 10:00",
    "2026-12-22 10:00:00 -00:00", "9999-12-31 23:59:59.9999999", "2026-12-22t10:00:00.000", "2026-12-22  10:00:00 Z", "<<", "=", "a b", "a  b", "a:b", "a: b", "a :b", "a#b", "a #b",
    "#a", "-", "- a", "-a", "?", "? a", "?a", ":", ": a", ":a", ":a: b", "::", "a:", "a::", "a,b", "a, b", "[a", "a]", "a]b", "{a", "a}",
    "a}b", "*a", "&a", "&a b", "&a", "!a", "!a b", "!", "! a", "! 5", "!!", "!!str", "!!str 5", "!!int 5", "!!int '5'", "!!int a", "!!float 5",
    "!!bool yes", "!!bool maybe", "!!null x", "!!binary aGVsbG8=", "!!binary 'aGVs bG8='", "!!binary \u00e9", "!!timestamp 2026-1-2", "!!timestamp x",
    "!!str", "!<tag:yaml.org,2002:str> 5", "!<tag:yaml.org,2002:int> 5", "!a!b c", "!!s%74r 5", "|a", ">a", "%a", "@a", "`a", "'a'", "'a''b'",
    "'a", "a'", "\"a\"", "\"a\\\"b\"", "\"a", "\"\\ud83d\\ude00\"", "\"\\ud800\"", "\"\\ud800x\"", "\"\\udc00\\ud800\"", "\"\\U0001F600\"",
    "\"\\UFFFFFFFF\"", "\"\\x41\\u00e9\\0\\a\\b\\t\\n\\v\\f\\r\\e\\ \\/\\N\\_\\L\\P\"", "\"\\q\"", "\"\\x4\"", "\"\\u00g0\"", "\u00e9\u5b57\U0001F389",
    "a\u00a0b", "a\u200bb", "a\u0085b", "a\u2028b", "a\u2029b", "\"a\u0085b\"", "\"a\u2028b\"", "'a\u2029b'", "\ufeffa", "a\ufeffb", "a\tb", "\ta",
    "a\t", "\"a\tb\"", "'a\tb'", "a\t#b", "x\\y", "{{ env \"A\" }}", "\"{{ .X }}\"", "{a: b}", "[a, b]", "{}", "[]", "{a}", "[a: b]", "[? a : b]",
    "[a: b, c]", "[:a]", "[a :b]", "[: a]", "[a:]", "[?a]", "[? a]", "{? a : b}", "{? a}", "{a: }", "{a:}", "{:a}", "{: a}", "{a: :b}", "{a: : b}",
    "{a: b:c}", "{'a':b}", "{\"a\":b}", "{\"a\":1}", "{\"a\": 1,}", "{\"a\": 1,,}", "{,}", "[,]", "[a,]", "[a,,b]", "{a: [b, {c: d}]}", "{a: b, a: c}",
    "[a\n, b]", "{a: b\n}", "{a\n: b}", "{\"a\"\n: b}", "[a b\n c]", "[a, # c\n b]", "[a# c, b]", "[-, a]", "[- a]", "[-a]", "{a: - b}", "[!!str , a]", "[&x , *x]", "[&x a, *x]",
    "{a: &x {b: c}, d: *x}", "[a?b]", "{path: /health?full=1}", "{a: https://x.y:80/z, b: c}", "[a: b: c]", "[--- , a]", "[\"a\" b]", "[a \"b\"]", "[%a]", "[@a]", "[|a]", "[>a]",
]
add(*SCALARS)
for s in SCALARS:
    add(f"k: {s}\n", f"- {s}\n", f"[{s}, z]\n", f"{{k: {s}, z: 1}}\n", f"{s}: v\n", f"k:\n  {s}\n", f"a: 1\nk: {s}\nb: 2\n", f"%YAML 1.1\n---\nk: {s}\n",
        f"- a: {s}\n  b: {s}\n", f"? {s}\n: {s}\n", f"[{s}]", f"{{{s}: v}}", f"{{{s}}}", f"---\n{s}\n...\n", f"k: # c\n  {s} # d\n")

BLOCK = [
    "|", ">", "|-", ">-", "|+", ">+", "|2", ">2", "|1-", "|-1", "|0", "|a", "| # c", "|#c", "|3",
]
BODIES = ["", "  a\n", "  a\n  b\n", "  a\n\n  b\n", "\n  a\n", "   a\n  b\n", "  a\n   b\n  c\n", "  a\n\n\n", "    a\n", "  a \n  b\t\n", "a\n", "  a\n b\n",
          "\n\n   a\n  b\n", "  a\u0085  b\n", "  a\u2028  b\n", "  # x\n", "  a", "  a\n  ", "  ---\n", "  a\n# c\n", "     \n  a\n", "  \ta\n  b\n"]
for h in BLOCK:
    for b in BODIES:
        add(f"k: {h}\n{b}", f"k: {h}\n{b}z: 1\n", f"- {h}\n{b}- z\n", f"{h}\n{b}", f"a:\n  k: {h}\n  {b}")
add("|\n---\n", ">\na\n---\n", "|\na\n...\n", "--- |\n a\n--- b\n", "--- >\na\nb\n")

STRUCT = [
    "a: b\nc: d\n", "a: b\n c: d\n", " a: b\nc: d\n", "a:\nb: c\n", "a:\n- b\n- c\n", "a:\n  - b\n - c\n", "a:\n- b\nc: d\n", "- a\n- b: c\n  d: e\n-\n- - x\n  - y\n",
    "- a\nb: c\n", "a: b\n- c\n", "a: b: c\n", "a: 'b': c\n", "a\nb\n", "a\nb: c\n", "a: b\nc\n", "? a\n? b\n: c\n", "? - a\n  - b\n: c\n", "? {a: b}\n: c\n", "? [a, b]\n: c\n",
    "{a: b}: c\n", "[a, b]: c\n", "[a]: b\n[a]: c\n", ": a\n", ": a\nb: c\n", "a: &x 1\nb: *x\n", "a: *x\n", "a: &x\n  b: *x\n", "a: &x [*x]\n", "&x a: b\nc: *x\n", "&x\na: b\n", "&x a\n",
    "&x &y a\n", "!!map &x\na: b\n", "&x !!map\na: b\n", "!!seq [a]\n", "!!map [a]\n", "!!str {a: b}\n", "!foo {a: b}\n", "!foo [a]\n", "a: &x {b: 1}\nc:\n  <<: *x\n  d: 2\n",
    "a: &x {b: 1}\nc:\n  d: 2\n  <<: *x\n  b: 3\n", "a: &x {b: 1}\ne: &y {b: 2, f: 3}\nc:\n  <<: [*x, *y]\n  d: 2\n", "a: &x {b: 1}\ne: &y {b: 2}\nc:\n  <<: *x\n  <<: *y\n",
    "<<: {a: 1}\nb: 2\n", "<<: 5\n", "<<: [1]\n", "<<: []\n", "'<<': {a: 1}\n", "a: 1\na: 2\n", "1: a\n1.0: b\n", "true: a\n1: b\n", "1: a\n'1': b\n", "a: 1\n<<: {a: 2}\na: 3\n", "null: a\n~: b\n",
    "---\n", "---\n---\n", "--- a\n--- b\n", "a: 1\n---\nb: 2\n", "a: 1\n...\n", "a: 1\n...\nb: 2\n", "a: 1\n... x\n", "...\n", "...\na: 1\n", "%YAML 1.2\n---\na: 1\n", "%YAML 1.1\na: 1\n",
    "%YAML 1.1\n%YAML 1.2\n---\na\n", "%YAML 2.0\n---\na\n", "%YAML 1\n---\na\n", "%YAML x\n---\na\n", "%TAG ! tag:x,2000:\n---\n!a b\n", "%TAG !y! tag:yaml.org,2002:\n---\n!y!int '5'\n",
    "%TAG !y! tag:yaml.org,2002:\n%TAG !y! tag:x\n---\na\n", "%TAG x y\n---\na\n", "%FOO bar\n---\na: 1\n", "%FOO bar # c\n---\na: 1\n", "a: 1\n%b: 2\n", "%\n", "a: %b\n", "!y!int 5\n",
    "a: \"b\n  c\"\n", "a: \"b\n\n  c\"\n", "a: \"b\\\n  c\"\n", "a: \"b \n  c\"\n", "a: 'b\n  c'\n", "a: \"b\n---\nc\"\n", "a: \"b\nc\"\n", "a: b\n  c\n", "a: b\n\n  c\n", "a: b\n  c: d\n", "a: b # c\n  d\n",
    "a: b\n  # c\n  d\n", "a: b\n  - c\n", "a: b\r\nc: d\r\n", "a: b\rc: d\r", "a: |\r\n  b\r\n  c\r\n", "a: b\u0085c: d\n", "a: b\u2028c: d\n", "a: b\n\u0085c: d\n", "a: [b\u0085, c]\n",
    "\ta: b\n", "a:\tb\n", "a: \tb\n", "a: b\t\n", "a:\n\tb: c\n", "a:\n  b: c\n\t\n", "a: [\tb,\n\tc]\n", "-\ta\n", "- \ta\n", "a: b\t# c\n", "#c\n", " # c\n#d\n", "\n\n", "  \n", "\t\n", "\ufeff", "\ufeffa: b\n", "\ufeff# c\na: b\n",
    "a: [b, c\nd: e\n", "a: {b: c\nd: e\n", "a: ]\n", "a: }\n", "]\n", "}\n", ",\n", "a: ,\n", "a: b, c\n", "a: [b] c\n", "a: [b]: c\n", "a: {b: c} # d\ne: f\n", "a: b]\n", "a: \"b\" c\n", "a: \"b\"c\n", "\"a\"b: c\n", "\"a\" : b\n", "a : b\n", "a   :   b\n",
    "a: !!omap [b: 1, c: 2]\n", "a: !!omap\n- b: 1\n- c: 2\n", "a: !!omap {b: 1}\n", "a: -\n", "a: - b\n", "a: ? b\n", "a: ?b\n", "a:\n  ? b\n  : c\n", "a:\n    b: c\n  d: e\n", "a:\n  b: c\n d: e\n", "-a: b\n", "- - - a\n", "- a: b\n   c: d\n", "- a:\n  - b\n  c: d\n", "- a:\n  - b\n - c\n",
    "x" * 1020 + ": a\n", "x" * 1025 + ": a\n", "? " + "x" * 2000 + "\n: a\n", "{" + "x" * 1025 + ": a}\n", "{\"" + "x" * 1020 + "\": a}\n", "{\"" + "x" * 1025 + "\": a}\n", "\"" + "x" * 5000 + "\"\n", "[" * 60 + "]" * 60 + "\n", "[" * 60 + "a: b" + "]" * 60 + "\n",
    "- " * 40 + "a\n", "a: \x07\n", "a: \x7f\n", "a: \x00b\n", "a: \"\x1b\"\n", "a: \ufffe\n", "a: \uffff\n", "a: \U0001FFFF\n", "9" * 4300 + "\n", "9" * 4301 + "\n", "0x" + "f" * 300 + "\n",
]
add(*STRUCT)

ENTRY = {"id": 1, "at": 5, "ts": "2026-08-01 10:00:00", "type": "info", "msg": "x", "category": "config"}
MSGS = ["? x", ": x", ":x", ":x: y", "::", ":", "- x", "# x", "[x", "{x", "&x", "*x", "!x", "|x", ">x", "%x", "@x", "`x", "x: y", "x #y", "\"x", "'x", "null", "true", "1", "~", "a\tb", "a\nb",
        "a\u0085b", "\u2028", "a\u2029b", "\ufeffx", "\x7fx", "\u200bx", "\\x", "\ud800", "a\udc00b", "\ud83d\ude00", "\U0001F600", "x" * 5000, "w " * 300 + "end", "\u00fcn\u00ef \u5b57 \U0001F389", "2026-12-22", "2026-12-22 10:00:00", "", " ", " x", "x ",
        "Route: a, b [c] {d}", "a,b", "a]", "a}", "key: \"v\"", "http://x.y:80/?a=b#c", "\x00", "\x1b[0m", "<b>", "\r\n", "\\ud800", "=", "<<", "%(name)s"]


class _Out:
    def __init__(self):
        self.parts = []

    def write(self, s):
        self.parts.append(s)


def dump(y, data):
    out = _Out()
    y.dump(data, out)
    return "".join(out.parts)


def old_dumpers():
    plain = YAML(typ="safe")
    block = YAML(typ="safe")
    block.default_flow_style = False
    rt = YAML()
    rt.preserve_quotes = True
    wide = YAML(typ="safe")
    wide.width = 4096
    return [plain, block, rt, state_yaml(), wide]


POOL = [chr(c) for c in list(range(1, 0x250)) + [0x85, 0x2028, 0x2029, 0xfeff, 0xd800, 0xdc00, 0x1f389, 0xffff]] + [" "] * 60 + list(":,[]{}#-?'\"&*!|>%@`\n\\") * 4
rand = ["".join(rng.choice(POOL) for _ in range(rng.randint(1, 40))) for _ in range(500)]
for y in old_dumpers():
    for m in MSGS + rand:
        for doc in ([dict(ENTRY, msg=m)], {"items": [dict(ENTRY, msg=m, i18n={"id": m, "params": {"name": m}})]}, {m: m}):
            try:
                add(dump(y, doc))
            except Exception:
                pass

ALPHABET = ["a", "b", "k", "1", "0", ":", ": ", ",", ", ", "[", "]", "{", "}", "- ", "-", "? ", "?", "#", " #", " ", "  ", "\n", "\n  ", "\n    ", "\n- ", "\"", "'", "\\", "|", ">", "&x ", "*x", "!!str ", "!t ", "%", "\t", "\u0085", "\u2028", "\u00e9", "---", "...", "\n---\n", "\n...\n", "<<: ", "~", "true", "1.5", "2026-01-02", "\r\n", "\"a\": "]
for _ in range(30000):
    add("".join(rng.choice(ALPHABET) for _ in range(rng.randint(1, 14))))

seen = set()
cases = []
for t in texts:
    if t in seen:
        continue
    seen.add(t)
    try:
        t.encode("utf-8")
    except UnicodeEncodeError:
        continue
    try:
        v = YAML(typ="safe").load(t)
        want = ownfile.dumps(v)
    except RecursionError:
        want = None
    except Exception:
        want = None
    if want is not None:
        back = YAML(typ="safe").load(want) if "x" * 1020 not in want else json.loads(want)
        if ownfile.dumps(back) != want or ownfile.dumps(ownfile.loads(want)) != want:
            sys.exit(f"v1 reads the JSON form of {t[:200]!r} differently: {back!r}")
    cases.append([t, want])
blob = json.dumps(cases, ensure_ascii=False, indent=0).encode() + b"\n"
target = HERE / "load.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases, {sum(1 for c in cases if c[1] is None)} v1 cannot read, {target.stat().st_size} bytes")
