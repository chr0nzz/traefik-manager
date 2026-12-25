import atexit
import gzip
import io
import json
import logging
import os
import re
import shutil
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-reset-"))
atexit.register(shutil.rmtree, TMP, ignore_errors=True)
MANAGER = TMP / "manager.yml"
KEY = "oQ0Qo3bS2lJt9C6zq0yF3xH1n6m8VvW2kq1Xb5u7Y4A="
for name in list(os.environ):
    if name.startswith(("OIDC_", "CONFIG_", "ADMIN_", "TRAEFIK_", "TM_", "AUTH_")):
        del os.environ[name]
os.environ.update(SETTINGS_PATH=str(MANAGER), CONFIG_PATHS=str(TMP / "dynamic.yml"), BACKUP_DIR=str(TMP / "backups"),
                  OTP_ENCRYPTION_KEY=KEY, SECRET_KEY="k" * 64, DOCKER_HOST="tcp://127.0.0.1:9", GIT_CONFIG_GLOBAL=str(TMP / "gitconfig"))
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
logging.disable(logging.CRITICAL)

import click  # noqa: E402
from click.testing import CliRunner  # noqa: E402
import core.monitor  # noqa: E402

core.monitor.start = lambda: False
import app  # noqa: E402
from cryptography.fernet import Fernet  # noqa: E402

OTP = Fernet(KEY.encode()).encrypt(b"JBSWY3DPEHPK3PXP").decode()
FULL = ("domains: [a.test]\npassword_hash: old\nsetup_complete: true\nsession_epoch: 4\nsetup_password_reset: true\n"
        f"must_change_password: true\notp_enabled: true\notp_secret: {OTP}\nauth_enabled: false\n")
TOKEN = re.compile(r"gAAAAA[A-Za-z0-9_\-=]+")
GOOD = "a-brand-new-password"

CASES = [
    {"args": ["--help"]}, {"args": ["--help", "extra"]}, {"args": ["--help", "--bogus"]}, {"args": ["--bogus"]}, {"args": ["--bogus=1"]},
    {"args": ["-x"]}, {"args": ["extra"]}, {"args": ["a", "b"]}, {"args": ["--", "--stdin"]}, {"args": ["-"]}, {"args": ["--password"]},
    {"args": ["--stdin=x"]}, {"args": ["--disable-otp=1"]}, {"args": []}, {"args": ["--disable-otp"]},
    {"args": ["--stdin"], "stdin": GOOD + "\n"}, {"args": ["--stdin"], "stdin": GOOD}, {"args": ["--stdin"], "stdin": GOOD + "\r\n"},
    {"args": ["--stdin"], "stdin": GOOD + "\nsecond line\n"}, {"args": ["--stdin"], "stdin": "\ufeff" + GOOD + "\n"},
    {"args": ["--stdin"], "stdin": "  spaces kept  \n"}, {"args": ["--stdin"], "stdin": ""}, {"args": ["--stdin"], "stdin": "\n"},
    {"args": ["--stdin"], "stdin": "\n" + GOOD + "\n"}, {"args": ["--stdin"], "stdin": "short\n"}, {"args": ["--stdin"], "stdin": "\udcff" * 9 + "\n"},
    {"args": ["--stdin"], "stdin": "\u00e9" * 8 + "\n"}, {"args": ["--stdin"], "stdin": "\u00e9" * 37 + "\n"}, {"args": ["--stdin", "--disable-otp"], "stdin": GOOD + "\n"},
    {"args": ["--password", GOOD]}, {"args": ["--password=" + GOOD, "--disable-otp"]}, {"args": ["--password", ""]}, {"args": ["--password="]},
    {"args": ["--password", "short"]}, {"args": ["--password", "a" * 72]}, {"args": ["--password", "a" * 73]}, {"args": ["--password", "--stdin"]},
    {"args": ["--password", "first-password", "--password", GOOD]},
    {"args": ["--stdin", "--password", GOOD], "stdin": GOOD}, {"args": ["--password", GOOD, "--prompt"]}, {"args": ["--prompt", "--stdin", "--password", GOOD]},
    {"args": ["--prompt"], "ask": [GOOD, GOOD]}, {"args": ["--prompt"], "ask": [GOOD, "other", GOOD, GOOD]}, {"args": ["--prompt"], "ask": ["", ""]},
    {"args": ["--prompt"], "ask": ["short", "short"]},
    {"args": ["--password", GOOD], "admin": "set"}, {"args": ["--stdin"], "stdin": GOOD, "admin": "set"}, {"args": ["--stdin"], "stdin": GOOD, "admin": "  "},
    {"args": [], "admin": "set"}, {"args": ["--password", "short"], "admin": "set"},
    {"args": ["--stdin"], "stdin": GOOD, "manager": None}, {"args": [], "manager": None}, {"args": ["--stdin"], "stdin": GOOD, "manager": ""},
    {"args": ["--stdin"], "stdin": GOOD, "manager": FULL.replace("setup_complete: true", "setup_complete: false")},
    {"args": ["--stdin"], "stdin": GOOD, "manager": "password_hash: x\n"},
]


def prompts(case):
    left = list(case.get("ask", []))
    return lambda prompt="": left.pop(0)


out = []
for case in CASES:
    manager = case.get("manager", FULL)
    MANAGER.unlink(missing_ok=True)
    if manager is not None:
        MANAGER.write_text(manager)
    os.environ["ADMIN_PASSWORD"] = case.get("admin", "")
    click.termui.visible_prompt_func = click.termui.hidden_prompt_func = None
    runner = CliRunner()
    stdin = case.get("stdin", "").encode("utf-8", "surrogateescape")
    if "ask" in case:
        stdin = "".join(a + "\n" for a in case["ask"]).encode()
    r = runner.invoke(app.app.cli, ["reset-password", *case["args"]], prog_name="flask", input=stdin)
    stdout = re.sub(r"(temporary password: )\S+", r"\1PASSWORD", r.stdout)
    if "ask" in case:
        stdout = re.sub(r"New password: ?\n|Repeat for confirmation: ?\n", "", stdout)
    after = MANAGER.read_text() if MANAGER.exists() else None
    if after is not None:
        after = TOKEN.sub(lambda m: "ENC(" + Fernet(KEY.encode()).decrypt(m.group(0).encode()).decode() + ")", after)
        after = re.sub(r"\$2b\$12\$[./A-Za-z0-9]{53}", "HASH", after)
    out.append({"args": case["args"], "stdin": stdin.decode("latin-1"), "ask": case.get("ask"), "admin": case.get("admin", ""),
                "input": None if manager is None else manager.replace(OTP, "@OTP@"), "exit": r.exit_code, "stdout": stdout, "stderr": r.stderr,
                "manager": after.replace(OTP, "@OTP@") if after is not None else None})

text = json.dumps(out, ensure_ascii=False, indent=1) + "\n"
target = HERE / "reset.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()).decode() != text:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(text.encode())
target.write_bytes(buf.getvalue())
print(len(out), "resets")
