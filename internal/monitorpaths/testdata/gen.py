import gzip
import io
import json
import os
import shutil
import sys
import tempfile
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
R = Path(os.path.realpath(tempfile.mkdtemp(prefix="tm-monitorpaths-")))
os.environ.update(SETTINGS_PATH=str(R / "config" / "manager.yml"), CONFIG_PATHS=str(R / "config" / "dynamic.yml"), BACKUP_DIR=str(R / "backups"),
                  STATIC_CONFIG_PATH="", GIT_CONFIG_GLOBAL=str(R / "gitconfig"))
(R / "config").mkdir()
sys.path[:0] = [str(ROOT / "contract" / "tools"), str(HERE.parents[1] / "geoip" / "testdata")]

import host_v1  # noqa: E402

V1 = host_v1.use()

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

import mmdb  # noqa: E402

from core import config, env, monitoring_paths  # noqa: E402
from core import settings as settings_mod  # noqa: E402

logging.disable(logging.CRITICAL)
config._APP_DIR = str(R / "app")
PEM = "-----BEGIN PRIVATE KEY-----\nc2VjcmV0\n-----END PRIVATE KEY-----\n"
STORE = {"le": {"Account": {"Email": "a@example.com", "PrivateKey": "c2VjcmV0"}, "Certificates": None}}
LOG = '10.0.0.1 - - [22/Dec/2026:10:00:00 +0000] "GET / HTTP/1.1" 200 5 "-" "-" 1 "a@file" "http://b" 1ms\n'
JLOG = '{"ClientAddr":"10.0.0.1:1","RequestPath":"/"}\n'
DB = mmdb.build().decode("latin-1")
FILES = {
    "config/manager.yml": "", "config/dynamic.yml": "", "config/.secret_key": "x", "config/.hidden.mmdb": "", "config/geoip/dbip-country-lite.mmdb": DB,
    "config/geoip/notes.txt": "x", "config/geoip/old.mmdb": "", "config/cache/x.mmdb": DB, "config/agents.yml": "", "config/site.mmdb": "", "config/notification_queue.json": "[]", "config/monitor.json": "{}", "config/crowdsec_cache.json": "{}", "config/access.log": LOG, "config/logs/traefik.json": JLOG, "config/logs/deep/x": "x", "config/sub/users": "x",
    "data/key.der": "0\x82\x04\xbe\x02\x01\x00", "data/small.der": "0\x05\x02\x01\x00ab", "data/seq.der": "0\x030\x01\x00", "data/zero.log": "0.5 x\n", "data/zero2.log": "0\x05abcde", "data/users": "a:b\n",
    "backups/a.log": LOG, "backups/b.mmdb": DB, "app/app.py": "", "app/core/x.log": LOG, "app/data.log": LOG,
    "logs/access.log": LOG * 3, "logs/empty": "", "logs/access.json": JLOG * 3, "logs/one.json": JLOG.strip(), "data/traefik": LOG,
    "data/keys.pem": PEM, "data/bundle.txt": "Bag Attributes\n    localKeyID: 01\n" + PEM, "data/indented.txt": "  " + PEM, "data/quoted.log": LOG.replace('"-"', '"-----BEGIN PRIVATE KEY-----"'),
    "data/late.pem": "x\n" * 40000 + PEM, "data/edge.pem": "x" * (64 * 1024 - 28) + "\n" + PEM, "data/lower.pem": PEM.replace("BEGIN", "begin"), "data/crlf.pem": "a\r\n" + PEM.replace("\n", "\r\n"),
    "data/store.json": json.dumps(STORE, indent=2), "data/store-line.json": json.dumps(STORE), "data/store-old.json": json.dumps(STORE["le"]), "data/store-certs.json": '{"Certificates": []}',
    "data/store-null.json": '{"le": {"Account": null}}', "data/store-names.json": '{"le": {"account": {}}, "Account": 5, "Certificates": "x"}', "data/store-nan.json": '{"n": NaN, "m": -Infinity, "s": "NaN \\" NaN", "Account": {}}',
    "data/store-spaces.json": "\n\t \n" + json.dumps(STORE, indent=1), "data/store-cut.json": json.dumps(STORE, indent=2)[:-3], "data/store-more.json": json.dumps(STORE) + "\n" + JLOG,
    "data/store-dup.json": '{"Account": {}, "Account": 1}', "data/store-dup2.json": '{"Account": 1, "Account": {}}', "data/store-list.json": "[" + json.dumps(STORE) + "]",
    "data/store-log.json": '{"a": 1}\n' + json.dumps(STORE), "data/store-pretty-log.json": '{\n"a": {"Certificates": 1}\n}\n', "data/store-trail.json": json.dumps(STORE) + " x", "data/store-ctl.json": '{"Account": {"a": "\t"}}',
    "data/store-long.json": '{"pad": "' + "x" * 70000 + '", "le": {"Account": {}}}', "data/store-vt.json": "\x0b" + json.dumps(STORE), "data/brace.txt": "{", "data/empty-obj.json": "{}",
    "acme/acme.json": "{}", "acme/access.json": "x", "acme/logs/access.json": "x", "acme/sub/cert.json": "x", "acme/my-Log.txt": "x", "acme/site.json": "x", "acme/db.mmdb": DB, "acme/new.mmdb": "",
    "one/acme.json": "x", "one/access.json": "x", "cs/client.pem": "x", "cs/client.key": "x", "cs/ca.crt": "x", "certs/a.bin": "x", "certs/b.bin": "x", "certs/c.bin": "x", "certs/d.bin": "x",
    "acme-logs/site.json": "x", "acme-logs/access.json": "x", "acme-logs/deep/site.json": "x",
    "geo/good.mmdb": DB, "geo/good.dat": DB, "geo/text.mmdb": "hello", "geo/zero.mmdb": "", "geo/zero.dat": "", "geo/UPPER.MMDB": "",
}
LINKS = {"links/log": "../logs/access.log", "links/store.log": "../data/store.json", "links/manager.log": "../config/manager.yml", "links/shadow.log": "/etc/shadow", "links/proc.log": "/proc/self/environ",
         "links/acme": "../acme", "links/none.log": "../nowhere.log", "links/db.mmdb": "../geo/good.mmdb", "links/etc": "/etc", "links/none.mmdb": "/etc/nothing.mmdb"}
CONFIGS = {
    "certs": "tls:\n  certificates:\n    - certFile: <R>/certs/a.bin\n      keyFile: '<R>/certs/b.bin'\n",
    "stores": "tls:\n  stores:\n    default:\n      defaultCertificate: {CERTFILE: <R>/certs/a.bin, keyFile: <R>/links/acme/site.json}\n",
    "options": "tls:\n  options:\n    a:\n      clientAuth:\n        caFiles: [<R>/certs/a.bin, 5, certs/b.bin, null]\nhttp:\n  serversTransports:\n    t:\n      rootCAs: <R>/certs/c.bin\n",
    "mw": "http:\n  middlewares:\n    m:\n      forwardAuth:\n        tls:\n          key: <R>/certs/a.bin\n          ca: \"<R>/certs/b.bin\\n\"\n          cert: |-\n            <R>/certs/c.bin\n",
    "template": "http:\n  middlewares:\n    m:\n      x:\n        key: '{{ env \"K\" }}'\n        cert: '<R>/certs/{{ x }}.bin'\n        ca: <R>/certs/a.bin\n",
    "users": "http:\n  middlewares:\n    a: {basicAuth: {usersFile: <R>/data/users}}\n    b: {digestAuth: {UsersFile: <R>/certs/a.bin}}\n    c: {plugin: {p: {usersfile: '<R>/certs/b.bin'}}}\n",
    "odd": "http: x\ntcp: {services: {s: {key: <R>/certs/a.bin}}}\nother: {deep: [[{key: <R>/certs/b.bin}]]}\n", "broken": "tls: [\n", "list": "- key: <R>/certs/a.bin\n", "empty": "",
}
SETUPS = {
    "plain": {}, "acme-files": {"acme_json_path": "<R>/one/acme.json, <R>/acme/acme.json"}, "acme-folder": {"acme_json_path": " <R>/acme ,<R>/one/acme.json"},
    "acme-folder-log": {"acme_json_path": "<R>/acme-logs"}, "acme-link": {"acme_json_path": "<R>/links/acme"}, "crowdsec": {"crowdsec_client_cert": "<R>/cs/client.pem", "crowdsec_client_key": "<R>/cs/client.key", "crowdsec_ca_cert": "<R>/cs/ca.crt"},
    "env": {"env": {"ACCESS_LOG_PATH": " <R>/data/store.json ", "GEOIP_DB_PATH": "<R>/geo/text.mmdb", "ACME_JSON_PATH": "<R>/acme", "CROWDSEC_CLIENT_CERT": "<R>/cs/client.pem", "CROWDSEC_CLIENT_KEY": "<R>/cs/client.key",
                    "CROWDSEC_CA_CERT": "<R>/cs/ca.crt"}},
    "env-empty": {"env": {"ACME_JSON_PATH": ""}, "acme_json_path": "<R>/acme/site.json"},
}
for c in CONFIGS:
    SETUPS[f"config-{c}"] = {"config": c}
SETUPS["static"] = {"static": "certs", "static_config_path": "<R>/config/traefik.yml"}
SETUPS["static-env"] = {"static": "mw", "env": {"STATIC_CONFIG_PATH": "<R>/config/traefik.yml"}}
SETUPS["static-toml"] = {"static_toml": 1, "static_config_path": "<R>/config/traefik.toml"}
SETUPS["two-files"] = {"config": "certs", "second": "options"}
SYSTEM = ["/etc/passwd", "/etc/shadow", "/etc", "/etc/", "/etcetera/x", "/etc/traefik/users", "/etc/traefik/access.log", "/etc/traefik/logs/access.log.1", "/etc/traefik/logs/x.json", "/etc/traefik/LOGS/x",
          "/etc/traefik/access", "/etc/logrotate.conf", "/etc/log/deep/users", "/etc/traefik/../traefik/users", "/etc/x.mmdb", "/etc/log.mmdb", "/proc/0/fd/1", "/dev/null", "/sys/x.mmdb", "/nope/access.log",
          "/nope/db.mmdb", "/nope/db.dat", "logs/access.log", "core/x.log", "db.mmdb", " <R>/logs/access.log ", "", "  ", "<R>/logs", "<R>/logs/new.log", "<R>/geo/new.mmdb", "<R>/geo/new.MMDB", "<R>/geo/new.db", "<R>/geo",
          "<R>/config/geoip", "<R>/config/geoip/new.mmdb", "<R>/config/geoip/sub/new.mmdb", "<R>/acme/logs", "<R>/acme/new-access.txt", "<R>/logs/access.log,<R>/data/keys.pem"]
VALUES = [f"<R>/{p}" for p in [*FILES, *LINKS]] + ["<R>/links/acme/site.json", "<R>/links/etc/passwd", "<R>/links/etc/access.log"] + SYSTEM


def fill(text):
    return text.replace("<R>", str(R))


def write(path, text):
    p = R / path
    p.parent.mkdir(parents=True, exist_ok=True)
    p.write_bytes(text.encode("latin-1"))


out = []
try:
    for path, content in FILES.items():
        write(path, content)
    for path, target in LINKS.items():
        (R / path).parent.mkdir(exist_ok=True)
        os.symlink(target, R / path)
    for name in ("CROWDSEC_CLIENT_CERT", "CROWDSEC_CLIENT_KEY", "CROWDSEC_CA_CERT", "ACCESS_LOG_PATH", "ACME_JSON_PATH", "GEOIP_DB_PATH"):
        os.environ.pop(name, None)
    os.chdir(R / "app")
    for name, setup in SETUPS.items():
        saved = {k: fill(v) for k, v in setup.items() if isinstance(v, str) and k not in ("config", "static", "second")}
        extra = {k: fill(v) for k, v in setup.get("env", {}).items()}
        os.environ.update(extra)
        write("config/dynamic.yml", fill(CONFIGS[setup.get("config", "empty")]))
        write("config/traefik.yml", fill(CONFIGS[setup.get("static", "empty")]))
        write("config/traefik.toml", '[a]\n  key = "' + str(R) + '/certs/a.bin"\n')
        write("config/second.yml", fill(CONFIGS[setup.get("second", "empty")]))
        env.CONFIG_PATHS = [str(R / "config" / "dynamic.yml")] + ([str(R / "config" / "second.yml")] if "second" in setup else [])
        settings_mod.load_settings = lambda s=saved: s
        monitoring_paths._named_cache.clear()
        for kind in ("log", "geoip"):
            for value in VALUES:
                problem = settings_mod.saved_path_problem(kind, fill(value))
                out.append([name, kind, value, str(problem).replace(str(R), "<R>")])
        for k in extra:
            os.environ.pop(k)
        os.environ["STATIC_CONFIG_PATH"] = ""
finally:
    os.chdir("/")
    shutil.rmtree(R)
doc = {"files": FILES, "links": LINKS, "configs": CONFIGS, "setups": SETUPS, "cases": out}
blob = json.dumps(doc, ensure_ascii=False, indent=0).encode() + b"\n"
target = HERE / "paths.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(blob)
target.write_bytes(buf.getvalue())
print(len(out), "cases,", sum(1 for c in out if c[3]), "refused")
