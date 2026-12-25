import gzip
import io
import json
import os
import shutil
import sys
import tempfile
from datetime import datetime, timezone
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-crowdsec-gen-"))
os.environ.update(SETTINGS_PATH=str(TMP / "manager.yml"), CONFIG_PATHS=str(TMP / "dynamic.yml"), BACKUP_DIR=str(TMP / "backups"),
                  STATIC_CONFIG_PATH="", GIT_CONFIG_GLOBAL=str(TMP / "gitconfig"))
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

from core import crowdsec as cs  # noqa: E402
from core import i18n  # noqa: E402
from core import settings as settings_mod  # noqa: E402

FIELDS = ("lapi_url", "api_key", "machine_id", "machine_password", "client_cert", "client_key", "ca_cert", "read_timeout", "alert_limit")
ENVS = ["CROWDSEC_" + k for k in ("LAPI_URL", "API_KEY", "MACHINE_ID", "MACHINE_PASSWORD", "CLIENT_CERT", "CLIENT_KEY", "CA_CERT",
                                  "READ_TIMEOUT", "CONNECT_TIMEOUT", "ALERT_LIMIT", "STREAM_FRESH_SECONDS")]


def config(saved, env):
    for k in ENVS:
        os.environ.pop(k, None)
    os.environ.update(env)
    values = {f"crowdsec_{k}": str(saved.get(k, "")) for k in FIELDS}
    settings_mod.load_settings = lambda: values
    connect, read = cs.cs_timeout()
    return {"saved": values, "env": env, "want": {
        "url": cs._cs_lapi_url(), "key": cs._cs_api_key(), "machine": cs._cs_machine_id(), "password": cs._cs_machine_password(),
        "cert": cs._cs_client_cert(), "client_key": cs._cs_client_key(), "ca": cs._cs_ca_cert(), "connect": connect, "read": read,
        "limit": cs.cs_alert_limit(), "fresh": cs.cs_stream_fresh_seconds(), "has_cert": cs._cs_has_cert(), "has_machine": cs._cs_has_machine(),
        "fp": cs._cs_fingerprint()}}


NUMBERS = ["", " ", "0", "1", "-1", "3", "25", "26", "30", "31", "500", "100000", "100001", "3600", "3601", "9" * 30, "-" + "9" * 30, "+4", " 7 ",
           "1_0", "1__0", "\u0665", "2.5", "1e3", "x", "0x10", "007"]
configs = []
for n in NUMBERS:
    for m in ("", "0", "2", "x", "-3", "999999"):
        configs.append(config({"read_timeout": n, "alert_limit": n}, {"CROWDSEC_READ_TIMEOUT": m, "CROWDSEC_ALERT_LIMIT": m}))
    configs.append(config({}, {k: n for k in ENVS if k.endswith(("TIMEOUT", "LIMIT", "SECONDS"))}))
TEXTS = {"lapi_url": " http://a ", "api_key": " k ", "machine_id": "m", "machine_password": " p ", "client_cert": "/c", "client_key": "/k ", "ca_cert": "/ca"}
for drop in ("", *TEXTS):
    kept = {k: v for k, v in TEXTS.items() if k != drop}
    configs.append(config(kept, {}))
    configs.append(config({}, {f"CROWDSEC_{k.upper()}": f" env{v}" for k, v in kept.items()}))
    configs.append(config(kept, {f"CROWDSEC_{k.upper()}": f"env{v}" for k, v in TEXTS.items()}))

UNITS = ["ns", "us", "\u00b5s", "\u03bcs", "ms", "s", "m", "h", "d", "", "S", "sm"]
durations = ["", " ", "0", "+0", "-0", "-", "+", "00", "0s", " 4h ", "4h\n", "3h59m30.5s", "-3h59m", "+1m", "--1m", "1h-1m", "1h 1m", "1", "1.5", ".s", ".5s",
             "5.s", "1.2.3s", "1e3s", "1,5s", "4H", "\u0664h", "1h1h", "9" * 62 + "h", "9" * 63 + "h", "9" * 64 + "h", "1h" * 32, "1h" * 33, "\u20034h\u2003",
             None, 5, True, 1.5, ["4h"], {"a": 1}] + [f"{n}{u}" for n in ("1", "1.25", "0.000001", ".75", "7.") for u in UNITS] + [
             f"{a}{u}{b}{w}" for a, b in (("1", "2"), ("3.5", ".5")) for u in UNITS for w in UNITS]

NOW = datetime(2025, 12, 19, tzinfo=timezone.utc)


def moment(text):
    try:
        t = datetime.fromisoformat(text.replace("Z", "+00:00"))
        return (t - datetime(1970, 1, 1, tzinfo=timezone.utc)).total_seconds()
    except (ValueError, TypeError):
        return None


moments = [d + sep + t + z for d in ("2025-12-18", "2024-02-29", "2025-02-29", "2025-13-01", "0001-01-02") for sep in ("T", " ")
           for t in ("10:20:30", "23:59:59", "10:20", "24:01:00", "10:60:00", "10:20:30.1", "10:20:30.123456", "10:20:30.123456789", "10:20:30,5")
           for z in ("Z", "+00:00", "-05:30", "+0530", "+05", "", "+25:00", "+01:02:03", "z")] + [
    "", "x", "2025-12-18", "Z", "2025-12-18T", "T10:20:30Z", "2025-12-18T10:20:30Zz", " 2025-12-18T10:20:30Z", "2025-12-18T10:20:30Z\n"]

SOURCES = [None, {}, {"ip": "192.0.2.1"}, {"value": " 192.0.2.2 "}, {"ip": "", "value": "192.0.2.0/24", "scope": "Range"}, {"ip": "192.0.2.3", "cn": "de"},
           {"ip": "192.0.2.4", "cn": "Germany", "as_name": "Net"}, {"ip": "192.0.2.5", "cn": "FR", "as_name": "Net, \u00fc", "as_number": "64500"},
           {"ip": "192.0.2.6", "as_number": 64501}, {"ip": "192.0.2.7", "cn": "1A"}, {"ip": 5, "cn": 7}, {"scope": "CAPI", "ip": "192.0.2.8"},
           {"scope": "lists:firehol", "ip": "192.0.2.9"}, {"scope": " Lists ", "ip": "x"}, {"scope": "Ip", "ip": "192.0.2.10", "cn": "\u00e4\u00f6"}]
SCENARIOS = ["crowdsecurity/ssh-bf", "crowdsecurity/", "own/x", "", None, " crowdsecurity/http-probing ", "crowdsecurity/a", "b", "c", "d", "e%(x)s", "100%"]
EVENTS = [None, 0, 1, 5, "7", " 8 ", "x", 2.9, -4, True, [1], {"a": 1}, 10 ** 15]
alerts = []
for i, s in enumerate(SOURCES * 9):
    alerts.append({"scenario": SCENARIOS[(i * 5 + i // 15) % len(SCENARIOS)], "events_count": EVENTS[(i * 3) % len(EVENTS)], "source": s})
DECISIONS = [None, [], [{"origin": "crowdsec"}], [{"origin": "CAPI"}], [{"origin": " CrowdSec "}, {"origin": "lists"}], [{"origin": ""}], [{"origin": None}, {}],
             ["x"], [{"origin": "cscli"}], [{"origin": "cscli"}, {"origin": "crowdsec"}]]
local = []
for s in SOURCES:
    for d in DECISIONS:
        a = {"source": s, "decisions": d}
        local.append({"alert": a, "want": cs._cs_alert_is_local(a)})
WINDOWS = ["", "10m", "1m", " 1H ", "1h", "24h", "2d", "1d", "30s", "1s", "0m", "x", "m", "10", "1.5h", "10w", "-5m", None, "1h30m"]
windows = [{"since": w, "want": i18n.to_stored(cs._cs_window_label(w))} for w in WINDOWS]
groups = [[]] + [[a] for a in alerts[:30]] + [alerts[i:i + n] for n in (2, 3, 5, 9, 20) for i in range(0, 120, 7)] + [
    [{"scenario": f"s{i}", "events_count": 1, "source": {"ip": "192.0.2.1"}} for i in range(n)] for n in (1, 3, 4, 5, 6, 9)] + [alerts]
summaries = []
for g in groups:
    for w in ("", "10m", "1h", "x"):
        msg = cs.summarise_alerts(g, cs._cs_window_label(w))
        summaries.append({"alerts": g, "window": w, "want": i18n.to_stored(msg) if msg else None, "text": str(msg)})

shutil.rmtree(TMP, ignore_errors=True)
doc = {"configs": configs, "durations": [{"raw": d, "want": cs._cs_duration_seconds(d)} for d in durations],
       "moments": [{"raw": m, "want": moment(m)} for m in moments], "local": local, "windows": windows, "summaries": summaries}
blob = json.dumps(doc, sort_keys=True, ensure_ascii=True, indent=0).encode() + b"\n"
target = HERE / "vectors.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(blob)
target.write_bytes(buf.getvalue())
print({k: len(v) for k, v in doc.items()})
