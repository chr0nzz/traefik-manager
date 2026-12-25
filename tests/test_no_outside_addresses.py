import os
import re

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OUTSIDE = r'(?:https?:)?//(?!www\.w3\.org/)[a-z0-9]'

LOADED = {
    'an element': re.compile(r'<(?:script|link|img|iframe|frame|embed|object|source|video|audio|track|input|use|image)\b[^>]*?'
                             r'\b(?:src|href|srcset|data|poster|xlink:href)\s*=\s*["\']?\s*(?=' + OUTSIDE + ')', re.I | re.S),
    'a style': re.compile(r'(?:url\(\s*["\']?|@import\s+["\']?)(?=' + OUTSIDE + ')', re.I),
    'a request': re.compile(r'\b(?:fetch|importScripts|import|Worker|SharedWorker|EventSource|WebSocket|sendBeacon|open|register|add|addAll)'
                            r'\(\s*["\'`](?=(?:https?:|wss?:)?//)', re.I),
    'a property': re.compile(r'\.(?:src|srcset|data|poster|action)\s*=\s*["\'`](?=' + OUTSIDE + ')', re.I),
    'a CDN': re.compile(r'(?:jsdelivr\.net|unpkg\.com|cdnjs\.|googleapis\.com|gstatic\.com|esm\.sh|skypack\.dev|bootstrapcdn\.com|jspm\.)', re.I),
}


def _files():
    for base in ('internal/pages/templates', 'static'):
        for folder, dirs, names in os.walk(os.path.join(ROOT, base)):
            dirs[:] = [d for d in dirs if d != 'vendor']
            for name in names:
                if name.endswith(('.html', '.js', '.css', '.json', '.svg')):
                    yield os.path.join(folder, name)


def _found(text):
    return [(what, text[max(0, m.start() - 20):m.end() + 60]) for what, rx in LOADED.items() for m in rx.finditer(text)]


def test_nothing_is_loaded_from_another_address():
    files = list(_files())
    assert len(files) > 70 and any(f.endswith('api.html') for f in files) and any(f.endswith('sw.js') for f in files)
    bad = []
    for path in files:
        with open(path, encoding='utf-8') as fh:
            bad += [f'{os.path.relpath(path, ROOT)}: {what}: {text!r}' for what, text in _found(fh.read())]
    assert not bad, 'the pages may only load files of Traefik Manager: ' + '\n'.join(bad)


@pytest.mark.parametrize('text', [
    '<script src="https://cdn.example.com/x.js"></script>', '<script\n  defer src=//cdn.example.com/x.js>', "<link rel='stylesheet' href='https://a.example/x.css'>",
    '<img alt="" src="http://a.example/x.png">', 'a { background: url(https://a.example/x.png) }', '@import "//a.example/x.css";',
    "fetch('https://a.example/x')", 'importScripts("//a.example/x.js")', "img.src = 'https://a.example/x.png'", "const A = 'https://cdn.jsdelivr.net/x'",
])
def test_the_check_sees(text):
    assert _found(text), text


@pytest.mark.parametrize('text', [
    '<a href="https://github.com/x" target="_blank">', '<input placeholder="https://example.com">', '<svg xmlns="http://www.w3.org/2000/svg">',
    "fetch('/api/x')", "url: 'https://github.com/x'", '<img src="/static/icons/icon.png">', 'url("data:image/svg+xml,%3Csvg")', "url(\"./phosphor/x.woff2\")",
])
def test_links_and_own_files_are_fine(text):
    assert not _found(text), text


def test_the_api_page_follows_the_base_path():
    with open(os.path.join(ROOT, 'static', 'api.html'), encoding='utf-8') as fh:
        page = fh.read()
    for fixed in ("url: '/static", 'src="/static', "src = '/static"):
        assert fixed not in page, fixed
    assert page.count("_base + '/") >= 3 and 'window.location.origin + _base' in page
