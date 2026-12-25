import json
import os
import re
import shutil
import subprocess
from html.parser import HTMLParser

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
NAME = 'a "b" <c> & \'d\''


def _read(name):
    with open(os.path.join(ROOT, 'static', 'js', name), encoding='utf-8') as fh:
        return fh.read()


def _fn(name, src):
    m = re.search(r'(function ' + name + r'\(.*?\n\})', src, re.S)
    assert m, name
    return m.group(1)


class _Page(HTMLParser):
    def __init__(self, text):
        super().__init__()
        self.found, self.text = [], ''
        self.feed(text)

    def handle_starttag(self, tag, attrs):
        self.found.append((tag, dict(attrs)))

    def handle_data(self, data):
        self.text += data


def _run(*parts):
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed')
    r = subprocess.run([node, '--input-type=module', '-e', '\n'.join(parts)], cwd=ROOT, capture_output=True, text=True)
    assert r.returncode == 0, r.stderr
    return _Page(json.loads(r.stdout))


def test_the_address_of_a_route_icon_stays_one_value():
    routes = _read('routes.js')
    for kind, url in (('url', NAME), ('slug', f'https://cdn.invalid/{NAME}.png')):
        page = _run('const window = { _showRouteIcons: true }; const _ROUTE_ICON_CDN = "https://cdn.invalid";',
                    'const _rmConfig = ' + json.dumps({'route_overrides': {'r': {
                        'icon_type': kind, 'icon_url': NAME, 'icon_slug': NAME}}}) + ';',
                    _fn('_esc', _read('core.js')), _fn('_routeIconSlug', routes), _fn('_routeIconUrl', routes),
                    _fn('_routeIconHtml', routes),
                    'console.log(JSON.stringify(_routeIconHtml({ id: "r", name: "app" })));')
        assert [tag for tag, _attrs in page.found] == ['img']
        assert page.found[0][1]['src'] == url
        assert page.found[0][1]['onerror'] == 'window.rmIconFallback(this)'


def test_a_route_card_escapes_the_icon_address():
    card = _fn('_tmRouteCard', _read('routes.js'))
    assert '<img src="${_esc(iconUrl)}"' in card


def test_file_names_of_a_commit_are_text():
    page = _run('const box = {}; const document = { getElementById: () => box }; let _gitDiffActive = 0;',
                'let _gitDiffFiles = ' + json.dumps([{'filename': 'dynamic/' + NAME}, {'filename': 'a.yml'}]) + ';',
                _fn('_esc', _read('core.js')), _fn('_renderGitDiffTabs', _read('static-config.js')),
                '_renderGitDiffTabs(); console.log(JSON.stringify(box.innerHTML));')
    assert [tag for tag, _attrs in page.found] == ['button', 'button']
    assert page.found[0][1]['title'] == 'dynamic/' + NAME
    assert set(page.found[0][1]) == {'onclick', 'id', 'title', 'class', 'style'}
    assert page.text == NAME + 'a.yml'


def test_the_last_push_is_text():
    page = _run('import { i18nPrelude } from "./scripts/i18n_test_prelude.mjs"; (0, eval)(i18nPrelude() + "Object.assign(globalThis, __tmI18n);");',
                'const box = { style: {} }; const document = { getElementById: () => box };',
                'const _gitFetch = async () => ({ json: async () => (' + json.dumps({'last_sha': NAME, 'last_push': NAME}) + ') });',
                _fn('_esc', _read('core.js')), 'async ' + _fn('loadGitStatus', _read('settings-modal.js')),
                'await loadGitStatus(); console.log(JSON.stringify(box.innerHTML));')
    assert [tag for tag, _attrs in page.found] == ['i', 'span']
    assert page.text.count(NAME) == 2


def test_only_markup_of_the_page_is_put_in_as_markup():
    raw = re.compile(r'tmHtml\((data|providerLabel|name|label)\b|<b>\$\{codeRank')
    folder = os.path.join(ROOT, 'static', 'js')
    found = [f'{name}: {m.group(0)}' for name in sorted(os.listdir(folder)) if name.endswith('.js')
             for m in raw.finditer(_read(name))]
    assert found == []


def test_names_from_traefik_are_text():
    raw = re.compile(r'>\$\{(ep|r\.namespace|proto|proto\.toUpperCase\(\))\}<|src="\$\{(?!_esc\()|d-proto-\$\{(?!_esc\()')
    found = []
    folder = os.path.join(ROOT, 'static', 'js')
    for name in sorted(os.listdir(folder)):
        if name.endswith('.js'):
            found += [f'{name}: {m.group(0)}' for m in raw.finditer(_read(name))]
    assert found == []
