import os
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def test_copy_buttons_work_with_and_without_https():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_copy_buttons.mjs where it is')
    proc = subprocess.run([node, os.path.join(ROOT, 'scripts', 'test_copy_buttons.mjs')], cwd=ROOT,
                          capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stdout + proc.stderr
