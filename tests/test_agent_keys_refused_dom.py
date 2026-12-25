import os
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def test_an_extra_agent_key_gets_a_clear_message():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_agent_keys_refused.mjs where it is')
    proc = subprocess.run([node, os.path.join(ROOT, 'scripts', 'test_agent_keys_refused.mjs')], cwd=ROOT,
                          capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stdout + proc.stderr
