import argparse
import io
import json
import pathlib
import subprocess
import sys
import tarfile
import time

ROOT = pathlib.Path(__file__).resolve().parents[1]
PACKAGES = {"git", "ca-certificates", "curl", "tzdata", "su-exec"}
BASE_PACKAGES = {"alpine-baselayout", "alpine-keys", "alpine-release", "apk-tools", "busybox", "musl-utils"}
REFUSED_PACKAGES = ("python", "py3-", "openssh", "perl", "go", "gcc", "nodejs")
FILES = {
    ".dockerenv", "dev/console", "dev/pts", "dev/shm", "etc/hostname", "etc/hosts", "etc/resolv.conf",
    "etc/apk/arch", "etc/apk/repositories", "etc/apk/world",
    "lib/apk/db/installed", "lib/apk/db/lock", "lib/apk/db/scripts.tar.gz", "lib/apk/db/triggers", "var/log/apk.log",
    "usr/local/bin/docker-entrypoint.sh", "usr/local/bin/tma",
}
FOLDERS = {"app", "app/backups", "app/config", "dev/pts", "dev/shm"}
PROGRAM = b"path\tgithub.com/chr0nzz/traefik-manager/cmd/tma\n"
HOST_ONLY = (b"traefik-manager/cmd/traefik-manager", b"traefik-manager/internal/launcher")
CONFIG = {
    "Entrypoint": ["/usr/local/bin/docker-entrypoint.sh"],
    "Cmd": ["tma"],
    "User": "",
    "ExposedPorts": {"8090/tcp": {}},
}


def installed(text):
    owned, packages, folder = set(), set(), ""
    for line in text.splitlines():
        kind, value = line[:2], line[2:]
        if kind == "P:":
            packages.add(value)
        elif kind == "F:":
            folder = value
            owned.add(folder)
        elif kind == "R:":
            owned.add(f"{folder}/{value}" if folder else value)
    return owned, packages


def content_problems(archive, entrypoint):
    def read(name):
        try:
            return archive.extractfile(name).read()
        except (KeyError, AttributeError):
            return b""

    found = []
    owned, packages = installed(read("lib/apk/db/installed").decode())
    world = set(read("etc/apk/world").decode().split())
    if world != PACKAGES | BASE_PACKAGES:
        found.append(f"packages asked for: {sorted(world ^ (PACKAGES | BASE_PACKAGES))} differ")
    found += [f"package {p} is installed" for p in sorted(packages) if p.startswith(REFUSED_PACKAGES)]
    for member in archive:
        name = member.name.rstrip("/")
        if name in owned:
            continue
        if member.issym():
            known = member.linkname == "/bin/busybox" or name.startswith("etc/ssl/certs/")
        elif member.isdir():
            known = name in FOLDERS
        else:
            known = name in FILES
        if not known:
            found.append(f"{name} does not belong in the agent image")
    program = read("usr/local/bin/tma")
    if PROGRAM not in program:
        found.append("usr/local/bin/tma is not built from ./cmd/tma")
    found += [f"usr/local/bin/tma holds {part.decode()}" for part in HOST_ONLY if part in program]
    if read("usr/local/bin/docker-entrypoint.sh") != entrypoint:
        found.append("the entrypoint is not scripts/docker-entrypoint.sh")
    return found


def config_problems(config):
    found = [f"{key} is {config.get(key)!r}, not {want!r}" for key, want in CONFIG.items() if (config.get(key) or type(want)()) != want]
    names = [entry.split("=", 1)[0] for entry in config.get("Env") or []]
    if names != ["PATH"]:
        found.append(f"the image sets {names}, only PATH is expected")
    if "${TMA_PORT:-8090}" not in " ".join((config.get("Healthcheck") or {}).get("Test") or []):
        found.append("the healthcheck does not follow TMA_PORT")
    return found


def docker(*args, limit=300):
    return subprocess.run(["docker", *args], check=True, capture_output=True, timeout=limit)


def image_problems(image, platform):
    chosen = ["--platform", platform] if platform else []
    box = docker("create", *chosen, image).stdout.decode().strip()
    try:
        config = json.loads(docker("inspect", box).stdout)[0]["Config"]
        archive = tarfile.open(fileobj=io.BytesIO(docker("export", box).stdout))
    finally:
        docker("rm", "-f", box)
    entrypoint = (ROOT / "scripts" / "docker-entrypoint.sh").read_bytes()
    return content_problems(archive, entrypoint) + config_problems(config)


def start_problems(image):
    found = []
    bare = docker("run", "-d", image).stdout.decode().strip()
    try:
        code = docker("wait", bare, limit=20).stdout.decode().strip()
        if code != "1" or b"TMA_API_KEY" not in docker("logs", bare).stderr:
            found.append(f"without a key: exit code {code}")
    except subprocess.TimeoutExpired:
        found.append("the image starts without a key")
    finally:
        docker("rm", "-f", bare)
    box = docker("run", "-d", "-e", "TMA_API_KEY=image-check", "-e", "TMA_PORT=9123", "-e", "http_proxy=http://127.0.0.1:1", image).stdout.decode().strip()
    try:
        state = "starting"
        for _ in range(60):
            state = docker("inspect", "-f", "{{.State.Health.Status}}", box).stdout.decode().strip()
            if state != "starting":
                break
            time.sleep(1)
        if state != "healthy":
            found.append(f"with TMA_PORT=9123 the container is {state}")
        docker("stop", box)
        code = docker("inspect", "-f", "{{.State.ExitCode}}", box).stdout.decode().strip()
        if code != "0":
            found.append(f"a stopped agent ends with exit code {code}")
    finally:
        docker("rm", "-f", box)
    return found


def main():
    parser = argparse.ArgumentParser(description="List the agent image and refuse anything that does not belong in it")
    parser.add_argument("image")
    parser.add_argument("--platform", default="")
    parser.add_argument("--start", action="store_true", help="also start it and wait for the healthcheck")
    args = parser.parse_args()
    found = image_problems(args.image, args.platform)
    if args.start:
        found += start_problems(args.image)
    if found:
        sys.exit(f"{args.image}:\n" + "\n".join(found))
    print(f"{args.image}: only the agent, its entrypoint and {', '.join(sorted(PACKAGES))}")


if __name__ == "__main__":
    main()
