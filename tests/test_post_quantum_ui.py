import os
import shutil
import subprocess

import pytest


def test_post_quantum_presets_badges_and_share():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_post_quantum.mjs where it is')
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    proc = subprocess.run([node, os.path.join(root, 'scripts', 'test_post_quantum.mjs')],
                          capture_output=True, text=True, timeout=60)
    assert proc.returncode == 0, proc.stdout + proc.stderr
