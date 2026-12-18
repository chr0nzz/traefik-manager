import json
import re

from conftest import post_json
from core import settings as settings_mod


def _reset(app_module):
    s = settings_mod.load_settings()
    settings_mod.save_settings(
        domains=s['domains'], cert_resolver=s['cert_resolver'],
        traefik_api_url=s['traefik_api_url'], auth_enabled=s['auth_enabled'],
        password_hash=s['password_hash'], visible_tabs=s['visible_tabs'],
        ui_prefs={})


def test_defaults_are_empty(client, app_module):
    _reset(app_module)
    assert client.get('/api/settings/ui').get_json()['ui_prefs'] == {}


def test_round_trip(client, app_module):
    _reset(app_module)
    post_json(client, '/api/settings/ui', {'ui_prefs': {
        'showDocsLink': False, 'svcViewMode': 'list'}})
    got = client.get('/api/settings/ui').get_json()['ui_prefs']
    assert got['showDocsLink'] is False
    assert got['svcViewMode'] == 'list'


def test_unknown_keys_are_dropped(client, app_module):
    _reset(app_module)
    r = post_json(client, '/api/settings/ui', {'ui_prefs': {
        'showDocsLink': True,
        'password_hash': 'pwned',
        'agents': [{'id': 'x'}],
        '../../etc/passwd': 'x',
    }})
    stored = r.get_json()['ui_prefs']
    assert stored == {'showDocsLink': True}, stored
    assert 'password_hash' not in settings_mod.load_settings()['ui_prefs']
    assert settings_mod.load_settings()['password_hash'] != 'pwned'


def test_invalid_view_mode_is_rejected(client, app_module):
    _reset(app_module)
    r = post_json(client, '/api/settings/ui', {'ui_prefs': {'mwViewMode': 'bogus'}})
    assert 'mwViewMode' not in r.get_json()['ui_prefs']
    r = post_json(client, '/api/settings/ui', {'ui_prefs': {'mwViewMode': 'list'}})
    assert r.get_json()['ui_prefs']['mwViewMode'] == 'list'


def test_partial_update_merges(client, app_module):
    _reset(app_module)
    post_json(client, '/api/settings/ui', {'ui_prefs': {'showDocsLink': False}})
    r = post_json(client, '/api/settings/ui', {'ui_prefs': {'showApiLink': True}})
    stored = r.get_json()['ui_prefs']
    assert stored['showDocsLink'] is False, 'an earlier preference was lost'
    assert stored['showApiLink'] is True


def test_prefs_are_injected_into_the_page(client, app_module):
    _reset(app_module)
    post_json(client, '/api/settings/ui', {'ui_prefs': {'showStatCards': False}})
    html = client.get('/').data.decode()
    m = re.search(r'window\.TM_UI_PREFS = (\{.*?\});', html)
    assert m, 'TM_UI_PREFS was not rendered into the page'
    assert json.loads(m.group(1))['showStatCards'] is False


def test_requires_authentication(anon_client):
    assert anon_client.get('/api/settings/ui').status_code != 200
    assert anon_client.post('/api/settings/ui', json={'ui_prefs': {}}).status_code != 200


def test_non_object_payload_is_rejected(client, app_module):
    _reset(app_module)
    r = client.post('/api/settings/ui',
                    data=json.dumps({'ui_prefs': 'not-an-object'}),
                    content_type='application/json',
                    headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 400


def test_sanitiser_accepts_every_documented_key():
    payload = {k: True for k in settings_mod.UI_PREF_BOOLS}
    payload.update({k: 'list' for k in settings_mod.UI_PREF_VIEWS})
    payload.update({k: 'dashboard' for k in settings_mod.UI_PREF_SCOPES})
    payload.update({k: 'fixed' for k in settings_mod.UI_PREF_LAYOUTS})
    payload.update({k: 'icons' for k in settings_mod.UI_PREF_DENSITY})
    payload.update({k: 'tab' for k in settings_mod.UI_PREF_PLACEMENTS})
    payload.update({k: ['entrypoints'] for k in settings_mod.UI_PREF_SECTION_LISTS})
    payload.update({k: 500 for k in settings_mod.UI_PREF_LINES})
    cleaned = settings_mod.sanitize_ui_prefs(payload)
    assert set(cleaned) == set(settings_mod.UI_PREF_KEYS)


def test_static_placement_validates(client):
    for good in ('off', 'settings', 'tab'):
        r = client.post('/api/settings/ui', json={'ui_prefs': {'staticPlacement': good}},
                        headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
        assert r.status_code == 200
        assert r.get_json()['ui_prefs']['staticPlacement'] == good
    r = client.post('/api/settings/ui', json={'ui_prefs': {'staticPlacement': 'bogus'}},
                    headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert r.status_code == 200
    assert r.get_json()['ui_prefs'].get('staticPlacement') == 'tab'


def test_static_open_sections_rejects_unknown_keys(client):
    r = client.post('/api/settings/ui',
                    json={'ui_prefs': {'staticOpenSections': ['log', 'bogus', 'log', 'api']}},
                    headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert r.status_code == 200
    assert r.get_json()['ui_prefs']['staticOpenSections'] == ['log', 'api']


def test_static_open_sections_ignores_non_lists(client):
    r = client.post('/api/settings/ui', json={'ui_prefs': {'staticOpenSections': 'log'}},
                    headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert r.status_code == 200
    assert 'staticOpenSections' not in r.get_json()['ui_prefs'] or \
        r.get_json()['ui_prefs']['staticOpenSections'] != 'log'


def test_stat_bar_scope_round_trips_and_validates(client):
    r = client.post('/api/settings/ui', json={'ui_prefs': {'statBarScope': 'dashboard'}},
                    headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert r.status_code == 200
    assert r.get_json()['ui_prefs']['statBarScope'] == 'dashboard'

    r = client.post('/api/settings/ui', json={'ui_prefs': {'statBarScope': 'bogus'}},
                    headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert r.status_code == 200
    assert r.get_json()['ui_prefs'].get('statBarScope') == 'dashboard'


def _put_layout(client, value):
    return client.post('/api/settings/ui', json={'ui_prefs': {'layoutMode': value}},
                       headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})


def _get_layout(client):
    return client.get('/api/settings/ui').get_json()['ui_prefs'].get('layoutMode')


def test_layout_mode_round_trips_and_rejects_junk(client):
    assert _put_layout(client, 'fixed').status_code == 200
    assert _get_layout(client) == 'fixed'

    _put_layout(client, 'fluid')
    assert _get_layout(client) == 'fluid'

    _put_layout(client, 'yolo')
    assert _get_layout(client) == 'fluid', 'junk must not overwrite a valid value'


def test_pre_1_11_layout_names_migrate(client):
    _put_layout(client, 'classic')
    assert _get_layout(client) == 'fixed'

    _put_layout(client, 'modern')
    assert _get_layout(client) == 'fluid'


def test_dash_pod_density_round_trips_and_validates(client):
    r = client.post('/api/settings/ui', json={'ui_prefs': {'dashPodDensity': 'icons'}},
                    headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert r.status_code == 200
    assert client.get('/api/settings/ui').get_json()['ui_prefs']['dashPodDensity'] == 'icons'

    client.post('/api/settings/ui', json={'ui_prefs': {'dashPodDensity': 'grid'}},
                headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert client.get('/api/settings/ui').get_json()['ui_prefs']['dashPodDensity'] == 'icons'


def test_section_lists_use_their_own_allowlist():
    payload = {
        'staticOpenSections': ['api', 'entrypoints', 'auth', 'backups'],
        'settingsOpenSections': ['auth', 'backups', 'entrypoints', 'bogus'],
    }
    cleaned = settings_mod.sanitize_ui_prefs(payload)
    assert cleaned['staticOpenSections'] == ['api', 'entrypoints']
    assert cleaned['settingsOpenSections'] == ['auth', 'backups']


def test_settings_sections_survive_the_endpoint(client):
    r = client.post('/api/settings/ui',
                    json={'ui_prefs': {'settingsOpenSections': ['auth', 'ui', 'auth', 'nope']}},
                    headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert r.status_code == 200
    assert r.get_json()['ui_prefs']['settingsOpenSections'] == ['auth', 'ui']


def test_line_counts_are_kept_as_whole_numbers_in_range():
    from core import settings as settings_mod
    clean = settings_mod.sanitize_ui_prefs
    assert clean({'logLines': 500, 'pqLines': '5000'}) == {'logLines': 500, 'pqLines': 5000}
    for bad in (0, -1, 50001, True, 1.5, '1e3', '12a', None, [100], {'n': 1}):
        assert clean({'pqLines': bad}) == {}, bad


def test_line_counts_are_saved_on_the_server(client):
    res = post_json(client, '/api/settings/ui', {'ui_prefs': {'logLines': 200, 'pqLines': 1000}})
    assert res.status_code == 200
    saved = client.get('/api/settings/ui').get_json()['ui_prefs']
    assert saved['logLines'] == 200 and saved['pqLines'] == 1000
    post_json(client, '/api/settings/ui', {'ui_prefs': {'pqLines': 999999}})
    assert client.get('/api/settings/ui').get_json()['ui_prefs']['pqLines'] == 1000


def test_the_line_count_steps_are_readable_by_the_apps(client, anon_client):
    assert client.get('/api/settings/ui').get_json()['log_line_steps'] == [100, 200, 500, 1000]
    post_json(client, '/api/settings/log-lines', {'steps': [250, 1000, 5000, 20000]})
    assert client.get('/api/settings/ui').get_json()['log_line_steps'] == [250, 1000, 5000, 20000]
    assert anon_client.get('/api/settings/ui').status_code in (302, 401)
