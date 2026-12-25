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
TMP = tempfile.mkdtemp(prefix="tm-secreturl-")
os.environ["SETTINGS_PATH"] = os.path.join(TMP, "config", "manager.yml")
os.environ["BACKUP_DIR"] = os.path.join(TMP, "backups")
os.environ["CONFIG_PATHS"] = os.path.join(TMP, "dynamic.yml")
os.environ.setdefault("SECRET_KEY", "secreturl-vectors-secret-key-0123456789")

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

import app  # noqa: E402
from core import notify_providers  # noqa: E402

OUT = HERE / "vectors.json"
URLS = ["", None, 5, True, "http://traefik:8080", "http://u:p@traefik:8080", "https://TOKEN@github.com/o/r.git",
        "ssh://git@git.test/r.git", "SSH://git@git.test/r.git", "git://git@git.test/r.git", "ssh://git:pw@git.test/r.git",
        "git@git.test:o/r.git", "https://[::1/x", "http://u:p@h?q=1#f", "HTTPS://U:P@Hook.Example:8443/p?q#f",
        "http://a@b@c/x", "nohost", "http:x?q", "x://u:p@h", "http://u:p@", " http://u:p@h ", "http://u:p@h/\u0130",
        "https://u:p@[::1]:8443/x", "http://u:p@h;params/x", "//u:p@h/x", "svn://u:p@h", "mailto:u@h",
        "u:p@traefik:8080", "u:p@traefik:8080/api?x=1#y", " u:p@h ", "u:p@h", "TOKEN@github.com/o/r.git", "TOKEN@h:8080", "git@git.test:22/r", "git:pw@git.test:o/r.git",
        "u:p/a@b@h", "http:/u:p@h", "http:u:p@h", "http:///u:p@h", "u:p@[::1]:8080", "u:p@http://h", "@h", "u@", "h:8080/a@b", "\u00fc:p@h", "\u00fc@h:x", "git@h:", "a b@h:x", "u:p@h\n",
        "traefik:8080", "h/path", "[::1/u:p@x",
        "http://u:p/w@h:80/x", "http://u:p/w@x@h", "http://u:/w@h", "http://u:p?w@h", "http://u:p#w@h", "http://a@u:p/w@h", "http://a:b@u:p/w@h/c@d",
        "ssh://git:p/w@h/r.git", "ssh://git@h:p/r@v", "//u:p/w@h", "HTTPS://u:p/w@H/X", "http://u:99999/w@h", "http://u:65535/w@h", "http://u:080/w@h", "http://u:000080/w@h",
        "http://u:+1/w@h", "http://u:\u0661/w@h", "http://h:8080/a@b", "http://[::1]:80/a@b", "http://[::1]:p/a@b", "http://[::1]/a@b", "http://h/@o/r", "http://u:p/w", "ht\ntp:/\n/u:p/w@h", "http://u:p/w@h\n", "http://:p/w@h",
        "http://u::/w@h", "http://u:p/w@"]
KINDS = ["discord", "slack", "ntfy", "generic", "unifiedpush", "gotify", "Discord", "telegram", "", None, 5]
PAIRS = [("http://a/x", "http://A/x/"), ("http://a/x", "http://a/\tx"), ("\x00http://a", "http://a"),
         ("http://evil@a/x", "http://a/x"), ("http://a/x?q", "http://a/x?Q"), ("http://a/x#f", "http://a/x"),
         ("HTTP://a", "http://a"), ("http://[::1", "http://[::1"), ("http://[::1", "http://[::1/"), ("", ""), ("", None),
         (5, "5"), ("http://\u0130.test", "http://i\u0307.test"), (" http://a ", "http://a"), ("http://a//", "http://a"),
         ("http://a/x\x7f", "http://a/x"), ("a", "A"), ("http://a:80", "http://a")]
GIT = [("https://GIT.test/r.git/", "https://git.test/r.git"), ("", ""), ("https://a/", "https://a//"),
       (" https://a ", "https://a"), ("https://a/R", "https://a/r"), ("ssh://git@a/r", "ssh://git@a/r")]
ORIGINS = ["", " ", "u:p@h:80", " u:p@h:80 ", "u:q@h:80", "h", "http://h", "http://u:p@h:80/", "http://[::1", "https://h"]
KEPT = [("http://x", "http://u:p@x", "http://***@x"), ("http://***@x", "http://u:p@x", "http://***@x"),
        ("http://***@y", "http://u:p@x", "http://***@x"), (" http://***@x ", " http://u:p@x ", "http://***@x"),
        ("***@h:80/x", "u:p@h:80/x", "***@h:80/x"), ("***@h:81/x", "u:p@h:80/x", "***@h:80/x"), ("***", None, None), ("***", 5, "***"), ("", "s", "m"), ("a***b", "s", "a***b")]
CHANNELS = [({"kind": "gotify", "url": "https://user:LONGPASSWORD@push.test/g?token=QUERYSECRET"}, "failed https://user:LONGPASSWORD@push.test/g?token=QUERYSECRET"),
            ({"kind": "unifiedpush", "url": "https://ntfy.test/upLONGSECRET"}, "post https://ntfy.test/upLONGSECRET failed"),
            ({"kind": "gotify", "url": "https://u:p@h/g?q=1"}, "u:p q=1"),
            ({"kind": "gotify", "url": "https://[::1/x?token=QUERYSECRET"}, "token=QUERYSECRET"),
            ({"kind": "pushover", "url": "https://u:LONGPASSWORD@h", "token": "TOKENTOKEN"}, "LONGPASSWORD TOKENTOKEN"),
            ({"kind": "Gotify", "url": "https://LONGUSERNAME@h"}, "LONGUSERNAME")]


def main():
    out = {
        "mask_credentials": [{"in": u, "out": app._mask_url_credentials(u)} for u in URLS],
        "mask_channel": [{"kind": k, "url": u, "out": app._mask_channel_url(k, u)} for k in KINDS for u in URLS],
        "same": [{"a": a, "b": b, "same": app._same_url(a, b)} for a, b in PAIRS],
        "git": [{"a": a, "b": b, "same": app._same_git_remote(a, b)} for a, b in GIT],
        "kept": [{"in": i, "stored": s, "masked": m, "out": list(app._kept_url(i, s, m))} for i, s, m in KEPT],
        "origin": [{"a": a, "b": b, "same": app._same_api_origin(a, b)} for a in ORIGINS for b in ORIGINS],
        "scrub": [{"channel": c, "text": t, "out": notify_providers.scrub(c, t)} for c, t in CHANNELS],
    }
    shutil.rmtree(TMP, ignore_errors=True)
    text = json.dumps(out, ensure_ascii=False, indent=1) + "\n"
    if "--check" in sys.argv:
        sys.exit(0 if OUT.exists() and OUT.read_text() == text else 1)
    OUT.write_text(text)


main()
