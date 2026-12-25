import json
import os
import sys
import unicodedata

from babel import Locale, UnknownLocaleError

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(os.path.dirname(HERE)))
OUT = os.path.join(os.path.dirname(HERE), 'languages.json')
CASES = os.path.join(HERE, 'language_options.json')
LOCALE_DIR = os.path.join(ROOT, 'locale')
DEFAULT_TAG = 'en'
SOURCE_TAG = 'en-CA'


def identifiers():
    names = [SOURCE_TAG.replace('-', '_')]
    for entry in sorted(os.listdir(LOCALE_DIR)):
        if os.path.isdir(os.path.join(LOCALE_DIR, entry)) and entry not in names:
            names.append(entry)
    return names


def first_counts(locale):
    first = {}
    for n in (*range(201), 1000, 10000, 100000, 1000000):
        first.setdefault(locale.plural_form(n), n)
    return first


def build():
    table = {}
    for identifier in identifiers():
        try:
            locale = Locale.parse(identifier)
            name = locale.get_display_name(identifier) or identifier
        except (ValueError, UnknownLocaleError):
            continue
        tag = DEFAULT_TAG if identifier == SOURCE_TAG.replace('-', '_') else identifier.replace('_', '-')
        name = name[:1].upper() + name[1:]
        plain = ''.join(ch for ch in unicodedata.normalize('NFKD', name) if not unicodedata.combining(ch))
        table[tag] = {'name': name, 'non_ascii': not plain[:1].isascii(), 'fold': plain.casefold(),
                      'rtl': locale.character_order == 'right-to-left', 'plural': first_counts(locale)}
    return json.dumps(table, ensure_ascii=False, indent=1, sort_keys=True) + '\n'


def cases():
    sys.path.insert(0, os.path.join(ROOT, 'contract', 'tools'))
    import host_v1
    host_v1.use()
    from core import i18n
    if i18n._PLURAL_SAMPLES != (*range(201), 1000, 10000, 100000, 1000000):
        sys.exit('core/i18n.py tries other counts than first_counts()')
    every = [DEFAULT_TAG] + [i.replace('_', '-') for i in identifiers()[1:]]
    sets = [
        [DEFAULT_TAG],
        every,
        [DEFAULT_TAG, 'en-GB', 'en-US'],
        [DEFAULT_TAG, 'fr', 'fr-CA', 'pt', 'pt-BR', 'zh-Hans'],
        [DEFAULT_TAG, 'ko', 'fa', 'ru', 'cs', 'de'],
        [DEFAULT_TAG, 'xx-Bogus'],
    ]
    out = []
    original = i18n.available_tags
    try:
        for tags in sets:
            i18n.available_tags = lambda locale_dir=None, t=tuple(tags): t
            out.append({'tags': tags, 'options': i18n.language_options()})
    finally:
        i18n.available_tags = original
    return json.dumps(out, ensure_ascii=False, indent=1) + '\n'


def main():
    wanted = {OUT: build(), CASES: cases()}
    if '--check' in sys.argv:
        for path, text in wanted.items():
            with open(path, encoding='utf-8') as fh:
                if fh.read() != text:
                    print(f'{os.path.basename(path)} is out of date: run python -I internal/i18n/testdata/languages.py')
                    return 1
        return 0
    for path, text in wanted.items():
        with open(path, 'w', encoding='utf-8') as fh:
            fh.write(text)
    return 0


if __name__ == '__main__':
    sys.exit(main())
