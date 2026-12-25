import gzip
import io
import json
import random
import sys
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import gen  # noqa: E402
from ruamel.yaml import YAML  # noqa: E402
from ruamel.yaml.scalarstring import DoubleQuotedScalarString, FoldedScalarString, SingleQuotedScalarString  # noqa: E402


def make():
    y = YAML()
    y.preserve_quotes = True
    return y


def dump(y, data):
    b = io.StringIO()
    y.dump(data, b)
    return b.getvalue()


def rt(raw):
    y = make()
    data = y.load(raw) or {}
    return data, dump(y, data)


def with_ops(raw, ops):
    y = make()
    data = y.load(raw)
    for op in ops:
        gen.apply(data, op)
    return dump(y, data)


WORDS = ["a", "bb", "entry", "https://example.com/some/path", "x" * 30, "y" * 85, "it's", 'say "hi"', "back\\slash", "caf\u00e9", "\U0001f680",
         "", "  ", "k: v", "#no", "tab\there", "10.0.0.0/8", "-", "?", "{a}", "[b]", ",", "\n", "\n\n"]


def long_text(rng):
    n = rng.randint(1, 25)
    sep = rng.choice([" ", " ", " ", "  ", ",", ""])
    return sep.join(rng.choice(WORDS if rng.random() < 0.3 else WORDS[:6]) for _ in range(n))


def long_value(rng, depth=0):
    r = rng.random()
    if depth < 3 and r < 0.25:
        return {long_key(rng): long_value(rng, depth + 1) for _ in range(rng.randint(0, 5))}
    if depth < 3 and r < 0.55:
        return [long_value(rng, depth + 1) for _ in range(rng.randint(0, 9))]
    if r < 0.6:
        return rng.choice([None, True, 7, 1.5, "true", "12"])
    return long_text(rng)


def long_key(rng):
    if rng.random() < 0.8:
        return "".join(rng.choice("abcdefgh") for _ in range(rng.randint(1, 12)))
    return " ".join("key%d" % rng.randint(1, 99) for _ in range(rng.randint(1, 22)))


def styled(v, rng, flow=False):
    from ruamel.yaml.comments import CommentedMap, CommentedSeq
    if isinstance(v, dict):
        inner = flow or rng.random() < 0.4
        m = CommentedMap()
        for k, x in v.items():
            m[k] = styled(x, rng, inner)
        if inner:
            m.fa.set_flow_style()
        return m
    if isinstance(v, list):
        inner = flow or rng.random() < 0.5
        s = CommentedSeq(styled(x, rng, inner) for x in v)
        if inner:
            s.fa.set_flow_style()
        return s
    if isinstance(v, str):
        r = rng.random()
        if r < 0.2:
            return DoubleQuotedScalarString(v)
        if r < 0.4:
            return SingleQuotedScalarString(v)
        if r < 0.5 and not flow and v and v == " ".join(v.split()) and not v.startswith("#"):
            return FoldedScalarString(v + "\n")
    return v


def documents():
    out = {f.stem: f.read_bytes().decode("utf-8-sig").replace("\r\n", "\n").replace("\r", "\n") for f in sorted((HERE / "corpus").glob("*.yml"))}
    out.update(json.loads((HERE / "random-docs.json").read_text()))
    for i, text in enumerate(("\na: 1\n", "\n\na: 1\n", "\n\n\n# c\n\n\na: 1\n", " \n\n# c\na: 1\n", "\n\n# c\n- 1\n", "---\n\n\n# c\na: 1\n", "\n\n---\n# c\na: 1\n",
                              "# x\n---\na: 1\n", "\n---\na: 1\n", "a: 1e-05\nb: 1E+20\n", "a: &x {k: 1}\nb: *x\nc: *x\n")):
        out[f"wide-lead-{i}"] = text
    rng = random.Random(8021)
    for i in range(700):
        v = {long_key(rng): long_value(rng) for _ in range(rng.randint(1, 4))}
        y = make()
        y.width = rng.choice([80, 80, 40, 100000])
        if rng.random() < 0.3:
            y.indent(mapping=2, sequence=4, offset=2)
        text = dump(y, styled(v, rng))
        if rng.random() < 0.3 and not text.startswith(("{", "[", "?")) and "? " not in text:
            text = gen.inject_comments(text, rng)
        out[f"wide-{i:03d}"] = text
    return out


def main():
    rng = random.Random(4242)
    sources = documents()
    out = {"docs": {}, "rt": {}, "errors": [], "edits": [], "values": []}
    for stem in sorted(sources):
        raw = sources[stem]
        try:
            data, text = rt(raw)
        except Exception:
            if stem.startswith("wide-"):
                continue
            out["errors"].append(stem)
            continue
        if stem.startswith("wide-"):
            out["docs"][stem] = raw
        out["rt"][stem] = text
        if not isinstance(data, dict) or not data:
            continue
        if stem.startswith("fx-") and not stem.startswith("fx-1.16.3-"):
            continue
        keys = [k for k in data if isinstance(k, str)]
        if len(keys) != len(data):
            continue
        cases = gen.dynamic_ops(data)[:2]
        cases += [[{"op": "del", "path": [], "key": keys[0]}],
                  [{"op": "set", "path": [], "key": keys[-1], "value": long_text(rng)}],
                  [{"op": "del", "path": [], "key": keys[-1]}, {"op": "set", "path": [], "key": "zz-new", "value": long_value(rng)}]]
        for i, ops in enumerate(cases):
            out["edits"].append({"name": f"{stem}.op{i:02d}", "stem": stem, "ops": ops, "want": with_ops(raw, ops)})
    for i in range(900):
        v = {long_key(rng): long_value(rng) for _ in range(rng.randint(1, 4))}
        out["values"].append({"name": f"wide-{i:03d}", "value": v, "want": dump(make(), v)})
    return json.dumps(out, ensure_ascii=False, indent=0).encode() + b"\n"


if __name__ == "__main__":
    blob = main()
    target = HERE / "golden-static.json.gz"
    if "--check" in sys.argv:
        if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
            sys.exit(f"{target.name} is out of date")
        print(f"{target.name}: up to date")
    else:
        target.write_bytes(gzip.compress(blob, mtime=0))
        print(f"wrote {target.name}: {len(blob)} bytes")
