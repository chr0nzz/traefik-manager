import argparse
import hashlib
import json
import pathlib
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
TARGET = ROOT / "contract" / "agent-v1"
SOURCE = TARGET / "SOURCE.json"
OWN = {"SOURCE.json", "README.md"}


def git(*args):
    return subprocess.run(["git", "-C", str(ROOT), *args], check=True, capture_output=True).stdout


def wanted(name):
    return name in ("go.mod", "go.sum") or (name.endswith(".go") and not name.endswith("_test.go"))


def blob(data):
    return hashlib.sha1(b"blob %d\0" % len(data) + data, usedforsecurity=False).hexdigest()


def in_commit(commit):
    out = {}
    for line in git("ls-tree", commit, "agent/").decode().splitlines():
        meta, path = line.split("\t", 1)
        mode, kind, sha = meta.split()
        name = path.removeprefix("agent/")
        if kind == "blob" and wanted(name):
            if mode != "100644":
                sys.exit(f"{path} has mode {mode}")
            out[name] = sha
    return dict(sorted(out.items()))


def refresh(commit):
    full = git("rev-parse", "--verify", f"{commit}^{{commit}}").decode().strip()
    files = in_commit(full)
    if "main.go" not in files or "go.mod" not in files:
        sys.exit(f"{full} holds no agent")
    TARGET.mkdir(parents=True, exist_ok=True)
    for path in TARGET.iterdir():
        if path.name not in OWN:
            path.unlink()
    for name in files:
        (TARGET / name).write_bytes(git("cat-file", "blob", files[name]))
    SOURCE.write_text(json.dumps({"commit": full, "files": files}, indent=2) + "\n")
    print(f"contract/agent-v1 is agent/ of {full}, {len(files)} files")


def check():
    source = json.loads(SOURCE.read_text())
    commit, files = source["commit"], source["files"]
    found = {p.name: blob(p.read_bytes()) for p in TARGET.iterdir() if p.name not in OWN and p.is_file()}
    others = [p.name for p in TARGET.iterdir() if not p.is_file() or p.is_symlink()]
    problems = [f"{n}: not a plain file" for n in others]
    problems += [f"{n}: missing" for n in files.keys() - found.keys()]
    problems += [f"{n}: not part of the commit" for n in found.keys() - files.keys()]
    problems += [f"{n}: changed by hand" for n in files.keys() & found.keys() if files[n] != found[n]]
    known = subprocess.run(["git", "-C", str(ROOT), "cat-file", "-e", f"{commit}^{{commit}}"], capture_output=True).returncode == 0
    if known and in_commit(commit) != files:
        problems.append(f"SOURCE.json does not list the files of {commit}")
    if problems:
        sys.exit("contract/agent-v1 is not the recorded agent:\n" + "\n".join(sorted(problems)))
    where = "compared with the commit" if known else "the commit is not in this clone, compared with SOURCE.json"
    print(f"contract/agent-v1 is agent/ of {commit}, {len(files)} files, {where}")


parser = argparse.ArgumentParser()
group = parser.add_mutually_exclusive_group(required=True)
group.add_argument("--check", action="store_true")
group.add_argument("--refresh", metavar="COMMIT")
args = parser.parse_args()
check() if args.check else refresh(args.refresh)
