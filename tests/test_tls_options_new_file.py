import pytest
from conftest import post_json
from ruamel.yaml import YAML

from core import env as env_mod

STATE = ('ACTIVE_CONFIG_DIR', 'CONFIG_PATHS', 'CONFIG_PATH', 'MULTI_CONFIG', 'ALLOWED_FILE_PREFIXES',
         '_config_scan_at', '_config_scan_mtime')
PROFILE = 'tls:\n  options:\n    by-hand:\n      minVersion: VersionTLS12\n'
ROUTE = ('http:\n  routers:\n    web:\n      rule: Host(`a.example.com`)\n      service: web\n'
         '      tls:\n        options: by-hand\n')


@pytest.fixture
def config_dir(tmp_path):
    saved = {name: getattr(env_mod, name) for name in STATE}
    directory = tmp_path / 'dynamic'
    directory.mkdir()
    (directory / 'dynamic.yml').write_text('http:\n  routers: {}\n')
    env_mod.ACTIVE_CONFIG_DIR = str(directory)
    env_mod._apply_config_paths([str(directory / 'dynamic.yml')])
    env_mod.refresh_config_paths(force=True)
    yield directory
    for name, value in saved.items():
        setattr(env_mod, name, value)


def _listed(client):
    return {o['name']: o['configFile'] for o in client.get('/api/tls-options').get_json()}


def test_a_profile_saved_into_a_new_file_is_listed(client, config_dir):
    res = post_json(client, '/api/tls-options', {'name': 'pq-only', 'configFile': 'pq.yml', 'minVersion': 'VersionTLS13'})
    assert res.status_code == 200, res.get_json()
    assert (config_dir / 'pq.yml').exists()
    assert str(config_dir / 'pq.yml') in env_mod.CONFIG_PATHS
    assert _listed(client) == {'pq-only': 'pq.yml'}


def test_a_profile_in_a_file_added_by_hand_is_listed(client, config_dir):
    assert _listed(client) == {}
    (config_dir / 'hand.yml').write_text(PROFILE)
    assert _listed(client) == {'by-hand': 'hand.yml'}


def test_a_route_in_a_new_file_keeps_its_profile(client, config_dir):
    (config_dir / 'dynamic.yml').write_text(PROFILE)
    (config_dir / 'route.yml').write_text(ROUTE)
    res = client.delete('/api/tls-options/by-hand?configFile=dynamic.yml', headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert res.status_code == 409, 'a profile in use by a route in a new file was deleted'
    assert 'by-hand' in (config_dir / 'dynamic.yml').read_text()


def test_a_rename_reaches_a_route_in_a_new_file(client, config_dir):
    (config_dir / 'dynamic.yml').write_text(PROFILE)
    (config_dir / 'route.yml').write_text(ROUTE)
    res = post_json(client, '/api/tls-options', {'name': 'renamed', 'originalName': 'by-hand', 'configFile': 'dynamic.yml'})
    assert res.status_code == 200, res.get_json()
    route = YAML(typ="safe").load((config_dir / 'route.yml').read_text())
    assert route['http']['routers']['web']['tls']['options'] == 'renamed'
