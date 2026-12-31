import os
import shutil
import subprocess

import pytest


@pytest.mark.parametrize('script', ['test_post_quantum.mjs', 'test_server_switch_clears.mjs', 'test_readiness_page.mjs', 'test_pq_switch_page.mjs', 'test_way_lost.mjs'])
def test_post_quantum_page_and_server_switch(script):
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/' + script + ' where it is')
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    proc = subprocess.run([node, os.path.join(root, 'scripts', script)],
                          capture_output=True, text=True, timeout=60)
    assert proc.returncode == 0, proc.stdout + proc.stderr
