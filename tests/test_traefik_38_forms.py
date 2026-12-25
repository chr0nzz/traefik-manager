import os
import re
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DRIVER = os.path.join(ROOT, 'scripts', 'test_traefik_38_forms.mjs')


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def test_the_driver_ships_with_the_repo():
    assert os.path.isfile(DRIVER)


def test_the_38_fields_follow_the_traefik_version():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_traefik_38_forms.mjs where it is')
    proc = subprocess.run([node, DRIVER], cwd=ROOT, capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, 'the 3.8 forms driver failed:\n%s\n%s' % (proc.stdout, proc.stderr)


def test_every_route_field_starts_disabled_so_it_is_not_sent():
    html = _read('internal/pages/templates', 'modals', 'route_modal.html')
    for name in ('routerReadTimeout', 'routerWriteTimeout', 'backendReadTimeout', 'backendWriteTimeout', 'peerCertSans'):
        tag = re.search(r'<(?:input|textarea)[^>]*name="%s"[^>]*>' % name, html).group(0)
        assert re.search(r'\sdisabled>$', tag), tag


def test_edit_clone_and_reset_fill_the_fields():
    js = _read('static', 'js', 'routes.js')
    for head in ('async function handleEdit(', 'async function cloneRoute('):
        body = js[js.index(head):]
        assert '_applyRoute38(app);' in body[:body.index('\n}\n')], head
    for head in ('function _resetRouteForm(', 'async function handleEdit('):
        body = js[js.index(head):]
        assert '_applyRoute38(null);' in body[:body.index('\n}\n')], head


def test_the_route_detail_shows_router_timeouts():
    js = _read('static', 'js', 'routes.js')
    body = js[js.index('function renderDetailPanel('):]
    assert '_routerTimeoutRows(app, liveRouter)' in body[:body.index('\n}\n')]
