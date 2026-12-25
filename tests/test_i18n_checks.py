import json
import os
import re
import shutil
import subprocess
import sys
import textwrap

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, os.path.join(ROOT, 'scripts', 'i18n'))

import tmi18n  # noqa: E402

DE_HEADER = textwrap.dedent('''\
    msgid ""
    msgstr ""
    "Project-Id-Version: Traefik Manager 1.15\\n"
    "Language: de\\n"
    "Plural-Forms: nplurals=2; plural=(n != 1);\\n"
    "MIME-Version: 1.0\\n"
    "Content-Type: text/plain; charset=utf-8\\n"
    "Content-Transfer-Encoding: 8bit\\n"

    ''')


def _node_ready():
    return bool(shutil.which('node')) and os.path.isdir(os.path.join(ROOT, 'scripts', 'i18n', 'node_modules', 'acorn'))


needs_node = pytest.mark.skipif(not _node_ready(), reason='node and acorn are needed for JS extraction '
                                '(make i18n-tools)')


needs_go = pytest.mark.skipif(not shutil.which('go') and not os.environ.get('CI'), reason='go is needed for the texts in Go files')


def _po(tmp_path, body, header=DE_HEADER, identifier='de'):
    path = tmp_path / identifier / 'LC_MESSAGES' / 'messages.po'
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(header + textwrap.dedent(body), encoding='utf-8')
    return str(path)


def _entry(msgid, msgstr, context=None):
    lines = []
    if context is not None:
        lines.append(f'msgctxt {json.dumps(context, ensure_ascii=False)}')
    lines.append(f'msgid {json.dumps(msgid, ensure_ascii=False)}')
    lines.append(f'msgstr {json.dumps(msgstr, ensure_ascii=False)}')
    return '\n'.join(lines) + '\n\n'


def _problems(tmp_path, *entries):
    path = _po(tmp_path, ''.join(entries))
    return [p.message for p in tmi18n.check_catalogue(path, 'de')]


def test_a_clean_translation_passes(tmp_path):
    assert _problems(tmp_path,
                     _entry('Save', 'Speichern'),
                     _entry('Remove %(name)s', '%(name)s entfernen'),
                     _entry('{n} routes selected', '{n} Routen ausgewählt'),
                     _entry("Don't", "Nicht"),
                     _entry('Down', 'Ausgefallen', context='status')) == []


@pytest.mark.parametrize('msgid, msgstr, fragment', [
    ('Save', '<img src=x onerror=alert(1)>', 'HTML'),
    ('Save', 'Speichern<script>', 'HTML'),
    ('Save', 'Speichern onmouseover=alert(1)', 'event handler'),
    ('Save', 'Speichern"', 'adds the character \'"\''),
    ('Save', 'Speichern`', "adds the character '`'"),
    ('Save', 'Speichern \\ x', 'adds the character'),
    ('Save', 'Speichern https://evil.example', 'link'),
    ('Save', 'javascript:alert(1)', 'scheme'),
    ('Save', 'data:text/html,x', 'scheme'),
    ('Save', 'www.evil.example', 'link'),
    ('Save', 'Speich‮ern', 'U+202E'),
    ('Save', 'Speich⁦ern', 'U+2066'),
    ('Save', 'Speichern %(secret)s', 'placeholders'),
    ('Remove %(name)s', '%(name)999999999s entfernen', 'placeholders'),
    ('Remove {name}', '{name.__class__} entfernen', 'unsafe placeholder'),
    ('Remove {name}', '{name} {other} entfernen', 'adds placeholders'),
    ('Remove {name}', 'Entfernen', 'drops placeholders'),
    ('Remove %(name)s', 'Entfernen', 'drops placeholders'),
    ('Copy %s to %s', '%d nach %s kopieren', 'positional'),
    ('Save', 'S' * 200, 'far longer'),
    ('Save', 'Spei\nchern', 'line breaks'),
    ('Save', ' Speichern', 'whitespace'),
    ('Save', 'Speichern\t', 'tab'),
    ('Allow encoded percent', 'Kodierte % erlauben', "adds a '%' sign"),
])
def test_hostile_or_broken_translations_are_rejected(tmp_path, msgid, msgstr, fragment):
    problems = _problems(tmp_path, _entry(msgid, msgstr))
    assert any(fragment in p for p in problems), problems


def test_percent_is_plain_text_in_brace_messages(tmp_path):
    assert _problems(tmp_path, _entry('{pct}% of that path', '{pct} % de ce chemin')) == []
    assert _problems(tmp_path, _entry('{pct}% done', '{pct} %(secret)s fertig')) != []


def test_raw_control_characters_are_rejected(tmp_path):
    problems = _problems(tmp_path, 'msgid "Save"\nmsgstr "Spei\x07chern"\n\n')
    assert any('U+0007' in p for p in problems), problems


def test_markup_already_in_the_source_may_be_kept(tmp_path):
    assert _problems(tmp_path, _entry('Use <b>{name}</b>', 'Nutze <b>{name}</b>')) == []
    assert _problems(tmp_path, _entry('Use <b>{name}</b>', 'Nutze <i>{name}</i>')) != []


def test_fuzzy_entries_are_not_checked_because_they_never_ship(tmp_path):
    body = '#, fuzzy\n' + _entry('Save', '<script>alert(1)</script>')
    assert _problems(tmp_path, body) == []


def test_plural_forms_must_be_complete(tmp_path):
    body = ('msgid "{n} route"\nmsgid_plural "{n} routes"\n'
            'msgstr[0] "{n} Route"\nmsgstr[1] ""\n\n')
    assert any('plural forms' in p for p in _problems(tmp_path, body))


def test_plural_forms_may_spell_out_one(tmp_path):
    body = ('msgid "{n} route"\nmsgid_plural "{n} routes"\n'
            'msgstr[0] "eine Route"\nmsgstr[1] "{n} Routen"\n\n')
    assert _problems(tmp_path, body) == []


def test_tampered_plural_rule_is_rejected(tmp_path):
    header = DE_HEADER.replace('nplurals=2; plural=(n != 1);', 'nplurals=2; plural=(n*n*n*n != 1);')
    path = _po(tmp_path, _entry('Save', 'Speichern'), header=header)
    assert any('Plural-Forms' in p.message for p in tmi18n.check_catalogue(path, 'de'))


def test_language_header_must_match_the_folder(tmp_path):
    header = DE_HEADER.replace('Language: de', 'Language: fr')
    path = _po(tmp_path, _entry('Save', 'Speichern'), header=header)
    assert any('Language header' in p.message for p in tmi18n.check_catalogue(path, 'de'))


def test_catalogue_must_match_the_template(tmp_path):
    from babel.messages.catalog import Catalog
    template = Catalog()
    template.add('Save')
    template.add('Cancel')
    path = _po(tmp_path, _entry('Save', 'Speichern') + _entry('Injected', 'x'))
    messages = [p.message for p in tmi18n.check_catalogue(path, 'de', template)]
    assert any('"Injected" is not in messages.pot' in m for m in messages)
    assert any('1 strings from messages.pot are missing' in m for m in messages)


def test_compiled_catalogue_round_trips(tmp_path):
    path = _po(tmp_path, _entry('Save', 'Speichern') + _entry('Down', 'Aus', context='status'))
    assert tmi18n.check_compiles(path, 'de') == []


@pytest.mark.parametrize('msgid, fragment', [
    ('Click <a href="x">here</a>', 'must not contain HTML'),
    ('Remove {name.attr}', 'plain name'),
    ('Copy %s to %s', 'named placeholders'),
    ('sig-ep-headic">', 'must not contain HTML'),
    ('<{tag} style="{st}">{inline}', 'must not contain HTML'),
    ('font-size:11px;color:var(--muted)', 'must not contain CSS'),
    ('rateLimit:\n  average: {val}\n  burst: {val2}', 'must not contain configuration'),
    ('accessLog:\n  filePath: "/logs/access.log"', 'must not contain configuration'),
])
def test_source_strings_are_checked(msgid, fragment):
    from babel.messages.catalog import Catalog
    template = Catalog()
    template.add(msgid)
    assert any(fragment in p.message for p in tmi18n.check_template(template))


def test_percent_after_a_brace_placeholder_is_allowed_in_sources():
    from babel.messages.catalog import Catalog
    template = Catalog()
    template.add('{status} on {path}, {pct}% of that path')
    assert tmi18n.check_template(template) == []


def _tree(tmp_path, files):
    for rel, text in files.items():
        path = tmp_path / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding='utf-8')
    return str(tmp_path)


def test_layout_rejects_unexpected_files_and_names(tmp_path):
    root = _tree(tmp_path, {
        'locale/LINGUAS': 'de\nde\nfr\n',
        'locale/messages.pot': '',
        'locale/de/LC_MESSAGES/messages.po': DE_HEADER,
        'locale/de/LC_MESSAGES/evil.js': 'x',
        'locale/zh_hans/LC_MESSAGES/messages.po': DE_HEADER,
        'locale/notes.txt': 'x',
    })
    messages = [str(p) for p in tmi18n.check_layout(root)]
    assert any('evil.js' in m and 'unexpected file' in m for m in messages)
    assert any('notes.txt' in m for m in messages)
    assert any('zh_hans' in m and 'should be named zh_Hans' in m for m in messages)
    assert any('de is listed twice' in m for m in messages)
    assert any('fr has no catalogue' in m for m in messages)


def test_the_image_ships_the_catalogues(tmp_path):
    root = _tree(tmp_path, {'Dockerfile': 'FROM x\nCOPY static ./static\n'})
    assert any(p.where == 'Dockerfile' for p in tmi18n.check_builds(root))
    assert tmi18n.check_builds(ROOT) == []


def test_mo_files_are_never_committed():
    tracked = subprocess.run(['git', 'ls-files', '*.mo'], cwd=ROOT, capture_output=True, text=True).stdout
    assert tracked.strip() == ''
    with open(os.path.join(ROOT, '.gitignore'), encoding='utf-8') as fh:
        assert '*.mo' in fh.read().split()


@pytest.mark.skipif(not (shutil.which('msgfmt') and shutil.which('pofilter')),
                    reason='msgfmt and pofilter are installed in CI')
def test_external_tools_flag_a_bad_catalogue(tmp_path):
    body = '#, python-format\nmsgid "Copy %(count)d files"\nmsgstr "Kopiere %(count)s Dateien"\n\n'
    path = _po(tmp_path, body)
    messages = [p.message for p in tmi18n.run_external({'de': path}, require=True)]
    assert any(m.startswith('msgfmt') for m in messages), messages
    assert any(m.startswith('pofilter') for m in messages), messages


def test_missing_tools_fail_only_when_required(monkeypatch, tmp_path):
    monkeypatch.setattr(tmi18n.shutil, 'which', lambda name: None)
    path = _po(tmp_path, _entry('Save', 'Speichern'))
    assert tmi18n.run_external({'de': path}, require=False) == []
    assert len(tmi18n.run_external({'de': path}, require=True)) == 2


def _extract_js(tmp_path, files):
    root = _tree(tmp_path, files)
    return tmi18n.run_js_extractor(root)


@needs_node
def test_js_extractor_survives_what_broke_babel(tmp_path):
    js = textwrap.dedent('''\
        function _esc(s) { return String(s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;'); }
        const re = /[/"'`]+/g;
        const x = a / b / c;
        function card(title) {
            return `<div class="x">
                <span>${_esc(title)}</span>
                ${items.map(i => `<b>${i}</b>`).join('')}
            </div>`;
        }
        // t('not a message, a comment')
        const s = "t('not a message, a string')";
        showToast(t('Route saved'));
        el.textContent = tn('{n} router', '{n} routers', count, { n: count });
        label = tc('status', 'Down');
        const tpl = t(`Plain template`);
    ''')
    result = _extract_js(tmp_path, {'static/js/a.js': js, 'internal/pages/templates/x.html': ''})
    assert result['errors'] == []
    got = {(m['context'], m['msgid'], m['plural']) for m in result['messages']}
    assert got == {
        (None, 'Route saved', None),
        (None, '{n} router', '{n} routers'),
        ('status', 'Down', None),
        (None, 'Plain template', None),
    }


@needs_node
@pytest.mark.parametrize('call, fragment', [
    ('t(name)', 'plain string literal'),
    ("t('Hello ' + name)", 'plain string literal'),
    ('t(`Hello ${name}`)', 'plain string literal'),
    ("tn('{n} x', plural, n)", 'argument 2'),
    ("tc(ctx, 'Down')", 'argument 1'),
    ("t('')", 'empty message'),
    ('t()', 'needs 1'),
])
def test_js_extractor_rejects_dynamic_messages(tmp_path, call, fragment):
    result = _extract_js(tmp_path, {'static/js/a.js': call + ';\n', 'internal/pages/templates/x.html': ''})
    assert any(fragment in e for e in result['errors']), result


@needs_node
def test_js_extractor_reads_inline_template_scripts(tmp_path):
    html = textwrap.dedent('''\
        <script type="application/json" id="i18n-catalog">{{json $.I18NCatalog}}</script>
        <script src="/static/js/core.js"></script>
        <p>{{t "Not JS"}}</p>
        <script>
            window.X = {{json $.Prefs}};
            var theme = '{{$.DefaultTheme}}' || 'dark';
            {{if $.AuthEnabled}}var on = {{if $.X}}true{{else}}false{{end}};{{end}}
            alert(t('Inline message'));
        </script>
    ''')
    result = _extract_js(tmp_path, {'static/js/.keep.js': '', 'internal/pages/templates/page.html': html})
    assert result['errors'] == []
    assert [(m['msgid'], m['location']) for m in result['messages']] == [('Inline message', 'internal/pages/templates/page.html:8')]


@needs_node
def test_js_extractor_reports_unparseable_files(tmp_path):
    result = _extract_js(tmp_path, {'static/js/a.js': 'function (\n', 'internal/pages/templates/x.html': ''})
    assert any('cannot parse' in e for e in result['errors'])


@needs_node
@needs_go
def test_repository_catalogues_pass_every_check():
    problems = tmi18n.check_all(require_tools=bool(os.environ.get('CI')))
    assert problems == [], '\n'.join(str(p) for p in problems)


WEBLATE_HEADER = DE_HEADER.replace('plural=(n != 1);', 'plural=n != 1;')


def test_the_plural_rule_weblate_writes_is_accepted(tmp_path):
    path = _po(tmp_path, _entry('Save', 'Speichern'), header=WEBLATE_HEADER)
    assert [p.message for p in tmi18n.check_catalogue(path, 'de')] == []


def test_a_plural_rule_that_picks_a_different_form_is_still_refused(tmp_path):
    path = _po(tmp_path, _entry('Save', 'Speichern'),
               header=DE_HEADER.replace('plural=(n != 1);', 'plural=(n > 1);'))
    assert any('Plural-Forms' in p.message for p in tmi18n.check_catalogue(path, 'de'))


def test_a_plural_rule_with_the_wrong_count_is_still_refused(tmp_path):
    path = _po(tmp_path, _entry('Save', 'Speichern'),
               header=DE_HEADER.replace('nplurals=2; plural=(n != 1);', 'nplurals=3; plural=(n != 1);'))
    assert any('Plural-Forms' in p.message for p in tmi18n.check_catalogue(path, 'de'))


PT_HEADER = DE_HEADER.replace('Language: de', 'Language: pt')


def test_the_plural_rule_the_browser_uses_is_accepted(tmp_path):
    path = _po(tmp_path, _entry('Save', 'Guardar'), identifier='pt',
               header=PT_HEADER.replace('plural=(n != 1);', 'plural=n > 1;'))
    assert [p.message for p in tmi18n.check_catalogue(path, 'pt')] == [], \
        'Weblate writes the CLDR rule for pt, which is what Intl.PluralRules applies in the browser'


def test_the_gettext_rule_is_still_accepted(tmp_path):
    path = _po(tmp_path, _entry('Save', 'Guardar'), identifier='pt', header=PT_HEADER)
    assert [p.message for p in tmi18n.check_catalogue(path, 'pt')] == []


@pytest.mark.parametrize('rule', ['nplurals=2; plural=(n*n > 1);', 'nplurals=2; plural=(n == 0 || n > 1);',
                                  'nplurals=3; plural=(n > 1);'])
def test_a_rule_matching_neither_is_refused(tmp_path, rule):
    path = _po(tmp_path, _entry('Save', 'Guardar'), identifier='pt',
               header=PT_HEADER.replace('nplurals=2; plural=(n != 1);', rule))
    assert any('Plural-Forms' in p.message for p in tmi18n.check_catalogue(path, 'pt'))


FA_HEADER = DE_HEADER.replace('Language: de', 'Language: fa').replace('plural=(n != 1);', 'plural=n > 1;')


def _plural_entry(one, other, forms):
    lines = [f'msgid {json.dumps(one)}', f'msgid_plural {json.dumps(other)}']
    lines += [f'msgstr[{i}] {json.dumps(f, ensure_ascii=False)}' for i, f in enumerate(forms)]
    return '\n'.join(lines) + '\n\n'


def test_the_browser_rule_sets_the_number_of_forms(tmp_path):
    path = _po(tmp_path, _plural_entry('{n} route', '{n} routes', ['{n} مسیر', '{n} مسیر']),
               identifier='fa', header=FA_HEADER)
    assert [p.message for p in tmi18n.check_catalogue(path, 'fa')] == [], \
        'Weblate writes two forms for Persian (CLDR one/other), where Babel alone would expect one'


def test_a_form_missing_under_the_browser_rule_is_still_refused(tmp_path):
    path = _po(tmp_path, _plural_entry('{n} route', '{n} routes', ['{n} مسیر']),
               identifier='fa', header=FA_HEADER)
    assert any('plural forms' in p.message for p in tmi18n.check_catalogue(path, 'fa'))


GETTEXT_PLURALS = {
    'de': 'nplurals=2; plural=n != 1;',
    'es': 'nplurals=2; plural=n != 1;',
    'fr': 'nplurals=2; plural=n > 1;',
    'zh_Hans': 'nplurals=1; plural=0;',
    'ru': ('nplurals=3; plural=n%10==1 && n%100!=11 ? 0 : '
           'n%10>=2 && n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2;'),
}


def test_the_rule_gettext_writes_is_accepted_for_every_starter_locale():
    assert set(GETTEXT_PLURALS) == set(tmi18n.STARTER_LOCALES)
    for identifier, written in GETTEXT_PLURALS.items():
        assert tmi18n.accepts_plural_rule(written, identifier), identifier


@pytest.mark.parametrize('identifier', sorted(tmi18n.GETTEXT_PLURALS))
def test_a_gettext_rule_belongs_to_its_own_language(identifier):
    written = tmi18n.GETTEXT_PLURALS[identifier]
    assert tmi18n.accepts_plural_rule(written, identifier)
    assert not tmi18n.accepts_plural_rule(written, 'zh_Hans')
    assert not tmi18n.accepts_plural_rule(written.replace('1', '2', 1), identifier)
    assert not tmi18n.accepts_plural_rule(written.replace('plural=(', 'plural=(n*n && '), identifier)


def test_ci_runs_the_translation_checks():
    from ruamel.yaml import YAML
    with open(os.path.join(ROOT, '.github', 'workflows', 'tests.yml'), encoding='utf-8') as fh:
        workflow = YAML(typ='safe').load(fh)
    jobs = workflow['jobs']
    steps = ' '.join(str(s.get('run', '')) for s in jobs['pytest']['steps'])
    with open(os.path.join(ROOT, 'Makefile'), encoding='utf-8') as fh:
        acorn = re.search(r'^ACORN_VERSION = (\d+\.\d+\.\d+)$', fh.read(), re.M).group(1)
    assert f'acorn@{acorn}' in steps and '--ignore-scripts' in steps
    assert 'scripts/i18n/check.py --require-tools' in steps
    names = [str(s.get('uses', '')) + str(s.get('run', '')) for s in jobs['pytest']['steps']]
    assert next(i for i, n in enumerate(names) if 'actions/setup-go@' in n) < next(
        i for i, n in enumerate(names) if 'scripts/i18n/check.py' in n)
    scope = jobs['weblate-scope']
    assert 'weblate' in scope['if']
    scope_run = ' '.join(str(s.get('run', '')) for s in scope['steps'])
    assert 'LC_MESSAGES/messages' in scope_run


LONG_MSGID = ('%(line_break)s⚠ A %(buffering)s/%(compress)s middleware is attached - '
              'remove it for smooth streaming and seeking.')


@pytest.mark.skipif(not shutil.which('msgmerge'), reason='gettext msgmerge is not installed')
def test_catalogues_are_wrapped_the_way_weblate_writes_them(tmp_path):
    pot = textwrap.dedent('''\
        msgid ""
        msgstr ""
        "MIME-Version: 1.0\\n"
        "Content-Type: text/plain; charset=utf-8\\n"
        "Content-Transfer-Encoding: 8bit\\n"

        msgid "%s"
        msgstr ""
        ''') % LONG_MSGID
    root = _tree(tmp_path, {
        'locale/messages.pot': pot,
        'locale/de/LC_MESSAGES/messages.po': DE_HEADER,
    })
    path = os.path.join(root, 'locale', 'de', 'LC_MESSAGES', 'messages.po')
    assert tmi18n.normalize_catalogue(path, os.path.join(root, 'locale', 'messages.pot'))
    lines = open(path, encoding='utf-8').read().splitlines()
    assert max(len(line) for line in lines) <= tmi18n.WRAP_WIDTH, \
        'Weblate rewraps at %d columns, so a wider catalogue comes back as a diff on every sync' % tmi18n.WRAP_WIDTH
    assert any(line.endswith('- remove "') for line in lines), \
        'the break must fall where gettext puts it, not where Babel does'
    assert not any('#:' in line for line in lines), 'locations stay out of the catalogues'


def test_normalising_a_catalogue_is_skipped_without_the_template(tmp_path):
    root = _tree(tmp_path, {'locale/de/LC_MESSAGES/messages.po': DE_HEADER})
    path = os.path.join(root, 'locale', 'de', 'LC_MESSAGES', 'messages.po')
    assert tmi18n.normalize_catalogue(path, os.path.join(root, 'locale', 'missing.pot')) is False
    assert open(path, encoding='utf-8').read() == DE_HEADER


def test_the_picker_shows_a_flag_or_a_globe_and_keeps_the_code_for_screen_readers():
    with open(os.path.join(ROOT, 'internal', 'pages', 'templates', 'sections', 'navbar.html'), encoding='utf-8') as fh:
        navbar = fh.read()
    assert "{{flag $.HTMLLangRegion}}" in navbar and "ph-globe" in navbar
    assert "{{flag $lang.Region}}" in navbar, 'every row in the menu needs its flag'
    assert 'class="sr-only" translate="no">{{$.HTMLLangCode}}' in navbar, \
        'the flag alone is not a label, the code stays for screen readers'


@pytest.mark.parametrize('identifier, source, expected', [
    ('en_GB', 'Optimize for streaming', 'Optimise for streaming'),
    ('en_GB', 'Git repo not initialized', 'Git repo not initialised'),
    ('en_GB', 'Visualizations', 'Visualisations'),
    ('en_GB', 'Analyze the log', 'Analyse the log'),
    ('en_GB', 'Resize the panel to any size', 'Resize the panel to any size'),
    ('en_GB', 'Emphasize the colour', 'Emphasise the colour'),
    ('en_US', 'Behaviour', 'Behavior'),
    ('en_US', 'centres it with the navigation', 'centers it with the navigation'),
    ('en_US', 'Centred and cancelled', 'Centered and canceled'),
    ('en_US', 'GPL-3.0 licence', 'GPL-3.0 license'),
    ('en_US', 'Grey catalogues', 'Gray catalogs'),
    ('en_US', 'Your hour of four colours', 'Your hour of four colors'),
    ('en_US', 'ORGANIZE THE COLOUR', 'ORGANIZE THE COLOR'),
])
def test_english_catalogues_respell_the_canadian_source(identifier, source, expected):
    assert tmi18n.respell(source, identifier) == expected


@pytest.mark.parametrize('source', [
    'Forward Authorization header',
    'Header name sanitize_headers and optimizeFor stay',
    'See https://example.com/initialize/colour',
    'Remove {summarize} and %(licence)s',
])
def test_respelling_leaves_placeholders_links_code_and_header_names_alone(source):
    assert tmi18n.respell(source, 'en_GB') == source
    assert tmi18n.respell(source, 'en_US') == source


def test_english_catalogues_hold_only_the_spellings_that_differ():
    from babel.messages.catalog import Catalog
    catalog = Catalog(locale='en_GB')
    catalog.add('Optimize for streaming')
    catalog.add('Save')
    catalog.add('Cancel', 'Cancel')
    catalog.add('Customize', 'Personalise')
    catalog.add(('{count} route', '{count} routes'), ('{count} route', '{count} routes'))
    catalog.add(('{count} visualization', '{count} visualizations'))
    catalog.add('Initialize', 'Old', flags=['fuzzy'])
    assert tmi18n.sync_spellings(catalog, 'en_GB') == 4
    assert catalog.get('Optimize for streaming').string == 'Optimise for streaming'
    assert not catalog.get('Save').string, 'a string spelled the same falls back to the source'
    assert catalog.get('Cancel').string == '', 'a copy of the source is dropped, it only costs page weight'
    assert catalog.get('Customize').string == 'Personalise', 'a translator edit must never be overwritten'
    assert tuple(catalog.get('{count} route').string) == ('', '')
    assert tuple(catalog.get('{count} visualization').string) == ('{count} visualisation', '{count} visualisations')
    assert catalog.get('Initialize').string == 'Old', 'fuzzy entries never ship, so they are left for review'
    assert tmi18n.sync_spellings(catalog, 'en_GB') == 0


def test_a_header_name_in_a_sentence_is_not_respelled():
    text = 'Records carry every header, including Authorization and Cookie'
    assert tmi18n.respell(text, 'en_GB') == text
    assert tmi18n.respell('Authorization failed', 'en_GB') == 'Authorisation failed'


def test_the_british_spelling_does_not_reach_the_other_catalogues(tmp_path, monkeypatch):
    from babel.messages.catalog import Catalog
    template = Catalog(project=tmi18n.PROJECT)
    template.add('Optimize the route for streaming media')
    monkeypatch.setattr(tmi18n, 'build_template', lambda root: (template, []))
    monkeypatch.setattr(tmi18n, 'app_series', lambda root: '1.16')
    for identifier in ('de', 'en_GB', 'en_US', 'fr'):
        path = tmp_path / 'locale' / identifier / 'LC_MESSAGES' / 'messages.po'
        path.parent.mkdir(parents=True)
        tmi18n._write(str(path), Catalog(locale=identifier, project=tmi18n.PROJECT))
    assert tmi18n.update_catalogues(str(tmp_path)) == []

    def string(identifier):
        path = tmp_path / 'locale' / identifier / 'LC_MESSAGES' / 'messages.po'
        return tmi18n.read_catalog(str(path), locale=identifier).get('Optimize the route for streaming media').string
    assert string('en_GB') == 'Optimise the route for streaming media'
    assert [string(i) for i in ('de', 'en_US', 'fr')] == ['', '', '']


@pytest.mark.parametrize('identifier,text,leaks', [
    ('fr', 'Optimise the route for streaming media', True), ('en_US', 'Optimise the route for streaming media', True),
    ('en_GB', 'Optimise the route for streaming media', False), ('fr', 'Optimiser la route', False)])
def test_the_check_finds_a_leaked_spelling(identifier, text, leaks):
    from babel.messages.catalog import Catalog
    catalog = Catalog(locale=identifier)
    catalog.add('Optimize the route for streaming media', text)
    catalog.add('Visualizations', 'Visualisations' if identifier == 'fr' else '')
    assert bool(tmi18n.leaked_spellings(catalog, identifier)) is leaks


def test_other_languages_are_not_respelled():
    assert tmi18n.is_source_variant('en_GB') and tmi18n.is_source_variant('en_US')
    assert not tmi18n.is_source_variant('de') and not tmi18n.is_source_variant('zh_Hans')


def test_a_missing_spelling_in_an_english_catalogue_fails_the_check(tmp_path):
    from babel.messages.catalog import Catalog
    template = Catalog()
    template.add('Save')
    template.add('Optimize')
    template.add('Visualize')
    header = DE_HEADER.replace('Language: de', 'Language: en_GB')
    body = _entry('Save', '') + _entry('Optimize', '') + _entry('Visualize', 'Visualise')
    path = _po(tmp_path, body, header=header, identifier='en_GB')
    messages = [p.message for p in tmi18n.check_catalogue(path, 'en_GB', template)]
    assert messages == ['1 strings are missing their en_GB spelling; run make i18n-extract']
    de = _po(tmp_path, _entry('Save', 'Speichern') + _entry('Optimize', '') + _entry('Visualize', ''))
    assert tmi18n.check_catalogue(de, 'de', template) == [], 'other languages may leave strings for translators'


def _found(*messages, errors=()):
    return {'errors': list(errors), 'messages': [
        {'context': c, 'msgid': i, 'plural': p, 'location': f'internal/a/a.go:{n}'} for n, (c, i, p) in enumerate(messages, 1)]}


def _template_with(monkeypatch, tmp_path, go, js=()):
    monkeypatch.setattr(tmi18n, 'run_go_extractor', lambda root: go)
    monkeypatch.setattr(tmi18n, 'run_js_extractor', lambda root: _found(*js))
    root = _tree(tmp_path, {'internal/version/version.go': 'package version\n\nconst App = "1.0.0"\n'})
    return tmi18n.build_template(root)


def test_texts_in_go_join_the_template_without_the_browser_mark(monkeypatch, tmp_path):
    go = _found((None, 'Shared', None), (None, 'Only Go', None), ('menu', 'Save', None), (None, '%(num)d row', '%(num)d rows'),
                (None, 'In JS too', None), errors=['internal/a/a.go:9: the text is not a constant'])
    catalog, problems = _template_with(monkeypatch, tmp_path, go, js=[(None, 'In JS too', None)])
    assert catalog.version == '1.0'
    assert tmi18n.message_set(catalog) == {
        (None, 'Shared', None, False), (None, 'Only Go', None, False), ('menu', 'Save', None, False),
        (None, '%(num)d row', '%(num)d rows', False), (None, 'In JS too', None, True)}
    assert [str(p) for p in problems] == ['internal/a/a.go:9: the text is not a constant']


def test_a_go_text_with_another_plural_is_a_problem(monkeypatch, tmp_path):
    _, problems = _template_with(monkeypatch, tmp_path, _found((None, 'Shared', 'Shares')), js=[(None, 'Shared', None)])
    assert 'both with and without the plural' in str(problems[0])


@needs_go
def test_the_go_extractor_reads_the_repository():
    found = tmi18n.run_go_extractor()
    assert found['errors'] == []
    texts = {(m['context'], m['msgid']) for m in found['messages']}
    assert {(None, 'Agent not found'), ('notification category', 'Config'), ('agent event', 'git backup'), ('check failure', 'connection timed out'),
            (None, 'Follow system'), ('tooltip', 'Navigation'), (None, 'A provider named %(name)s already exists'), (None, 'The request ended before it was done, so nothing was saved.')} <= texts
    assert len(texts) > 1500


def test_the_go_extractor_reports_code_that_does_not_build(tmp_path):
    if not shutil.which('go'):
        pytest.skip('go is not installed')
    with pytest.raises(RuntimeError, match='Go extraction failed'):
        tmi18n.run_go_extractor(_tree(tmp_path, {'internal/a/a.go': 'package a\n'}))
