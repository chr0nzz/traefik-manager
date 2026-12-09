import os
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DRIVER = os.path.join(ROOT, 'scripts', 'test_logs_large.mjs')


def test_the_large_logs_driver_ships_with_the_repo():
    assert os.path.isfile(DRIVER)


def test_the_logs_tab_handles_custom_steps_and_50000_lines():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_logs_large.mjs where it is')
    proc = subprocess.run([node, DRIVER], cwd=ROOT, capture_output=True, text=True, timeout=180)
    assert proc.returncode == 0, 'the large logs driver failed:\n%s\n%s' % (proc.stdout, proc.stderr)


def test_the_tab_renders_the_saved_steps(client):
    from core import settings as settings_mod
    settings_mod.update_settings(log_line_steps=[5000, 10000, 25000, 50000])
    html = client.get('/').get_data(as_text=True)
    assert 'window.TM_LOG_LINE_STEPS = [5000, 10000, 25000, 50000];' in html
    assert 'id="log-50000"' in html and 'id="log-100"' not in html
