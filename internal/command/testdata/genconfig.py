import atexit
import concurrent.futures
import gzip
import io
import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-gunicorn-"))
atexit.register(shutil.rmtree, TMP, ignore_errors=True)
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

SHIPPED = (Path(host_v1.unpack()) / "gunicorn.conf.py").read_text(encoding="utf-8")
ASK = """
import json, os, sys
from gunicorn.app.wsgiapp import WSGIApplication
from gunicorn.config import Config
sys.argv = ["gunicorn", *json.loads(sys.argv[1])]
cfg = WSGIApplication("%(prog)s", prog="gunicorn").cfg
full = lambda p: os.path.abspath(p) if p else ""
print("TOLD" + json.dumps({"bind": cfg.bind, "cert": full(cfg.certfile), "key": full(cfg.keyfile), "ca": full(cfg.ca_certs), "reqs": int(cfg.cert_reqs),
    "user": 0 if cfg.uid == os.geteuid() else cfg.uid, "group": 0 if cfg.gid == os.getegid() else cfg.gid, "groups": bool(cfg.initgroups),
    "grace": cfg.graceful_timeout, "chdir": cfg.chdir, "env": cfg.env, "hook": cfg.settings["ssl_context"].get() is not Config().settings["ssl_context"].get()}))
"""
TLS = 'certfile = "/c.pem"\nkeyfile = "/k.pem"\n'
MTLS = TLS + 'ca_certs = "/ca.pem"\ncert_reqs = 2\n'

WAYS = [
    '{n} = {v}\n', '{n}={v}\n', '{n} = {v}  # note\n', '{n} = \\\n    {v}\n', 'x = 1; {n} = {v}\n', '{n} = ({v})\n', '{n}: object = {v}\n', '{n}: object\n',
    'if True:\n    {n} = {v}\n', 'if True: {n} = {v}\n', 'if False:\n    {n} = {v}\n', 'if False: x = 1; {n} = {v}\n', 'try:\n    {n} = {v}\nexcept ValueError:\n    pass\n',
    'for {n} in [{v}]:\n    pass\n', 'for x, {n} in [(1, {v})]: pass\n', 'x = {n} = {v}\n', '{n} = x = {v}\n', '({n}) = {v}\n', '({n}, x) = ({v}, 1)\n', '[{n}, x] = [{v}, 1]\n',
    '{n}, x = {v}, 1\n', '*{n}, x = [{v}, 1]\n', 'print({n} := {v})\n', '({n} := {v})\n', 'x = [({n} := {v})]\n', 'x = f"{{({n}:={v})}}"\n', '{n} = {v}\n{n} = {v}\n', '{n} = {v}\ndel {n}\n',
    '{n} = {v} if True else None\n', '{n} = {v} or None\n', '{n} = None\n', '{n} = lambda: 1\n', 'import os\n{n} = os.environ.get("NOT_THERE", {v})\n', 'import os\n{n} = os.getenv("NOT_THERE") or {v}\n',
    'x = {v}\n{n} = x\n', 'def f():\n    return {v}\n{n} = f()\n', 'def f():\n    global {n}\n    {n} = {v}\nf()\n', 'def f(server):\n    {n} = {v}\n', 'def {n}(): pass\n', 'class {n}: pass\n',
    'class A:\n    {n} = {v}\n', 'from values import {n}\n', 'from values import other as {n}\n', 'import values as {n}\n', 'from values import *\n', 'from values import (\n    {n})\n', 'if True: from values import *\n',
    'globals()["{n}"] = {v}\n', 'vars()["{n}"] = {v}\n', 'locals().update({n}={v})\n', 'exec("{n} = " + repr({v}))\n', 'import builtins\nbuiltins.exec("{n} = " + repr({v}))\n',
    'import sys\nsys.modules[__name__].{n} = {v}\n', 'from sys import modules\nmodules[__name__].{n} = {v}\n', 'import sys\nsetattr(sys.modules[__name__], "{n}", {v})\n',
    'with open("/dev/null") as {n}: pass\n', 'import contextlib\nwith contextlib.nullcontext({v}) as {n}:\n    pass\n', 'try:\n    1 / 0\nexcept ZeroDivisionError as {n}:\n    pass\n',
    'match {v}:\n    case {n}: pass\n', 'match [{v}]:\n    case [{n}]:\n        pass\n', 'type {n} = int\n', 'while True:\n    {n} = {v}\n    break\n', 'def f(): pass\n{n} = {v}\n', '\n\n"""\n{n} = 5\n"""\n{n} = {v}\n',
    'x = """a\n""" ; {n} = {v}\n', "x = 'it\\'s'\n{n} = {v}\n", 'x = r"\\"\n"\n', 'x = [\n1,\n]\n{n} = {v}\n', '\f{n} = {v}\n', '\ufeff{n} = {v}\n', '# {n} = 5\n{n} = {v}\n', 'x = "#"; {n} = {v}\n',
    'server = dict({n}=5)\n{n} = {v}\n', 'class S: pass\nS.{n} = 5\n{n} = {v}\n', 'def post_fork(server, worker):\n    server.log.info(server.cfg.{n})\n{n} = {v}\n', '{n} = {v}\nprint({n})\n', '{n} = {v}\nif {n}: x = {n}\n',
    '{n} = {v}\r\nx = 1\r\n', '# coding: latin-1\n{n} = {v}\n', '# coding: utf-7\n{n} = {v}\n', '# -*- coding: utf-8 -*-\n{n} = {v}\n', 'x = f"{{1}}{{{{"\n{n} = {v}\n', 'async def f():\n    {n} = {v}\n', '\uff42ind = "127.0.0.1:77"\n',
    '{n} += {v}\n', '{n} = {v}\n{n} += {v}\n', '{n} = {v}; {n} = None\n', 'x = lambda {n}: 1\n{n} = {v}\n', 'if (lambda: 1)(): {n} = {v}\n', '\\\n{n} = {v}\n', '{n} \\\n = {v}\n',
]
VALUES = {'certfile': '"/c.pem"', 'bind': '"127.0.0.1:99"', 'cert_reqs': '2', 'raw_env': '["A=b"]', 'chdir': '"/"'}
LITERALS = {
    'certfile': ['"/c.pem"', "'/c.pem'", 'r"/c\\d.pem"', '"/a" "/b"', '"""/c.pem"""', '" /c.pem "', '"c.pem"', '"../c.pem"', '""', 'b"/c.pem"', 'f"/c.pem"', 'u"/c.pem"', '"/\\x63.pem"', '"/\\u0063\\t.pem"', '"/\\143.pem"',
                 '"/\\N{LATIN SMALL LETTER C}.pem"', '"/\\d.pem"', '"/c" + ".pem"', '"/%s" % "c"', '"/c.pem".strip()', '["/c.pem"]', '5', 'True', '"/\u00e4.pem"', '"""/c\n.pem"""', '"/c\\\n.pem"'],
    'bind': ['"127.0.0.1:99"', '["127.0.0.1:99"]', '["127.0.0.1:99",]', '[\n  "127.0.0.1:99",\n  "127.0.0.1:98",\n]', '("127.0.0.1:99",)', '[]', '""', '["a" "b:1"]', '[x for x in ("a:1",)]', '["a:1"][0]', '["a:1"] + ["b:1"]', '"unix:/run/x.sock"', '[,]', '["a:1",,]', '99'],
    'cert_reqs': ['0', '1', '2', '"2"', '3', '-1', '0x2', '1_0', '2.0', 'True', '1 + 1', 'ssl.CERT_REQUIRED', 'ssl.CERT_OPTIONAL', 'ssl.CERT_NONE', 'ssl.VerifyMode.CERT_REQUIRED', 'int("2")', '(2)'],
    'user': ['4242', '"4242"', '-1', '4_242', 'None', '"4242" or 1'],
    'group': ['4343', '"4343"'],
    'initgroups': ['True', 'False', '1', 'None', 'not False'],
    'graceful_timeout': ['60', '"60"', '30 * 2', '0'],
    'raw_env': ['["A=b", "C=d=e"]', '"A=b"', '("A=b",)', '["A=" + "b"]', '[]'],
    'chdir': ['"/"', '"sub"', '"sub/.."', '"/nowhere-at-all"', '"."'],
    'ssl_context': ['5', 'None'],
}
ORDER = [
    ("line wins", ["-c", "own.py", "--bind", "a:1", "--certfile", "/l.pem", "app:app"], "--bind b:1 --keyfile /e.pem", {"own.py": 'bind = "c:1"\n' + MTLS}),
    ("environment wins over the file", ["-c", "own.py", "app:app"], "--bind b:1 --certfile /e.pem --cert-reqs 1", {"own.py": 'bind = "c:1"\n' + MTLS}),
    ("the file of the line hides the one of the environment", ["-c", "own.py", "app:app"], "-c other.py", {"own.py": MTLS, "other.py": 'bind = "c:1"\n'}),
    ("the file of the environment", ["app:app"], "--config=own.py", {"own.py": MTLS, "gunicorn.conf.py": 'bind = "c:1"\n'}),
    ("the last file of the line", ["-c", "none.py", "--config", "own.py", "app:app"], "", {"own.py": MTLS}),
    ("the default file", ["app:app"], "", {"gunicorn.conf.py": MTLS}),
    ("an own file hides the default one", ["-c", "own.py", "app:app"], "", {"own.py": 'bind = "c:1"\n', "gunicorn.conf.py": MTLS}),
    ("an empty name means the default file", ["--config=", "app:app"], "", {"gunicorn.conf.py": MTLS}),
    ("the default file is not looked for in --chdir", ["--chdir", "sub", "app:app"], "", {"sub/gunicorn.conf.py": MTLS}),
    ("the own file is not looked for in --chdir", ["--chdir", "sub", "-c", "own.py", "app:app"], "", {"own.py": 'certfile = "c.pem"\n', "sub/own.py": 'bind = "c:1"\n'}),
    ("--chdir moves the certificate", ["--chdir", "sub", "-c", "own.py", "app:app"], "", {"own.py": 'certfile = "c.pem"\nkeyfile = "../k.pem"\n', "sub/x": ""}),
    ("chdir of the file moves the certificate", ["-c", "own.py", "--keyfile", "k.pem", "app:app"], "", {"own.py": 'certfile = "c.pem"\nchdir = "sub"\n', "sub/x": ""}),
    ("--chdir wins over the file", ["-c", "own.py", "--chdir", "/", "app:app"], "", {"own.py": 'certfile = "c.pem"\nchdir = "sub"\n', "sub/x": ""}),
    ("file:", ["-c", "file:own.py", "app:app"], "", {"own.py": MTLS}),
    ("file: in the environment", ["app:app"], "--config file:own.py", {"own.py": MTLS}),
    ("a module", ["-c", "python:own", "app:app"], "", {"own.py": MTLS}),
    ("another ending", ["-c", "own.txt", "app:app"], "", {"own.txt": MTLS}),
    ("no file", ["-c", "none.py", "app:app"], "", {}),
    ("a folder", ["-c", "sub", "app:app"], "", {"sub/x": ""}),
    ("a folder with the default name", ["app:app"], "", {"gunicorn.conf.py/x": ""}),
    ("an expression the line replaces", ["-c", "own.py", "--certfile", "/l.pem", "app:app"], "", {"own.py": 'certfile = "/" + "c.pem"\nkeyfile = "/k.pem"\n'}),
    ("an expression the environment replaces", ["-c", "own.py", "app:app"], "--certfile /l.pem", {"own.py": 'certfile = "/" + "c.pem"\nkeyfile = "/k.pem"\n'}),
    ("environment of the line replaces the one of the file", ["-c", "own.py", "-e", "A=line", "app:app"], "", {"own.py": 'raw_env = ["A=file", "B=file"]\n'}),
    ("the shipped file", ["-c", "own.py", "app:app"], "", {"own.py": SHIPPED}),
    ("the shipped file with certificates", ["-c", "own.py", "app:app"], "", {"own.py": SHIPPED + MTLS}),
    ("a hook for the certificates", ["-c", "own.py", "app:app"], "", {"own.py": MTLS + "def ssl_context(config, factory):\n    return factory()\n"}),
    ("a hook for the certificates, options on the line", ["-c", "own.py", "--certfile", "/c.pem", "app:app"], "", {"own.py": "ssl_context = lambda config, factory: factory()\n"}),
    ("capital letters", ["-c", "own.py", "app:app"], "", {"own.py": 'CERTFILE = "/c.pem"\nBind = "c:1"\n'}),
    ("an error in the file", ["-c", "own.py", "app:app"], "", {"own.py": MTLS + "1 / 0\n"}),
    ("a syntax error", ["-c", "own.py", "app:app"], "", {"own.py": MTLS + "x = (\n"}),
    ("other names", ["-c", "own.py", "app:app"], "", {"own.py": 'import multiprocessing\nworkers = multiprocessing.cpu_count() * 2 + 1\naccesslog = "-"\ndef on_starting(server):\n    server.log.info("x")\n' + MTLS}),
]


def cases():
    for name, args, env, files in ORDER:
        yield {"name": name, "args": args, "env": env, "files": files}
    for name, value in VALUES.items():
        for n, way in enumerate(WAYS):
            yield {"name": f"way {n} {name}", "args": ["-c", "own.py", "app:app"], "env": "", "files": {"own.py": way.format(n=name, v=value), "values.py": f"{name} = {value}\nother = {value}\n"}}
    for name, values in LITERALS.items():
        for n, value in enumerate(values):
            yield {"name": f"value {n} {name}", "args": ["-c", "own.py", "app:app"], "env": "", "files": {"own.py": f"import ssl\n{name} = {value}\n", "sub/x": ""}}


def ask(job):
    n, case = job
    folder = TMP / str(n)
    folder.mkdir()
    for name, text in case["files"].items():
        path = folder / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(text.encode())
    env = {k: v for k, v in os.environ.items() if not k.startswith("GUNICORN_") and k not in ("PORT", "PWD", "WEB_CONCURRENCY")}
    env |= {"GUNICORN_CMD_ARGS": case["env"], "PYTHONDONTWRITEBYTECODE": "1"}
    done = subprocess.run([sys.executable, "-c", ASK, json.dumps(case["args"])], cwd=folder, env=env, capture_output=True, text=True, timeout=120)
    lines = [line for line in done.stdout.splitlines() if line.startswith("TOLD")]
    told = json.loads(lines[-1][4:].replace(str(folder), "<DIR>").replace(str(TMP), "<UP>")) if done.returncode == 0 and lines else None
    return {**case, "told": told}


with concurrent.futures.ThreadPoolExecutor(4) as pool:
    out = list(pool.map(ask, enumerate(cases())))
text = "\n".join(json.dumps(c, sort_keys=True) for c in out) + "\n"
target = HERE / "config.jsonl.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()).decode() != text:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(text.encode())
target.write_bytes(buf.getvalue())
print(len(out), "config files,", sum(c["told"] is None for c in out), "refused by gunicorn")
