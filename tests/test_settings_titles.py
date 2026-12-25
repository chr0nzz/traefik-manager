import os
import shutil
import subprocess

import pytest


def test_the_titles_of_the_settings_pages_are_the_texts_of_the_menu():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_settings_titles.mjs where it is')
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    proc = subprocess.run([node, os.path.join(root, 'scripts', 'test_settings_titles.mjs')],
                          capture_output=True, text=True, timeout=60)
    assert proc.returncode == 0, proc.stdout + proc.stderr
