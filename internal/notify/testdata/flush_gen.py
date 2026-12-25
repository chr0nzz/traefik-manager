import gzip
import json
import logging
import os
import shutil
import sys
import tempfile
import time
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-flush-"))
os.environ.update(SETTINGS_PATH=str(TMP / "manager.yml"), TZ="America/Toronto")
time.tzset()
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
sys.path.insert(0, str(ROOT / "internal" / "localetest"))
logging.disable(logging.CRITICAL)

import frozen  # noqa: E402

LOC = frozen.unpack(TMP / "locale")

from core import env, http_ua, i18n  # noqa: E402
from core import notifications as noti  # noqa: E402

i18n.LOCALE_DIR = str(LOC)
i18n.available_tags.cache_clear()
env.NOTIFICATIONS_PATH = str(TMP / "notifications.yml")
QUEUE = TMP / "notification_queue.json"
BASE = time.mktime((2026, 12, 19, 12, 0, 0, 0, 0, -1))
NOW = [BASE]
time.time = lambda: NOW[0]
SETTINGS = {}
noti.settings_mod.load_settings = lambda: SETTINGS
SENT = []
http_ua.post = lambda url, json=None, **kw: SENT.append({"url": url, "body": json}) or type("R", (), {"status_code": 200, "text": "", "headers": {}})()
CATS = list(noti.CATEGORY_LABELS)
LANGS = ["", *i18n.available_tags()]


def item(i, ago, typ="info", cat="config", **kw):
    at = NOW[0] - ago
    return {"type": typ, "msg": f"message {i}", "ts": time.strftime("%Y-%m-%d %H:%M:%S", time.localtime(at)), "category": cat, "at": at, **kw}


def channel(cid="c1", **kw):
    return {"id": cid, "name": cid, "kind": "generic", "enabled": True, "url": f"https://{cid}.test/x", "digest": "hourly", "quiet_hours": "", **kw}


reports, flushes = [], []
SETS = {
    "one": [item(1, 60)], "two": [item(1, 60), item(2, 50)], "five": [item(i, 60 - i, cat="traefik") for i in range(5)], "all": [item(i, 60 - i, cat=c) for i, c in enumerate(CATS[::-1] * 2)],
    "unknown": [item(1, 60, cat="my own"), item(2, 50, cat="config"), item(3, 40, cat="my own"), item(4, 30, cat="it's x2y")], "blank": [item(1, 60, cat=""), item(2, 50, cat=""), item(3, 40, cat="certs")], "none-cat": [item(1, 60, cat=None), item(2, 50, cat=None)],
    "text": [item(1, 60, msg="%(x)s %s <b> \u5b57 \U0001f389\nline")], "many": [item(i, 600 - i, cat=CATS[i % 3]) for i in range(500)], "none": [],
}
for name, items in SETS.items():
    for lang in LANGS:
        for dropped in (0, 1, 2, 5, 340):
            reports.append({"name": name, "items": items, "dropped": dropped, "lang": lang, "text": noti.build_report(items, dropped, i18n.translations_for(lang))})


def flush(name, queue, channels, only=None, force=False, lang="", now=BASE):
    NOW[0] = now
    SETTINGS.clear()
    SETTINGS.update(notification_channels=channels, default_language=lang)
    QUEUE.write_text(json.dumps(queue))
    SENT.clear()
    count = noti.flush_queue(only, force)
    flushes.append({"name": name, "queue": json.dumps(queue), "channels": channels, "only": only or "", "force": force, "lang": lang, "now": now,
                    "count": count, "sent": list(SENT), "after": json.loads(QUEUE.read_text())})


def held(*items, started=None, dropped=0):
    return {"items": list(items), "dropped": dropped, "started": items[0]["at"] if started is None and items else started}


for digest, period in (("immediate", 0), ("hourly", 3600), ("daily", 86400), (" Hourly ", 3600), ("weekly", 0)):
    for ago in (0, 1, period - 1, period, period + 1, 86399, 86400, 86401, 172800, 172801, 200000):
        flush(f"due-{digest}-{ago}", {"c1": held(item(1, max(ago, 0)))}, [channel(digest=digest)])
        flush(f"mixed-{digest}-{ago}", {"c1": held(item(1, max(ago, 0)), item(2, 5, "error"), started=BASE - 400000)}, [channel(digest=digest)])
for hour in (0, 6, 7, 12, 22, 23):
    for window in ("", "23:00-07:00", "07:00-23:00", "12:00-12:00", "x"):
        now = time.mktime((2026, 12, 19, hour, 0, 0, 0, 0, -1))
        NOW[0] = now
        for force in (False, True):
            flush(f"quiet-{hour}-{window}", {"c1": held(item(1, 4000))}, [channel(quiet_hours=window)], force=force, now=now)
NOW[0] = BASE
OLD = item(1, 4000)
two = {"c1": held(OLD), "c2": held(OLD), "gone": held(OLD), "off": held(OLD)}
CHS = [channel(), channel("c2"), channel("off", enabled=False)]
for only in (None, "c1", "gone", "off", "nope"):
    for force in (False, True):
        flush(f"only-{only}", two, CHS, only=only, force=force)
for types in (["info", "warning"], ["error", "warning", "error"], ["success", "info"], ["info", "success"], ["odd", "info"], ["warning", "odd"], ["error"]):
    flush("worst-" + "-".join(types), {"c1": held(*[item(i, 4000 - i, t) for i, t in enumerate(types)])}, [channel()])
for started in ("x", None, True, 1, BASE - 3600, BASE + 50):
    flush(f"started-{started}", {"c1": {"items": [item(1, 10)], "started": started}}, [channel()])
for name, extra in (("no-at", {"at": None}), ("text-at", {"at": "5"}), ("bool-at", {"at": True}), ("bad-ts", {"at": None, "ts": "bad"}), ("int-at", {"at": int(BASE - 10)})):
    flush(f"item-{name}", {"c1": held({**item(1, 4000), **extra}, started=BASE - 4000)}, [channel()])
for lang in LANGS:
    flush(f"lang-{lang}", {"c1": held(*SETS["all"], started=BASE - 4000, dropped=3)}, [channel()], lang=lang)
flush("empty-items", {"c1": {"items": [], "started": 1}, "c2": {}}, CHS)
flush("no-queue", {}, CHS)
flush("same-id", {"c1": held(OLD)}, [channel(), channel(url="https://second.test/x")])
blob = json.dumps({"reports": reports, "flushes": flushes}, ensure_ascii=False, indent=0).encode() + b"\n"
target = HERE / "flush.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_bytes(gzip.compress(blob, mtime=0))
print(len(reports), "reports,", len(flushes), "flushes")
