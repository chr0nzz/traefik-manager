import os
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DRIVER = os.path.join(ROOT, 'scripts', 'test_agent_restart_error.mjs')


def test_the_driver_ships_with_the_repo():
    assert os.path.isfile(DRIVER)


def test_a_failed_agent_restart_is_not_shown_as_success():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_agent_restart_error.mjs where it is')
    proc = subprocess.run([node, DRIVER], cwd=ROOT, capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stdout + proc.stderr
