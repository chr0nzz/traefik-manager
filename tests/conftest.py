import atexit
import os
import shutil
import tempfile
from pathlib import Path

TMP = Path(tempfile.mkdtemp(prefix='tm-tests-'))
atexit.register(shutil.rmtree, TMP, ignore_errors=True)
(TMP / 'gitconfig').write_text('[user]\n\tname = Traefik Manager Tests\n\temail = tests@localhost\n[init]\n\tdefaultBranch = main\n')
os.environ['GIT_CONFIG_GLOBAL'] = str(TMP / 'gitconfig')
os.environ['GIT_CONFIG_NOSYSTEM'] = '1'
