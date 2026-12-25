import copy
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
TMP = Path(tempfile.mkdtemp(prefix="tm-routes-vectors-"))
for k in ("CONFIG_DIR", "CONFIG_PATHS", "STATIC_CONFIG_PATH"):
    os.environ.pop(k, None)
os.environ["CONFIG_PATH"] = str(TMP / "dynamic.yml")
os.environ["SETTINGS_PATH"] = str(TMP / "manager.yml")
os.environ["BACKUP_DIR"] = str(TMP / "backups")
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
sys.path.insert(0, str(HERE))

import shapes  # noqa: E402
from ruamel.yaml import YAML  # noqa: E402

from core import config as cfg_mod  # noqa: E402
import types  # noqa: E402

cfg_mod._TEMPLATE_NONCE = "5eed5eed5eed5eed"
cfg_mod.secrets = types.SimpleNamespace(token_hex=lambda n=None: "6e" * (n or 32))
from core import env  # noqa: E402
from core import routes_build as rb  # noqa: E402
from core import settings as settings_mod  # noqa: E402
from core import traefik as traefik_mod  # noqa: E402

CURRENT = {}


def fake_settings():
    out = {}
    if CURRENT["ledger"] is not None:
        out["managed_middlewares"] = copy.deepcopy(CURRENT["ledger"])
    out["disabled_routes"] = copy.deepcopy(CURRENT["disabled"])
    return out


def fake_get_all(path, complete=None):
    proto, kind = path.split("/")[2], path.split("/")[3]
    src = CURRENT["live"] if kind == "routers" else CURRENT["services"]
    if src is None:
        return None
    return copy.deepcopy(src.get(proto))


settings_mod.load_settings = fake_settings
traefik_mod.traefik_api_get_all = fake_get_all
_real_epmw = rb._entrypoint_mw_map
rb._entrypoint_mw_map = lambda: copy.deepcopy(CURRENT["epmw"])


def run(files, multi, dirset, ledger, disabled, live, services, epmw, external, internal):
    CURRENT.update(ledger=ledger, disabled=disabled, live=live, services=services, epmw=epmw)
    d = TMP / "case"
    shutil.rmtree(d, ignore_errors=True)
    d.mkdir()
    paths = []
    for name, text in files:
        p = d / name
        p.write_bytes(text.encode())
        paths.append(str(p))
    env.MULTI_CONFIG = multi
    env.ACTIVE_CONFIG_DIR = str(d) if dirset else ""
    try:
        parsed = [cfg_mod.parse_config_file(p) for p in paths]
        apps, mws = rb._build_all_apps(include_external=external, include_internal=internal, live_tls=not external, parsed=parsed)
        out = json.dumps({"apps": apps, "middlewares": mws, "configErrors": cfg_mod.parse_errors_from(parsed)},
                         sort_keys=True, separators=(",", ":"), allow_nan=False)
        return out, ""
    except Exception as e:
        return None, type(e).__name__


rt = YAML()
rt.width = 4096


def load(text):
    return json.loads(json.dumps(YAML(typ="safe").load(text)))


def dump(data):
    buf = io.StringIO()
    rt.dump(data, buf)
    return buf.getvalue()


VARIANTS = [
    ("plain", "none", "none", "none", "none", "none", False),
    ("full", "owned", "mix", "file-mirror", "none", "some", False),
    ("down", "owned", "mix", "none", "none", "some", False),
    ("odd", "none", "none", "odd", "none", "none", False),
    ("ext", "owned", "mix", "file-mirror", "some", "some", True),
    ("ext-down", "none", "none", "none", "none", "none", True),
    ("ext-odd", "owned", "none", "odd", "some", "none", True),
    ("ext-noint", "owned", "mix", "file-mirror", "some", "some", "noint"),
]
LAYOUTS = [("single", False, False), ("dir", False, True), ("multi", True, False)]

configs = list(shapes.CONFIGS.items())
for v in sorted(p.name for p in (ROOT / "contract" / "upgrade" / "fixtures").iterdir()):
    dyn = ROOT / "contract" / "upgrade" / "fixtures" / v / "config" / "dynamic.yml"
    if dyn.exists():
        configs.append((f"fixture-{v}", dyn.read_text()))
mut = shapes.mutations(load, dump, 1500)

vectors = []


def add(name, files, layout, variant):
    lname, multi, dirset = layout
    vname, ledger, disabled, live, services, epmw, external = variant
    internal = external is True
    external = bool(external)
    out, err = run(files, multi, dirset, shapes.LEDGERS[ledger], shapes.DISABLED[disabled], shapes.LIVE[live],
                   shapes.SERVICES[services], shapes.EPMW[epmw], external, internal)
    vectors.append({"name": f"{name}/{lname}/{vname}", "files": files, "multi": multi, "dir": dirset,
                    "ledger": shapes.LEDGERS[ledger], "disabled": shapes.DISABLED[disabled], "live": shapes.LIVE[live],
                    "services": shapes.SERVICES[services], "epmw": shapes.EPMW[epmw], "external": external, "internal": internal,
                    "out": out, "error": err})


for name, text in configs:
    for variant in VARIANTS:
        add(name, [["dynamic.yml", text]], LAYOUTS[0], variant)
        add(name, [["dynamic.yml", text], ["b.yml", shapes.OTHER["b.yml"]]], LAYOUTS[2], variant)
    add(name, [["dynamic.yml", text]], LAYOUTS[1], VARIANTS[1])
for name, text in mut:
    add(name, [["dynamic.yml", text]], LAYOUTS[0], VARIANTS[1])
    add(name, [["dynamic.yml", text]], LAYOUTS[0], VARIANTS[4])

static = []
for name, text in shapes.STATIC.items():
    p = TMP / "traefik.yml"
    p.write_text(text)
    settings_mod._get_static_config_path = lambda: str(p)
    static.append({"name": name, "text": text, "out": json.dumps(_real_epmw(), separators=(",", ":"))})
shutil.rmtree(TMP, ignore_errors=True)
blob = json.dumps({"builds": vectors, "static": static}, ensure_ascii=False, indent=0).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "vectors.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(blob)
target.write_bytes(buf.getvalue())
print(len(vectors), "vectors,", sum(1 for v in vectors if v["out"] is None), "raise in v1")
