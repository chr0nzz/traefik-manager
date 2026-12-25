import os
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DRIVER = os.path.join(ROOT, 'scripts', 'test_toast_category.mjs')


def test_the_driver_ships_with_the_repo():
    assert os.path.isfile(DRIVER), (
        'scripts/test_toast_category.mjs is the only coverage for how a toast picks '
        'its notification category; without it every toast silently files under config')


def test_toast_category_inference():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_toast_category.mjs where it is')
    proc = subprocess.run([node, DRIVER], cwd=ROOT, capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, (
        'the toast category driver failed:\n%s\n%s' % (proc.stdout, proc.stderr))
