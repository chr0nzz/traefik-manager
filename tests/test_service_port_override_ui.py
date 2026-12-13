import os
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DRIVER = os.path.join(ROOT, 'scripts', 'test_service_port_override.mjs')


def test_the_service_port_override_driver_ships_with_the_repo():
    assert os.path.isfile(DRIVER)


def test_use_another_port_parses_fills_and_escapes():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_service_port_override.mjs where it is')
    proc = subprocess.run([node, DRIVER], cwd=ROOT, capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, 'the service port override driver failed:\n%s\n%s' % (proc.stdout, proc.stderr)
