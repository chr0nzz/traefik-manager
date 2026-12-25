import gzip
import io
import json
import logging
import os
import random
import sys
import tempfile
import types
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent

import flask  # noqa: E402
import werkzeug.utils as wu  # noqa: E402

NOW = 1766100000.75
FILES = {}
_real_os = os


def _stat(path):
    content, mtime = FILES[path]
    return types.SimpleNamespace(st_size=len(content), st_mtime=mtime)


wu.os = types.SimpleNamespace(path=os.path, stat=_stat, PathLike=os.PathLike)
wu.open = lambda path, mode: io.BytesIO(FILES[path][0])
wu.time = lambda: NOW
logging.disable(logging.CRITICAL)

app = flask.Flask("sendfile", root_path="/app")
CURRENT = {}


@app.route("/f")
def view():
    kwargs = {} if CURRENT["max_age"] is None else {"max_age": CURRENT["max_age"]}
    return flask.send_file(CURRENT["path"], mimetype=CURRENT["mimetype"], conditional=True, **kwargs)


KEEP = ("Content-Type", "Content-Length", "Content-Disposition", "Last-Modified", "Cache-Control", "Expires", "ETag",
        "Accept-Ranges", "Content-Range")


def real_mtime(sec, nsec):
    fd, name = tempfile.mkstemp()
    os.close(fd)
    try:
        os.utime(name, ns=(0, sec * 10**9 + nsec))
        return os.stat(name).st_mtime
    finally:
        os.unlink(name)


cases = []


def ask(path, content, mtime, headers, method="GET", max_age=None, mimetype="image/png"):
    value = real_mtime(*mtime)
    FILES.clear()
    FILES[path] = (content, value)
    CURRENT.update(path=path, max_age=max_age, mimetype=mimetype)
    resp = app.test_client().open("/f", method=method, headers=headers)
    cases.append({"path": path, "content": content.decode("latin-1"), "sec": mtime[0], "nsec": mtime[1], "headers": headers,
                  "method": method, "max_age": -1 if max_age is None else max_age, "mimetype": mimetype,
                  "status": resp.status_code, "body": resp.get_data().decode("latin-1"),
                  "resp": {k: resp.headers[k] for k in KEEP if k in resp.headers}})


P = "/app/config/cache/plex.png"
BODY = bytes(range(48, 68))
M = (1766000000, 250000000)
ask(P, BODY, M, {}, max_age=86400)
TAG = cases[0]["resp"]["ETag"]
LAST = cases[0]["resp"]["Last-Modified"]
BARE = TAG.strip('"')
BEFORE, AFTER = "Wed, 17 Dec 2025 19:33:19 GMT", "Wed, 17 Dec 2025 19:33:21 GMT"
RANGES = ["bytes=0-4", "bytes=0-", "bytes=5-", "bytes=-5", "bytes=-0", "bytes=-20", "bytes=-21", "bytes=19-19", "bytes=19-",
          "bytes=20-", "bytes=20-30", "bytes=5-4", "bytes=5-5", "bytes=0-19", "bytes=0-20", "bytes=0-999999", "bytes=0-1,3-4",
          "bytes=3-4,0-1", "bytes=-1,-2", "bytes=0-,1-2", "bytes= 0-4", "bytes=0-4 ", "BYTES=0-4", "Bytes=2-", "items=0-4",
          "bytes=00-04", "bytes=0-1, 5-6", "bytes=999999999999999999-"]
ODD_RANGES = ["", "bytes", "bytes=", "bytes=a-b", "0-4", "bytes=0-4;x", "bytes =0-4", "bytes=0 - 4", "bytes=--5", "bytes=0-4,",
              "bytes=0", "bytes=+0-4", "bytes=0_0-4", "=0-4", "bytes=\u00b2-", "bytes=0-4-5", "bytes=-", "bytes=1" + "0" * 30 + "-"]
IF_RANGES = [None, "", TAG, "W/" + TAG, "w/" + TAG, '"other"', LAST, BEFORE, AFTER, '"1766000000.0-20-1"']
ODD_IF_RANGES = [BARE, "other", '""', LAST.replace("GMT", "+0000"), "17 Dec 2025", TAG + ", " + '"x"', "*", '"a b"', '"']
DATES = [None, "", LAST, BEFORE, AFTER, "Thu, 17 Dec 2025 19:33:20 GMT", "Thu, 01 Jan 1970 00:00:00 GMT", "Fri, 31 Dec 9999 23:59:59 GMT"]
ODD_DATES = ["x", "0", LAST.replace("GMT", "UTC"), LAST.replace("GMT", "+0100"), "Wednesday, 17-Dec-25 19:33:20 GMT",
             "Wed Dec 17 19:33:20 2025", "Wed, 17 Dec 25 19:33:20 GMT", "Wed, 32 Dec 2025 19:33:20 GMT",
             "Wed, 17 Dec 2025 25:33:20 GMT", "Wed, 17 Dec 2025 19:33:60 GMT", "wed, 17 dec 2025 19:33:20 gmt",
             LAST + "; length=5", "Wed, 17 Dec 1960 19:33:20 GMT", "Wed, 30 Feb 2025 19:33:20 GMT"]
TAGS = [None, "", TAG, "W/" + TAG, BARE, "*", '"x"', '"x", ' + TAG, '"x",W/' + TAG, TAG + ' , "x"', '*, "x"', '"x", *', '""', 'W/""',
        '"", ' + TAG, '"*"', "x", "x, y", '"a b"']
ODD_TAGS = ['"a,b"', TAG + ",", "," + TAG, '"x" ' + TAG, '"unclosed', "W/" + BARE, "W/*", 'a"b"', "a b", '"a"b"', "\u00e9", '"x";q=1']


def h(**kw):
    names = {"rng": "Range", "ifr": "If-Range", "ims": "If-Modified-Since", "inm": "If-None-Match", "im": "If-Match"}
    return {names[k]: v for k, v in kw.items() if v is not None}


for rng in RANGES:
    for ifr in IF_RANGES:
        for ims, inm, im in ((None, None, None), (AFTER, None, None), (None, TAG, None), (None, '"x"', None), (None, None, '"x"'),
                             (None, None, TAG)):
            ask(P, BODY, M, h(rng=rng, ifr=ifr, ims=ims, inm=inm, im=im), max_age=86400)
for ims in DATES:
    for inm in TAGS:
        for im in (None, "", TAG, "*", '"x"', "W/" + TAG):
            ask(P, BODY, M, h(ims=ims, inm=inm, im=im), max_age=86400)
for im in TAGS:
    ask(P, BODY, M, h(im=im), max_age=86400)
    ask(P, BODY, M, h(im=im, ifr=TAG), max_age=86400)
for name, values in (("rng", ODD_RANGES), ("ims", ODD_DATES), ("inm", ODD_TAGS), ("im", ODD_TAGS)):
    for v in values:
        ask(P, BODY, M, h(**{name: v}), max_age=86400)
for v in ODD_IF_RANGES:
    ask(P, BODY, M, h(ifr=v, rng="bytes=0-4"), max_age=86400)
for rng in RANGES[:12]:
    ask(P, b"", M, h(rng=rng), max_age=86400)
    ask(P, b"x", M, h(rng=rng))
    ask(P, BODY, M, h(rng=rng), method="HEAD", max_age=86400)
for inm in TAGS:
    ask(P, BODY, M, h(inm=inm), method="HEAD")
    ask(P, b"", M, h(inm=inm))
for max_age in (None, 0, 1, 86400):
    for headers in ({}, h(inm="*"), h(rng="bytes=1-2"), h(im='"x"')):
        ask(P, BODY, M, headers, max_age=max_age)
        ask("/app/static/api.html", BODY, M, headers, max_age=max_age, mimetype="text/html")
rnd = random.Random(30)
MTIMES = [(0, 0), (1, 0), (1766000000, 0), (1766000000, 1), (1766000000, 999999999), (1766000000, 999999500), (1766000000, 999999499),
          (1766000000, 500000000), (1766000000, 123456789), (2147483648, 1000), (4102444800, 7), (1, 999999999), (0, 10), (0, 100000)]
MTIMES += [(rnd.randrange(0, 2**32), rnd.randrange(0, 10**9)) for _ in range(300)]
for mt in MTIMES:
    ask(P, BODY, mt, {})
    stamp = cases[-1]["resp"]["Last-Modified"]
    ask(P, BODY, mt, h(ims=stamp))
    ask(P, BODY, mt, h(inm=cases[-2]["resp"]["ETag"]))
for path in ("/a", "/app/static/api.html", "/" + "x" * 400 + "/long.png", "/caf\u00e9/plex.png", "/a b/c-d_e.f.png", "/app/a b.png", "/app/GitHub Light.json", "/app/ .png"):
    ask(path, BODY, M, {})
for path in ("/app/caf\u00e9.png", "/app/a;b.png", '/app/a"b.png'):
    ask(path, BODY, M, {})

blob = json.dumps({"now": NOW, "cases": cases}, ensure_ascii=False, sort_keys=True, indent=0).encode() + b"\n"
target = HERE / "sendfile.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases to {target.name}")
