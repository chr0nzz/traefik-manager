import gzip
import io
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.unpack()
KEY = "oQ0Qo3bS2lJt9C6zq0yF3xH1n6m8VvW2kq1Xb5u7Y4A="
SECRET_KEY = "k" * 64
BASE = "domains: [example.com]\npassword_hash: abc\nsetup_complete: true\notp_enabled: false\n"
TOKEN = re.compile(r"gAAAAA[A-Za-z0-9_\-=]+")
HASH = re.compile(r"\$2b\$12\$[./A-Za-z0-9]{53}")

CASES = {
    "fresh": {},
    "fresh-admin": {"env": {"ADMIN_PASSWORD": "from-the-environment"}},
    "empty": {"manager": ""},
    "no-hash": {"manager": "setup_complete: true\notp_enabled: false\ndomains: [a.test, B.test]\n"},
    "no-hash-reset": {"manager": BASE.replace("abc", "''") + "session_epoch: 7\nadmin_password_fp: ''\n"},
    "plain": {"manager": BASE},
    "oidc-any": {"manager": BASE + "oidc_enabled: true\noidc_allow_any_authenticated: true\nauth_enabled: false\n"},
    "admin-first": {"manager": BASE, "env": {"ADMIN_PASSWORD": " spaces around "}},
    "admin-changed": {"manager": BASE + "session_epoch: 4\nadmin_password_fp: 0123abcd\n", "env": {"ADMIN_PASSWORD": "next"}},
    "admin-blank": {"manager": BASE + "session_epoch: 4\nadmin_password_fp: 0123abcd\n", "env": {"ADMIN_PASSWORD": "  "}},
    "open": {"manager": BASE + "auth_enabled: false\n"},
    "open-ack": {"manager": BASE + "auth_enabled: false\nauth_external_ack: true\n"},
    "open-env": {"manager": BASE, "env": {"AUTH_ENABLED": "No"}},
    "on-env": {"manager": BASE + "auth_enabled: false\n", "env": {"AUTH_ENABLED": "1"}},
    "secrets": {"manager": BASE + "oidc_client_secret: hand-written\nsession_epoch: 3\n", "mode": 0o644},
    "secret-channel": {"manager": BASE + "notification_channels: [{id: c1, name: n, kind: gotify, url: 'http://127.0.0.1:1', "
                                         "enabled: false, token: hand-written}]\n"},
    "secret-other-key": {"manager": BASE + "git_backup_token: gAAAAABother\n"},
    "wide": {"manager": BASE, "mode": 0o664, "keymode": 0o640},
    "login-in-url": {"manager": BASE + "traefik_api_url: http://user:pw@traefik:8080\ncert_resolver: ''\n"},
    "proxies": {"manager": BASE, "env": {"TRUSTED_PROXIES": "10.0.0.1, nope,172.16.5.0/12,::1,300.1.1.1", "PROXY_FIX_HOPS": "3"}},
    "proxies-star": {"manager": BASE, "env": {"TRUSTED_PROXIES": "*", "PROXY_FIX_HOPS": "-2"}},
    "hops-text": {"manager": BASE, "env": {"PROXY_FIX_HOPS": "many", "RESTART_METHOD": "Poison-Pill"}},
    "base-path": {"manager": BASE, "env": {"BASE_PATH": "tm/"}},
    "base-path-ok": {"manager": BASE, "env": {"BASE_PATH": "/tm/"}},
    "limits": {"manager": BASE, "env": {"LOGIN_FAILURE_LIMIT": "lots", "OTP_FAILURE_LIMIT": "off", "RESTART_LIMIT": " it's ",
                                        "RESTART_TOTAL_LIMIT": "5 per minute"}},
    "two-configs": {"manager": BASE, "env": {"CONFIG_PATHS": "@/conf/a.yml,@/conf/b.yml"}},
    "config-dir": {"manager": BASE, "env": {"CONFIG_DIR": "@/one"}},
    "config-dir-two": {"manager": BASE, "env": {"CONFIG_DIR": "@/conf"}},
    "static-env": {"manager": BASE, "env": {"STATIC_CONFIG_PATH": "@/traefik.yml"}},
    "static-saved": {"manager": BASE + "static_config_path: '@/traefik.yml'\n"},
    "static-refused": {"manager": BASE + "static_config_path: /proc/1/environ\n"},
    "read-only-backups": {"manager": BASE, "env": {"BACKUP_DIR": "@/locked/backups"}},
    "read-only-config": {"manager": BASE, "env": {"CONFIG_PATHS": "@/locked/dynamic.yml"}},
}

PROBE = r'''
import json, logging, os, sys
records = []
class Catch(logging.Handler):
    def emit(self, r):
        records.append([r.levelname, r.getMessage()])
sys.path.insert(0, os.environ["TM_ROOT"])
logging.getLogger("traefik-manager").addHandler(Catch())
import core.monitor
core.monitor.start = lambda: False
import app
print("@@" + json.dumps({"log": records, "notes": [n["msg"] for n in app._noti._notifications]}))
sys.stdout.flush()
os._exit(0)
'''


def run(item):
    name, case = item
    tmp = Path(tempfile.mkdtemp(prefix="tm-start-"))
    try:
        config = tmp / "config"
        for d in ("config", "conf", "one", "locked"):
            (tmp / d).mkdir()
        for f in ("dynamic.yml", "conf/a.yml", "conf/b.yml", "one/a.yml", "locked/dynamic.yml", "traefik.yml"):
            (tmp / f).write_text("{}\n")
        (tmp / "locked").chmod(0o500)
        (config / ".otp_key").write_text(KEY)
        (config / ".otp_key").chmod(case.get("keymode", 0o600))
        manager = config / "manager.yml"
        if "manager" in case:
            manager.write_text(case["manager"].replace("@", str(tmp)) if "'@/" in case["manager"] else case["manager"])
            manager.chmod(case.get("mode", 0o600))
        env = {"PATH": os.environ.get("PATH", ""), "HOME": str(tmp), "TM_ROOT": str(V1), "SECRET_KEY": SECRET_KEY,
               "SETTINGS_PATH": str(manager), "BACKUP_DIR": str(tmp / "backups"), "DOCKER_HOST": "tcp://127.0.0.1:9",
               "GIT_CONFIG_GLOBAL": str(tmp / "gitconfig"), "TM_TRAEFIK_LABELS": "go", "PYTHONDONTWRITEBYTECODE": "1"}
        extra = {k: v.replace("@/", str(tmp) + "/") for k, v in case.get("env", {}).items()}
        if "CONFIG_DIR" not in extra:
            env["CONFIG_PATHS"] = str(tmp / "dynamic.yml")
        env.update(extra)
        r = subprocess.run([sys.executable, "-c", PROBE], capture_output=True, text=True, cwd=V1, env=env, timeout=180)
        lines = [ln for ln in r.stdout.splitlines() if ln.startswith("@@")]
        if not lines:
            sys.exit(f"{name}: {r.stdout[-2000:]}{r.stderr[-3000:]}")
        got = json.loads(lines[0][2:])

        def clean(text):
            text = re.sub(r"Password: \S+", "Password: PASSWORD", text.replace(str(tmp), "@"))
            text = re.sub(r"write-probe\.\d+", "write-probe.PID", text)
            return HASH.sub("HASH", TOKEN.sub("TOKEN", text))
        log = [[lv, clean(m)] for lv, m in got["log"] if m != "Manager settings saved" and "UP and Ready" not in m]
        return name, {"case": case, "log": log, "notes": [clean(json.dumps(n) if not isinstance(n, str) else n) for n in got["notes"]],
                      "manager": clean(manager.read_text()) if manager.exists() else None,
                      "mode": oct(manager.stat().st_mode & 0o777) if manager.exists() else "",
                      "keymode": oct((config / ".otp_key").stat().st_mode & 0o777)}
    finally:
        (tmp / "locked").chmod(0o700)
        shutil.rmtree(tmp, ignore_errors=True)


with ThreadPoolExecutor(4) as pool:
    out = dict(pool.map(run, CASES.items()))
text = json.dumps(out, ensure_ascii=False, indent=1) + "\n"
target = HERE / "start.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()).decode() != text:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(text.encode())
target.write_bytes(buf.getvalue())
print(len(out), "starts")
