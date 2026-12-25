import os
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def test_the_tls_default_driver_passes():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed')
    r = subprocess.run([node, os.path.join(ROOT, 'scripts', 'test_tls_default_confirm.mjs')], capture_output=True, text=True)
    assert r.returncode == 0, r.stdout + r.stderr
