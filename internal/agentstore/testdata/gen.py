import gzip
import json
import os
import random
import shutil
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
HERE = Path(__file__).resolve().parent
TMP = Path(tempfile.mkdtemp(prefix="tm-agentstore-"))
KEY = "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="
OTHER = "dGhpcy1pcy1ub3QtdGhlLXJpZ2h0LWtleS0wMTIzNDU="
os.environ.update(SETTINGS_PATH=str(TMP / "manager.yml"), CONFIG_PATH=str(TMP / "dynamic.yml"), BACKUP_DIR=str(TMP / "b"),
                  OTP_ENCRYPTION_KEY=KEY)
for k in ("CONFIG_PATHS", "CONFIG_DIR"):
    os.environ.pop(k, None)
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

import types  # noqa: E402

import cryptography.fernet as fernet  # noqa: E402

fernet.os = types.SimpleNamespace(urandom=lambda n: b"\x01" * n)
fernet.time = types.SimpleNamespace(time=lambda: 1766100000)

from core import agents_store as store  # noqa: E402
from core import config, env  # noqa: E402

sys.path.insert(0, str(ROOT / "internal" / "ownfile" / "testdata"))

import ownform  # noqa: E402

GOOD = fernet.Fernet(KEY).encrypt(b"good-secret").decode()
BAD = fernet.Fernet(OTHER).encrypt(b"lost-secret").decode()
MIN = "- id: a1\n  name: edge\n  url: http://a:8090/\n"
VALUES = ["", "null", "true", "false", "0", "5", "1.5", "text", "' padded '", "''", "[a, b]", "{a: 1}", "2025-12-01", "'***'", "caf\u00e9", "0x1F",
          "a, b  c", "['A.com', 5, null, 'a.com']", "{docker: yes, certs: 0, '5': true}", "1e3", ".inf", "'x\ty'", GOOD, BAD, "'gAAAAAshort'"]
FIELDS = ["api_key", "created_at", "traefik_api_url", "traefik_insecure_skip_verify", "cert_resolver", "config_path", "backup_dir", "backup_keep_count",
          "acme_writable", "restart_method", "traefik_container", "install_method", "traefik_api_password", "crowdsec_api_key", "crowdsec_machine_password",
          "git_backup_enabled", "git_backup_branch", "git_backup_token", "git_backup_auto_push", "git_backup_commit_message", "git_host_backup",
          "git_host_branch", "tma_port", "domains", "visible_tabs", "provider_tabs_seen", "unknown_field"]


def texts():
    for d in sorted((ROOT / "contract" / "upgrade" / "fixtures").iterdir()):
        f = d / "config" / "agents.yml"
        if f.exists():
            yield f"fixture-{d.name}", f.read_text()
    for name, t in {
        "empty": "", "blank": "\n", "null": "null\n", "braces": "{}\n", "no-list": "agents:\n", "empty-list": "agents: []\n", "comment": "# none\n",
        "text": "just text\n", "list": "- id: a1\n", "map": "agents:\n  a1: {name: x}\n", "agents-text": "agents: x\n", "agents-zero": "agents: 0\n",
        "zero": "0\n", "empty-map": "agents: {}\n", "broken": "agents:\n  - id: a1\n   name: [\n", "tab": "agents:\n\t- id: a1\n",
        "odd-items": "agents:\n- x\n- 5\n- [a]\n- {id: b, name: n}\n- {id: '', name: n, url: u}\n- {id: c, name: 0, url: u}\n" + MIN,
        "two": "agents:\n" + MIN + MIN.replace("a1", "a2"), "same-id": "agents:\n" + MIN + MIN.replace("edge", "other"),
        "ids": "agents:\n- {id: 5, name: 7, url: 9}\n- {id: true, name: [x], url: {a: 1}}\n- {id: 2025-01-01, name: 1.50, url: ' http://x// '}\n",
        "long-name": "agents:\n- {id: a, name: " + "\u00e9" * 150 + ", url: u}\n", "extra-top": "agents:\n" + MIN + "other: 1\n",
        "json": json.dumps({"agents": [{"id": "a1", "name": "caf\u00e9 \U0001f600", "url": "http://a", "api_key": GOOD}]}, indent=2),
        "json-flat": '{"agents":[{"id":"a1","name":"x","url":"http://a","api_key":"plain"}]}',
    }.items():
        yield name, t
    for f in FIELDS:
        for i, v in enumerate(VALUES):
            if (f, v) == ("provider_tabs_seen", "2025-12-01"):
                continue
            yield f"{f}-{i}", "agents:\n" + MIN + f"  {f}: {v}\n"
    for n in range(400):
        r = random.Random(n)
        out = "agents:\n"
        for a in range(r.randint(1, 4)):
            out += f"- id: a{a}\n  name: n{a}\n  url: http://h{a}\n"
            for f in r.sample(FIELDS, r.randint(0, 9)):
                if f != "provider_tabs_seen":
                    out += f"  {f}: {r.choice(VALUES)}\n"
        yield f"random-{n}", out


def show(agent):
    agent = {k: ownform._join(v) if isinstance(v, str) else v for k, v in agent.items()}
    return {"fields": agent, "sealed": {f: agent[f].stored for f in store.SECRET_FIELDS if isinstance(agent[f], store.StoredSecret)}}


cases = []
for name, text in texts():
    Path(env.AGENTS_PATH).unlink(missing_ok=True)
    for p in TMP.glob("agents.yml.before-json*"):
        p.unlink()
    Path(env.AGENTS_PATH).write_text(text, encoding="utf-8")
    config.forget_parse()
    c = {"name": name, "text": text}
    try:
        with open(env.AGENTS_PATH, "rb") as f:
            c["agents"] = [show(a) for a in store._parse_store(f.read())]
    except config.ConfigUnreadable as e:
        c["refused"] = str(e.detail) or "it is not a map of sections"
    except Exception as e:
        c["refused"] = config._parse_error_line(e)
    if "refused" not in c:
        store.save_agents_file(store.load_agents(fresh=True))
        c["saved"] = Path(env.AGENTS_PATH).read_text(encoding="utf-8")
    cases.append(c)

legacy = {
    "yaml": "domains: [x]\nagents:\n" + MIN + "  api_key: plain-key\n- x\n",
    "none": "domains: [x]\n", "empty": "agents: []\n", "text": "agents: nope\n", "missing": None,
}
migrations = []
for name, text in legacy.items():
    Path(env.AGENTS_PATH).unlink(missing_ok=True)
    Path(env.SETTINGS_PATH).unlink(missing_ok=True)
    if text is not None:
        Path(env.SETTINGS_PATH).write_text(text)
    config.forget_parse()
    got = store.load_agents(fresh=True)
    p = Path(env.AGENTS_PATH)
    migrations.append({"name": name, "manager": text, "agents": [show(a) for a in got], "saved": p.read_text() if p.exists() else None})

blob = json.dumps({"key": KEY, "cases": cases, "migrations": migrations}, ensure_ascii=False, indent=0).encode() + b"\n"
target = HERE / "store.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases to {target.name}")
