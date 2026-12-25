import os
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ACORN = os.path.join(ROOT, 'scripts', 'i18n', 'node_modules', 'acorn')


def test_every_value_in_markup_is_escaped():
    node = shutil.which('node')
    if not node or not os.path.isdir(ACORN):
        pytest.skip('needs node and acorn: make i18n-tools')
    proc = subprocess.run([node, os.path.join(ROOT, 'scripts', 'test_markup_escaped.mjs')], cwd=ROOT,
                          capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stdout + proc.stderr
