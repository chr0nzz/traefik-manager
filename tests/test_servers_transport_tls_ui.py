import os
import re
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DRIVER = os.path.join(ROOT, 'scripts', 'test_servers_transport_tls.mjs')


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def test_the_driver_ships_with_the_repo():
    assert os.path.isfile(DRIVER)


def test_the_transport_tls_fields_follow_the_traefik_version():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_servers_transport_tls.mjs where it is')
    proc = subprocess.run([node, DRIVER], cwd=ROOT, capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, 'the servers transport TLS driver failed:\n%s\n%s' % (proc.stdout, proc.stderr)


def test_every_route_field_starts_disabled_so_it_is_not_sent():
    html = _read('internal/pages/templates', 'modals', 'route_modal.html')
    for name in ('stMinVersion', 'stMaxVersion', 'stCipherSuites', 'stCurvePreferences'):
        tag = re.search(r'<(?:select|textarea)[^>]*name="%s"[^>]*>' % name, html).group(0)
        assert re.search(r'\sdisabled>$', tag), tag


def test_the_route_fields_add_no_inline_handlers():
    html = _read('internal/pages/templates', 'modals', 'route_modal.html')
    block = html[html.index('id="httpBackendTls"'):html.index('id="stTlsWarn"')]
    assert not re.search(r'\son[a-z]+=', block)


def test_the_route_form_checks_the_older_minimum_before_saving():
    js = _read('static', 'js', 'routes.js')
    body = js[js.index('async function saveRouteAjax('):]
    body = body[:body.index('\n}\n')]
    assert body.index('_routeTpTlsProblem()') < body.index('new FormData(form)')


def test_the_static_system_save_sends_the_gated_payload():
    js = _read('static', 'js', 'static-config.js')
    body = js[js.index("} else if (section === 'system') {"):]
    assert '..._sfTpTlsPayload()' in body[:body.index("} else if (section === 'providers')")]
    render = js[js.index('function _renderStaticSystem('):]
    assert '_sfSyncTpTls(' in render[:render.index('\n}\n')]
