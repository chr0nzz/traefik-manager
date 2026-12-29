import atexit
import os
import shutil
import subprocess
import tempfile
from pathlib import Path

TMP = Path(tempfile.mkdtemp(prefix='tm-tests-'))
atexit.register(shutil.rmtree, TMP, ignore_errors=True)
(TMP / 'gitconfig').write_text('[user]\n\tname = Traefik Manager Tests\n\temail = tests@localhost\n[init]\n\tdefaultBranch = main\n')
os.environ['GIT_CONFIG_GLOBAL'] = str(TMP / 'gitconfig')
os.environ['GIT_CONFIG_NOSYSTEM'] = '1'


def start_page_host(tmp, port, env):
    root = Path(__file__).resolve().parent.parent
    program = TMP / 'traefik-manager'
    if not program.exists():
        subprocess.run(['go', 'build', '-o', str(program), './cmd/traefik-manager'], cwd=root, check=True)
    with open(tmp / 'host.log', 'w') as log:
        return subprocess.Popen([str(program)], env={**env, 'TM_APP_DIR': str(root), 'GUNICORN_BIND': f'127.0.0.1:{port}'}, stdout=log, stderr=log)
