import os
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def test_the_service_worker_stores_static_files_only():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_service_worker.mjs where it is')
    proc = subprocess.run([node, os.path.join(ROOT, 'scripts', 'test_service_worker.mjs')], cwd=ROOT,
                          capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stdout + proc.stderr
