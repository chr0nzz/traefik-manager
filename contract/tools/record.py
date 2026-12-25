import argparse
import concurrent.futures
import hashlib
import os
import pathlib
import subprocess
import sys
import time

ROOT = pathlib.Path(__file__).resolve().parents[2]
RECORDER = ROOT / "contract" / "recorder"
LISTED = RECORDER / "generators.txt"
FIRST = ("routesapi/gensave", "routesapi/genlist", "routesapi/genraw", "routesapi/gentoggle")
LIMIT = 3600
SHARED = {"internal/agentsapi/testdata/common.py", "internal/routesapi/testdata/editviews.py"}


def short(path):
    parts = path.split("/")
    return f"{parts[1]}/{pathlib.PurePath(path).stem}"


def generators():
    return [line for line in LISTED.read_text().split() if line]


def unlisted():
    known = set(generators())
    out = []
    for path in sorted(ROOT.glob("internal/*/testdata/*.py")):
        name = path.relative_to(ROOT).as_posix()
        if name not in known | SHARED and "--check" in path.read_text(encoding="utf-8"):
            out.append(name)
    return [f"{n} takes --check but is not in {LISTED.relative_to(ROOT)}" for n in out] + [
        f"{n} is in {LISTED.relative_to(ROOT)} but not there" for n in sorted(known) if not (ROOT / n).is_file()]


def chosen(words):
    every = generators()
    out = []
    for word in words:
        hits = [g for g in every if word in (g, short(g)) or word == short(g).split("/")[0]]
        if not hits:
            sys.exit(f"no generator {word!r}. Known: {' '.join(short(g) for g in every)}")
        out += hits
    return sorted(set(out or every), key=lambda g: (short(g) not in FIRST, g))


def one(path, check):
    start = time.monotonic()
    args = [sys.executable, "-I", path, *(["--check"] if check else [])]
    try:
        run = subprocess.run(args, cwd=ROOT, capture_output=True, text=True, errors="replace", timeout=LIMIT, stdin=subprocess.DEVNULL)
        code, text = run.returncode, run.stdout + run.stderr
    except subprocess.TimeoutExpired:
        code, text = 124, f"stopped after {LIMIT} s"
    return path, code, text, time.monotonic() - start


def alone(path):
    _, code, _, took = one(path, True)
    print(f"{'ok  ' if code == 0 else 'FAIL'} {took:6.1f} s  {short(path)}, once more with nothing beside it", flush=True)
    return code == 0


def inside(paths, check, jobs):
    start, failed = time.monotonic(), []
    with concurrent.futures.ThreadPoolExecutor(jobs) as pool:
        for done in concurrent.futures.as_completed([pool.submit(one, p, check) for p in paths]):
            path, code, text, took = done.result()
            print(f"{'ok  ' if code == 0 else 'FAIL'} {took:6.1f} s  {short(path)}", flush=True)
            if code:
                failed.append(path)
                print("\n".join("       " + line for line in text.strip().splitlines()[-25:]), flush=True)
    if check:
        failed = [path for path in failed if not alone(path)]
    print(f"{len(paths) - len(failed)} of {len(paths)} {'equal' if check else 'written'}, {time.monotonic() - start:.0f} s, {jobs} at a time")
    if failed:
        sys.exit(f"failed: {' '.join(sorted(short(p) for p in failed))}")


def image():
    digest = hashlib.sha256()
    for name in ("Dockerfile", "packages.lock"):
        digest.update((RECORDER / name).read_bytes())
    tag = f"tm-recorder:{digest.hexdigest()[:16]}"
    if subprocess.run(["docker", "image", "inspect", tag], capture_output=True).returncode:
        print(f"building {tag}", flush=True)
        subprocess.run(["docker", "build", "--quiet", "--tag", tag, str(RECORDER)], check=True)
    return tag


def outside(words, check, jobs):
    if words:
        chosen(words)
    user = f"{os.getuid()}:{os.getgid()}" if os.getuid() else "1000:1000"
    if not check and not os.getuid():
        sys.exit("run this as a normal user, it writes into the repository")
    args = ["docker", "run", "--rm", "--init", "--network", "none", "--user", user, "--read-only", "--cap-drop", "ALL",
            "--security-opt", "no-new-privileges", "--tmpfs", "/tmp:exec,mode=1777", "--volume", f"{ROOT}:/work{':ro' if check else ''}",
            image(), "python", "-I", "contract/tools/record.py", "--inside", "--jobs", str(jobs), *(["--check"] if check else []), *words]
    sys.exit(subprocess.run(args).returncode)


def main():
    parser = argparse.ArgumentParser(description="Record the answers of v1 again, in the one image made for it")
    parser.add_argument("names", nargs="*", help="routesapi, routesapi/gensave or a path; all without one")
    parser.add_argument("--check", action="store_true", help="compare only, write nothing")
    parser.add_argument("--jobs", type=int, default=max(2, (os.cpu_count() or 2) * 3 // 4))
    parser.add_argument("--list", action="store_true")
    parser.add_argument("--inside", action="store_true", help=argparse.SUPPRESS)
    args = parser.parse_args()
    if problems := unlisted():
        sys.exit("\n".join(problems))
    if args.list:
        print("\n".join(short(g) for g in chosen(args.names)))
    elif args.inside:
        inside(chosen(args.names), args.check, args.jobs)
    else:
        outside(args.names, args.check, args.jobs)


if __name__ == "__main__":
    main()
