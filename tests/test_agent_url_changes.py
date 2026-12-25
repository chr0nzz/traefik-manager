import os
import shutil
import subprocess

import pytest


ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def test_an_agent_url_edit_sends_the_key_only_when_the_url_changed():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_agent_url_key.mjs where it is')
    proc = subprocess.run([node, os.path.join(ROOT, 'scripts', 'test_agent_url_key.mjs')], cwd=ROOT,
                          capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stdout + proc.stderr
