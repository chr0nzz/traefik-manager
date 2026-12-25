import base64
import gzip
import json
import os
import random
import re
import shutil
import sys
import tempfile
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-acmestore-"))
os.environ.update(SETTINGS_PATH=str(TMP / "config" / "manager.yml"), CONFIG_PATHS=str(TMP / "dynamic.yml"),
                  BACKUP_DIR=str(TMP / "backups"), DOCKER_HOST="tcp://127.0.0.1:1")
(TMP / "config").mkdir()
sys.path[:0] = [str(ROOT / "contract" / "tools"), str(HERE)]

import host_v1  # noqa: E402

V1 = host_v1.use()

from certgen import account, b64, cert, entry, store  # noqa: E402

from core import acme_store, certs  # noqa: E402

rnd = random.Random(20261222)
PER_VERSION = re.compile(r",\s*[}\]]|\\u[0-9A-Fa-f]{4}$")

BASE = [
    "", " ", "null", "true", "false", "NaN", "Infinity", "-Infinity", "-", "-I", "0", "-0", "01", "1.", "1.5", "-1.50e3", "1e5", "1E+2", "1e",
    "1e+", "0.1e-6", "1e400", "-1e400", "1e16", "123456789012345.6", "1e-5", "0.0001", "123456789012345678901234567890", "2.5e-7", "nul", "tru",
    "nulls", "[1 2]", "[", "[1", "[1,", "{", "{\"a\"", "{\"a\":", "{\"a\":1", "{\"a\":1,", "{a:1}", "{1:2}", "{\"a\" 1}", "{\"a\":1 \"b\":2}", "]", "}",
    "[]", "{}", "[ ]", "{ }", "[[]]", "[{}]", "{\"a\":[]}", "{\"a\":{\"b\":[1,{\"c\":null}]}}", "{\"a\":1,\"b\":2,\"a\":3}", "1 2", "{} x", "[1]]",
    "\"", "\"a", "\"a\\", "\"\\x\"", "\"\\u12\"", "\"\\u12", "\"\\u12G4\"", "\"\\u0041\"", "\"\\ud83d\\ude00\"", "\"\\ud83d\"", "\"\\ude00\\ud83d\"",
    "\"\\ud83d\\u0041\"", "\"\\ud83d\\uZZZZ\"", "\"\\ud83dx\"", "\"\\uD83D\\\"", "\"a\nb\"", "\"a\tb\"", "\"\\b\\f\\n\\r\\t\\/\\\\\\\"\"", "\"\x7f\"", "\"\u00e9 \u2028 \U0001f600\"",
    "\u00e9", "[\"\u00e9\",\n \"\u00e9\" x]", "\ufeff{}", "\u00a0{}", "{\"k\\u00e9y\": \"v\"}", "{\"\\ud800\": 1}", "'a'", "{'a': 1}", "/* c */ {}", "[1]\n\n", "\n\n [1,\n  2,\n x]",
    "[" * 30 + "]" * 30, "\"\\u000\"", "\"\\u0000\"", "[-]", "[-01]", "[1.e5]", "[.5]", "[+1]", "[0x1]", "[1,2,3", "{\"a\":\"b\",\"c\"}",
]
SAMPLE = json.dumps(store(le=[entry("a.test", ["b.test"], "X"), entry("*.c.test", [], "Y")], other=[]), indent=1)
inputs = list(BASE)
for _ in range(1500):
    text = rnd.choice(BASE + [SAMPLE, SAMPLE[:200]])
    for _ in range(rnd.randint(1, 3)):
        at = rnd.randint(0, len(text))
        how = rnd.random()
        if how < 0.4:
            text = text[:at] + text[at + rnd.randint(1, 4):]
        elif how < 0.8:
            text = text[:at] + rnd.choice(["\"", "{", "}", "[", "]", ",", ":", "\\", "\\u", "1", "-", "e", ".", " ", "\n", "\u00e9", "n", "null"]) + text[at:]
        else:
            text = text[:at]
    inputs.append(text)
json_cases = []
for text in dict.fromkeys(inputs):
    if PER_VERSION.search(text):
        continue
    try:
        json_cases.append({"in": text, "out": json.dumps(json.loads(text), indent=2)})
    except ValueError as e:
        json_cases.append({"in": text, "error": str(e)})

A, B, C = entry("a.test", ["a1.test"], "A"), entry("b.test", [], "B"), entry("a.test", ["other.test"], "A2")
two = store(le=[A, B, C], dns=[entry("a.test", [], "D")])
STORES = {
    "two": json.dumps(two), "indent": json.dumps(two, indent=2), "unicode": json.dumps({"l\u00e9": {"Certificates": [entry("\u00e9.test", [], "U")]}}, ensure_ascii=False),
    "lower": json.dumps({"le": {"Account": account(), "certificates": [A, B]}}),
    "both-keys": json.dumps({"le": {"certificates": [A], "Certificates": [B]}}), "null-then-lower": json.dumps({"le": {"Certificates": None, "certificates": [A]}}),
    "null": json.dumps({"le": {"Certificates": None}, "x": None, "y": 5, "z": [A]}), "empty": "", "spaces": " \n", "no-map": "[1]", "text": "\"x\"", "zero": "0",
    "broken": "{\"le\": {\"Certificates\": [", "bom": "\ufeff{}", "odd-entries": json.dumps({"le": {"Certificates": [None, 5, "a.test", [], {}, {"domain": None}, {"domain": {}}, {"domain": {"main": None}}, A]}}),
    "number-main": json.dumps({"le": {"Certificates": [{"domain": {"main": 5}}, {"domain": {"main": 1.5}}, {"domain": {"main": True}}, {"domain": {"main": 0}}]}}),
    "more-fields": json.dumps({"le": {"Certificates": [{**A, "future": {"x": [1, 1.0, 1e30, None, True, "\u2028"]}}, B], "Later": 1}}),
    "empty-resolver": json.dumps({"": {"Certificates": [entry("", [], "E"), A]}}), "dup": "{\"le\": {\"Certificates\": [1]}, \"le\": {\"Certificates\": []}}",
}
WANTED = {"none": [], "a": [["le", "a.test"]], "a-dns": [["dns", "a.test"]], "both": [["le", "a.test"], ["dns", "a.test"]], "wrong": [["nope", "a.test"]], "case": [["le", "A.test"]],
          "all": [["le", "a.test"], ["le", "b.test"], ["dns", "a.test"]], "empty": [["", ""]], "empty-main": [["le", ""]], "san": [["le", "a1.test"]], "uni": [["l\u00e9", "\u00e9.test"]],
          "five": [["le", "5"], ["le", "1.5"], ["le", "True"]], "anon": [["", "a.test"]]}
plans = []
for sname, raw in STORES.items():
    for wname, wanted in WANTED.items():
        case = {"name": f"{sname}/{wname}", "raw": raw, "wanted": wanted}
        try:
            removed, body = acme_store.plan("/x/acme.json", [tuple(w) for w in wanted], raw.encode())
            case.update(removed=removed, body=body.decode() if body else None)
        except acme_store.AcmeStoreError as e:
            case["error"] = str(e)
        plans.append(case)

PLAIN = cert()
DER = base64.b64decode("".join(PLAIN.splitlines()[1:-1]))
NOT_CERT = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"
EXPIRY = {
    "plain": b64(PLAIN), "chain": b64(PLAIN + cert(("ca.test",), end="2036-01-01T00:00:00")), "text": "C", "empty": "", "words": "not a certificate!", "none": None, "number": 5,
    "list": [b64(PLAIN)], "der": b64(DER), "key": b64(NOT_CERT), "key-then-cert": b64(NOT_CERT + PLAIN), "spaces": " " + b64(PLAIN)[:40] + "\n" + b64(PLAIN)[40:] + " ",
    "no-pad": b64(PLAIN + "x").rstrip("="), "extra-pad": b64(PLAIN) + "==", "unicode": b64(PLAIN) + "\u00e9", "raw-pem": PLAIN,
    "far": b64(cert(end="2150-06-01T00:00:00")), "old": b64(cert(end="2001-02-03T04:05:06")), "leading": b64("junk before\n" + PLAIN), "x509-label": b64(PLAIN.replace("CERTIFICATE", "X509 CERTIFICATE")),
}
expiry = [{"name": k, "in": v, "out": certs._parse_cert_expiry(v)} for k, v in EXPIRY.items()]

SETS = [["/a/acme.json"], ["/a/acme.json", "/b/acme.json"], ["/a/x/acme.json", "/b/x/acme.json"], ["/a/x/acme.json", "/b/x/acme.json", "/c/y/acme.json"], ["/acme.json", "/b/acme.json"],
        ["/a b/acme.json", "/a_b/acme.json"], ["/caf\u00e9/acme.json", "/x/acme.json"], ["/a/acme.json", "/a/acme.json"], ["/a:b/acme.json", "/a-b/acme.json"], ["/a/one.json", "/a/two.json"], [],
        ["/le/a/acme.json", "/le/b/acme.json"], ["/srv/ovh.json", "/srv/lan.json"], ["/one/le@prod/acme.json", "/two/acme.json"], ["acme.json", "/x/acme.json"],
        ["/x/certs/acme.json", "/y/certs/acme.json"]]
keys = [{"paths": s, "keys": acme_store.backup_keys(s)} for s in SETS]
blob = json.dumps({"json": json_cases, "plans": plans, "expiry": expiry, "keys": keys}, sort_keys=True, indent=0).encode() + b"\n"
shutil.rmtree(TMP, ignore_errors=True)
target = HERE / "vectors.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
print(f"{len(json_cases)} JSON texts, {len(plans)} plans, {len(expiry)} certificates, {len(keys)} path sets")
