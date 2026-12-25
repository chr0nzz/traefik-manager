import os
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DRIVER = os.path.join(ROOT, 'scripts', 'test_notif_filters.mjs')


def test_the_filter_driver_ships_with_the_repo():
    assert os.path.isfile(DRIVER), (
        'scripts/test_notif_filters.mjs is the only executable coverage the '
        'notification category filter has: the counts, the hide-when-pointless '
        'rule, and clearing a filter whose category no longer exists')


def test_notification_category_filters_behave():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_notif_filters.mjs where it is')
    proc = subprocess.run([node, DRIVER], cwd=ROOT, capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, (
        'the notification filter driver failed:\n%s\n%s' % (proc.stdout, proc.stderr))
