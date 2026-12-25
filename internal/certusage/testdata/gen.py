import datetime as dt
import gzip
import json
import os
import random
import shutil
import sys
import tempfile
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
TMP = Path(tempfile.mkdtemp(prefix="tm-certusage-"))
os.environ.update(SETTINGS_PATH=str(TMP / "manager.yml"), CONFIG_PATHS=str(TMP / "dynamic.yml"), BACKUP_DIR=str(TMP / "backups"),
                  DOCKER_HOST="tcp://127.0.0.1:1")
sys.path.insert(0, str(HERE.parents[2] / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

from flask import Flask  # noqa: E402
from flask_babel import Babel  # noqa: E402

from core import cert_usage as cu  # noqa: E402
from core import config as cfg  # noqa: E402

app = Flask("vectors")
Babel(app, default_locale="en")
rnd = random.Random(20261223)
NOW = dt.datetime(2026, 1, 1, tzinfo=dt.timezone.utc)
NAMES = ["a.test", "b.test", "www.a.test", "x.www.a.test", "*.a.test", "**.a.test", "*.www.a.test", "*", "a.test.", "A.TEST", " a.test ", "", None, "localhost", "test", "*.test",
         "**.", "*.", "**.test", ".", "..", "a..test", "a.*.test", 5, 0, True, 1.5, "xn--bcher-kva.test", "a.test .", ". ."]
UNICODE = ["b\u00fccher.test", "B\u00dcCHER.test", "xn--bcher-kva.test", "stra\u00dfe.test", "\u4f8b.test", "*.b\u00fccher.test", "\uff21.test", "a\u3002test", "\u00e9" * 70 + ".test",
           "x.\u00f1.test", "\u0130.test", "\u03c2.test", "a\u200db.test"]
RULES = ["Host(`a.test`)", "Host(`a.test`) && !Host(`b.test`)", "! Host(`b.test`)", "Host(`a.test`) || Host(`www.a.test`)", "HostSNI(`a.test`)", "HostSNI(`*`)", "Host(`*`)",
         'Host("a.test")', "Host(`a.test`, `b.test`)", "Host(`a.test` `b.test`)", "Host(`a.test`,`b.test`,)", "HostRegexp(`^.+$`)", "HostSNIRegexp(`^.+$`)", "hostregexp (`x`)",
         "Host(`a.test`) && HostRegexp(`^x$`)", "PathPrefix(`/api`)", "Host(`*.a.test`)", "Host(`**.a.test`)", "", None, "Host(``)", "Host(` a.test `)", "HOST(`A.test`)", "host( `a.test` )",
         "!  \tHost(`a.test`)", "!(Host(`a.test`))", 'Host("a\\"b.test")', 'Host("a\\\\b")', "Host(`a.test`", "Host(a.test)", "MyHost(`a.test`)", "Header(`Host(`,`x`)", "Host(\n`a.test`\n,\n`b.test`\n)",
         "Host(\x1c`a.test`\x0b)", "Host (`a.test`)", "Host(`a.test`)Host(`b.test`)", 5, True, "Host(`www.a.test`) && Path(`/HostRegexp(`)", "Host(`a`b`)", 'Host("")', 'Host(`a.test`, "b.test")', "HostRegexp", "_Host(`a.test`)", "\\Host(`a.test`)"]
TLS = [None, False, True, {}, {"certResolver": "le"}, {"passthrough": True}, {"passthrough": False}, {"passthrough": "x"}, "yes", []]
rules = []
for r in RULES:
    hosts, opaque = cfg.rule_host_patterns(r)
    rules.append({"in": r, "hosts": hosts, "opaque": opaque})
normal = [{"in": n, "out": cu.normalize(n)} for n in UNICODE + NAMES]
covers = [{"served": a, "cert": b, "out": cu.router_pattern_covers(a, b)} for a in NAMES for b in NAMES]


def domains():
    kind = rnd.random()
    if kind < 0.5:
        return []
    return [rnd.choice([{"main": rnd.choice(NAMES), "sans": rnd.sample(NAMES, rnd.randint(0, 3))}, {"main": rnd.choice(NAMES)}, {"sans": None}, {"sans": [rnd.choice(NAMES)]}, "x", None, 5])
            for _ in range(rnd.randint(1, 3))]


def one_app(i, tame):
    out = {"id": rnd.choice([f"r{i}", i, None, "same"]), "rule": rnd.choice(RULES[:5] if tame else RULES), "tls": rnd.choice(TLS), "tlsDomains": domains()}
    if rnd.random() < 0.1:
        del out[rnd.choice(list(out))]
    return out if rnd.random() > 0.03 else rnd.choice([None, "x", 5])


def one_cert():
    out = {"main": rnd.choice(NAMES), "sans": rnd.choice([None, [], rnd.sample(NAMES, rnd.randint(0, 3))]), "resolver": rnd.choice(["le", "dns", "file", "", " le", "gone"]),
           "not_after": rnd.choice([None, "", "2025-12-31T23:59:59Z", "2026-01-01T00:00:00Z", "2026-01-01T00:00:01Z", "soon"]), "source": "acme.json"}
    if rnd.random() < 0.15:
        del out[rnd.choice(list(out))]
    return out if rnd.random() > 0.03 else rnd.choice([None, "x"])


CONFIGS = [None, {}, {"tls": {}}, {"tls": {"stores": {"default": {"defaultGeneratedCert": {"resolver": "le", "domain": {"main": "b.test", "sans": ["*.a.test"]}}}}}},
           {"tls": {"stores": {"default": {"defaultGeneratedCert": {"domain": None}}, "x": None, "y": {"defaultGeneratedCert": "z"}}}}, {"tls": {"stores": [1]}},
           {"tls": {"stores": {"d": {"defaultGeneratedCert": {"domain": {"sans": ["www.a.test"]}}}}}}, {"tls": {"stores": {"d": {"defaultGeneratedCert": {"domain": "a.test"}}}}}]
cases = []
with app.test_request_context():
    for n in range(4000):
        tame = n % 2 == 0
        kw = {"certs": [one_cert() for _ in range(rnd.randint(0, 4))], "apps": [one_app(i, tame) for i in range(rnd.randint(0, 4))], "configs": rnd.sample(CONFIGS, rnd.randint(0, 2)),
              "resolvers": rnd.choice([None, [], ["le"], [" le ", "dns"], ["", "le"]]), "routers_ok": rnd.random() > 0.05, "configs_ok": rnd.random() > 0.05,
              "exclude_ids": rnd.choice([[], [], ["r0"], ["same", "1"], ["None"], ["r0", "r1", "r2", "0"]])}
        cases.append({"in": kw, "out": cu.analyze(now=NOW, **kw)})
blob = json.dumps({"now": NOW.isoformat(), "rules": rules, "covers": covers, "normal": normal, "cases": cases}, sort_keys=True, indent=0).encode() + b"\n"
shutil.rmtree(TMP, ignore_errors=True)
target = HERE / "vectors.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
print(f"{len(rules)} rules, {len(covers)} name pairs, {len(cases)} analyses")
