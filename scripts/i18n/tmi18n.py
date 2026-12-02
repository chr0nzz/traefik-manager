import copy
import html
import io
import json
import os
import re
import shutil
import subprocess
import tempfile
import unicodedata
from dataclasses import dataclass
from gettext import GNUTranslations, c2py

from babel import Locale, UnknownLocaleError
from babel.messages.catalog import Catalog
from babel.messages.extract import extract_from_dir
from babel.messages.mofile import write_mo
from babel.messages.plurals import PLURALS
from babel.messages.pofile import read_po, write_po

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
LOCALE_DIR = os.path.join(ROOT, 'locale')
POT_PATH = os.path.join(LOCALE_DIR, 'messages.pot')
JS_EXTRACTOR = os.path.join(ROOT, 'scripts', 'i18n', 'extract_js.mjs')

PROJECT = 'Traefik Manager'
BROWSER_MARK = 'Used in the browser'
BUGS_ADDRESS = 'https://github.com/chr0nzz/tm-locale/issues'
STARTER_LOCALES = ('de', 'fr', 'es', 'zh_Hans', 'ru')
WRAP_WIDTH = 79
PLURAL_FORMS_RE = re.compile(r'nplurals\s*=\s*(\d+)\s*;\s*plural\s*=\s*(.+?)\s*;?\s*$')
PLURAL_TOKEN_RE = re.compile(r'\d+|[A-Za-z_]+|[<>!=]=|&&|\|\||[-+*/%<>?:]')
CLDR_CATEGORIES = ('zero', 'one', 'two', 'few', 'many', 'other')

PY_KEYWORDS = {
    '_': None,
    'gettext': None,
    'ngettext': (1, 2),
    'pgettext': ((1, 'c'), 2),
    'npgettext': ((1, 'c'), 2, 3),
    'lazy_gettext': None,
    'lazy_ngettext': (1, 2),
    'lazy_pgettext': ((1, 'c'), 2),
}
METHOD_MAP = [
    ('app.py', 'python'),
    ('core/**.py', 'python'),
    ('templates/**.html', 'jinja2'),
]

POFILTER_TESTS = ('escapes', 'newlines', 'nplurals', 'printf', 'pythonbraceformat', 'variables', 'xmltags')

PRINTF_RE = re.compile(r'%(?:\((?P<name>[^)]*)\))?[#0\- +]*(?:\*|\d+)?(?:\.(?:\*|\d+))?(?P<conv>[diouxXeEfFgGcrsa%])')
BRACE_RE = re.compile(r'\{([^{}]*)\}')
IDENT_RE = re.compile(r'^[A-Za-z_][A-Za-z0-9_]*$')
TAG_RE = re.compile(r'<\s*/?\s*[A-Za-z!][^<>]*>?')
MARKUP_PIECE_RE = re.compile(r'''["']\s*/?>|=\s*["']|<\s*\{''')
CSS_RE = re.compile(r'(?i)\b(?:font|color|margin|padding|border|background|display|width|height|gap|align|justify|opacity|animation)(?:-[a-z]+)*\s*:\s*[^;\s][^;]*;')
YAML_LINE_RE = re.compile(r'(?m)^[ \t]*-?[ \t]*[A-Za-z_][\w.-]*:(?:[ \t]|$)')
URL_RE = re.compile(r'(?i)(?:\b[a-z][a-z0-9+.\-]*://[^\s<>"\']*|\bwww\.[^\s<>"\']+|\b(?:javascript|data|vbscript|file)\s*:)')
EVENT_ATTR_RE = re.compile(r'(?i)\bon[a-z]+\s*=')
RISKY_ASCII = ('"', '`', '<', '>', '\\')
FORBIDDEN_CODEPOINTS = set(range(0x202A, 0x202F)) | set(range(0x2066, 0x206A)) | {0x2028, 0x2029, 0xFEFF}
ALLOWED_FILES_RE = re.compile(r'^(?:LINGUAS|messages\.pot|[A-Za-z]{2,3}(?:_[A-Za-z0-9]+)*/LC_MESSAGES/messages\.po)$')


@dataclass(frozen=True)
class Problem:
    where: str
    message: str

    def __str__(self):
        return f'{self.where}: {self.message}'


def app_series(root=ROOT):
    with open(os.path.join(root, 'core', 'env.py'), encoding='utf-8') as fh:
        match = re.search(r'APP_VERSION\s*=\s*["\'](\d+)\.(\d+)', fh.read())
    return f'{match.group(1)}.{match.group(2)}' if match else ''


def header_comment(language=None):
    title = f'{PROJECT} interface strings, {language}.' if language else f'{PROJECT} interface strings.'
    return f'# {title}\n# This file is distributed under the same license as {PROJECT}, GPL-3.0.\n#'


def message_key(message):
    msgid = message.id
    browser = BROWSER_MARK in (message.auto_comments or [])
    if isinstance(msgid, (list, tuple)):
        return (message.context, msgid[0], msgid[1], browser)
    return (message.context, msgid, None, browser)


def message_set(catalog):
    return {message_key(m) for m in catalog if m.id}


def run_js_extractor(root=ROOT):
    node = shutil.which('node')
    if not node:
        raise RuntimeError('node is not installed; it runs scripts/i18n/extract_js.mjs')
    proc = subprocess.run([node, JS_EXTRACTOR, root],
                          cwd=root, capture_output=True, text=True, timeout=300)
    if proc.returncode != 0:
        raise RuntimeError('JS extraction failed:\n' + proc.stderr.strip())
    return json.loads(proc.stdout)


def build_template(root=ROOT):
    catalog = Catalog(project=PROJECT, version=app_series(root), msgid_bugs_address=BUGS_ADDRESS,
                      copyright_holder=f'{PROJECT} contributors', charset='utf-8', fuzzy=False)
    catalog.header_comment = header_comment()
    problems = []

    for filename, lineno, message, _comments, context in extract_from_dir(
            root, METHOD_MAP, {}, PY_KEYWORDS, (), strip_comment_tags=True):
        if isinstance(message, tuple):
            if not message[0]:
                problems.append(Problem(f'{filename}:{lineno}', 'empty message'))
                continue
            msgid = message[:2]
        else:
            if not message:
                problems.append(Problem(f'{filename}:{lineno}', 'empty message'))
                continue
            msgid = message
        _add(catalog, msgid, context, problems, f'{filename}:{lineno}')

    js = run_js_extractor(root)
    problems.extend(Problem(e.split(': ', 1)[0], e.split(': ', 1)[-1]) for e in js['errors'])
    for entry in js['messages']:
        msgid = (entry['msgid'], entry['plural']) if entry['plural'] is not None else entry['msgid']
        _add(catalog, msgid, entry['context'], problems, entry['location'], browser=True)
    return catalog, problems


def _add(catalog, msgid, context, problems, where, browser=False):
    key_id = msgid[0] if isinstance(msgid, tuple) else msgid
    existing = catalog.get(key_id, context=context)
    if existing is not None:
        old_plural = existing.id[1] if isinstance(existing.id, tuple) else None
        new_plural = msgid[1] if isinstance(msgid, tuple) else None
        if old_plural != new_plural:
            problems.append(Problem(where, f'"{key_id}" is used both with and without the plural "{new_plural or old_plural}"'))
        if browser and BROWSER_MARK not in existing.auto_comments:
            existing.auto_comments.append(BROWSER_MARK)
        return
    catalog.add(msgid, context=context, auto_comments=[BROWSER_MARK] if browser else [])


def _write(path, catalog):
    buf = io.BytesIO()
    write_po(buf, catalog, width=76, no_location=True, omit_header=False, sort_output=True,
             ignore_obsolete=True, include_previous=False)
    with open(path, 'wb') as fh:
        fh.write(buf.getvalue())


def normalize_catalogue(path, pot_path=POT_PATH):
    msgmerge = shutil.which('msgmerge')
    if not msgmerge or not os.path.isfile(pot_path):
        return False
    proc = subprocess.run([msgmerge, '--quiet', '--no-location', f'--width={WRAP_WIDTH}',
                           '--backup=none', '--update', path, pot_path],
                          capture_output=True, text=True)
    return proc.returncode == 0


SOURCE_LANGUAGE = 'en'
SPELLING_RULES = {
    'en_GB': (
        (re.compile(r'(?!(?:re|down|up|over|under|cap|super)siz)([a-z]{3,})iz(e|es|ed|ing|ation|ations|er|ers|able)'),
         r'\1is\2'),
        (re.compile(r'([a-z]+)yz(e|es|ed|ing|er|ers)'), r'\1ys\2'),
    ),
    'en_US': (
        (re.compile(r'(behavi|col|fav|hon|lab|neighb|flav|hum|rum|harb|vap|arm|endeav|sav)our([a-z]*)'), r'\1or\2'),
        (re.compile(r'(cent|met|theat|fib|calib|lit|spect|somb|meag)re(s?)'), r'\1er\2'),
        (re.compile(r'(cent|met|theat|fib|calib|lit)(?:red|ring)'), None),
        (re.compile(r'(lic|def|off|pret)ence(s?)'), r'\1ense\2'),
        (re.compile(r'(catal|anal)ogue(s?)'), r'\1og\2'),
        (re.compile(r'(cancel|label|travel|model|signal|level|fuel|counsel|marshal|tunnel|channel|total|dial|duel|'
                    r'funnel|rival|shovel|jewel)l(ed|ing|er|ers)'), r'\1\2'),
        (re.compile(r'grey(s|ed|ing|ish)?'), r'gray\1'),
        (re.compile(r'(enrol|fulfil)(s|ment|ments)?'), r'\1l\2'),
        (re.compile(r'(skil|wil)ful(ly)?'), r'\1lful\2'),
        (re.compile(r'instalment(s?)'), r'installment\1'),
    ),
}
SPELLING_WORD_RE = re.compile(r'(?<![\w./])[A-Za-z]+(?![\w/])')
SPELLING_KEEP_RES = (BRACE_RE, PRINTF_RE, URL_RE, re.compile(r'\b(?:[A-Z][A-Za-z]*-)*[A-Z][A-Za-z]* header\b'),
                     re.compile(r'(?<=[a-z,] )Authorization\b'))


def is_source_variant(identifier):
    try:
        return Locale.parse(identifier).language == SOURCE_LANGUAGE
    except (ValueError, UnknownLocaleError):
        return False


def _respell_word(word, rules):
    lower = word.lower()
    if lower != word and word[1:] != lower[1:] and not word.isupper():
        return word
    for pattern, replacement in rules:
        match = pattern.fullmatch(lower)
        if not match:
            continue
        if replacement is None:
            stem = match.group(1)
            new = stem + ('ered' if lower.endswith('red') else 'ering')
        else:
            new = match.expand(replacement)
        if word.isupper():
            return new.upper()
        return new[:1].upper() + new[1:] if word[:1].isupper() else new
    return word


def respell(text, identifier):
    rules = SPELLING_RULES.get(identifier)
    if not rules or not text:
        return text
    kept = [m.span() for keep in SPELLING_KEEP_RES for m in keep.finditer(text)]

    def swap(match):
        if any(start <= match.start() < end for start, end in kept):
            return match.group(0)
        return _respell_word(match.group(0), rules)
    return SPELLING_WORD_RE.sub(swap, text)


def _as_forms(message, texts, num_plurals):
    if isinstance(message.id, (list, tuple)):
        return tuple(texts[min(i, len(texts) - 1)] for i in range(num_plurals))
    return texts[0]


def spelling_changes(catalog, identifier):
    changes = []
    for message in catalog:
        if not message.id or message.fuzzy:
            continue
        texts = _msgid_texts(message)
        copy = _as_forms(message, texts, catalog.num_plurals)
        respelled = _as_forms(message, [respell(text, identifier) for text in texts], catalog.num_plurals)
        empty = _as_forms(message, [''] * len(texts), catalog.num_plurals)
        have = tuple(message.string) if isinstance(message.string, (list, tuple)) else message.string or ''
        if any(_msgstr_forms(message)) and have != copy:
            continue
        wanted = respelled if respelled != copy else empty
        if have != wanted:
            changes.append((message, wanted))
    return changes


def leaked_spellings(catalog, identifier):
    found = []
    for message in catalog:
        if not message.id or message.fuzzy:
            continue
        texts = _msgid_texts(message)
        forms = [f for f in _msgstr_forms(message) if f]
        if not forms or not (is_source_variant(identifier) or len(texts[0].split()) > 3):
            continue
        own = {respell(text, identifier) for text in texts}
        for variant in SPELLING_RULES:
            other = {respell(text, variant) for text in texts} - set(texts) - own
            if variant != identifier and any(form in other for form in forms):
                found.append(message)
                break
    return found


def sync_spellings(catalog, identifier):
    changes = spelling_changes(catalog, identifier)
    for message, wanted in changes:
        message.string = wanted
    return len(changes)


def read_catalog(path, locale=None):
    with open(path, 'rb') as fh:
        return read_po(fh, locale=locale, abort_invalid=True)


def po_paths(locale_dir=LOCALE_DIR):
    out = {}
    if not os.path.isdir(locale_dir):
        return out
    for name in sorted(os.listdir(locale_dir)):
        path = os.path.join(locale_dir, name, 'LC_MESSAGES', 'messages.po')
        if os.path.isfile(path):
            out[name] = path
    return out


def update_catalogues(root=ROOT, init=()):
    template, problems = build_template(root)
    if problems:
        return problems
    locale_dir = os.path.join(root, 'locale')
    pot_path = os.path.join(locale_dir, 'messages.pot')
    os.makedirs(locale_dir, exist_ok=True)
    current = read_catalog(pot_path) if os.path.isfile(pot_path) else None
    if current is None or message_set(current) != message_set(template) or current.project != PROJECT:
        _write(pot_path, template)

    paths = po_paths(locale_dir)
    for identifier in init:
        if identifier in paths:
            continue
        Locale.parse(identifier)
        path = os.path.join(locale_dir, identifier, 'LC_MESSAGES', 'messages.po')
        os.makedirs(os.path.dirname(path), exist_ok=True)
        catalog = Catalog(locale=identifier, project=PROJECT, version=app_series(root),
                          msgid_bugs_address=BUGS_ADDRESS, copyright_holder=f'{PROJECT} contributors',
                          charset='utf-8', fuzzy=False)
        catalog.update(template, no_fuzzy_matching=True)
        catalog.header_comment = header_comment(Locale.parse(identifier).english_name)
        _write(path, catalog)
        normalize_catalogue(path, pot_path)
        paths[identifier] = path

    for identifier, path in paths.items():
        catalog = read_catalog(path, locale=identifier)
        needs_header = (catalog.project != PROJECT or catalog.msgid_bugs_address != BUGS_ADDRESS
                        or 'PROJECT' in catalog.header_comment or 'FIRST AUTHOR' in catalog.header_comment)
        variant = is_source_variant(identifier)
        if message_set(catalog) == message_set(template) and not needs_header and not (variant and spelling_changes(catalog, identifier)):
            continue
        catalog.update(copy.deepcopy(template), no_fuzzy_matching=True, update_header_comment=False)
        catalog.project = PROJECT
        catalog.version = app_series(root)
        catalog.msgid_bugs_address = BUGS_ADDRESS
        catalog.copyright_holder = f'{PROJECT} contributors'
        catalog.header_comment = header_comment(Locale.parse(identifier).english_name)
        if variant:
            sync_spellings(catalog, identifier)
        _write(path, catalog)
        normalize_catalogue(path, pot_path)
    return []


def placeholders(text, brace_style=None):
    named, positional, braces = [], [], []
    for m in BRACE_RE.finditer(text):
        braces.append(m.group(1))
    for m in PRINTF_RE.finditer(text):
        if m.group('conv') == '%':
            continue
        if m.group('name') is not None:
            named.append(m.group(0))
        else:
            positional.append(m.group(0))
    if brace_style is None:
        brace_style = bool(braces) and not named
    if brace_style:
        positional = []
    return named, positional, braces


def _msgstr_forms(message):
    if isinstance(message.string, (list, tuple)):
        return list(message.string)
    return [message.string]


def _msgid_texts(message):
    return list(message.id) if isinstance(message.id, (list, tuple)) else [message.id]


def check_message(message, num_plurals, where):
    problems = []
    ids = _msgid_texts(message)
    forms = _msgstr_forms(message)
    source = '\n'.join(ids)
    label = f'{where} "{ids[0][:60]}"'

    if not any(forms):
        return problems
    if isinstance(message.id, (list, tuple)):
        if len(forms) != num_plurals:
            problems.append(Problem(label, f'has {len(forms)} plural forms, the language needs {num_plurals}'))
        if not all(forms):
            problems.append(Problem(label, 'fills some plural forms and leaves others empty'))

    src_named, src_positional, src_braces = set(), [], set()
    for text in ids:
        n, p, b = placeholders(text)
        src_named.update(n)
        src_positional = src_positional or p
        src_braces.update(b)
    brace_style = bool(src_braces) and not src_named

    for form in forms:
        if not form:
            continue
        named, positional, braces = placeholders(form, brace_style)
        for brace in braces:
            if not IDENT_RE.match(brace):
                problems.append(Problem(label, f'unsafe placeholder {{{brace}}}, only {{name}} is allowed'))
        extra_named = set(named) - src_named
        if extra_named:
            problems.append(Problem(label, 'adds or changes placeholders ' + ', '.join(sorted(extra_named))))
        extra_braces = set(braces) - src_braces
        if extra_braces:
            problems.append(Problem(label, 'adds placeholders ' + ', '.join(sorted('{' + b + '}' for b in extra_braces))))
        if positional != src_positional:
            problems.append(Problem(label, f'positional placeholders {positional} differ from the source {src_positional}'))
        if not isinstance(message.id, (list, tuple)):
            missing = (src_named - set(named)) | {'{' + b + '}' for b in src_braces - set(braces)}
            if missing:
                problems.append(Problem(label, 'drops placeholders ' + ', '.join(sorted(missing))))

        for ch in RISKY_ASCII:
            if form.count(ch) > max(t.count(ch) for t in ids):
                problems.append(Problem(label, f'adds the character {ch!r}, which could change markup or code around the text'))
        if '%' in form and '%' not in source:
            problems.append(Problem(label, "adds a '%' sign the source does not have, which breaks the page where the text is formatted"))
        if sorted(t.lower() for t in TAG_RE.findall(form)) != sorted(t.lower() for t in TAG_RE.findall(source)) and TAG_RE.search(form):
            problems.append(Problem(label, 'adds or changes HTML markup'))
        for url in URL_RE.findall(form):
            if url not in source:
                problems.append(Problem(label, f'adds a link or scheme not in the source: {url}'))
        if EVENT_ATTR_RE.search(form) and not EVENT_ATTR_RE.search(source):
            problems.append(Problem(label, 'contains an HTML event handler'))
        for ch in form:
            cp = ord(ch)
            if cp in FORBIDDEN_CODEPOINTS:
                problems.append(Problem(label, f'contains the invisible control character U+{cp:04X}'))
                break
            if unicodedata.category(ch) == 'Cc' and ch not in '\n\t':
                problems.append(Problem(label, f'contains the control character U+{cp:04X}'))
                break
        if form.count('\n') not in {t.count('\n') for t in ids}:
            problems.append(Problem(label, 'has a different number of line breaks than the source'))
        if '\t' in form and '\t' not in source:
            problems.append(Problem(label, 'adds a tab character'))
        if (form[:1].isspace(), form[-1:].isspace()) not in {(t[:1].isspace(), t[-1:].isspace()) for t in ids}:
            problems.append(Problem(label, 'leading or trailing whitespace differs from the source'))
        if len(form) > 4 * max(len(t) for t in ids) + 40:
            problems.append(Problem(label, f'is {len(form)} characters, far longer than the source'))
    return problems


def check_template(template, where='locale/messages.pot'):
    problems = []
    for message in template:
        if not message.id:
            continue
        for text in _msgid_texts(message):
            label = f'{where} "{text[:60]}"'
            if TAG_RE.search(text) or MARKUP_PIECE_RE.search(text):
                problems.append(Problem(label, 'source strings must not contain HTML; keep markup outside the translated text'))
            if len(YAML_LINE_RE.findall(text)) >= 2:
                problems.append(Problem(label, 'source strings must not contain configuration; keep YAML and code samples untranslated'))
            if CSS_RE.search(text):
                problems.append(Problem(label, 'source strings must not contain CSS; keep styles outside the translated text'))
            for brace in BRACE_RE.findall(text):
                if not IDENT_RE.match(brace):
                    problems.append(Problem(label, f'placeholder {{{brace}}} must be a plain name'))
            named, positional, braces = placeholders(text)
            if positional and (named or braces or len(positional) > 1):
                problems.append(Problem(label, 'use named placeholders so translators can reorder them'))
        if message.context is not None and not message.context.strip():
            problems.append(Problem(f'{where} "{_msgid_texts(message)[0][:60]}"', 'empty context'))
    return problems


def same_plural_rule(actual, expected):
    if actual == expected:
        return True
    mine, theirs = PLURAL_FORMS_RE.match(actual or ''), PLURAL_FORMS_RE.match(expected or '')
    if not mine or not theirs or mine.group(1) != theirs.group(1):
        return False
    if PLURAL_TOKEN_RE.findall(mine.group(2)) != PLURAL_TOKEN_RE.findall(theirs.group(2)):
        return False
    try:
        got, want = c2py(mine.group(2)), c2py(theirs.group(2))
    except ValueError:
        return False
    return all(got(n) == want(n) for n in range(201))


def matches_browser_plurals(actual, identifier):
    mine = PLURAL_FORMS_RE.match(actual or '')
    if not mine:
        return False
    tokens = PLURAL_TOKEN_RE.findall(mine.group(2))
    if not any(tokens == PLURAL_TOKEN_RE.findall(rule) for _, rule in PLURALS.values()):
        return False
    try:
        cldr = Locale.parse(identifier).plural_form
        got = c2py(mine.group(2))
    except (ValueError, UnknownLocaleError):
        return False
    categories = [cldr(n) for n in range(201)]
    forms = sorted(set(categories), key=CLDR_CATEGORIES.index)
    if int(mine.group(1)) != len(forms):
        return False
    return all(got(n) == forms.index(category) for n, category in enumerate(categories))


def check_catalogue(path, identifier, template=None):
    rel = os.path.relpath(path, ROOT)
    problems = []
    try:
        catalog = read_catalog(path, locale=identifier)
    except Exception as exc:
        return [Problem(rel, f'cannot be read: {exc}')]

    expected = Catalog(locale=identifier)
    if str(catalog.locale) != identifier:
        problems.append(Problem(rel, f'Language header is {catalog.locale}, expected {identifier}'))
    plural_rule_ok = (same_plural_rule(catalog.plural_forms, expected.plural_forms)
                      or matches_browser_plurals(catalog.plural_forms, identifier))
    if not plural_rule_ok:
        problems.append(Problem(rel, f'Plural-Forms is "{catalog.plural_forms}", expected "{expected.plural_forms}"'))
    num_plurals = catalog.num_plurals if plural_rule_ok else expected.num_plurals
    content_type = dict(catalog.mime_headers).get('Content-Type', '')
    if 'charset=utf-8' not in content_type.lower():
        problems.append(Problem(rel, 'must be UTF-8'))

    for message in catalog:
        if not message.id or message.fuzzy:
            continue
        problems.extend(check_message(message, num_plurals, rel))
    for message in leaked_spellings(catalog, identifier):
        problems.append(Problem(rel, f'"{_msgid_texts(message)[0][:60]}" holds the spelling of another English catalogue'))

    if template is not None:
        have, want = message_set(catalog), message_set(template)
        for context, msgid, _plural, _browser in sorted(have - want, key=str):
            problems.append(Problem(rel, f'"{msgid[:60]}" is not in messages.pot'))
        missing = want - have
        if missing:
            problems.append(Problem(rel, f'{len(missing)} strings from messages.pot are missing; run make i18n-extract'))
        unspelled = [m for m, wanted in spelling_changes(catalog, identifier)
                     if any(wanted if isinstance(wanted, tuple) else [wanted])] if is_source_variant(identifier) else []
        if unspelled:
            problems.append(Problem(rel, f'{len(unspelled)} strings are missing their {identifier} spelling; '
                                         'run make i18n-extract'))
    return problems


def check_compiles(path, identifier):
    rel = os.path.relpath(path, ROOT)
    catalog = read_catalog(path, locale=identifier)
    buf = io.BytesIO()
    try:
        write_mo(buf, catalog, use_fuzzy=False)
        buf.seek(0)
        translations = GNUTranslations(buf)
    except Exception as exc:
        return [Problem(rel, f'does not compile: {exc}')]
    problems = []
    for message in catalog:
        if not message.id or message.fuzzy or not message.string or isinstance(message.id, (list, tuple)):
            continue
        got = translations.pgettext(message.context, message.id) if message.context else translations.gettext(message.id)
        if got != message.string:
            problems.append(Problem(rel, f'"{message.id[:60]}" does not survive compiling'))
    return problems


def check_layout(root=ROOT):
    problems = []
    locale_dir = os.path.join(root, 'locale')
    for dirpath, _dirs, files in os.walk(locale_dir):
        for name in files:
            if name.endswith('.mo'):
                continue
            rel = os.path.relpath(os.path.join(dirpath, name), locale_dir).replace(os.sep, '/')
            if not ALLOWED_FILES_RE.match(rel):
                problems.append(Problem(f'locale/{rel}', 'unexpected file; only LINGUAS, messages.pot and <locale>/LC_MESSAGES/messages.po belong here'))
    for identifier in po_paths(locale_dir):
        try:
            parsed = Locale.parse(identifier)
        except (ValueError, UnknownLocaleError):
            problems.append(Problem(f'locale/{identifier}', 'is not a known locale'))
            continue
        if str(parsed) != identifier:
            problems.append(Problem(f'locale/{identifier}', f'should be named {parsed}'))
    linguas = os.path.join(locale_dir, 'LINGUAS')
    if os.path.isfile(linguas):
        seen = set()
        with open(linguas, encoding='utf-8') as fh:
            for lineno, line in enumerate(fh, 1):
                for name in line.split('#', 1)[0].split():
                    if name in seen:
                        problems.append(Problem(f'locale/LINGUAS:{lineno}', f'{name} is listed twice'))
                    seen.add(name)
                    if name not in po_paths(locale_dir):
                        problems.append(Problem(f'locale/LINGUAS:{lineno}', f'{name} has no catalogue'))
    return problems


def _files(root, rel_dirs, suffixes):
    for rel in rel_dirs:
        base = os.path.join(root, rel)
        if os.path.isfile(base):
            yield base
            continue
        for dirpath, _dirs, files in os.walk(base):
            for name in sorted(files):
                if name.endswith(suffixes):
                    yield os.path.join(dirpath, name)


GETTEXT_CALL = r'\b(?:_|gettext|ngettext|pgettext|npgettext|lazy_gettext|lazy_ngettext|lazy_pgettext)\('
CODE_RULES = (
    (('app.py', 'core'), ('.py',), re.compile(GETTEXT_CALL + r'\s*[fF][rRbB]?["\']'),
     'f-string inside a gettext call cannot be extracted or translated'),
    (('app.py', 'core'), ('.py',), re.compile(GETTEXT_CALL + r'[^\n]*\)\s*\.format\('),
     'str.format on a translated string lets a translation read object attributes; use named %(x)s placeholders'),
    (('app.py', 'core'), ('.py',), re.compile(r'\bMarkup\(\s*' + GETTEXT_CALL[2:]),
     'Markup() on a translated string trusts the translation as HTML'),
    (('templates',), ('.html',), re.compile(r'\{\{[^}]*' + GETTEXT_CALL + r'[^}]*\|\s*safe\b'),
     'a translated string piped through |safe is rendered as HTML'),
    (('templates',), ('.html',), re.compile(r'\{%-?\s*trans\b[^%]*\|\s*safe\b'),
     'a trans block variable piped through |safe is rendered as HTML'),
    (('templates',), ('.html',), re.compile(r'\{%-?\s*autoescape\s+false'),
     'autoescape false would render translations as HTML'),
)


def check_code(root=ROOT):
    problems = []
    for dirs, suffixes, pattern, message in CODE_RULES:
        for path in _files(root, dirs, suffixes):
            with open(path, encoding='utf-8') as fh:
                for lineno, line in enumerate(fh, 1):
                    if pattern.search(line):
                        problems.append(Problem(f'{os.path.relpath(path, root)}:{lineno}', message))
    return problems


def check_dockerfile(root=ROOT):
    problems = []
    for rel in ('Dockerfile', os.path.join('scripts', 'setup-assets.sh')):
        with open(os.path.join(root, rel), encoding='utf-8') as fh:
            lines = [ln.strip() for ln in fh]
        compile_lines = [ln for ln in lines if re.search(r'(?i)pybabel\S*\s+compile\b', ln)]
        if not compile_lines:
            problems.append(Problem(rel, 'must compile the catalogues with pybabel compile'))
        for line in compile_lines:
            if '--use-fuzzy' in line or re.search(r'\s-f\b', line):
                problems.append(Problem(rel, 'must not compile fuzzy translations, they are unreviewed'))
    return problems


def run_external(paths, require=False):
    problems = []
    msgfmt = shutil.which('msgfmt')
    pofilter = shutil.which('pofilter')
    if require:
        if not msgfmt:
            problems.append(Problem('tools', 'msgfmt is not installed (apt install gettext)'))
        if not pofilter:
            problems.append(Problem('tools', 'pofilter is not installed (pip install translate-toolkit)'))
    for identifier, path in paths.items():
        rel = os.path.relpath(path, ROOT)
        if msgfmt:
            proc = subprocess.run([msgfmt, '--check-format', '--check-header', '-o', os.devnull, path],
                                  capture_output=True, text=True)
            if proc.returncode != 0:
                problems.append(Problem(rel, 'msgfmt: ' + proc.stderr.strip()))
        if pofilter:
            with tempfile.TemporaryDirectory() as tmp:
                out = os.path.join(tmp, 'out.po')
                args = [pofilter, '--progress=none', '--nofuzzy']
                for test in POFILTER_TESTS:
                    args += ['-t', test]
                subprocess.run(args + [path, out], capture_output=True, text=True)
                if os.path.isfile(out):
                    flagged = [m for m in read_catalog(out) if m.id]
                    for m in flagged:
                        note = ' '.join(c for c in m.auto_comments + m.user_comments if 'pofilter' in c.lower() or '(' in c)
                        problems.append(Problem(rel, f'pofilter: "{_msgid_texts(m)[0][:60]}" {note}'.strip()))
    return problems


def check_all(root=ROOT, require_tools=False, extract=True):
    problems = []
    problems.extend(check_layout(root))
    problems.extend(check_code(root))
    problems.extend(check_untranslated(root))
    problems.extend(check_dockerfile(root))

    locale_dir = os.path.join(root, 'locale')
    pot_path = os.path.join(locale_dir, 'messages.pot')
    template = None
    if not os.path.isfile(pot_path):
        problems.append(Problem('locale/messages.pot', 'missing; run make i18n-extract'))
    else:
        template = read_catalog(pot_path)
        problems.extend(check_template(template))

    if extract:
        fresh, extract_problems = build_template(root)
        problems.extend(extract_problems)
        if template is not None and message_set(fresh) != message_set(template):
            added = len(message_set(fresh) - message_set(template))
            removed = len(message_set(template) - message_set(fresh))
            problems.append(Problem('locale/messages.pot',
                                    f'is stale ({added} new, {removed} removed strings); run make i18n-extract and commit'))

    paths = po_paths(locale_dir)
    for identifier, path in paths.items():
        problems.extend(check_catalogue(path, identifier, template))
        problems.extend(check_compiles(path, identifier))
    problems.extend(run_external(paths, require=require_tools))
    return problems


VOID_TAGS = {'area', 'base', 'br', 'col', 'embed', 'hr', 'img', 'input', 'link', 'meta', 'source', 'track', 'wbr'}
UNTRANSLATED_SKIP_TAGS = {'script', 'style', 'code', 'pre', 'kbd', 'textarea', 'svg', 'samp', 'var'}
TRANSLATABLE_ATTRS = ('title', 'placeholder', 'aria-label', 'alt', 'data-tip', 'data-note')
LETTER_RE = re.compile(r'[^\W\d_]', re.UNICODE)
LITERAL_WORDS = {
    'traefik', 'traefik manager', 'manager', 'crowdsec', 'docker', 'podman', 'kubernetes', 'unraid', "let's encrypt",
    'cloudflare', 'weblate', 'github', 'tma', 'http', 'https', 'tcp', 'udp', 'tls', 'api', 'oidc', 'sso', 'yaml', 'json',
    'ip', 'ipv4', 'ipv6', 'dns', 'acme', 'url', 'uri', 'id', 'ms', 's', 'kb', 'mb', 'gb', 'ok', 'discord', 'slack', 'ntfy',
    'gotify', 'pushover', 'pushbullet', 'telegram', 'swarm', 'nomad', 'ecs', 'consul', 'consul catalog', 'consul kv',
    'redis', 'etcd', 'zookeeper', 'mtls', 'h2c', 'grpc', 'grpc-web', 'lapi', 'geoip', 'maxmind', 'db-ip', 'totp', '2fa',
    'cidr', 'sni', 'alpn', 'pwa', 'authelia', 'authentik', 'keycloak', 'pocket id', 'x-forwarded-for', 'cors', 'hsts',
    'csp', 'ws', 'wss', 'sse',
}
CODE_LIKE_RE = re.compile(
    r'(^[\w.-]+\.(ya?ml|json|toml|conf|mmdb|pem|crt|key|log|sh|py|go)$)|://|^/[\w/.-]*$|^[A-Z][A-Z0-9_]{2,}$'
    r'|^[a-z]+[A-Z]\w*$|^[\w-]+\.[\w-]+\.[\w.-]+$|^\$|^--?[a-z]|^[a-z_]+=|@[a-z]+$|^[a-z0-9_]+\([^)]*\)$|^v?\d+(\.\d+)+$')
HINT_WORDS = ('optional', 'required', 'none', 'auto', 'search')
TEMPLATE_TOKEN_RE = re.compile(r'\{\{|\{%|\{#|<!--|<[A-Za-z/!]')
ATTR_VALUE_RE = re.compile(r'([A-Za-z_:][\w:.-]*)\s*=\s*("([^"]*)"|\'([^\']*)\')')


def is_literal(text):
    t = ' '.join(text.split()).strip(' .:,;!?()[]-/·•|+#*"\'')
    if not t or not LETTER_RE.search(t):
        return True
    low = t.lower()
    if low in LITERAL_WORDS:
        return True
    parts = [p for p in re.split(r'[\s/,+&|·•()]+', low) if p]
    if parts and all(p in LITERAL_WORDS or not LETTER_RE.search(p) or re.fullmatch(r'v?\d[\w.]*', p) for p in parts):
        return True
    if CODE_LIKE_RE.search(t):
        return True
    items = [x.strip() for x in t.split(',')]
    if len(items) > 1 and all(re.fullmatch(r'[a-z0-9._@*-]+', x) for x in items):
        return True
    if re.fullmatch(r'[a-z0-9]+(?:-[a-z0-9]+)+', t) or re.fullmatch(r'[\w-]+\.(?:dev|com|net|org|io|xyz|sh|st|app)', t):
        return True
    if '{' in t and '}' in t:
        return True
    if re.fullmatch(r'[a-z0-9]+[_./][\w./-]*', t) or re.fullmatch(r'[a-z0-9_]+\.\.\.', t):
        return True
    if re.match(r'(?:cscli|docker|podman|tm|git|curl|sudo|flask|openssl|htpasswd)\s', t):
        return True
    if re.fullmatch(r'[a-z]+(?:\([a-z-]+\))?: [a-z ]+', t):
        return True
    return False


def _scan_tag(src, i):
    j, n, quote = i + 1, len(src), None
    while j < n:
        for opener, closer in (('{{', '}}'), ('{%', '%}')):
            if src.startswith(opener, j):
                k = src.find(closer, j)
                j = k + 2 if k != -1 else n
                break
        else:
            c = src[j]
            if quote:
                if c == quote:
                    quote = None
            elif c in '"\'':
                quote = c
            elif c == '>':
                return j + 1
            j += 1
    return n


def template_tokens(src):
    tokens, i, n = [], 0, len(src)
    while i < n:
        m = TEMPLATE_TOKEN_RE.search(src, i)
        if not m:
            tokens.append(('text', src[i:]))
            break
        if m.start() > i:
            tokens.append(('text', src[i:m.start()]))
        s, opener = m.start(), m.group(0)
        closers = {'{{': ('expr', '}}'), '{%': ('stmt', '%}'), '{#': ('comment', '#}'), '<!--': ('comment', '-->')}
        if opener in closers:
            kind, closer = closers[opener]
            e = src.find(closer, s)
            e = n if e == -1 else e + len(closer)
            tokens.append((kind, src[s:e]))
        else:
            e = _scan_tag(src, s)
            tag = src[s:e]
            name = re.match(r'<\s*(/?)\s*([A-Za-z][\w:-]*)', tag)
            if name and not name.group(1) and name.group(2).lower() in ('script', 'style'):
                close = re.compile(r'</\s*' + name.group(2) + r'\s*>', re.I).search(src, e)
                e = close.end() if close else n
                tokens.append(('raw', src[s:e]))
            else:
                tokens.append(('tag', tag))
        i = e
    return tokens


def _tag_parts(tag):
    m = re.match(r'<\s*(/?)\s*([A-Za-z][\w:-]*)', tag)
    if not m:
        return None, False, False
    return m.group(2).lower(), bool(m.group(1)), tag.rstrip('>').rstrip().endswith('/')


def _attr(tag, name):
    for m in ATTR_VALUE_RE.finditer(tag):
        if m.group(1).lower() == name:
            return m.group(3) if m.group(3) is not None else m.group(4)
    return None


def _exempt(stack, attrs=False):
    for name, tag in stack:
        cls = _attr(tag, 'class') or ''
        if 'notranslate' in cls or (_attr(tag, 'translate') or '').lower() == 'no':
            return True
        if attrs:
            if name in ('script', 'style', 'svg'):
                return True
        elif name in UNTRANSLATED_SKIP_TAGS or 'font-mono' in cls:
            return True
    return False


def untranslated_in(src, where):
    problems = []
    stack = []
    line = 1
    for kind, val in template_tokens(src):
        if kind == 'tag':
            name, closing, selfclose = _tag_parts(val)
            if name and not closing and not _exempt(stack + [(name, val)], attrs=True):
                for m in ATTR_VALUE_RE.finditer(val):
                    attr, value = m.group(1).lower(), m.group(3) if m.group(3) is not None else m.group(4)
                    if attr not in TRANSLATABLE_ATTRS or '{{' in value or '{%' in value:
                        continue
                    if attr == 'placeholder' and _exempt(stack + [(name, val)]):
                        continue
                    if not LETTER_RE.search(value) or is_literal(value):
                        continue
                    if attr == 'placeholder' and re.fullmatch(r'[a-z][a-z0-9]*', value.strip()) and value.strip() not in HINT_WORDS:
                        continue
                    problems.append(Problem(f'{where}:{line}', f'{attr}="{value[:60]}" is not marked for translation'))
            if name:
                if closing:
                    for k in range(len(stack) - 1, -1, -1):
                        if stack[k][0] == name:
                            del stack[k:]
                            break
                elif name not in VOID_TAGS and not selfclose:
                    stack.append((name, val))
        elif kind == 'text' and not _exempt(stack):
            text = ' '.join(val.split())
            if LETTER_RE.search(text) and not is_literal(html.unescape(text)):
                problems.append(Problem(f'{where}:{line}', f'"{text[:60]}" is not marked for translation'))
        line += val.count('\n')
    return problems


def check_untranslated(root=ROOT):
    problems = []
    for path in _files(root, ('templates',), ('.html',)):
        with open(path, encoding='utf-8') as fh:
            problems.extend(untranslated_in(fh.read(), os.path.relpath(path, root)))
    return problems
