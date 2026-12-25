import gzip
import io
import json
import os
import sys
import tempfile
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-notify-"))
CFG = TMP / "config"
CFG.mkdir()
os.environ["SETTINGS_PATH"] = str(CFG / "manager.yml")
os.environ["TZ"] = "America/Toronto"
time.tzset()
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

import requests  # noqa: E402

from core import env, http_ua  # noqa: E402
from core import notifications as noti  # noqa: E402
from core import notify_providers as prov  # noqa: E402

NOW = [1766100000.0]
time.time = lambda: NOW[0]
noti.threading.Thread = lambda target, args, daemon: type("T", (), {"start": lambda self: None})()


class Resp:
    def __init__(self, status, body=b"", headers=None):
        self.status_code = status
        self._body = body
        self.text = body.decode("utf-8", "replace")
        self.headers = headers or {}

    def json(self):
        return json.loads(self._body)


SENT = []
REPLY = [Resp(200)]


def fake_post(url, **kw):
    kw.pop("timeout", None)
    kw.pop("allow_redirects", None)
    prep = requests.Request("POST", url, **http_ua.with_ua(kw)).prepare()
    body = prep.body if isinstance(prep.body, bytes) else (prep.body or "").encode()
    SENT.append({"url": prep.url, "body": body.decode("utf-8"),
                 "ctype": prep.headers.get("Content-Type", ""), "auth": prep.headers.get("Authorization", ""),
                 "headers": {k: v for k, v in prep.headers.items() if k.lower().startswith(("x-", "access-token"))},
                 "ua": prep.headers.get("User-Agent", "")})
    r = REPLY[0]
    if isinstance(r, Exception):
        raise r
    return r


http_ua.post = fake_post
prov.http_ua.post = fake_post

CHANNELS = [
    {"kind": "discord", "url": "https://discord.example/api/webhooks/123456789/secret-token-abcdef"},
    {"kind": "discord", "url": "https://d.example/x", "username": "u", "password": "päss"},
    {"kind": "slack", "url": "https://hooks.slack.example/T000/B000/XXXXXXXXXXXX"},
    {"kind": "ntfy", "url": "https://ntfy.example/topic-secret-123", "username": "u", "password": "pw"},
    {"kind": "generic", "url": "https://g.example/hook"},
    {"kind": "unifiedpush", "url": "https://up.example/UP?token=1"},
    {"kind": "gotify", "url": "https://gotify.example/sub/", "token": "Agotifytoken123"},
    {"kind": "gotify", "url": "https://gotify.example", "token": "Agotifytoken123"},
    {"kind": "pushover", "token": "apptoken12345678", "token2": "usertoken1234567"},
    {"kind": "pushover", "token": "apptoken12345678", "token2": "usertoken1234567", "priority": "2", "html": True},
    {"kind": "pushover", "token": "apptoken12345678", "token2": "usertoken1234567", "priority": 9, "monospace": 1},
    {"kind": "pushbullet", "token": "o.pushbullettoken99"},
    {"kind": "telegram", "token": "123456:ABCdefGHIjkl", "token2": "-100123"},
    {"kind": "gotify", "url": "https://gotify.example"},
    {"kind": "nope", "url": "x"},
    {"kind": "", "url": "x"},
]
REPLIES = [
    ("ok", Resp(200)),
    ("fail", Resp(500, b"  server   error\nwith https://discord.example/api/webhooks/123456789/secret-token-abcdef inside  ")),
    ("pushover-errors", Resp(400, json.dumps({"errors": ["user identifier is invalid", "", 5]}).encode())),
    ("limit", Resp(200, b"{}", {"X-Limit-App-Remaining": " 9999 "})),
    ("timeout", requests.exceptions.Timeout("slow")),
]
sends = []
for ci, ch in enumerate(CHANNELS):
    for typ in ("info", "warning", "error", "success", ""):
        for title in ("", "Traefik Manager", "Security"):
            for rname, reply in (REPLIES if typ == "error" and title == "" else REPLIES[:1]):
                SENT.clear()
                REPLY[0] = reply
                ok, err = prov.send(ch, typ, title, "Msg & <b>café</b> \U0001F600 é", "2026-12-19 10:00:00")
                sends.append({"channel": ci, "type": typ, "title": title, "reply": rname, "ok": ok, "err": err,
                              "sent": list(SENT)})

NP = CFG / "notifications.yml"
env.NOTIFICATIONS_PATH = str(NP)


def state():
    data = NP.read_text() if NP.exists() else ""
    counter = (Path(str(NP) + ".next_id").read_text() if Path(str(NP) + ".next_id").exists() else "")
    queue = (CFG / "notification_queue.json").read_text() if (CFG / "notification_queue.json").exists() else ""
    return {"data": data, "counter": counter, "queue": queue}


from core import i18n  # noqa: E402

steps = []


def step(name, fn):
    res = fn()
    steps.append({"name": name, "result": res, "state": state(), "now": NOW[0]})


for p in (NP, Path(str(NP) + ".next_id"), CFG / "notification_queue.json"):
    if p.exists():
        p.unlink()
NP.write_text("items:\n  - {ts: '2026-12-19 09:00:00', type: info, msg: old}\n  - {ts: bad, msg: x, id: 0}\n  - 5\n  - {id: 7, at: 3, msg: y}\n")
step("add-1", lambda: noti.add_notification("info", "First", "config"))
NOW[0] += 3
step("dedupe", lambda: noti.add_notification("info", "First", "config"))
step("other", lambda: noti.add_notification("warning", "  Second  ", "security"))
step("empty", lambda: noti.add_notification("info", "   ", "config"))
NOW[0] += 20
step("after-window", lambda: noti.add_notification("info", "First", "config"))
step("i18n", lambda: noti.add_notification("info", i18n.lazy_gettext("Login from %(ip)s", ip="10.0.0.1"), "security"))
step("delete", lambda: noti.delete_notification_by_id(7))
step("delete-missing", lambda: noti.delete_notification_by_id(999))
for i in range(205):
    NOW[0] += 10
    noti.add_notification("info", f"bulk {i}", "config")
step("bulk", lambda: noti.highest_id())
step("queue", lambda: noti.queue_add("ch1", "error", "Queued", "2026-12-19 11:00:00", "security") or True)
step("queue-2", lambda: noti.queue_add("ch1", "info", "Queued 2", "2026-12-19 11:00:01", "config") or True)
step("clear", lambda: noti.clear_notifications())
Path(str(NP) + ".next_id").write_text(" 41 \n")
step("counter", lambda: noti.add_notification("error", "After counter", "agent"))

quiet = []
for window in ("", "22:00-07:00", "07:00-22:00", "10:00-10:00", "bad", "1_0:00-11:00", " 9:30 - 10:30 ", "25:00-26:00", "9-10"):
    for hour, minute in ((6, 59), (7, 0), (9, 45), (10, 0), (21, 59), (22, 0), (23, 30)):
        when = time.mktime((2026, 12, 19, hour, minute, 0, 0, 0, -1))
        quiet.append({"window": window, "at": when, "quiet": noti._in_quiet_hours(window, when)})

text = json.dumps({"channels": CHANNELS, "sends": sends, "steps": steps, "quiet": quiet}, ensure_ascii=False, indent=0) + "\n"
target = HERE / "golden.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()).decode() != text:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(text.encode())
target.write_bytes(buf.getvalue())
if "--check" not in sys.argv:
    print(len(sends), "sends", len(steps), "steps", len(quiet), "quiet checks")
