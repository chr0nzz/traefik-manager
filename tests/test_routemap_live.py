import os
import shutil
import subprocess

import pytest


def test_the_live_route_map_logic_and_escaping():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_routemap_live.mjs where it is')
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    proc = subprocess.run([node, os.path.join(root, 'scripts', 'test_routemap_live.mjs')],
                          capture_output=True, text=True, timeout=60)
    assert proc.returncode == 0, proc.stdout + proc.stderr
