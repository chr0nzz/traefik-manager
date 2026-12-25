import os
import shutil
import subprocess

import pytest



def test_the_form_rules_hold():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_entrypoint_header_strategy.mjs where it is')
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    proc = subprocess.run([node, os.path.join(root, 'scripts', 'test_entrypoint_header_strategy.mjs')],
                          cwd=root, capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, 'the form driver failed:\n%s\n%s' % (proc.stdout, proc.stderr)
