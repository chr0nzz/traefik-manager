import os

import pytest


def test_a_warning_is_shown_only_for_the_server_that_was_saved():
    import shutil
    import subprocess
    if not shutil.which('node'):
        pytest.skip('node is not installed')
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    r = subprocess.run(['node', os.path.join(root, 'scripts', 'test_static_save_warnings.mjs')],
                       capture_output=True, text=True, timeout=60)
    assert r.returncode == 0, r.stdout + r.stderr
