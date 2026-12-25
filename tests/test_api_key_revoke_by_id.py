
import pytest



def test_the_settings_page_revokes_by_id():
    import os
    import shutil
    import subprocess
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_api_key_revoke.mjs where it is')
    proc = subprocess.run([node, os.path.join(root, 'scripts', 'test_api_key_revoke.mjs')], cwd=root,
                          capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stdout + proc.stderr
