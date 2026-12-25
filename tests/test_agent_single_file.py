import shutil
import subprocess
from pathlib import Path

import pytest



def test_the_forms_offer_a_new_file_only_to_folder_agents():
    node = shutil.which('node')
    if not node:
        pytest.skip('node not available')
    script = Path(__file__).resolve().parent.parent / 'scripts' / 'test_agent_single_file.mjs'
    done = subprocess.run([node, str(script)], capture_output=True, text=True, timeout=60)
    assert done.returncode == 0, done.stdout + done.stderr
