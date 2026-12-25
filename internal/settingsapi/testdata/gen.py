import gzip
import io
import json
import os
import shutil
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-settingsapi-"
os.environ["TM_VIEWS_SECRET_KEY"] = "settingsapi-corpus-secret-key-0123456789ab"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import (  # noqa: E402
    BASE,
    HASH,
    J,
    NOW,
    OTP_KEY,
    ROOT,
    SETTINGS,
    TMP,
    jb,
    run,
)

SETTINGS.clear()
SETTINGS.update({
    "normal": {"yaml": BASE, "env": {}},
    "log-saved": {"yaml": BASE + "access_log_path: /etc/passwd\nacme_json_path: /nope/acme.json\n", "env": {}},
    "prefs": {"yaml": BASE + "ui_prefs:\n  dashboard_view: list\n  compact: true\nlog_line_steps: [50, 150, 400, 2000]\n"
                       "route_check_enabled: false\nroute_check_interval: 900\nbackup_keep_count: 7\n"
                       "visible_tabs:\n  docker: false\n  certs: true\ndefault_theme: light\ndefault_language: de\n", "env": {}},
    "odd": {"yaml": BASE + "ui_prefs: [1]\nlog_line_steps: '1,2'\nroute_check_enabled: 'no'\nroute_check_interval: 61\n"
                     "visible_tabs: {extra: 1}\n", "env": {}},
    "authoff": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false"), "env": {}},
    "env-steps": {"yaml": BASE, "env": {"LOG_LINE_STEPS": "10,20,30,40"}},
    "secrets": {"yaml": BASE + "traefik_api_url: http://traefik:8080\ntraefik_api_user: admin\ntraefik_api_password: tp\n"
                        "oidc_enabled: true\noidc_client_secret: os\nwebhook_password: wp\notp_secret: JBSWY3DPEHPK3PXP\n"
                        "crowdsec_lapi_url: ' http://cs:8080 '\ncrowdsec_api_key: ck\ncrowdsec_machine_id: m\n"
                        "crowdsec_machine_password: mp\ngit_backup_repo: https://git.example/r.git\ngit_backup_token: gt\n"
                        "auth_external_ack: 1\nadmin_password_fp: fp\n"
                        "notification_channels:\n"
                        "- {id: c1, kind: discord, url: 'https://discord.com/api/webhooks/1/abc', token: t}\n"
                        "- {id: c2, kind: slack, url: 'nohost', password: p}\n"
                        "- {id: c3, kind: ntfy, url: 'https://[::1/x'}\n"
                        "- {id: c4, kind: gotify, url: 'https://g.example/message', token2: t2}\n"
                        "- {id: c5, kind: generic, url: ''}\n"
                        "- {id: c6, kind: generic, url: 'HTTPS://U:P@Hook.Example:8443/p?q#f'}\n"
                        "- {id: c7, kind: email, url: x}\n- notachannel\n", "env": {}},
    "cs-env": {"yaml": BASE, "env": {"CROWDSEC_LAPI_URL": " http://cs:8080 ", "CROWDSEC_MACHINE_ID": "m",
                                     "CROWDSEC_MACHINE_PASSWORD": "mp", "ADMIN_PASSWORD": "x", "AUTH_ENABLED": " No "}},
    "cs-cert": {"yaml": BASE + "crowdsec_lapi_url: https://cs:8080\n", "env": {"CROWDSEC_CLIENT_CERT": "/c.pem",
                                                                              "CROWDSEC_CLIENT_KEY": "/k.pem"}},
    "cs-half": {"yaml": BASE + "crowdsec_lapi_url: https://cs:8080\ncrowdsec_machine_id: m\n",
                "env": {"CROWDSEC_CLIENT_CERT": "/c.pem", "AUTH_ENABLED": "true"}},
    "admin-env-only": {"yaml": BASE.replace(f"password_hash: '{HASH}'\n", ""), "env": {"ADMIN_PASSWORD": "Env-Pass-1"}},
    "no-password": {"yaml": BASE.replace(f"password_hash: '{HASH}'\n", ""), "env": {}},
    "odd-values": {"yaml": BASE + "crowdsec_api_key: 5\ngit_backup_token: 0\nauth_external_ack: 'no'\nbig: 100000000000000000000\n"
                           "ratio: 0.5\nwhen: 2025-01-02\nnested: {a: [1, {b: null}]}\n", "env": {}},
    "cred-urls": {"yaml": BASE + "traefik_api_url: http://u:TSECRET@traefik:8080\ntraefik_api_user: admin\n"
                          "traefik_api_password: tp\nwebhook_url: https://discord.com/api/webhooks/1/HOOKSECRET\n"
                          "webhook_type: discord\nwebhook_password: wp\n"
                          "crowdsec_lapi_url: http://u:CSSECRET@cs:8080\ncrowdsec_api_key: ck\n"
                          "crowdsec_machine_password: mp\ngit_backup_repo: https://u:REPOSECRET@git.test/r.git\n"
                          "git_backup_token: gt\noidc_provider_url: https://u:OIDCSECRET@id.test/realm\n"
                          "notification_channels:\n"
                          "- {id: c1, kind: discord, url: 'https://discord.com/api/webhooks/1/abc', token: t}\n"
                          "- {id: g1, kind: gotify, url: 'https://u:GPASS@push.test/g?k=QSECRET#frag', token: gt1}\n"
                          "- {id: u1, kind: unifiedpush, url: 'https://ntfy.test/upSECRET?up=1'}\n"
                          "- {id: t1, kind: telegram, url: '', token: TGTOKEN, token2: '1'}\n"
                          "- {id: b1, kind: discord, url: 'https://discord.com/api/webhooks/4/BARESECRET', token: ''}\n"
                          "- {id: h1, kind: Gotify, url: 'http:x?q'}\n", "env": {}},
    "ssh-urls": {"yaml": BASE + "git_backup_repo: ssh://git@git.test/r.git\ngit_backup_token: gt\n"
                         "traefik_api_url: 'http://user@traefik:8080'\ncrowdsec_lapi_url: 'ssh://u:p@cs:22'\n"
                         "oidc_provider_url: 'https://[::1/x'\nwebhook_url: 'nohost'\n", "env": {}},
    "odd-urls": {"yaml": BASE + "git_backup_repo: 5\ncrowdsec_lapi_url: null\nwebhook_url: 7\noidc_provider_url: true\n"
                         "traefik_api_url: http://traefik:8080\n", "env": {}},
    "cs-envkey": {"yaml": BASE + "crowdsec_lapi_url: http://cs:8080\ncrowdsec_api_key: ck\ncrowdsec_machine_password: mp\n",
                  "env": {"CROWDSEC_API_KEY": "ENVKEY", "CROWDSEC_MACHINE_PASSWORD": " ", "CROWDSEC_LAPI_URL": "http://cs-env:8080"}},
    "cs-envmp": {"yaml": BASE + "crowdsec_lapi_url: ''\n", "env": {"CROWDSEC_MACHINE_PASSWORD": "ENVMP",
                                                                   "CROWDSEC_LAPI_URL": " http://CS-ENV:8080/ "}},
})
CALLERS_USED = ["anon", "key", "badkey", "session", "session-nocsrf", "german", "proxied"]

S = "/api/settings"
BODIES = {
    "empty": ("", J), "null": ("null", J), "list": ("[1]", J), "empty-list": ("[]", J), "zero": ("0", J),
    "string": ('"x"', J), "true": ("true", J), "text": ("x=1", "text/plain"), "broken": ("{", J), "obj": ("{}", J),
    "vendor": ("{}", "application/x.tm+json"),
}


def odd_bodies(prefix, path):
    return [(f"{prefix}-{n}", "POST", path, b, ct) for n, (b, ct) in BODIES.items()]


REQ = []
for v in ("dark", " LIGHT ", "System", "blue", "", "lİght", 5, None, ["dark"], {"a": 1}):
    REQ.append((f"theme-{v!r}", "POST", S + "/theme", jb({"default_theme": v}), J))
REQ += odd_bodies("theme", S + "/theme")
for v in ("de", " DE ", "pt_br", "pt-BR", "en", "en-US", "xx", "", 5, None, ["de"]):
    REQ.append((f"lang-{v!r}", "POST", S + "/language", jb({"default_language": v}), J))
REQ += odd_bodies("lang", S + "/language")
REQ.append(("settings-get", "GET", S, None, None))
REQ.append(("settings-get-de", "GET", "/de" + S, None, None))
REQ.append(("settings-head", "HEAD", S, None, None))
REQ.append(("ui-get", "GET", S + "/ui", None, None))
REQ.append(("ui-get-de", "GET", "/de" + S + "/ui", None, None))
for name, body in (
    ("ui-wrapped", {"ui_prefs": {"dashboard_view": "grid", "compact": 0, "unknown": 1}}),
    ("ui-flat", {"dashboard_view": "LIST", "layout": "modern", "log_lines": "500"}),
    ("ui-not-object", {"ui_prefs": [1]}),
    ("ui-string", {"ui_prefs": "x"}),
    ("ui-null", {"ui_prefs": None}),
    ("ui-empty", {"ui_prefs": {}}),
    ("ui-lines", {"log_lines": 70000, "logs_lines": True, "routes_lines": " 200 "}),
):
    REQ.append((name, "POST", S + "/ui", jb(body), J))
REQ += odd_bodies("ui", S + "/ui")
for name, steps in (
    ("ok-list", [1000, 100, 500, 200]), ("ok-text", " 5, 10 ,20,40"), ("dup", [1, 1, 2, 3]), ("range", [0, 1, 2, 3]),
    ("big", [1, 2, 3, 50001]), ("count", [1, 2, 3]), ("bool", [True, 2, 3, 4]), ("float", [1.0, 2, 3, 4]),
    ("strs", ["1", "2", "3", "4"]), ("arabic", ["١", "2", "3", "4"]), ("none", None), ("dict", {"a": 1}),
    ("seven-digits", ["1000000", "2", "3", "4"]),
):
    REQ.append((f"lines-{name}", "POST", S + "/log-lines", jb({"steps": steps}), J))
REQ += odd_bodies("lines", S + "/log-lines")
for name, body in (
    ("on-60", {"enabled": True, "interval": 60}), ("off", {"enabled": 0}), ("int-text", {"interval": "900"}),
    ("float", {"interval": 1800.7}), ("bad", {"interval": "fast"}), ("odd", {"interval": 61}),
    ("bool", {"interval": True}), ("none", {"interval": None}), ("list", {"interval": [60]}),
    ("arabic", {"interval": "٦٠"}), ("underscore", {"interval": "1_800"}), ("spaces", {"interval": " 300 "}),
    ("big", {"interval": 10 ** 30}), ("inf", {"interval": 1e400}), ("enabled-text", {"enabled": "no"}),
):
    REQ.append((f"health-{name}", "POST", S + "/route-health", jb(body) if name != "inf" else '{"interval": 1e400}', J))
REQ += odd_bodies("health", S + "/route-health")
for name, body in (
    ("five", {"backup_keep_count": 5}), ("neg", {"backup_keep_count": -3}), ("text", {"backup_keep_count": "12"}),
    ("bad", {"backup_keep_count": "x"}), ("none", {"backup_keep_count": None}), ("missing", {}),
    ("float", {"backup_keep_count": 2.9}), ("big", {"backup_keep_count": 10 ** 25}),
):
    REQ.append((f"keep-{name}", "POST", S + "/backup-retention", jb(body), J))
REQ.append(("keep-inf", "POST", S + "/backup-retention", '{"backup_keep_count": 1e400}', J))
REQ += odd_bodies("keep", S + "/backup-retention")
for name, body in (
    ("some", {"docker": False, "certs": 1, "logs": "", "nope": True}), ("all-off", {t: False for t in ("dashboard", "routemap", "static")}),
    ("empty", {}),
):
    REQ.append((f"tabs-{name}", "POST", S + "/tabs", jb(body), J))
REQ += odd_bodies("tabs", S + "/tabs")
FULL = {"domains": "a.test, B.test b.test", "cert_resolver": " le ", "traefik_api_url": " http://traefik:8080 ",
        "acme_json_path": "", "access_log_path": "", "static_config_path": "", "webhook_url": "https://hook.test/x",
        "webhook_type": "slack", "webhook_username": " u ", "webhook_password": "", "crowdsec_lapi_url": "http://cs:8080",
        "crowdsec_api_key": "", "crowdsec_alert_limit": "250", "crowdsec_machine_id": " m ",
        "crowdsec_machine_password": "", "crowdsec_client_cert": "", "crowdsec_client_key": "", "crowdsec_ca_cert": "",
        "traefik_api_user": "", "traefik_api_password": "", "git_backup_enabled": 1, "git_backup_repo": " https://git.test/r.git ",
        "git_backup_branch": "", "git_backup_username": " g ", "git_backup_token": "", "git_backup_commit_message": "",
        "git_backup_auto_push": 0, "backup_keep_count": "7", "default_theme": " LIGHT "}
POSTS = [
    ("post-min", {"domains": "a.test"}), ("post-full", FULL), ("post-no-domain", {}), ("post-blank-domain", {"domains": " , "}),
    ("post-domain-list", {"domains": ["A.test", "b.test a.test", None, 5]}), ("post-domain-int", {"domains": 5}),
    ("post-api-ftp", {"domains": "a.test", "traefik_api_url": "ftp://x"}),
    ("post-api-none", {"domains": "a.test", "traefik_api_url": None}),
    ("post-static-proc", {"domains": "a.test", "static_config_path": "/proc/self/environ"}),
    ("post-static-dev", {"domains": "a.test", "static_config_path": " /dev/null "}),
    ("post-log-proc", {"domains": "a.test", "access_log_path": "/proc/0/fd/1"}),
    ("post-log-etc", {"domains": "a.test", "access_log_path": "/etc/passwd"}),
    ("post-log-etc-ok", {"domains": "a.test", "access_log_path": " /etc/nope/logs/a.json "}),
    ("post-log-acme", {"domains": "a.test", "access_log_path": "/nope/acme.json", "acme_json_path": "/nope/acme.json"}),
    ("post-acme-sys", {"domains": "a.test", "acme_json_path": "/nope/a.json, /sys/x.json"}),
    ("post-acme-ok", {"domains": "a.test", "acme_json_path": "/nope/a.json,/nope/dir.JSON"}),
    ("post-static-missing", {"domains": "a.test", "static_config_path": "/nope/missing.yml"}),
    ("post-static-ext", {"domains": "a.test", "static_config_path": "/nope/missing.txt"}),
    ("post-two-problems", {"domains": "a.test", "static_config_path": "/proc/x.yml", "acme_json_path": "/sys/a.json"}),
    ("post-nul-acme", {"domains": "a.test", "acme_json_path": "/x\u0000.json"}),
    ("post-nul-log", {"domains": "a.test", "access_log_path": "/x\u0000.log"}),
    ("post-nul-static", {"domains": "a.test", "static_config_path": "/x\u0000.yml"}),
]
for name, v in (("x", "x"), ("neg", "-1"), ("big", "100001"), ("spaces", " 50 "), ("arabic", "\u0665"), ("under", "1_000"),
                ("int", 7), ("float", "5.0"), ("zero", "0"), ("max", "100000"), ("bool", True)):
    POSTS.append((f"post-alert-{name}", {"domains": "a.test", "crowdsec_alert_limit": v}))
for name, v in (("ftp", "ftp://x"), ("upper", " HTTPS://git.test/r "), ("empty", ""), ("ssh", "ssh://git@h/r"),
                ("none", None), ("int", 5)):
    POSTS.append((f"post-git-{name}", {"domains": "a.test", "git_backup_repo": v}))
POSTS += [
    ("post-git-fields", {"domains": "a.test", "git_backup_enabled": "0", "git_backup_branch": " dev ",
                         "git_backup_commit_message": "  ", "git_backup_auto_push": [], "git_backup_username": None}),
    ("post-theme", {"domains": "a.test", "default_theme": "Blue"}),
]
for name, v in (("five", 5), ("neg", -3), ("text", " 12 "), ("float", 2.9), ("bool", True), ("empty", ""), ("spaces", "  "),
                ("bad", "x"), ("none", None), ("list", [1])):
    POSTS.append((f"post-keep-{name}", {"domains": "a.test", "backup_keep_count": v}))
POSTS += [
    ("post-channels", {"domains": "a.test", "notification_channels": [
        {"id": "c1", "kind": "discord", "url": "https://discord.com/***", "token": "***"},
        {"id": "c2", "kind": "slack", "url": "https://hooks.slack.test/new", "password": ""},
        {"id": "new", "kind": "ntfy", "url": "https://ntfy.test/t", "token": "fresh"},
        {"id": "c4", "kind": "gotify", "url": "x***y", "token2": "***"}, "notachannel", 5]}),
    ("post-channels-not-list", {"domains": "a.test", "notification_channels": {"a": 1}}),
    ("post-channels-empty", {"domains": "a.test", "notification_channels": []}),
    ("post-secrets-kept", {"domains": "a.test", "traefik_api_url": "http://traefik:8080", "traefik_api_user": "admin"}),
    ("post-api-moved", {"domains": "a.test", "traefik_api_url": "http://other:8080", "traefik_api_user": "admin"}),
    ("post-api-moved-pw", {"domains": "a.test", "traefik_api_url": "http://other:8080", "traefik_api_user": "admin",
                           "traefik_api_password": "new"}),
    ("post-api-moved-nouser", {"domains": "a.test", "traefik_api_url": "http://other:8080"}),
    ("post-api-same-origin", {"domains": "a.test", "traefik_api_url": "http://TRAEFIK:8080/", "traefik_api_user": "admin"}),
    ("post-api-default-port", {"domains": "a.test", "traefik_api_url": "http://traefik:80", "traefik_api_user": "admin"}),
    ("post-api-scheme", {"domains": "a.test", "traefik_api_url": "https://traefik:8080", "traefik_api_user": "admin"}),
    ("post-api-path", {"domains": "a.test", "traefik_api_url": "http://traefik:8080/api", "traefik_api_user": "admin"}),
    ("post-api-badport", {"domains": "a.test", "traefik_api_url": "http://traefik:99999", "traefik_api_user": "admin"}),
    ("post-api-ipv6", {"domains": "a.test", "traefik_api_url": "http://[::1", "traefik_api_user": "admin"}),
    ("post-odd-types", {"domains": "a.test", "cert_resolver": None, "webhook_type": 5, "webhook_url": [1],
                        "crowdsec_lapi_url": {"a": 1}, "traefik_api_user": False, "webhook_password": 0}),
]
CHG = {"domains": "a.test", "traefik_api_url": "http://***@traefik:8080", "webhook_url": "https://discord.com/***",
       "webhook_type": "discord", "crowdsec_lapi_url": "http://***@cs:8080", "git_backup_repo": "https://***@git.test/r.git"}
for name, over in (
    ("round-trip", {}), ("git-edited", {"git_backup_repo": "https://***@git.test/other.git"}),
    ("lapi-edited", {"crowdsec_lapi_url": "http://***@cs:9090"}), ("hook-edited", {"webhook_url": "https://discord.com/***x"}),
    ("api-edited", {"traefik_api_url": "http://***@evil.test:8080"}), ("hook-type", {"webhook_type": "Generic"}),
    ("hook-new", {"webhook_url": "https://discord.com/api/webhooks/9/NEW"}),
    ("hook-same", {"webhook_url": "https://DISCORD.com/api/webhooks/1/HOOKSECRET/"}),
    ("hook-new-pw", {"webhook_url": "https://hook.test/n", "webhook_password": "np"}),
    ("lapi-moved", {"crowdsec_lapi_url": "http://evil.test:8080"}),
    ("lapi-moved-key", {"crowdsec_lapi_url": "http://evil.test:8080", "crowdsec_api_key": "NK"}),
    ("lapi-moved-both", {"crowdsec_lapi_url": "http://evil.test:8080", "crowdsec_api_key": "NK",
                         "crowdsec_machine_password": "NM"}),
    ("lapi-blank", {"crowdsec_lapi_url": ""}), ("lapi-env", {"crowdsec_lapi_url": "http://cs-env:8080/"}),
    ("lapi-ctrl", {"crowdsec_lapi_url": "http://cs:8080/\x01"}),
    ("git-moved", {"git_backup_repo": "https://evil.test/r.git"}),
    ("git-case", {"git_backup_repo": "https://U:REPOSECRET@GIT.test/r.git/"}),
    ("git-ssh-same", {"git_backup_repo": "ssh://git@git.test/r.git"}), ("git-absent", {"git_backup_repo": None}),
    ("api-moved", {"traefik_api_url": "http://evil.test:8080", "traefik_api_user": ""}),
):
    body = dict(CHG, **over)
    if over.get("git_backup_repo", "") is None:
        del body["git_backup_repo"]
    POSTS.append((f"post-dest-{name}", body))
CH = [{"id": "c1", "kind": "discord", "url": "https://discord.com/***", "token": "***"},
      {"id": "g1", "kind": "gotify", "url": "https://***@push.test/g?***#***", "token": "***"},
      {"id": "u1", "kind": "unifiedpush", "url": "https://ntfy.test/***"},
      {"id": "t1", "kind": "telegram", "url": "", "token": "***", "token2": "***"},
      {"id": "b1", "kind": "discord", "url": "https://discord.com/***", "token": ""}]


def chans(i, **over):
    out = [dict(c) for c in CH]
    out[i].update(over)
    return out


for name, ch in (
    ("same", CH), ("url-moved", chans(0, url="https://discord.com/api/webhooks/9/ATTACKER")),
    ("kind-moved", chans(0, kind="generic", url="https://collect.test/")), ("kind-only", chans(0, kind="slack")),
    ("new-secret", chans(0, url="https://discord.com/api/webhooks/9/NEW", token="NEW")),
    ("gotify-edited", chans(1, url="https://***@push.test/other")), ("gotify-kind", chans(1, kind="ntfy")),
    ("tg-url", chans(3, url="https://anything.test/")), ("tg-kind", chans(3, kind="generic", url="https://c.test/")),
    ("bare-kind", chans(4, kind="gotify")), ("unknown-masked", CH + [{"id": "zz", "kind": "discord", "url": "https://discord.com/***"}]),
    ("case-kind", chans(0, kind=" DISCORD ")), ("trailing", chans(1, url="https://u:GPASS@PUSH.test/g/?k=QSECRET#frag")),
):
    POSTS.append((f"post-chan-{name}", {"domains": "a.test", "notification_channels": ch}))
for name, over in (
    ("same", {"crowdsec_lapi_url": "http://cs:8080"}), ("moved", {"crowdsec_lapi_url": "http://evil.test:8080"}),
    ("moved-key", {"crowdsec_lapi_url": "http://evil.test:8080", "crowdsec_api_key": "NK"}),
    ("moved-both", {"crowdsec_lapi_url": "http://evil.test:8080", "crowdsec_api_key": "NK", "crowdsec_machine_password": "NM"}),
    ("env", {"crowdsec_lapi_url": "http://cs-env:8080/"}), ("env-upper", {"crowdsec_lapi_url": "HTTP://cs-env:8080"}),
    ("blank", {"crowdsec_lapi_url": ""}), ("absent", {}),
):
    POSTS.append((f"post-cs-{name}", dict({"domains": "a.test"}, **over)))
for name, body in POSTS:
    REQ.append((name, "POST", S, jb(body), J))
REQ += odd_bodies("post", S)

SETTINGS["insecure"] = {"yaml": BASE + "traefik_api_url: http://traefik:8080\n", "env": {"TRAEFIK_INSECURE_SKIP_VERIFY": "TRUE"}}
SETTINGS["insecure-off"] = {"yaml": BASE + "traefik_api_url: http://traefik:8080\n", "env": {"TRAEFIK_INSECURE_SKIP_VERIFY": " true"}}
SETTINGS["hook"] = {"yaml": BASE + "webhook_url: https://hook.test/saved\nwebhook_type: Slack\nwebhook_username: ' su '\n"
                            "webhook_password: spw\ntraefik_api_url: http://traefik:8080\ntraefik_api_user: 5\n"
                            "traefik_api_password: tp\n", "env": {}}
SKIP_OUTBOUND = {"insecure", "insecure-off", "hook"}

cases = []
for setting in SETTINGS:
    if setting in SKIP_OUTBOUND:
        continue
    for caller in CALLERS_USED:
        for req in REQ:
            if caller not in ("session", "key") and setting != "normal":
                continue
            c = run(setting, caller, req)
            cases.append(c)

import socket  # noqa: E402
import time  # noqa: E402

import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

from harness import NOW as CLOCK, OUTBOUND  # noqa: E402

DNS = {"hook.test": ["203.0.113.30"], "traefik": ["203.0.113.31"], "traefik.test": ["203.0.113.32"],
       "meta.test": ["169.254.169.254"], "discord.com": ["203.0.113.33"]}
SENT_HEADERS = ("Content-Type", "Authorization", "X-Title", "X-Priority", "X-Tags")
_real_gai, _real_send, _real_strftime = socket.getaddrinfo, requests.sessions.Session.send, time.strftime


def _fake_gai(host, port, *args, **kwargs):
    if host in DNS:
        ips = DNS[host]
    else:
        try:
            socket.inet_pton(socket.AF_INET6 if ":" in host else socket.AF_INET, host)
            ips = [host]
        except OSError:
            raise socket.gaierror(-2, "Name or service not known")
    return [(socket.AF_INET6 if ":" in ip else socket.AF_INET, socket.SOCK_STREAM, 6, "", (ip, 0)) for ip in ips]


RAISE = {"refused": lambda: requests.exceptions.ConnectionError(ConnectionRefusedError(111, "Connection refused")),
         "timeout": lambda: requests.exceptions.ConnectTimeout("timed out"),
         "dns": lambda: requests.exceptions.ConnectionError(socket.gaierror(-2, "Name or service not known")),
         "reset": lambda: requests.exceptions.ConnectionError(ConnectionResetError(104, "Connection reset by peer"))}


def _fake_send(self, request, **kw):
    body = request.body
    if isinstance(body, bytes):
        body = body.decode()
    verify = kw.get("verify", True)
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": verify is not False, "timeout": kw.get("timeout")})
    spec = OUTBOUND["script"].get(request.url)
    if spec and spec.get("raise"):
        raise RAISE[spec["raise"]]()
    r = requests.Response()
    r.url, r.request = request.url, request
    if spec is None:
        r.status_code, r.reason, r._content, r.headers = 404, "Not Found", b"", CaseInsensitiveDict()
    else:
        r.status_code, r.reason = spec["status"], spec.get("reason", "OK")
        r.headers = CaseInsensitiveDict(spec.get("headers", {}))
        r._content = spec.get("body", "").encode()
    r.encoding = requests.utils.get_encoding_from_headers(r.headers)
    return r


socket.getaddrinfo = _fake_gai
requests.sessions.Session.send = _fake_send
time.strftime = lambda fmt, t=None: _real_strftime(fmt, time.gmtime(CLOCK) if t is None else t)
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY"):
    os.environ.pop(k, None)

W, T = S + "/webhook-test", S + "/test-connection"
CTJ = {"Content-Type": "application/json"}


def ver(body, status=200, headers=None):
    return {"status": status, "headers": CTJ if headers is None else headers, "body": body}


HOOK_OK = {"https://hook.test/x": {"status": 204, "reason": "No Content"}}
OUT_REQ = []
for name, body, script in (
    ("discord", {"url": "https://hook.test/x", "webhook_type": "discord"}, HOOK_OK),
    ("slack", {"url": "https://hook.test/x", "webhook_type": "slack"}, HOOK_OK),
    ("ntfy", {"url": "https://hook.test/x", "webhook_type": "ntfy"}, HOOK_OK),
    ("generic", {"url": "https://hook.test/x", "webhook_type": "generic"}, HOOK_OK),
    ("teams", {"url": "https://hook.test/x", "webhook_type": "teams"}, HOOK_OK),
    ("upper-type", {"url": "https://hook.test/x", "webhook_type": "Discord"}, HOOK_OK),
    ("default-type", {"url": "https://hook.test/x"}, HOOK_OK),
    ("root", {"url": "https://hook.test", "webhook_type": "slack"}, {}),
    ("auth", {"url": "https://hook.test/x", "username": " u ", "password": " p "}, HOOK_OK),
    ("pass-only", {"url": "https://hook.test/x", "password": "p"}, HOOK_OK),
    ("latin-user", {"url": "https://hook.test/x", "username": "u\u0101", "password": "p"}, HOOK_OK),
    ("latin-pass", {"url": "https://hook.test/x", "username": "\u00fc", "password": "\U0001f600"}, HOOK_OK),
    ("e500", {"url": "https://hook.test/x"}, {"https://hook.test/x": {"status": 500, "reason": "Internal Server Error"}}),
    ("redirect", {"url": "https://hook.test/x"}, {"https://hook.test/x": {"status": 302, "headers": {"Location": "http://meta.test/"}}}),
    ("refused", {"url": "https://hook.test/x"}, {"https://hook.test/x": {"raise": "refused"}}),
    ("timeout", {"url": "https://hook.test/x"}, {"https://hook.test/x": {"raise": "timeout"}}),
    ("dns", {"url": "https://hook.test/x"}, {"https://hook.test/x": {"raise": "dns"}}),
    ("reset", {"url": "https://hook.test/x", "webhook_type": "ntfy"}, {"https://hook.test/x": {"raise": "reset"}}),
    ("ftp", {"url": "ftp://hook.test/x"}, {}), ("empty", {}, {}), ("none", {"url": None}, {}), ("int", {"url": 5}, {}),
    ("meta", {"url": "http://meta.test/x"}, {}), ("meta-ip", {"url": "http://169.254.169.254/x"}, {}),
    ("nodns", {"url": "https://nohost.test/x"}, {}), ("port", {"url": "http://hook.test:8080/p?q=1"}, {}),
    ("masked", {"url": "https://hook.test/***", "webhook_type": "slack"}, {}),
    ("masked-type", {"url": "https://hook.test/***", "webhook_type": "generic"}, {}),
    ("masked-pw", {"url": "https://hook.test/***", "webhook_type": "SLACK", "password": "typed"}, {}),
    ("masked-user", {"url": "https://hook.test/***", "webhook_type": "slack", "username": "typed"}, {}),
    ("masked-edited", {"url": "https://hook.test/***x"}, {}), ("masked-bare", {"url": "***"}, {}),
):
    OUT_REQ.append((f"w-{name}", "POST", W, jb(body), J, script))
OUT_REQ += [("w-list", "POST", W, "[1]", J, {}), ("w-text", "POST", W, "x", "text/plain", {}),
            ("w-broken", "POST", W, "{", J, {}), ("w-zero", "POST", W, "0", J, {})]
TV = "http://traefik:8080/api/version"
for name, body, script in (
    ("ok", {"url": "http://traefik:8080"}, {TV: ver('{"Version": "3.8.3", "Codename": "x"}')}),
    ("ok-typed", {"url": "http://traefik:8080", "user": " x ", "password": " y "}, {TV: ver('{"Version": "3.8.3"}')}),
    ("ok-user-only", {"url": "http://traefik:8080", "user": "x"}, {TV: ver('{"Version": "3.8.3"}')}),
    ("ok-slash", {"url": "http://TRAEFIK:8080/"}, {"http://TRAEFIK:8080//api/version": ver("{}")}),
    ("other", {"url": "http://traefik.test:8080"}, {"http://traefik.test:8080/api/version": ver("{}", 401, {})}),
    ("e401", {"url": "http://traefik:8080"}, {TV: ver("", 401, {})}),
    ("e403", {"url": "http://traefik:8080"}, {TV: ver("", 403, {})}),
    ("e500", {"url": "http://traefik:8080"}, {TV: ver("", 500, {})}),
    ("e204", {"url": "http://traefik:8080"}, {TV: ver("", 204, {})}),
    ("e302", {"url": "http://traefik:8080"}, {TV: {"status": 302, "headers": {"Location": "http://meta.test/"}}}),
    ("list", {"url": "http://traefik:8080"}, {TV: ver("[1]")}), ("str", {"url": "http://traefik:8080"}, {TV: ver('"x"')}),
    ("int", {"url": "http://traefik:8080"}, {TV: ver("5")}), ("float", {"url": "http://traefik:8080"}, {TV: ver("5.5e1")}),
    ("null", {"url": "http://traefik:8080"}, {TV: ver("null")}), ("bool", {"url": "http://traefik:8080"}, {TV: ver("true")}),
    ("empty-body", {"url": "http://traefik:8080"}, {TV: ver("")}), ("html", {"url": "http://traefik:8080"}, {TV: ver("<html>", headers={"Content-Type": "text/html"})}),
    ("spaces", {"url": "http://traefik:8080"}, {TV: ver("  \n oops")}),
    ("no-version", {"url": "http://traefik:8080"}, {TV: ver('{"x": 1}')}),
    ("obj-version", {"url": "http://traefik:8080"}, {TV: ver('{"Version": {"a": [1, null]}}')}),
    ("refused", {"url": "http://traefik:8080"}, {TV: {"raise": "refused"}}),
    ("timeout", {"url": "http://traefik:8080"}, {TV: {"raise": "timeout"}}),
    ("dns", {"url": "http://traefik:8080"}, {TV: {"raise": "dns"}}),
    ("reset", {"url": "http://traefik:8080"}, {TV: {"raise": "reset"}}),
    ("latin", {"url": "http://traefik:8080", "user": "\u00fcx", "password": "p\u0101"}, {}),
    ("ftp", {"url": "ftp://traefik"}, {}), ("empty", {}, {}), ("none", {"url": None}, {}),
    ("meta", {"url": "http://meta.test"}, {}), ("nodns", {"url": "http://nohost.test"}, {}),
    ("masked-plain", {"url": "http://***@traefik:8080"}, {}), ("masked-bare", {"url": "***"}, {}),
    ("path", {"url": "http://traefik:8080/sub"}, {"http://traefik:8080/sub/api/version": ver('{"Version": "v"}')}),
):
    OUT_REQ.append((f"t-{name}", "POST", T, jb(body), J, script))
OUT_REQ += [("t-list-body", "POST", T, "[1]", J, {}), ("t-text", "POST", T, "x", "text/plain", {})]
OUT_SETTINGS = ["normal", "secrets", "cred-urls", "hook", "insecure", "insecure-off"]
OUT_REQ.append(("w-upper-host", "POST", W, jb({"url": "https://Hook.test/x"}), J, {}))
OUT_REQ.append(("t-upper-host", "POST", T, jb({"url": "http://Traefik:8080"}), J, {}))
OUTBOUND["sent"] = []
for setting in OUT_SETTINGS:
    for caller in ("session", "key", "anon"):
        for name, method, path, body, ctype, script in OUT_REQ:
            if caller == "anon" and name not in ("w-discord", "t-ok"):
                continue
            OUTBOUND["script"] = script
            c = run(setting, caller, (name, method, path, body, ctype))
            cases.append(c)
OUTBOUND.clear()
socket.getaddrinfo, requests.sessions.Session.send, time.strftime = _real_gai, _real_send, _real_strftime

ENV_KEYS = ("TRAEFIK_API_URL", "CONFIG_PATHS", "BACKUP_DIR", "STATIC_CONFIG_PATH")
meta = {"dns": DNS, "new_password": "", "env": {k: os.environ[k].replace(str(TMP), "<TMP>") for k in ENV_KEYS},
        "now": NOW, "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY, "settings": SETTINGS,
        "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
if problems := harness.mark(cases, HERE, "views", draft=True):
    sys.exit("\n".join(problems[:20]))
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
target = HERE / "views.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(blob)
target.write_bytes(buf.getvalue())
print(len(cases), "cases")
