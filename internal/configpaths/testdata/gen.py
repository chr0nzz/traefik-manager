import glob
import gzip
import json
import os
import random
import shutil
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
rng = random.Random(9202)
NAMES = ["a", "b", "ab", "a b", "[x]", "x", "é", "a-b", "a^b", "!a", ".h", "a.yml", "A", "10", "a\\b", "字"]
FILES = ["a.yml", "b.yaml", "c.txt", ".h.yml", "é.yml", "[x].yml", "UP.YML", "d.yml.bak", "10.yml", "yml", ".yml", "a b.yaml"]
PARTS = ["*", "?", "a*", "*b", "[ab]", "[!a]", "[a-b]*", "[^a]", "[]x]", "[[]x]", "[x", "[]", "**", "a", "b", ".h", ".*", "x", "é", "?b", "[!]a]", "[z-a]", "[a-]*", "a\\b",
         "[\\]*", "[a\\]*", "[&&]", "*[!0-9]"]


def tree():
    dirs, out = [""], []
    for _ in range(rng.randint(2, 9)):
        d = os.path.join(rng.choice(dirs), rng.choice(NAMES))
        if d not in dirs and d.count("/") < 4:
            dirs.append(d)
            out.append({"dir": d})
    for _ in range(rng.randint(2, 14)):
        f = os.path.join(rng.choice(dirs), rng.choice(FILES))
        if not any(f in e.values() for e in out):
            out.append({"file": f})
    if rng.random() < 0.4:
        away = rng.choice(["l", "l.yml", "a.l"])
        target = rng.choice(dirs[1:] + ["gone"])
        holder = rng.choice(dirs)
        path = os.path.join(holder, away)
        if not any(path in e.values() for e in out) and not (holder + "/").startswith(target + "/"):
            out.append({"link": path, "to": target})
    return out


def pattern():
    r = rng.random()
    if r < 0.15:
        return "<T>"
    parts = ["<T>"] + [rng.choice(PARTS) for _ in range(rng.randint(1, 3))]
    text = parts[0]
    for p in parts[1:]:
        text += rng.choice(["/", "/", "/", "/", "//", "/./", "/a/../"]) + p
    if rng.random() < 0.15:
        text = text.replace("<T>/", "", 1).lstrip("/") or "a"
    return text + rng.choice(["", "", "", "/", "//"])


cases = []
for _ in range(700):
    spec = tree()
    root = os.path.realpath(tempfile.mkdtemp(prefix="tm-glob-"))
    for e in spec:
        if "dir" in e:
            os.makedirs(os.path.join(root, e["dir"]), exist_ok=True)
        elif "file" in e:
            p = os.path.join(root, e["file"])
            if not os.path.isdir(p):
                open(p, "w").close()
        else:
            p = os.path.join(root, e["link"])
            if not os.path.lexists(p):
                os.symlink(os.path.join(root, e["to"]), p)
    os.chdir(root)
    found = {}
    for _ in range(12):
        pat = pattern()
        base = pat.replace("<T>", root)
        got = glob.glob(os.path.join(base, "**", "*.yml"), recursive=True) + glob.glob(os.path.join(base, "**", "*.yaml"), recursive=True)
        found[pat] = sorted({p.replace(root, "<T>") for p in got})
    os.chdir("/")
    shutil.rmtree(root)
    cases.append({"tree": spec, "found": found})
blob = json.dumps(cases, ensure_ascii=False, indent=0, sort_keys=True).encode() + b"\n"
target = HERE / "glob.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} trees, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} trees, {sum(len(c['found']) for c in cases)} patterns, {sum(bool(v) for c in cases for v in c['found'].values())} with files")
