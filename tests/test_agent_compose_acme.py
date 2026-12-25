import os
import shutil
import subprocess

import pytest


ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DRIVER = os.path.join(ROOT, 'scripts', 'test_agent_compose_acme.mjs')


def test_the_driver_ships_with_the_repo():
    assert os.path.isfile(DRIVER)


def test_the_agent_compose_follows_the_cert_removal_choice():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_agent_compose_acme.mjs where it is')
    proc = subprocess.run([node, DRIVER], cwd=ROOT, capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stdout + proc.stderr


def test_the_template_has_the_toggle():
    html = open(os.path.join(ROOT, 'internal/pages/templates', 'modals', 'settings_modal.html'), encoding='utf-8').read()
    assert 'id="agCfgAcmeWritable"' in html
