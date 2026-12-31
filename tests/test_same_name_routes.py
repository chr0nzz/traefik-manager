import os
import shutil
import subprocess

import pytest


def test_the_page_names_the_type_of_a_route_with_a_shared_name():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed')
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    r = subprocess.run([node, os.path.join(root, 'scripts', 'test_same_name_routes.mjs')], capture_output=True, text=True)
    assert r.returncode == 0, r.stdout + r.stderr
