import os
import re
import shutil
import subprocess

import pytest


def test_the_route_menu_sends_the_protocol():
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    with open(os.path.join(root, 'static', 'js', 'routes.js'), encoding='utf-8') as fh:
        src = fh.read()
    body = re.search(r'async function deleteRoute\(id, configFile, protocol, enabled\).*?\n\}', src, re.S).group(0)
    assert "if (protocol) data.append('protocol', protocol);" in body
    assert "deleteRoute(${_jsArg(id)},${cf},${_jsArg(app.protocol || '')},${app.enabled !== false})" in src


def test_the_pages_name_the_state_of_the_card():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed')
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    r = subprocess.run([node, os.path.join(root, 'scripts', 'test_route_delete_state.mjs')], capture_output=True, text=True)
    assert r.returncode == 0, r.stdout + r.stderr
