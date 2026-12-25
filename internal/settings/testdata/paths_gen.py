import json
import os
import shutil
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
OUT = HERE / "paths.json"
R = Path(os.path.realpath(tempfile.mkdtemp(prefix="tm-paths-")))
os.environ["SETTINGS_PATH"] = str(R / "config" / "manager.yml")
os.environ["BACKUP_DIR"] = str(R / "backups")
for k in ("STATIC_CONFIG_PATH", "ACCESS_LOG_PATH", "ACME_JSON_PATH"):
    os.environ.pop(k, None)
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

from core import config  # noqa: E402
from core import settings as settings_mod  # noqa: E402

TREE = [
    ("dir", "config"), ("file", "config/manager.yml"), ("file", "config/dynamic.yml"), ("file", "config/traefik.toml"),
    ("file", "config/.secret_key"), ("file", "config/.otp_key"), ("file", "config/.hidden.yml"), ("dir", "config/cache"),
    ("file", "config/cache/x.yml"), ("dir", "config/geoip"), ("dir", "config/sub"), ("file", "config/sub/s.YML"),
    ("dir", "backups"), ("file", "backups/b.yml"), ("dir", "app"), ("file", "app/app.py"), ("dir", "app/core"),
    ("file", "app/core/x.yml"), ("dir", "app/docs"), ("file", "app/docs/d.yml"), ("dir", "logs"),
    ("file", "logs/access.log"), ("dir", "acme"), ("file", "acme/acme.json"), ("dir", "links"),
    ("link", "links/to-manager", "../config/manager.yml"), ("link", "links/to-dyn", "../config/dynamic.yml"),
    ("link", "links/to-proc", "/proc/self/environ"), ("link", "links/to-code", "../app/core"),
    ("link", "links/dangling.yml", "../nowhere.yml"), ("link", "links/to-backups", "../backups"),
]

CASES = [
    ("static", ""), ("static", "   "), ("static", "<R>/config/dynamic.yml"), ("static", " <R>/config/traefik.toml "),
    ("static", "<R>/config/sub/s.YML"), ("static", "<R>/config/missing.yml"), ("static", "<R>/config/manager.yml"),
    ("static", "<R>/config/notifications.yml"), ("static", "<R>/config/agents.yml"), ("static", "<R>/config/.secret_key"),
    ("static", "<R>/config/.hidden.yml"), ("static", "<R>/config/cache/x.yml"), ("static", "<R>/backups/b.yml"),
    ("static", "<R>/app/app.py"), ("static", "<R>/app/core/x.yml"), ("static", "<R>/app/docs/d.yml"), ("static", "<R>/app"),
    ("static", "/proc/self/environ"), ("static", "/sys/x.yml"), ("static", "/dev/null"), ("static", "/devices/x.yml"),
    ("static", "<R>/links/to-manager"), ("static", "<R>/links/to-dyn"), ("static", "<R>/links/to-proc"),
    ("static", "<R>/links/to-code/x.yml"), ("static", "<R>/links/dangling.yml"), ("static", "<R>/config/.yml"),
    ("static", "<R>/config/dynamic.txt"), ("static", "<R>/config/../config/dynamic.yml"), ("static", "core/x.yml"),
    ("log", "<R>/logs/access.log"), ("log", "<R>/logs"), ("log", "<R>/logs/new.log"), ("log", "<R>/config/manager.yml"),
    ("log", "/proc/0/fd/1"), ("log", "<R>/links/to-backups/x.log"),
    ("acme", "<R>/acme/acme.json"), ("acme", "<R>/acme"), ("acme", "<R>/acme/missing.JSON"), ("acme", "<R>/acme/a.txt"),
    ("acme", "<R>/acme/acme.json, <R>/acme ,,"), ("acme", "<R>/acme/acme.json,/proc/x.json"),
    ("acme", "<R>/acme,<R>/config/.secret_key"), ("acme", " , "),
]


def build():
    for kind, path, *target in TREE:
        p = R / path
        if kind == "dir":
            p.mkdir(exist_ok=True)
        elif kind == "file":
            p.write_text("")
        else:
            os.symlink(target[0], p)


def main():
    try:
        build()
        config._APP_DIR = str(R / "app")
        cwd = os.getcwd()
        os.chdir(R / "app")
        out = []
        try:
            for kind, value in CASES:
                problem = settings_mod.saved_path_problem(kind, value.replace("<R>", str(R)))
                rec = {"kind": kind, "value": value, "id": "", "params": {}}
                if problem:
                    spec = problem.spec if getattr(problem, "spec", None) else None
                    rec["text"] = str(problem).replace(str(R), "<R>")
                    rec["id"] = spec["id"] if spec else ""
                out.append(rec)
        finally:
            os.chdir(cwd)
    finally:
        shutil.rmtree(R)
    text = json.dumps({"tree": TREE, "cases": out}, indent=1) + "\n"
    if "--check" in sys.argv:
        sys.exit(0 if OUT.exists() and OUT.read_text() == text else 1)
    OUT.write_text(text)


main()
