import os
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def test_presets_and_accents_stay_readable():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_look.mjs where it is')
    proc = subprocess.run([node, os.path.join(ROOT, 'scripts', 'test_look.mjs')], cwd=ROOT, capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stdout + proc.stderr
