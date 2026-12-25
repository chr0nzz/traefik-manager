import json
import re
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MODULE = "go.yaml.in/yaml/v3"
VERSION = r"v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?"


def upstream(patches, gomod):
    named = re.findall(rf"`{re.escape(MODULE)}` ({VERSION})(?![\w.-])", patches)
    if len(named) != 1:
        sys.exit(f"third_party/goyaml/PATCHES.md must name one version of {MODULE}, found {named or 'none'}")
    wanted = re.findall(rf"^\s*(?:require\s+)?{re.escape(MODULE)} ({VERSION})\s*$", gomod, re.M)
    if wanted != named:
        sys.exit(f"go.mod asks for {wanted or 'no version'}, PATCHES.md names {named[0]}")
    return named[0]


def scanned(output):
    decoder, at, found = json.JSONDecoder(), 0, {}
    while at < len(output):
        if output[at].isspace():
            at += 1
            continue
        message, at = decoder.raw_decode(output, at)
        for module in (message.get("SBOM") or {}).get("modules") or []:
            found[module.get("path")] = module.get("version")
    return found


def run(*args, cwd):
    return subprocess.run(args, cwd=cwd, stdout=subprocess.PIPE, text=True)


def main():
    version = upstream((ROOT / "third_party/goyaml/PATCHES.md").read_text(), (ROOT / "go.mod").read_text())
    go = re.search(r"^go (\S+)$", (ROOT / "go.mod").read_text(), re.M).group(1)
    with tempfile.TemporaryDirectory(prefix="tm-yaml-audit-") as work:
        Path(work, "go.mod").write_text(f"module audit\n\ngo {go}\n\nrequire {MODULE} {version}\n")
        Path(work, "main.go").write_text(f'package main\n\nimport _ "{MODULE}"\n\nfunc main() {{}}\n')
        if run("go", "mod", "tidy", cwd=work).returncode:
            sys.exit(f"{MODULE} {version} cannot be downloaded")
        listed = run("govulncheck", "-scan", "module", "-format", "json", cwd=work)
        if listed.returncode:
            sys.exit("govulncheck failed")
        if scanned(listed.stdout).get(MODULE) != version:
            sys.exit(f"govulncheck did not check {MODULE} {version}")
        result = run("govulncheck", "-scan", "module", cwd=work)
        print(result.stdout)
        if result.returncode:
            sys.exit(f"{MODULE} {version}, the base of third_party/goyaml, did not pass")
    print(f"{MODULE} {version}, the base of third_party/goyaml, has no known vulnerability")


if __name__ == "__main__":
    main()
