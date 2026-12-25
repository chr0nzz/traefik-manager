import atexit
import os
import shutil
import tempfile
from pathlib import Path

from babel.messages.frontend import CompileCatalog

from core import i18n


def compiled_catalogues():
    folder = Path(tempfile.mkdtemp(prefix="tm-contract-locale-", dir=os.environ["HOME"]))
    atexit.register(shutil.rmtree, folder, ignore_errors=True)
    shutil.copytree(Path(os.environ["TM_REPO"]) / "locale", folder, dirs_exist_ok=True)
    cmd = CompileCatalog()
    cmd.initialize_options()
    cmd.directory, cmd.domain = str(folder), "messages"
    cmd.finalize_options()
    cmd.run()
    return str(folder)


i18n.LOCALE_DIR = compiled_catalogues()

import core.monitor  # noqa: E402

core.monitor.start = lambda: False

from app import app  # noqa: E402,F401

app.static_folder = os.path.join(os.environ["TM_REPO"], "static")

if os.environ.get("TM_MONITOR_OWNER") != "go":
    core.monitor.run_checks_once(force=True)
