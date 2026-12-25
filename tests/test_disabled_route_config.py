import os
import shutil
import subprocess

import pytest


ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


@pytest.mark.skipif(not shutil.which('node'), reason='node is not installed')
def test_the_web_route_detail_uses_the_saved_tls():
    r = subprocess.run(['node', os.path.join(ROOT, 'scripts', 'test_disabled_route_detail.mjs')],
                       capture_output=True, text=True, timeout=60)
    assert r.returncode == 0, r.stdout + r.stderr
