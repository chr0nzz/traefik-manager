import hashlib
import json
import os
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

from babel.support import Translations  # noqa: E402
from flask import Flask  # noqa: E402

import frozen  # noqa: E402
from core import i18n  # noqa: E402

LOC = frozen.unpack(TMP / 'locale')
i18n.LOCALE_DIR = str(LOC)
i18n.available_tags.cache_clear()

compiled = sorted(p.parent.parent.name for p in LOC.glob('*/LC_MESSAGES/messages.mo'))
tags = list(i18n.available_tags())

MSGIDS = ['Not authenticated', 'Session expired - please refresh the page.',
          'API keys cannot change sign-in settings. Use the web interface.', 'password change required']


def digest(tr):
    items = []
    for k, v in getattr(tr, '_catalog', {}).items():
        if isinstance(k, str) and k and '\x04' not in k and v:
            items.append(k + '\x00' + v)
    return hashlib.sha256('\x01'.join(sorted(items)).encode()).hexdigest(), len(items)


catalogs = {}
for tag in tags:
    tr = Translations.load(str(LOC), [i18n.catalog_identifier(tag)], 'messages')
    h, n = digest(tr)
    client = json.dumps(i18n.client_catalog(tag, str(LOC)), ensure_ascii=False, sort_keys=True, separators=(',', ':'))
    catalogs[tag] = {'dir': i18n.text_direction(tag), 'client': hashlib.sha256(client.encode()).hexdigest(), 'sha256': h, 'count': n, 'strings': {m: tr.gettext(m) for m in MSGIDS}}

HEADERS = ['', 'de', 'de-DE', 'de-AT,de;q=0.9', 'fr-CA', 'fr-FR', 'fr', 'pt', 'pt-PT', 'pt-BR,pt;q=0.8',
           'en-US', 'en', 'en-CA', 'en-GB;q=0.5,de;q=0.6', 'zh-CN', 'zh-Hans', 'zh', 'ZH-hans',
           'xx,de', '*', '*,de;q=0.1', 'de;q=0', 'de;q=0,fr', 'de;q=1.5,fr', 'de;q=abc,fr', 'de;q=-0,fr;q=0.5',
           'de;level=1,fr', 'de-AT;level=1', 'de;q=0.5;level=1', '"de",fr', '"de', 'de,,fr', ' ,de',
           'es-419', 'es-MX,es;q=0.9', 'ko-KR', 'nl-BE', 'ru-RU', 'cs', 'da-DK', 'fa-IR', 'sv',
           'fr;q=0.5,de;q=0.5', 'de_DE', 'pt_br', 'de; q=0.3, fr; q=0.7', 'en-US,en;q=0.9,de;q=0.8',
           'de;Q=0.1,fr;q=0.2', 'de;q="0.1",fr;q=0.2', 'de;q=0.10000,fr', 'de;q=1.0,fr;q=1']

app = Flask(__name__)
resolve = []
for h in HEADERS:
    for saved, args, key, url in [('', None, False, None), ('fr', None, False, None), ('', 'pt-BR', False, None),
                                  ('', 'xx', False, None), ('de', None, True, None), ('', None, False, 'ko'),
                                  ('', 'de', False, 'fr')]:
        headers = {'Accept-Language': h} if h else {}
        if key:
            headers['X-Api-Key'] = 'k'
        path = '/' + ('?lang=' + args if args is not None else '')
        with app.test_request_context(path, headers=headers) as ctx:
            if url:
                ctx.request.environ[i18n.URL_LOCALE_KEY] = url
            got = i18n.resolve_tag(i18n.normalize(saved) or '')
        resolve.append({'accept': h, 'saved': saved, 'lang': args, 'apikey': key, 'url': url, 'tag': got})

HREFS = []
for path in ('/', '/login', '//setup', '/a b/é'):
    for query in ('', 'lang=de', 'a=1&lang=de&b=2', 'b=2&a=1&b=3&lang=x&lang=y', 'next=%2Froutes%3Fx%3D1%26y&x', '&&=v&k=',
                  'q=a+b%20c~*()%C3%A9', 'bad=%C3%28%ff&half=%E2%82&pct=%zz%4', 'e=\u00e9', '%6Cang=de&L=1', 'x=%11%1G'):
        for tag, base in (('', ''), ('de', ''), ('pt-BR', '/tm')):
            with app.test_request_context('/', environ_overrides={'PATH_INFO': path.encode().decode('latin1'),
                                                                'QUERY_STRING': query.encode().decode('latin1')}):
                HREFS.append({'tag': tag, 'base': base, 'path': path, 'query': query, 'href': i18n.language_href(tag, base)})

text = json.dumps({'hrefs': HREFS, 'compiled': compiled, 'tags': tags, 'catalogs': catalogs, 'resolve': resolve},
                  indent=1, ensure_ascii=False) + '\n'
target = HERE / 'python.json'
if '--check' in sys.argv:
    if not target.exists() or target.read_text() != text:
        sys.exit(f'{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}')
    sys.exit(0)
target.write_text(text)
if "--check" not in sys.argv:
    print(len(tags), 'tags', len(resolve), 'resolve cases')
