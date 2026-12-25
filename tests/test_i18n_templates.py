import os
import sys

import pytest


ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, os.path.join(ROOT, 'scripts', 'i18n'))

import tmi18n  # noqa: E402


@pytest.mark.parametrize('src, expected', [
    ('<p>Save the route</p>', ['"Save the route" is not marked']),
    ('<p title="Delete this route">1</p>', ['title="Delete this route" is not marked']),
    ('<p>{{t "Save the route"}}</p>', []),
    ('<p>{{if $.X}}Save the route{{end}}</p>', ['"Save the route" is not marked']),
    ('<p title="{{tp "tooltip" "Save the route"}}">1</p>', []),
    ('<p>{{t "A %(x)s" "x" (tag "code" "{{ }}" "style_" "color:red,")}}</p>', []),
    ('<p title="{{t "One"}}" data-note="Save the route">1</p>', ['data-note="Save the route" is not marked']),
    ('<p translate="no">Save the route</p>', []),
    ('<code>Save the route</code>', []),
    ('<span class="font-mono">Save the route</span>', []),
    ('<p>Traefik Manager</p><p>ACME_JSON_PATH</p><p>example.com, other.net</p><p>v1.14.0</p>', []),
    ('<input placeholder="websecure"><input placeholder="optional">', ['placeholder="optional" is not marked']),
    ('<script>const x = "Save the route";</script>', []),
    ('<button class="font-mono" title="Traefik Manager version">v1</button>', ['title="Traefik Manager version" is not marked']),
    ('<div data-note="These routes are read-only here."></div>', ['data-note="These routes are read-only here." is not marked']),
    ('<input class="font-mono" placeholder="^/foo/(.*)">', []),
    ('<div class="notranslate" title="Keep this"></div>', []),
])
def test_untranslated_text_is_found(src, expected):
    messages = [p.message for p in tmi18n.untranslated_in(src, 'x.html')]
    assert len(messages) == len(expected)
    for got, want in zip(messages, expected):
        assert want in got


def test_the_templates_have_no_untranslated_text():
    assert len([p for p in tmi18n._files(ROOT, (tmi18n.PAGES,), ('.html',))]) > 30
    assert tmi18n.check_untranslated() == []
