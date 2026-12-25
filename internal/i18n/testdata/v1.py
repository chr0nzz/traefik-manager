import json
import logging
import os
import re
import shutil
import sys
import tempfile
from pathlib import Path

logging.disable(logging.CRITICAL)
sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parents[3]
TMP = Path(tempfile.mkdtemp(prefix='tm-i18n-'))
os.environ['SETTINGS_PATH'] = str(TMP / 'cfg' / 'manager.yml')
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

from babel.messages.frontend import CompileCatalog  # noqa: E402
from babel.messages.pofile import read_po  # noqa: E402
from flask import Flask  # noqa: E402
from markupsafe import Markup  # noqa: E402

from core import i18n  # noqa: E402

COUNTS = [*range(0, 31), 100, 101, 102, 111, 121, 1000, 1000000]
PLACE = re.compile(r'%\((\w+)\)[#0\- +]*\d*(?:\.\d+)?([a-zA-Z])')
VALUES = {'d': 7, 'i': 7, 'f': 1.5}
HOSTILE = '<b title=\'x\'>"&amp;'


def compiled(source):
    target = TMP / 'locale'
    shutil.copytree(source, target)
    for old in target.glob('*/LC_MESSAGES/messages.mo'):
        old.unlink()
    cmd = CompileCatalog()
    cmd.initialize_options()
    cmd.directory, cmd.domain = str(target), 'messages'
    cmd.finalize_options()
    cmd.run()
    return target


def main():
    locale = compiled(sys.argv[1])
    i18n.LOCALE_DIR = str(locale)
    with open(locale / 'messages.pot', 'rb') as fh:
        template = [m for m in read_po(fh) if m.id]
    app = Flask('v1')
    i18n.init_app(app, lambda: '')
    show = app.jinja_env.from_string('{{ _(text, **values) }}')
    show_in = app.jinja_env.from_string('{{ pgettext(ctx, text, **values) }}')
    messages = []
    for m in template:
        plural = isinstance(m.id, (list, tuple))
        texts = list(m.id) if plural else [m.id]
        entry = {'ctx': m.context, 'id': texts[0], 'plural': texts[1] if plural else None}
        if not plural and PLACE.search(texts[0] + ' ') or not plural and '%' not in texts[0]:
            entry['values'] = {name: VALUES.get(kind, HOSTILE) for name, kind in PLACE.findall(texts[0])}
        messages.append(entry)
    languages = {}
    for tag in i18n.available_tags():
        with app.test_request_context('/', environ_overrides={i18n.URL_LOCALE_KEY: tag}):
            texts, pages = [], []
            translations = i18n.get_translations()
            for m in messages:
                if m['plural'] is not None:
                    texts.append([translations.unpgettext(m['ctx'], m['id'], m['plural'], n) if m['ctx']
                                  else translations.ungettext(m['id'], m['plural'], n) for n in COUNTS])
                    pages.append(None)
                    continue
                texts.append(translations.upgettext(m['ctx'], m['id']) if m['ctx'] else translations.ugettext(m['id']))
                if 'values' not in m:
                    pages.append(None)
                    continue
                first = True
                values = {}
                for name, value in m['values'].items():
                    values[name] = Markup('<i>x</i>') if first and value == HOSTILE else value
                    first = False
                pages.append(show_in.render(ctx=m['ctx'], text=m['id'], values=values) if m['ctx']
                             else show.render(text=m['id'], values=values))
            languages[tag] = {'dir': i18n.text_direction(tag), 'client': i18n.client_catalog(tag, str(locale)),
                              'texts': texts, 'pages': pages}
    out = {'tags': list(i18n.available_tags()), 'options': i18n.language_options(), 'counts': COUNTS,
           'messages': messages, 'languages': languages}
    Path(sys.argv[2]).write_text(json.dumps(out), encoding='utf-8')


try:
    main()
finally:
    shutil.rmtree(TMP, ignore_errors=True)
