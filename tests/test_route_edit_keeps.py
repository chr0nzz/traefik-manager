import json
import os

import pytest

import core.config as cfg_mod
import core.env as env
import core.settings as settings_mod
from conftest import DYNAMIC_PATH, post_form, post_json, read_config, write_config

OTHER = DYNAMIC_PATH.parent / 'other.yml'
ONE = """http:
  routers:
    app: {rule: Host(`app.example.com`), entryPoints: [https], service: app-service}
  services:
    app-service: {loadBalancer: {servers: [{url: 'http://10.0.0.1:80'}]}}
"""
BOTH = """http:
  routers:
    db: {rule: Host(`db.example.com`), service: h}
  services:
    h: {loadBalancer: {servers: [{url: 'http://10.0.0.1:80'}]}}
tcp:
  routers:
    db: {rule: HostSNI(`*`), entryPoints: [db], service: t}
  services:
    t: {loadBalancer: {servers: [{address: '10.0.0.3:5432'}]}}
"""
COMMENTS = """http:
  routers:
    api:
      rule: Host(`api.example.com`)
      service: lb
  services:
    lb:
      weighted:
        services:
          # first
          - {name: api, weight: 1} # one
          - name: web
            weight: 1
    api: {loadBalancer: {servers: [{url: 'http://10.0.0.1:80'}]}}
    web: {loadBalancer: {servers: [{url: 'http://10.0.0.2:80'}]}}
"""


@pytest.fixture(autouse=True)
def _files(monkeypatch):
    monkeypatch.setattr(env, 'CONFIG_PATHS', [str(DYNAMIC_PATH), str(OTHER)])
    monkeypatch.setattr(env, 'MULTI_CONFIG', True)
    monkeypatch.setattr(env, 'refresh_config_paths', lambda force=False: None)
    OTHER.write_text('http: {}\n')
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})
    yield
    OTHER.unlink(missing_ok=True)
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})


def _save(client, **form):
    data = dict(serviceName='app', protocol='http', isEdit='true', originalId='app',
                httpRule='Host(`app.example.com`)', targetIp='10.0.0.2', targetPort='80')
    data.update(form)
    return post_form(client, '/save', **data)


def _off(client, name='db'):
    return post_json(client, f'/api/routes/{name}/toggle', {'enable': False})


def _disabled():
    return settings_mod.load_settings()['disabled_routes']


@pytest.mark.parametrize('form', [
    {'originalId': 'routes.yml::app'},
    {'originalId': 'routes.yml::app', 'configFile': 'FULL'},
    {'originalId': 'FULL::app', 'configFile': 'routes.yml'},
    {'originalId': 'routes.yml::app', 'configFile': 'routes'},
    {'originalId': 'routes::app', 'configFile': 'routes.yml'},
])
def test_an_edit_keeps_the_route_however_its_file_is_named(client, monkeypatch, form):
    routes = DYNAMIC_PATH.parent / 'routes.yml'
    routes.write_text(ONE)
    monkeypatch.setattr(env, 'CONFIG_PATHS', [str(routes), str(OTHER)])
    monkeypatch.setattr(env, 'CONFIG_PATH', str(routes))
    monkeypatch.setattr(env, 'ACTIVE_CONFIG_DIR', str(routes.parent))
    try:
        r = _save(client, **{k: v.replace('FULL', str(routes)) for k, v in form.items()})
        assert r.status_code == 200, r.get_data(as_text=True)
        doc = cfg_mod.load_config(str(routes))['http']
        assert list(doc['routers']) == ['app']
        assert doc['services']['app-service']['loadBalancer']['servers'] == [{'url': 'http://10.0.0.2:80'}]
    finally:
        routes.unlink()


def test_an_edit_still_moves_a_route_to_another_file(client):
    write_config(ONE)
    assert _save(client, originalId='dynamic.yml::app', configFile='other.yml').status_code == 200
    assert 'http' not in read_config()
    assert list(cfg_mod.load_config(str(OTHER))['http']['routers']) == ['app']


def test_switching_off_keeps_a_switched_off_route_with_that_name(client):
    write_config(BOTH)
    off = {'enable': False}
    assert post_json(client, '/api/routes/db/toggle', {**off, 'protocol': 'http'}).status_code == 200
    before = _disabled()
    r = post_json(client, '/api/routes/db/toggle', {**off, 'protocol': 'tcp'})
    assert r.status_code == 409 and 'db' in r.get_json()['error'] and r.get_json()['message']
    assert _disabled() == before and before['db']['protocol'] == 'http'
    assert list(read_config()['tcp']['routers']) == ['db']


def test_switching_off_twice_is_fine(client):
    write_config(BOTH.split('tcp:')[0])
    assert _off(client).status_code == 200
    before = _disabled()
    assert _off(client).status_code == 200
    assert _disabled() == before


def test_switching_off_on_an_agent_keeps_a_switched_off_route_with_that_name(client, monkeypatch, app_module):
    files = {'dynamic.yml': cfg_mod.load_config_text(BOTH)}
    monkeypatch.setattr(app_module, '_agent_by_id', lambda i: {'id': 'edge', 'name': 'edge'})
    monkeypatch.setattr(app_module, '_agent_load_configs', lambda a: files)
    monkeypatch.setattr(app_module, '_agent_write_config', lambda a, n, c: files.__setitem__(n, c))
    monkeypatch.setattr(app_module, '_git_push_agent_if_enabled', lambda *a: None)
    body = {'enable': False, 'agent_id': 'edge'}
    assert post_json(client, '/api/routes/dynamic.yml::db/toggle', {**body, 'protocol': 'http'}).status_code == 200
    before = _disabled()
    assert post_json(client, '/api/routes/dynamic.yml::db/toggle', {**body, 'protocol': 'tcp'}).status_code == 409
    assert _disabled() == before and 'db' in files['dynamic.yml']['tcp']['routers']


def test_renaming_a_switched_off_route_keeps_another_one(client):
    write_config(BOTH.replace('tcp:\n  routers:\n    db:', 'tcp:\n  routers:\n    sql:'))
    assert _off(client, 'db').status_code == 200 and _off(client, 'sql').status_code == 200
    before = _disabled()
    r = _save(client, serviceName='db', protocol='tcp', originalId='sql', tcpRule='HostSNI(`*`)',
              targetIp=['', '10.0.0.3'], targetPort=['', '5432'], serviceRef='t')
    assert r.status_code == 409, r.get_data(as_text=True)
    assert _disabled() == before


def _new_route(client, **form):
    return _save(client, serviceName='new', originalId='', isEdit='false', httpRule='Host(`n.example.com`)', **form)


def test_a_save_never_writes_a_file_that_cannot_be_read_again(client):
    write_config(COMMENTS)
    r = _new_route(client, insecureSkipVerify='true')
    assert r.status_code == 409 and 'dynamic.yml' in r.get_json()['message']
    assert DYNAMIC_PATH.read_text() == COMMENTS
    assert settings_mod.load_settings()['managed_middlewares'] == {}


def test_a_refused_move_leaves_both_files(client):
    write_config(ONE)
    OTHER.write_text(COMMENTS)
    r = _save(client, originalId='dynamic.yml::app', configFile='other.yml')
    assert r.status_code == 409
    assert DYNAMIC_PATH.read_text() == ONE and OTHER.read_text() == COMMENTS


def test_a_refused_switch_keeps_the_route_and_its_service(client):
    text = COMMENTS.replace('  services:\n    lb:', '    x: {rule: Host(`x.example.com`), service: s}\n  services:\n    lb:')
    write_config(text)
    OTHER.write_text("http:\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://10.0.0.3:80'}]}}\n")
    kept = OTHER.read_text()
    r = post_json(client, '/api/routes/dynamic.yml::x/toggle', {'enable': False})
    assert r.status_code == 409 and _disabled() == {}
    assert DYNAMIC_PATH.read_text() == text and OTHER.read_text() == kept


def test_the_text_for_an_agent_is_checked_too():
    with pytest.raises(cfg_mod.ConfigUnreadable) as err:
        cfg_mod.dump_config_text({**cfg_mod.load_config_text(COMMENTS)}, 'edge.yml')
    assert 'edge.yml' in str(err.value.message)


def test_templates_survive_the_check(client):
    text = ONE.replace('Host(`app.example.com`)', "'Host(`{{ env \"HOST\" }}`)'")
    write_config(text)
    assert _new_route(client).status_code == 200
    assert '{{ env "HOST" }}' in DYNAMIC_PATH.read_text()
    assert json.dumps(os.listdir(DYNAMIC_PATH.parent)).count('.tmp.') == 0
