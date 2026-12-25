import json
import os
import shutil
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
TMP = tempfile.mkdtemp(prefix="tm-origin-")
os.environ["SETTINGS_PATH"] = os.path.join(TMP, "config", "manager.yml")
os.environ["BACKUP_DIR"] = os.path.join(TMP, "backups")

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

from core.config import same_api_origin  # noqa: E402

OUT = HERE / "origin.json"
PAIRS = [
    ("http://traefik:8080", "http://traefik:8080"), ("http://traefik:8080", "http://TRAEFIK:8080/"),
    ("http://traefik", "http://traefik:80"), ("http://traefik:0", "http://traefik"), ("http://traefik:0", "http://traefik:80"),
    ("https://t", "https://t:443"), ("https://t:0", "https://t:443"), ("http://t", "https://t"), ("HTTP://t", "http://t"),
    ("http://t/api", "http://t/api/"), ("http://t/api", "http://t/"), ("http://t:99999", "http://t:99999"),
    ("http://[::1", "http://[::1"), ("http://[::1]:8080", "http://[::1]:8080"), ("ftp://t", "ftp://t"),
    ("ftp://t:0", "ftp://t"), ("ftp://t:21", "ftp://t"), ("", "http://t"), ("http://", "http://"), (" http://t ", "http://t"),
    ("http://u:p@t:8080", "http://t:8080"), ("http://t:8080?x", "http://t:8080#y"), ("http://t:00080", "http://t:80"),
    ("http://t:+80", "http://t:80"), ("http://İ.test", "http://i̇.test"), ("//t:80", "//t:80"), ("t:80", "t:80"),
]


def main():
    shutil.rmtree(TMP, ignore_errors=True)
    text = json.dumps([{"a": a, "b": b, "same": same_api_origin(a, b)} for a, b in PAIRS], ensure_ascii=False, indent=1) + "\n"
    if "--check" in sys.argv:
        sys.exit(0 if OUT.exists() and OUT.read_text() == text else 1)
    OUT.write_text(text)


main()
