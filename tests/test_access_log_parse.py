import os
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DRIVER = os.path.join(ROOT, 'scripts', 'test_access_log_parse.mjs')


def test_the_access_log_driver_ships_with_the_repo():
    assert os.path.isfile(DRIVER)


def test_quotes_in_an_access_log_line_do_not_lose_its_fields():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_access_log_parse.mjs where it is')
    proc = subprocess.run([node, DRIVER], cwd=ROOT, capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, 'the access log driver failed:\n%s\n%s' % (proc.stdout, proc.stderr)
