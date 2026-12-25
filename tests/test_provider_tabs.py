import os


ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def test_the_setup_wizard_ticks_what_traefik_reports():
    html = _read('internal/pages/templates', 'login.html')
    assert 'const DETECTED_TABS = {{json $.DetectedTabs}};' in html
    assert 'DETECTED_TABS.forEach(t => { setupTabs[t] = true; });' in html
    assert '_paintSetupTabs();' in html, 'the toggles would read off while the value says on'


def test_external_file_routes_compare_against_the_selected_server():
    js = _read('static', 'js', 'tab-file_external.js')
    assert "'/api/manager/router-names' + (_activeAgent ? '?server=' + encodeURIComponent(_activeAgent.id) : '')" in js
