import os
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def test_refusals_and_left_out_files_are_shown():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_refusals_shown.mjs where it is')
    proc = subprocess.run([node, os.path.join(ROOT, 'scripts', 'test_refusals_shown.mjs')], cwd=ROOT,
                          capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stdout + proc.stderr
