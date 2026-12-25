import os
import re

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def _list_from(pattern, text, label):
    m = re.search(pattern, text, re.M)
    assert m, 'no OPTIONAL_TABS found in %s' % label
    return re.findall(r'[\'"]([a-z_]+)[\'"]', m.group(1))


def test_optional_tabs_match_between_server_and_js():
    server = _list_from(r'^var OptionalTabs = \[\]string\{(.*?)\}', _read('internal', 'settings', 'settings.go'), 'internal/settings')
    js = _list_from(r'^const OPTIONAL_TABS = \[(.*?)\];', _read('static', 'js', 'core.js'), 'static/js/core.js')
    assert server == js, (
        'internal/settings gates the server, static/js/core.js gates applyTabVisibility.\n'
        'A tab missing from the JS list is saved as enabled but its button never leaves display:none.\n'
        '  server: %s\n  js:     %s\n  only on the server: %s\n  only in js: %s'
        % (server, js, sorted(set(server) - set(js)), sorted(set(js) - set(server))))


def test_every_optional_tab_has_a_nav_entry_and_a_content_div():
    tabs = _list_from(r'^var OptionalTabs = \[\]string\{(.*?)\}', _read('internal', 'settings', 'settings.go'), 'internal/settings')
    index = _read('internal/pages/templates', 'index.html')
    includes = re.findall(r'\{\{template "tabs/([a-z_]+\.html)"', index)
    bodies = ''.join(_read('internal/pages/templates', 'tabs', f) for f in includes)

    core_js = _read('static', 'js', 'core.js')
    defs = re.search(r'^const TAB_DEFS = \[(.*?)^\];', core_js, re.M | re.S)
    assert defs, 'no TAB_DEFS found in static/js/core.js'
    nav_ids = re.findall(r"id:\s*'([a-z_]+)'", defs.group(1))

    missing_btn = [t for t in tabs if t not in nav_ids]
    missing_div = [t for t in tabs if 'id="tab-%s"' % t not in bodies + index]

    assert not missing_btn, (
        'optional tabs with no TAB_DEFS entry: %s\n'
        'buildSideNav() renders from TAB_DEFS, so these can be enabled but never appear.'
        % missing_btn)
    assert not missing_div, (
        'optional tabs with no #tab-<key> content div: %s\n'
        'switchTab() would leave every panel hidden for these.' % missing_div)
