import json

import pytest
from conftest import post_form, post_json

import core.config as cfg_mod
import core.settings as settings_mod
from core import env

ROUTE = {'rule': 'Host(`x`)', 'service': 'svc', 'middlewares': ['auth'], 'tls': {'options': 'strict'}}
FIRST = {
    'http': {'routers': {'home': {'rule': 'Host(`home`)', 'service': 'svc'}},
             'services': {'svc': {'loadBalancer': {'servers': [{'url': 'http://10.0.0.1:80'}]}}},
             'middlewares': {'auth': {'stripPrefix': {'prefixes': ['/x']}}}},
    'tls': {'options': {'strict': {'minVersion': 'VersionTLS12'}}},
}
LATE = {'http': {'routers': {'late': ROUTE}, 'middlewares': {'ban': {'plugin': {'f2b': {'a': 1}}}}}}
STATIC = 'experimental:\n  plugins:\n    f2b:\n      moduleName: github.com/a/b\n      version: v1.0.0\n'


@pytest.fixture
def late(client, tmp_path, monkeypatch):
    folder = tmp_path / 'dynamic'
    (folder / 'sub').mkdir(parents=True)
    (folder / 'first.yml').write_text(json.dumps(FIRST))
    static = tmp_path / 'traefik.yml'
    static.write_text(STATIC)
    for name in ('CONFIG_PATHS', 'CONFIG_PATH', 'MULTI_CONFIG', 'ALLOWED_FILE_PREFIXES', '_config_scan_at', '_config_scan_mtime'):
        monkeypatch.setattr(env, name, getattr(env, name))
    monkeypatch.setattr(env, 'ACTIVE_CONFIG_DIR', str(folder))
    monkeypatch.setattr(env, 'CONFIG_PATHS', [])
    monkeypatch.setenv('STATIC_CONFIG_PATH', str(static))
    monkeypatch.setattr(env, 'STATIC_CONFIG_PATH', str(static), raising=False)
    env.refresh_config_paths(force=True)
    monkeypatch.setattr(env, 'CONFIG_SCAN_TTL', 3600)
    (folder / 'sub' / 'late.yml').write_text(json.dumps(LATE))
    assert [p.rsplit('/', 1)[-1] for p in env.CONFIG_PATHS] == ['first.yml']
    yield lambda name='sub/late.yml': cfg_mod.load_config(str(folder / name))
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})


def router(late):
    return late()['http']['routers']['late']


def test_a_middleware_delete_sees_it(client, late):
    asked = post_form(client, '/delete-middleware/auth', configFile='first.yml')
    assert asked.status_code == 409 and asked.get_json()['inUseBy'] == ['late']
    assert post_form(client, '/delete-middleware/auth', configFile='first.yml', force='true').status_code == 200
    assert not router(late).get('middlewares')


def test_a_confirmed_middleware_delete_sees_it_by_itself(client, late):
    assert post_form(client, '/delete-middleware/auth', configFile='first.yml', force='true').status_code == 200
    assert not router(late).get('middlewares')


def test_a_middleware_rename_sees_it(client, late):
    r = post_form(client, '/save-middleware', configFile='first.yml', middlewareName='fresh', mwProtocol='http', isMwEdit='true',
                  middlewareContent='stripPrefix:\n  prefixes: [/y]', originalMwId='auth', originalMwProtocol='http')
    assert r.status_code == 200 and router(late)['middlewares'] == ['fresh']


def test_a_service_delete_sees_it(client, late):
    r = client.delete('/api/services/svc', headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert r.status_code == 409 and r.get_json()['inUseBy'] == ['home', 'late']


def test_a_tls_profile_delete_sees_it(client, late):
    r = client.delete('/api/tls-options/strict?configFile=first.yml', headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert r.status_code == 409 and r.get_json()['inUseBy'] == ['late']


def test_a_plugin_removal_sees_it(client, late):
    r = post_json(client, '/api/static/config', {'content': 'experimental:\n  plugins: {}\n'})
    assert r.status_code == 409 and r.get_json()['inUseBy'] == ['ban']


def test_a_route_delete_keeps_the_service_it_uses(client, late):
    assert post_form(client, '/delete/home', configFile='first.yml').status_code == 200
    assert 'svc' in late('first.yml')['http']['services']


def test_a_route_in_it_can_be_deleted(client, late):
    assert post_form(client, '/delete/late').status_code == 200
    assert 'late' not in ((late().get('http') or {}).get('routers') or {})


def test_an_agent_edit_does_not_rescan_this_server(client, app_module, monkeypatch):
    scans = []
    monkeypatch.setattr(env, 'refresh_config_paths', lambda force=False: scans.append(force) or env.CONFIG_PATHS)
    monkeypatch.setattr(app_module, '_edit_scope', lambda: 'config:agent:a1')
    with app_module.app.test_request_context():
        app_module._config_edit(lambda: None)()
    assert scans == []
