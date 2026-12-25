import os
import re
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DRIVER = os.path.join(ROOT, 'scripts', 'test_route_form_tabs.mjs')


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def test_the_driver_ships_with_the_repo():
    assert os.path.isfile(DRIVER)


def test_the_route_form_tabs_group_gate_and_keep_the_payload():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_route_form_tabs.mjs where it is')
    proc = subprocess.run([node, DRIVER], cwd=ROOT, capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, 'the route form tabs driver failed:\n%s\n%s' % (proc.stdout, proc.stderr)


def test_every_open_path_resets_and_settles_the_tabs():
    js = _read('static', 'js', 'routes.js')
    for head, auto in (('async function openModal(', 'false'), ('async function cloneRoute(', 'true'), ('async function handleEdit(', 'true')):
        body = js[js.index(head):]
        body = body[:body.index('\n}\n')]
        assert body.index('_routeTabsReset()') < body.index('_openRoutePanel()') < body.index('await _fillRouteSelects(')
        assert body.rstrip().endswith('_routeTabsLoaded(tabSeq, %s);' % auto)


def test_a_save_problem_opens_the_tab_with_the_field():
    js = _read('static', 'js', 'routes.js')
    body = js[js.index('async function saveRouteAjax('):]
    body = body[:body.index('\n}\n')]
    assert body.index("_routeTabReveal(document.getElementById('stMaxVersion'))") < body.index("getElementById('stMaxVersion')?.scrollIntoView")


def test_the_tabs_reuse_the_backend_toggle_style():
    html = _read('internal/pages/templates', 'modals', 'route_modal.html')
    tabs = re.findall(r'<button[^>]*role="tab"[^>]*>', html)
    assert len(tabs) == 7
    assert all('class="proto-btn proto-btn-sm route-tab"' in tab for tab in tabs)
    assert 'auth-sub-tab' not in ''.join(tabs)
    css = _read('static', 'css', 'app.css')
    assert '.proto-btn.proto-btn-sm { padding: 4px 12px; font-size: 11px; border-radius: 6px; }' in css
    assert '.route-tabs { display: flex;' in css and 'overflow-x: auto' in css
    assert '.route-tabs .auth-sub-tab' not in css
    assert '.route-tab-off { display: none !important; }' in css


def test_the_tab_names_are_in_the_catalogue():
    pot = _read('locale', 'messages.pot')
    for msgid in ('Backend TLS', 'Timeouts', 'Certificate', 'has values', 'More route options', 'Traefik {version}+'):
        assert 'msgid "%s"' % msgid in pot
