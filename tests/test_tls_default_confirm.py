import os
import shutil
import subprocess

import pytest


def test_the_browser_asks_before_the_default_profile_goes():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_tls_default_confirm.mjs where it is')
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    proc = subprocess.run([node, os.path.join(root, 'scripts', 'test_tls_default_confirm.mjs')],
                          capture_output=True, text=True, timeout=60)
    assert proc.returncode == 0, proc.stdout + proc.stderr
