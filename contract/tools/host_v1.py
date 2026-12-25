import argparse
import hashlib
import io
import json
import lzma
import os
import pathlib
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile

ROOT = pathlib.Path(__file__).resolve().parents[2]
PLACE = ROOT / "contract" / "host-v1"
SOURCE = PLACE / "SOURCE.json"
PACKED = PLACE / "host-v1.tar.xz"
FILES = {"app.py", "gunicorn.conf.py", "requirements.txt", "static/api.html", "static/openapi.yaml"}
FOLDERS = ("core/", "templates/")
MTIME = 1764547200


def git(*args, cwd=ROOT, **more):
    return subprocess.run(["git", *args], cwd=cwd, check=True, capture_output=True, **more).stdout


def wanted(name):
    return name in FILES or name.startswith(FOLDERS)


def blob(data):
    return hashlib.sha1(b"blob %d\0" % len(data) + data, usedforsecurity=False).hexdigest()


def digest(data):
    return hashlib.sha256(data).hexdigest()


def in_commit(commit):
    out = {}
    for line in git("ls-tree", "-r", commit).decode().splitlines():
        meta, path = line.split("\t", 1)
        mode, kind, sha = meta.split()
        if kind == "blob" and wanted(path):
            if mode != "100644":
                sys.exit(f"{path} has mode {mode}")
            out[path] = sha
    return dict(sorted(out.items()))


def source():
    return json.loads(SOURCE.read_text())


def contents():
    packed = PACKED.read_bytes()
    if digest(packed) != source()["sha256"]:
        sys.exit(f"{PACKED.name} does not have the checksum of SOURCE.json")
    out = {}
    with tarfile.open(fileobj=io.BytesIO(lzma.decompress(packed))) as archive:
        for member in archive:
            if not member.isreg() or not wanted(member.name) or ".." in member.name.split("/"):
                sys.exit(f"{PACKED.name} holds {member.name}, which does not belong there")
            out[member.name] = archive.extractfile(member).read()
    return out


def cache():
    base = os.environ.get("TM_V1_CACHE") or os.path.join(os.environ.get("XDG_CACHE_HOME") or os.path.expanduser("~/.cache"), "traefik-manager-v1")
    place = pathlib.Path(base)
    place.mkdir(mode=0o700, parents=True, exist_ok=True)
    seen = os.lstat(place)
    if not stat.S_ISDIR(seen.st_mode) or seen.st_uid != os.getuid() or seen.st_mode & 0o022:
        sys.exit(f"{place} must be a folder that only this user can write")
    return place


def listing(folder):
    return {p.relative_to(folder).as_posix(): "link" if p.is_symlink() else digest(p.read_bytes()) for p in sorted(folder.rglob("*")) if p.is_symlink() or not p.is_dir()}


def write_out(folder):
    for name, data in contents().items():
        path = folder / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
    for path in sorted(folder.rglob("*"), reverse=True):
        path.chmod(0o755 if path.is_dir() else 0o644)
        os.utime(path, (MTIME, MTIME))


def unpack():
    place, key = cache(), source()["sha256"][:32]
    target, seal = place / key, place / f"{key}.json"
    try:
        if json.loads(seal.read_text()) == listing(target):
            return target
    except (OSError, ValueError):
        pass
    work = pathlib.Path(tempfile.mkdtemp(prefix="new-", dir=place))
    old = place / f"{work.name}-old"
    try:
        write_out(work)
        sealed = json.dumps(listing(work))
        work.chmod(0o755)
        try:
            target.rename(old)
        except FileNotFoundError:
            pass
        try:
            work.rename(target)
        except OSError:
            if json.dumps(listing(target)) != sealed:
                raise
        tmp = place / f"{work.name}.json"
        tmp.write_text(sealed)
        tmp.replace(seal)
    finally:
        shutil.rmtree(work, ignore_errors=True)
        shutil.rmtree(old, ignore_errors=True)
    return target


def use():
    sys.dont_write_bytecode = True
    folder = unpack()
    sys.path.insert(0, str(folder))
    return folder


def pack(files):
    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode="w", format=tarfile.USTAR_FORMAT) as archive:
        for name, sha in files.items():
            data = git("cat-file", "blob", sha)
            member = tarfile.TarInfo(name)
            member.size, member.mtime, member.mode = len(data), MTIME, 0o644
            archive.addfile(member, io.BytesIO(data))
    return lzma.compress(raw.getvalue(), preset=9 | lzma.PRESET_EXTREME)


def refresh(commit):
    full = git("rev-parse", "--verify", f"{commit}^{{commit}}").decode().strip()
    files = in_commit(full)
    if "app.py" not in files:
        sys.exit(f"{full} holds no v1 host")
    data = pack(files)
    PACKED.write_bytes(data)
    SOURCE.write_text(json.dumps({"commit": full, "sha256": digest(data), "files": files}, indent=2) + "\n")
    print(f"contract/host-v1 is v1 of {full}, {len(files)} files, {len(data) >> 10} KB")


def in_images():
    out = []
    for name in (".dockerignore", "Dockerfile.agent.dockerignore"):
        lines = [line.strip().strip("/") for line in (ROOT / name).read_text().splitlines()]
        if not {"contract", "*", "**"} & set(lines) or any(line.startswith("!contract") for line in lines):
            out.append(f"{name}: contract/ would be in the image")
    return out


def check():
    known = source()
    commit, files = known["commit"], known["files"]
    found = {name: blob(data) for name, data in contents().items()}
    problems = [f"{n}: missing" for n in files.keys() - found.keys()]
    problems += [f"{n}: not part of the commit" for n in found.keys() - files.keys()]
    problems += [f"{n}: changed" for n in files.keys() & found.keys() if files[n] != found[n]]
    there = subprocess.run(["git", "cat-file", "-e", f"{commit}^{{commit}}"], cwd=ROOT, capture_output=True).returncode == 0
    if there and in_commit(commit) != files:
        problems.append(f"SOURCE.json does not list the files of {commit}")
    loose = [p.relative_to(ROOT).as_posix() for p in PLACE.rglob("*") if p.suffix in (".py", ".html") or p.name == "requirements.txt"]
    problems += [f"{p}: v1 lies here unpacked" for p in loose]
    problems += in_images()
    if problems:
        sys.exit("contract/host-v1 is not the recorded v1:\n" + "\n".join(sorted(problems)))
    where = "compared with the commit" if there else "the commit is not in this clone, compared with SOURCE.json"
    print(f"contract/host-v1 is v1 of {commit}, {len(files)} files, {where}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    group = parser.add_mutually_exclusive_group(required=True)
    group.add_argument("--check", action="store_true")
    group.add_argument("--refresh", metavar="COMMIT")
    group.add_argument("--unpack", action="store_true", help="print the folder of the unpacked v1")
    args = parser.parse_args()
    if args.check:
        check()
    elif args.refresh:
        refresh(args.refresh)
    else:
        print(unpack())
