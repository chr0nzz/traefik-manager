import itertools
import json
import sys
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

from core import transport_tls as t  # noqa: E402

KEYS = {f: f for f in t.FIELDS}
SHORT = {"cipherSuites": "a", "minVersion": "b", "maxVersion": "c", "curvePreferences": "d"}
cases = []


def result(fn):
    try:
        return {"ok": fn()}
    except t.Invalid as e:
        return {"code": e.code, "field": e.field, "value": e.value}


def add(source, current=None, keys=KEYS):
    out = result(lambda: t.parse(source, keys))
    case = {"source": source, "keys": keys, "parse": out}
    if current is not None and "ok" in out:
        case["current"] = current
        case["against"] = result(lambda: t.check_against(current, out["ok"]))
        target = dict(current)
        t.apply(target, out["ok"])
        case["applied"] = target
    cases.append(case)


V = list(t.VERSIONS)
for name in V + ["", " VersionTLS12 ", "versiontls12", "VersionTLS14", "VersionTLS12\n", "\u00a0VersionTLS13", "x" * 200, "\u00e9" * 100, None,
                 12, 1.3, True, False, [], ["VersionTLS12"], {}, {"a": 1}]:
    add({"minVersion": name}, {"maxVersion": "VersionTLS12"})
    add({"maxVersion": name}, {"minVersion": "VersionTLS12"})
for low, high in itertools.product(V + ["", None], repeat=2):
    add({"minVersion": low, "maxVersion": high}, {"minVersion": "VersionTLS13", "maxVersion": "VersionTLS10", "sniStrict": True})
for low, high in itertools.product(V + ["odd", 12, None, ["VersionTLS13"]], repeat=2):
    add({"minVersion": low} if low in V else {"cipherSuites": ""}, {"minVersion": low, "maxVersion": high})
for field, names in (("cipherSuites", t.CIPHER_SUITES), ("curvePreferences", t.CURVES)):
    for name in names:
        add({field: name}, {field: ["old"]})
        add({field: [name]}, {})
        add({field: name.lower() + "x"})
        add({field: name.swapcase()})
    add({field: list(names)}, {})
    add({field: " ,".join(names)}, {})
    a, b = names[0], names[1]
    other = t.CURVES[0] if field == "cipherSuites" else t.CIPHER_SUITES[0]
    for raw in (f"{a},{b}", f"{a} {b}", f"{a}\n{b}\t{a}", f",,{a},,", f"{a}\u00a0{b}", f"{a}\u2003{b}\x1c{a}", f"{a}\u200b", f"{a};{b}", "", " ", ",", None, 0, 5, True,
                {}, {a: 1}, [], [a, b, a], [f" {a} ", ""], [f"{a},{b}"], [a, None], [a, 1], [[a]], [other], other, [a, "x" * 100, 5], [5, "x"], "\u00e9" * 90):
        add({field: raw}, {field: ["old"], "minVersion": "VersionTLS12"})
add({}, {"minVersion": "VersionTLS13", "maxVersion": "VersionTLS10"})
add({"cipherSuites": "bad", "minVersion": "bad"})
add({"minVersion": "bad", "curvePreferences": "bad"})
add({"b": "VersionTLS13", "minVersion": "bad", "a": ""}, {}, SHORT)

if __name__ == "__main__":
    text = json.dumps({"versions": V, "suites": t.CIPHER_SUITES, "curves": t.CURVES, "cases": cases}, indent=0) + "\n"
    target = HERE / "vectors.json"
    if "--check" in sys.argv:
        if not target.exists() or target.read_text() != text:
            sys.exit(f"{target.name} is out of date")
        print(f"{target.name}: {len(cases)} cases, up to date")
    else:
        target.write_text(text)
        print(f"wrote {len(cases)} cases")
