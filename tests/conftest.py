import atexit
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT))

_TMP = Path(tempfile.mkdtemp(prefix="tm-tests-"))
atexit.register(shutil.rmtree, _TMP, ignore_errors=True)
_CONFIG_DIR = _TMP / "config"
_CONFIG_DIR.mkdir(parents=True, exist_ok=True)

SETTINGS_PATH = _CONFIG_DIR / "manager.yml"
DYNAMIC_PATH = _CONFIG_DIR / "dynamic.yml"
BACKUP_DIR = _TMP / "backups"

PASSWORD_HASH = '$2b$12$abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQR'

SETTINGS_PATH.write_text(
    "domains:\n"
    "  - example.com\n"
    "cert_resolver: letsencrypt\n"
    "traefik_api_url: http://traefik:8080\n"
    "auth_enabled: true\n"
    "setup_complete: true\n"
    "must_change_password: false\n"
    f"password_hash: '{PASSWORD_HASH}'\n"
)
DYNAMIC_PATH.write_text("http:\n  routers: {}\n  services: {}\n")
STATIC_PATH = _CONFIG_DIR / "traefik.yml"
STATIC_PATH.write_text("providers:\n  docker: {}\n")

CONFIG_DIR_PATHS = [str(DYNAMIC_PATH)]

os.environ["SETTINGS_PATH"] = str(SETTINGS_PATH)
os.environ["CONFIG_PATHS"] = str(DYNAMIC_PATH)
os.environ["BACKUP_DIR"] = str(BACKUP_DIR)
os.environ["TRAEFIK_API_URL"] = "http://traefik.invalid:8080"
os.environ["STATIC_CONFIG_PATH"] = str(STATIC_PATH)
_GIT_CONFIG = _TMP / "gitconfig"
_GIT_CONFIG.write_text(
    "[user]\n\tname = Traefik Manager Tests\n\temail = tests@localhost\n"
    "[init]\n\tdefaultBranch = main\n"
)
os.environ["GIT_CONFIG_GLOBAL"] = str(_GIT_CONFIG)
os.environ["GIT_CONFIG_NOSYSTEM"] = "1"
import core.monitor as _tm_monitor

if not hasattr(_tm_monitor, 'real_start'):
    _tm_monitor.real_start = _tm_monitor.start
    _tm_monitor.start = lambda: False

import app as tm
from core import settings_watch

EMPTY_CONFIG = "http:\n  routers: {}\n  services: {}\n"


@pytest.fixture(autouse=True)
def clean_config():
    DYNAMIC_PATH.write_text(EMPTY_CONFIG)
    settings_watch.forget()
    _reset_settings()
    _reset_rate_limits()
    yield
    DYNAMIC_PATH.write_text(EMPTY_CONFIG)


def _reset_rate_limits():
    try:
        import app as _app
        _app.limiter.reset()
    except Exception:
        pass
    from core import auth as _auth_mod
    _auth_mod.reset_otp_attempts()


def _reset_settings():
    s = tm.load_settings()
    tm.save_settings(
        domains=s["domains"],
        cert_resolver=s["cert_resolver"],
        traefik_api_url=s["traefik_api_url"],
        auth_enabled=True,
        password_hash=PASSWORD_HASH,
        visible_tabs=s["visible_tabs"],
        disabled_routes={},
        managed_middlewares={},
        must_change_password=False,
        setup_password_reset=False,
        setup_complete=True,
        session_epoch=0,
        admin_password_fp='',
        log_line_steps=[100, 200, 500, 1000],
        oidc_client_secret='',
    )


CONFIRM_PASSWORD = 'Confirm-pass-1234'
_CONFIRM_HASH = []


@pytest.fixture
def confirm_password():
    import bcrypt
    if not _CONFIRM_HASH:
        _CONFIRM_HASH.append(bcrypt.hashpw(CONFIRM_PASSWORD.encode(), bcrypt.gensalt(4)).decode())
    tm.update_settings(password_hash=_CONFIRM_HASH[0])
    return {'confirm_password': CONFIRM_PASSWORD}


@pytest.fixture
def client():
    c = tm.app.test_client()
    with c.session_transaction() as s:
        s["authenticated"] = True
        s["csrf_token"] = "testtoken"
    return c


@pytest.fixture
def anon_client():
    return tm.app.test_client()


@pytest.fixture
def restore_core_env():
    yield
    import importlib
    import core.env as env_mod
    import core.config as config_mod
    os.environ["SETTINGS_PATH"] = str(SETTINGS_PATH)
    os.environ["CONFIG_PATHS"] = str(DYNAMIC_PATH)
    os.environ["BACKUP_DIR"] = str(BACKUP_DIR)
    os.environ["STATIC_CONFIG_PATH"] = str(STATIC_PATH)
    os.environ.pop("CONFIG_PATH", None)
    importlib.reload(env_mod)
    importlib.reload(config_mod)


@pytest.fixture
def config_path():
    return DYNAMIC_PATH


@pytest.fixture
def app_module():
    return tm


def read_config():
    from ruamel.yaml import YAML
    yaml = YAML()
    with open(DYNAMIC_PATH) as f:
        return yaml.load(f) or {}


def write_config(text):
    DYNAMIC_PATH.write_text(text)


def post_form(client, path, **form):
    form.setdefault("csrf_token", "testtoken")
    return client.post(path, data=form, headers={
        "X-CSRF-Token": "testtoken",
        "X-Requested-With": "fetch",
    })


def post_json(client, path, payload):
    import json
    body = dict(payload)
    body.setdefault("csrf_token", "testtoken")
    return client.post(path, data=json.dumps(body), content_type="application/json",
                       headers={"X-CSRF-Token": "testtoken", "X-Requested-With": "fetch"})


def start_page_host(tmp, port, env):
    code = f"import app; app.app.run('127.0.0.1', {port}, threaded=True)"
    with open(tmp / 'host.log', 'w') as log:
        return subprocess.Popen([sys.executable, '-c', code], cwd=ROOT, env={**env, 'PYTHONPATH': str(ROOT)}, stdout=log, stderr=log)
