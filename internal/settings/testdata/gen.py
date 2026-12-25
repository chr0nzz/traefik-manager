import gzip
import io
import json
import os
import re
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-settings-"))
CFG = TMP / "config"
CFG.mkdir()
SETTINGS = CFG / "manager.yml"
os.environ["SETTINGS_PATH"] = str(SETTINGS)
CLEAR = ("DOMAINS", "CERT_RESOLVER", "TRAEFIK_API_URL", "OIDC_ENABLED", "OIDC_PROVIDER_URL", "OIDC_CLIENT_ID",
         "OIDC_CLIENT_SECRET", "OIDC_DISPLAY_NAME", "OIDC_ALLOWED_EMAILS", "OIDC_ALLOWED_GROUPS", "OIDC_GROUPS_CLAIM",
         "OIDC_ALLOW_ANY_AUTHENTICATED", "OIDC_AUTO_LOGIN", "TRAEFIK_API_USER", "TRAEFIK_API_PASSWORD",
         "AGENT_API_RATE_LIMIT", "BACKUP_KEEP_COUNT", "LOG_LINE_STEPS", "OTP_ENCRYPTION_KEY")
for k in CLEAR:
    os.environ.pop(k, None)
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
sys.path.insert(0, str(ROOT / "internal" / "localetest"))

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

import frozen  # noqa: E402

LOC = frozen.unpack(TMP / "locale")

from core import i18n  # noqa: E402

i18n.LOCALE_DIR = str(LOC)
i18n.available_tags.cache_clear()

from cryptography.fernet import Fernet  # noqa: E402

from core import config  # noqa: E402
from core import settings as st  # noqa: E402

st._new_channel_id = lambda: "ch_fixed00"

USED_DEFAULTS = []
_log = st.logger


class _Spy:
    def __getattr__(self, name):
        return getattr(_log, name)

    def warning(self, msg, *a, **k):
        if "using defaults" in str(msg):
            USED_DEFAULTS.append(True)
        return _log.warning(msg, *a, **k)


st.logger = _Spy()

KEY = "oQ0Qo3bS2lJt9C6zq0yF3xH1n6m8VvW2kq1Xb5u7Y4A="
FIXTURES = sorted((ROOT / "contract" / "upgrade" / "fixtures").glob("*/config/manager.yml"))
TOKEN = re.compile(r"gAAAAA[A-Za-z0-9_\-=]+")

INPUTS = [("fixture-" + p.parent.parent.name, p.read_text(), (p.parent / ".otp_key").read_text().strip()
           if (p.parent / ".otp_key").exists() else KEY) for p in FIXTURES]
EDGE = [
    "", "auth_enabled: no\n", "- a\n", "a: [\n", "domains: 'a.com, B.com  c.com'\n", "domains: [a.com, 'b.com,c.com', null, 5]\n",
    "traefik_api_url: ftp://x\n", "traefik_api_url: ' https://t:8080 '\n",
    "visible_tabs: {docker: 1, nope: true, certs: ''}\n", "session_epoch: '7'\n", "session_epoch: 2.9\n",
    "session_epoch: .inf\n", "route_check_interval: x\nnotifications_read_until: -4\n",
    "password_hash: abc\n", "password_hash: abc\notp_enabled: false\n",
    "api_keys: [{name: a, hash: 'sha256:x', preview: p, id: short}, {name: b, hash: 'sha256:x', preview: p}, {name: '', hash: h, preview: p}]\n",
    "api_keys: [{name: " + "n" * 60 + ", hash: h1, preview: p, id: abcdefgh, created_at: 2026-01-02}]\n",
    "api_key_hash: legacy\napi_key_preview: tm_l\n",
    "self_route: {domain: ' x.example ', router_name: ''}\n",
    "default_theme: LIGHT\ndefault_language: pt_br\n", "default_language: xx\n",
    "ui_prefs: {showStatCards: 1, routeViewMode: ' LIST ', layoutMode: classic, logLines: '500', pqLines: 0, staticOpenSections: [api, api, bad, log], junk: 1}\n",
    "provider_tabs_seen: [docker, nope, 5]\n",
    "notification_channels: [{kind: Discord, url: ' https://d ', categories: [security, bad], min_severity: LOUD, digest: daily, name: ''}, {kind: nope}, x, {kind: ntfy, categories: 'abc', id: fixed}]\n",
    "notification_channels: x\nwebhook_url: https://hook\nwebhook_type: slack\nwebhook_password: pw\n",
    "webhook_url: https://hook\n",
    "git_backup_branch: ''\ngit_backup_commit_message: ''\nagent_api_rate_limit: 0\nbackup_keep_count: -3\n",
    "log_line_steps: '50, 10, 20, 30'\n", "log_line_steps: [1, 2, 2, 3]\n", "log_line_steps: [1, 2, 3]\n",
    "disabled_routes: {r1: {a: 1, 1: x, true: y}, 'r2': [1, 2.5, 2026-01-02]}\nmanaged_middlewares: {m: {b: [{c: d}]}}\n",
    "crowdsec_alert_limit: 50\ncrowdsec_client_cert: ' /c '\n",
    "base: &b {auth_enabled: false, session_epoch: 3}\n<<: *b\nsession_epoch: 5\n",
    "otp_secret: plain-secret\nwebhook_password: plain\n",
    "auth_enabled: false\n---\nsession_epoch: 2\n",
    "big: 123456789012345678901234567890\nsession_epoch: 123456789012345678901234567890\n",
    "x: 017\ny: 08\nz: 0x1F\nw: 1_000\ndisabled_routes: {a: 0777, b: 08, c: 1.5e3, d: .nan, e: -.inf}\n",
    "auth_enabled: false\nroute_check_interval: .inf\n",
    "api_key_hash: legacy\nnotifications_read_until: -.inf\n",
    "auth_enabled: false\nroute_check_interval: 1e400\n",
    "auth_enabled: false\ncert_resolver: 0x" + "f" * 3600 + "\n",
    "auth_enabled: false\ncert_resolver: 0x" + "f" * 3570 + "\n",
    "auth_enabled: false\ndomains: [a.com, 0o" + "7" * 4800 + "]\n",
    "auth_enabled: false\nadmin_password_fp: 0x" + "f" * 3600 + "\n",
    "auth_enabled: false\ndefault_language: 0x" + "f" * 3600 + "\n",
    "auth_enabled: false\nprovider_tabs_seen: [docker, 0x" + "f" * 3600 + "]\n",
    "auth_enabled: false\nui_prefs: {routeViewMode: 0x" + "f" * 3600 + "}\n",
    "auth_enabled: false\nui_prefs: {settingsOpenSections: [about, 0x" + "f" * 3600 + "]}\n",
    "auth_enabled: false\nui_prefs: {logLines: 0x" + "f" * 3600 + "}\n",
    "auth_enabled: false\nself_route: {entry_point: 0x" + "f" * 3600 + "}\n",
    "auth_enabled: false\napi_keys: [{name: a, hash: h, preview: p, id: 0x" + "f" * 3600 + "}]\n",
    "auth_enabled: false\napi_keys: [{name: a, hash: h, preview: p, created_at: 0x" + "f" * 3600 + "}]\n",
    "auth_enabled: false\napi_keys: [{name: '', hash: h, preview: 0x" + "f" * 3600 + "}]\n",
    "auth_enabled: false\napi_key_hash: legacy\napi_key_preview: 0x" + "f" * 3600 + "\n",
    "auth_enabled: false\napi_key_hash: ''\napi_key_preview: 0x" + "f" * 3600 + "\n",
    "auth_enabled: false\napi_keys: []\napi_key_hash: 0x" + "f" * 3600 + "\n",
    "auth_enabled: false\nnotification_channels: [{kind: slack, url: 0x" + "f" * 3600 + "}]\n",
    "auth_enabled: false\ncert_resolver: [a, {b: 0b" + "1" * 14400 + "}]\n",
    "notification_channels: [{kind: slack, name: 0x" + "f" * 3600 + "}, {kind: ntfy, url: u}]\n",
    "notification_channels: [" + ", ".join("{kind: slack, %s: 0x%s}" % (k, "f" * 3600) for k in (
        "min_severity", "digest", "id", "username", "quiet_hours")) + ", {kind: ntfy, url: u}]\n",
    "auth_enabled: false\ncert_resolver: %#x\n" % (10 ** 4300 - 1),
    "auth_enabled: false\ncert_resolver: %#x\n" % 10 ** 4300,
    "auth_enabled: false\ncert_resolver: -%#x\n" % (10 ** 4300 - 1),
    "auth_enabled: false\ncert_resolver: -%#x\n" % 10 ** 4300,
    "auth_enabled: false\napi_key_hash: 0x" + "f" * 3600 + "\n",
    "auth_enabled: false\nroute_check_interval: 1_0e400\n",
    "auth_enabled: false\nroute_check_interval: 1_0e40\n",
    "auth_enabled: false\ncert_resolver: '0x" + "f" * 3600 + "'\nroute_check_interval: '1e400'\n",
    "auth_enabled: false\nx: " + "1" * 4301 + "\n",
    "auth_enabled: false\nx: " + "1" * 4300 + "\n",
    "auth_enabled: false\nx: -" + "1" * 4301 + "\n",
    "auth_enabled: false\nx: +" + "1" * 4300 + "\n",
    "auth_enabled: false\nx: " + "1_" * 2150 + "1\n",
    "auth_enabled: false\nx: 0" + "1" * 4300 + "\n",
    "auth_enabled: false\nsession_epoch: " + "1" * 4301 + "\n",
    "auth_enabled: false\ncert_resolver: " + "1" * 4301 + "\n",
    "auth_enabled: false\nx: 1" + "0" * 400 + "\ny: -" + "9" * 500 + "\n",
    "auth_enabled: false\nx: -_\n",
    "auth_enabled: false\nsession_epoch: .5e+400\n", "auth_enabled: false\nsession_epoch: -.5e+400\n",
    "auth_enabled: false\nsession_epoch: ._5e+400\n", "auth_enabled: false\ncert_resolver: .5e+400\n",
    "auth_enabled: false\nx: .5e+400\n", "auth_enabled: false\nx: +.5_0e+400\n", "auth_enabled: false\nx: ._e+4\n",
    "auth_enabled: false\nsession_epoch: .5e400\nx: .e+4\ny: _.5e+4\nz: .5e+4_\n",
    "auth_enabled: false\nroute_check_interval: 1_0.5e400\nsession_epoch: .5e-400\n",
    "disabled_routes: {r: {a: .5_0e+4, b: 1_0.5e+4, c: ._5, d: 1_0e400, e: -.5e-400, f: 1., g: 1_0., h: .5e+400}}\n",
    "disabled_routes: {r: {a: -0x1F, b: +0b11, c: -0o17, d: +0o17, e: -0x" + "f" * 40 + ", f: -0b1, g: +0x0}}\nsession_epoch: -0x10\n",
    "auth_enabled: false\nsession_epoch: +0x10\nroute_check_interval: -0b11\n",
    "auth_enabled: false\nx: 0x_\n", "auth_enabled: false\nx: -0x\ny: -0o\n",
    "auth_enabled: false\nsession_epoch: '" + "1" * 4301 + "'\n",
    "auth_enabled: false\nroute_check_interval: '" + "1" * 4301 + "'\nlog_line_steps: '" + "2" * 4301 + ", 5'\n",
    "auth_enabled: false\nagent_api_rate_limit: '" + "1" * 4301 + "'\nbackup_keep_count: '" + "1" * 4301 + "'\n",
    "auth_enabled: false\ncert_resolver: 0x" + "f" * 3601 + "\n", "auth_enabled: false\ncert_resolver: -0b1" + "0" * 20000 + "\n",
    "auth_enabled: false\ndomains: [a.com, 0o" + "7" * 9000 + "]\n",
    "disabled_routes: {r: {n: 1" + "0" * 400 + ", m: -" + "9" * 500 + "}}\n",
    "auth_enabled: false\nx: _\ny: __1\nz: 1__\n",
]
INPUTS += [(f"edge-{i}", text, KEY) for i, text in enumerate(EDGE)]

CHANGES = [
    {},
    {"session_epoch": 4, "must_change_password": True},
    {"api_keys": [{"id": "kabcdef0123456789", "name": "new", "hash": "sha256:" + "a" * 64, "preview": "tm_ab", "created_at": "2026-12-19"}]},
    {"otp_secret": "JBSWY3DPEHPK3PXP", "otp_enabled": True},
    {"otp_secret": "", "otp_enabled": False},
    {"default_language": "DE", "default_theme": "system", "ui_prefs": {"showLangPicker": 0, "logLines": 200}},
    {"oidc_enabled": True, "oidc_client_secret": "oidc-secret", "oidc_provider_url": "https://idp"},
    {"notification_channels": [{"id": "c1", "name": "n", "kind": "gotify", "enabled": False, "url": "u", "token": "t", "token2": "",
                                "username": "u", "password": "p", "categories": ["security"], "min_severity": "error",
                                "digest": "hourly", "quiet_hours": "22:00-07:00", "break_through": True}]},
    {"auth_external_ack": True, "auth_enabled": False},
    {"log_line_steps": [5, 1, 3, 2], "route_check_interval": "60", "notifications_read_until": 9},
    {"visible_tabs": {"docker": True}, "provider_tabs_seen": ["certs", "x"], "geoip_db_path": " /g "},
]


MERGES = [
    {"before": {"disabled_routes": {"a": {"x": 1}, "b": {"y": 2}}},
     "after": {"disabled_routes": {"a": {"x": 1}, "c": {"z": 3}}}},
    {"before": {"managed_middlewares": {}}, "after": {"managed_middlewares": {"m1": {"k": "v"}}}},
    {"before": {"disabled_routes": {"app": {"protocol": "http"}}}, "after": {"disabled_routes": {"app": {"protocol": "tcp"}}}},
]


def normalize(text, key):
    f = Fernet(key.encode())

    def sub(m):
        try:
            return "ENC(" + f.decrypt(m.group(0).encode()).decode() + ")"
        except Exception:
            return "UNREADABLE"
    return TOKEN.sub(sub, text)


def plain_json(v):
    return json.dumps(v, default=str, ensure_ascii=False, separators=(",", ":"))


cases = []
for name, text, key in INPUTS:
    os.environ["OTP_ENCRYPTION_KEY"] = key
    SETTINGS.write_text(text)
    st._unreadable_logged = False
    config._parsed_cache.clear() if hasattr(config, "_parsed_cache") else None
    USED_DEFAULTS.clear()
    loaded = st.load_settings(fresh=True)
    loaded = {k: v for k, v in loaded.items() if k != "agents"}
    entry = {"name": name, "input": text, "key": key, "load": plain_json(loaded),
             "defaults": bool(USED_DEFAULTS), "unreadable": bool(st.settings_unreadable()), "writes": []}
    for i, changes in enumerate(CHANGES):
        for mode in ("update", "bump"):
            if mode == "bump" and i > 2:
                continue
            SETTINGS.write_text(text)
            try:
                if mode == "update":
                    st.update_settings(**changes)
                else:
                    st.bump_session_epoch(**changes)
                out = normalize(SETTINGS.read_text(), key)
            except Exception as e:
                out = "ERROR " + type(e).__name__
            entry["writes"].append({"changes": i, "mode": mode, "out": out})
    for i, m in enumerate(MERGES):
        SETTINGS.write_text(text)
        try:
            st.merge_settings_dicts(m["before"], **m["after"])
            out = normalize(SETTINGS.read_text(), key)
        except Exception as e:
            out = "ERROR " + type(e).__name__
        entry["writes"].append({"changes": i, "mode": "merge", "out": out})
    cases.append(entry)

compiled = sorted(p.parent.parent.name for p in LOC.glob("*/LC_MESSAGES/messages.mo"))
text = json.dumps({"compiled": compiled, "changes": CHANGES, "merges": MERGES, "cases": cases}, ensure_ascii=False, indent=0) + "\n"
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
    print(len(cases), "inputs")
