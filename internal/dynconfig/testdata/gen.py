import json
import os
import shutil
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
CORPUS = ROOT / 'internal' / 'yamlrt' / 'testdata' / 'corpus'
os.environ.setdefault('SETTINGS_PATH', str(Path(tempfile.mkdtemp()) / 'manager.yml'))
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

from core import config as c  # noqa: E402


def keep(name, text):
    path = HERE / name
    if '--check' in sys.argv:
        if not path.exists() or path.read_text() != text:
            sys.exit(f'{path.relative_to(ROOT)} is out of date')
        return
    path.write_text(text)


def main():
    out = {}
    work = Path(tempfile.mkdtemp())
    for f in sorted(CORPUS.glob('*.yml')):
        if f.stem.startswith('err-'):
            continue
        for mode in ('load', 'strip'):
            p = work / f.name
            shutil.copy(f, p)
            try:
                data = c.load_config(str(p))
                if mode == 'strip':
                    c.strip_empty_sections(data)
                c.save_config(data, str(p))
            except Exception:
                continue
            out[f'{f.stem}.{mode}'] = p.read_text()
    p = work / 'missing.yml'
    c.save_config(c.load_config(str(p)), str(p))
    out['missing.load'] = p.read_text()
    shutil.rmtree(work)
    keep('golden.json', json.dumps(out, ensure_ascii=False, indent=0) + '\n')


if __name__ == '__main__':
    main()
