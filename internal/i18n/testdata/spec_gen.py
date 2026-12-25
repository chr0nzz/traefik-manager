import gzip
import hashlib
import io
import json
import os
import re
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp())
os.environ['SETTINGS_PATH'] = str(TMP / 'cfg' / 'manager.yml')
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()
sys.path.insert(0, str(ROOT / 'internal' / 'localetest'))

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

from babel.messages.pofile import read_po  # noqa: E402

import frozen  # noqa: E402
from core import i18n  # noqa: E402

LOC = frozen.unpack(TMP / 'locale')
i18n.LOCALE_DIR = str(LOC)
i18n.available_tags.cache_clear()

PH = re.compile(r'%\(([^)]*)\)[#0\- +]*\d*(?:\.\d+)?[hlL]?([a-zA-Z])')
VALUES = {'s': 'X<&', 'd': 7, 'i': -3, 'f': 1.5, 'r': 'R', 'x': 255}
COUNTS = [0, 1, 2, 3, 5, 11, 21, 22, 25, 101, 111, 1000]

with open(LOC / 'messages.pot', 'rb') as fh:
    pot = read_po(fh)

specs = []
for m in pot:
    if not m.id:
        continue
    plural = isinstance(m.id, (list, tuple))
    msgid = m.id[0] if plural else m.id
    text = ' '.join(m.id) if plural else m.id
    params = {}
    for name, conv in PH.findall(text):
        if name != 'num' or not plural:
            params[name] = VALUES.get(conv, 'v')
    base = {'id': msgid}
    if m.context:
        base['ctx'] = m.context
    if params:
        base['params'] = params
    if plural:
        for n in COUNTS:
            specs.append(dict(base, plural=m.id[1], n=n))
    else:
        specs.append(base)
specs.append({'id': '%(a)s and %(b)d', 'params': {'a': {'id': 'Config', 'ctx': 'notification category'}, 'b': 'nope'}})
specs.append({'id': 'Width %(a)5s|%(b)-4d|%(c)05.1f|%(d).2s%%', 'params': {'a': 'ab', 'b': 3, 'c': 2.25, 'd': 'xyz'}})
specs.append({'id': 'Missing %(z)s', 'params': {'a': 1}})
specs.append({'id': 'Bad %', 'params': {'a': 1}})
specs.append({'id': 'No params %(a)s'})
specs.append({'id': 'one', 'plural': 'many %(num)d', 'n': None})

results = {}
for tag in ['en'] + [t for t in i18n.available_tags() if t != 'en']:
    tr = i18n.translations_for(tag)
    out = [i18n.render(s, tr) for s in specs]
    results[tag] = hashlib.sha256('\x00'.join(out).encode()).hexdigest()
    if '--full' in sys.argv:
        (TMP / f'{tag}.txt').write_text('\n'.join(json.dumps(o, ensure_ascii=False) for o in out))

compiled = sorted(p.parent.parent.name for p in LOC.glob('*/LC_MESSAGES/messages.mo'))
text = json.dumps({'compiled': compiled, 'specs': specs, 'results': results}, ensure_ascii=False) + '\n'
target = HERE / 'specs.json.gz'
if '--check' in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()).decode() != text:
        sys.exit(f'{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}')
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode='wb', mtime=0, filename='') as gz:
    gz.write(text.encode())
target.write_bytes(buf.getvalue())
print(len(specs), 'specs', 'full output in', TMP if '--full' in sys.argv else '-')
