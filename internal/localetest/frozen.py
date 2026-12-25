import gzip
import io
import json
import sys
from pathlib import Path

from babel.messages.catalog import Catalog
from babel.messages.mofile import write_mo
from babel.messages.pofile import read_po, write_po

ROOT = Path(__file__).resolve().parents[2]
PACKED = Path(__file__).resolve().parent / 'testdata' / 'locale.json.gz'
BROWSER_MARK = 'Used in the browser'


def _key(message):
    return message.context, message.id[0] if isinstance(message.id, (list, tuple)) else message.id


def _read(path, locale=None):
    with open(path, 'rb') as fh:
        return read_po(fh, locale=locale, abort_invalid=True)


def pack(locale_dir=ROOT / 'locale'):
    template = [m for m in _read(locale_dir / 'messages.pot') if m.id]
    languages = {}
    for path in sorted(locale_dir.glob('*/LC_MESSAGES/messages.po')):
        name = path.parent.parent.name
        catalog = _read(path, name)
        texts = {_key(m): m.string for m in catalog if m.id and not m.fuzzy and m.string}
        languages[name] = {'plural_forms': catalog.plural_forms, 'texts': [texts.get(_key(m)) for m in template]}
    return {
        'linguas': (locale_dir / 'LINGUAS').read_text(encoding='utf-8'),
        'messages': [{'ctx': m.context, 'id': m.id[0] if isinstance(m.id, (list, tuple)) else m.id,
                      'plural': m.id[1] if isinstance(m.id, (list, tuple)) else None,
                      'browser': BROWSER_MARK in m.auto_comments} for m in template],
        'languages': languages,
    }


def unpack(target):
    data = json.loads(gzip.decompress(PACKED.read_bytes()))
    target = Path(target)
    target.mkdir(parents=True)
    (target / 'LINGUAS').write_text(data['linguas'], encoding='utf-8')
    template = Catalog(charset='utf-8', fuzzy=False)
    for m in data['messages']:
        template.add(m['id'] if m['plural'] is None else (m['id'], m['plural']), context=m['ctx'],
                     auto_comments=[BROWSER_MARK] if m['browser'] else [])
    with open(target / 'messages.pot', 'wb') as fh:
        write_po(fh, template)
    for name, language in data['languages'].items():
        folder = target / name / 'LC_MESSAGES'
        folder.mkdir(parents=True)
        catalog = _empty(name, language['plural_forms'])
        for m, text in zip(data['messages'], language['texts']):
            if text:
                catalog.add(m['id'] if m['plural'] is None else (m['id'], m['plural']),
                            text if m['plural'] is None else tuple(text), context=m['ctx'])
        with open(folder / 'messages.po', 'wb') as fh:
            write_po(fh, catalog)
        with open(folder / 'messages.mo', 'wb') as fh:
            write_mo(fh, catalog)
    return target


def _empty(name, plural_forms):
    text = f'msgid ""\nmsgstr ""\n"Content-Type: text/plain; charset=utf-8\\n"\n"Plural-Forms: {plural_forms}\\n"\n'
    return read_po(io.BytesIO(text.encode()), locale=name, abort_invalid=True)


def main():
    text = json.dumps(pack(), ensure_ascii=False, separators=(',', ':'), sort_keys=True) + '\n'
    if PACKED.exists() and gzip.decompress(PACKED.read_bytes()).decode() == text:
        print('nothing changed')
        return 0
    buf = io.BytesIO()
    with gzip.GzipFile(fileobj=buf, mode='wb', compresslevel=9, mtime=0, filename='') as gz:
        gz.write(text.encode())
    PACKED.parent.mkdir(exist_ok=True)
    PACKED.write_bytes(buf.getvalue())
    print(len(buf.getvalue()), 'bytes')
    return 0


if __name__ == '__main__':
    sys.exit(main())
