import pytest

import core.env as env
import core.service_ownership as own
import core.settings as settings_mod
from conftest import DYNAMIC_PATH, post_form, post_json, read_config, write_config

HEADERS = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}
OTHER = DYNAMIC_PATH.parent / 'other.yml'
BALANCER = """http:
  routers:
    web: {rule: Host(`web.example.com`), service: one}
  services:
    one:
      loadBalancer:
        servers: [{url: 'http://10.0.0.1:80'}]
        sticky: {cookie: {name: s}}
        passHostHeader: false
        serversTransport: mytp
        healthCheck: {path: /up, custom: kept}
  serversTransports:
    mytp: {serverName: inside.example.com}
"""
POOL = """http:
  services:
    app:
      weighted: {services: [{name: app-backend-1, weight: 1}, {name: app-backend-2, weight: 1}]}
    app-backend-1: {loadBalancer: {servers: [{url: 'http://10.0.0.1:80'}]}}
    app-backend-2: {loadBalancer: {servers: [{url: 'http://10.0.0.2:80'}]}}
"""
USER = "http:\n  routers:\n    x: {rule: Host(`x.example.com`), service: app-backend-2}\n"
ROUTE = """http:
  routers:
    app: {rule: Host(`app.example.com`), service: app-service}
  services:
    app-service: {loadBalancer: {servers: [{url: 'http://10.0.0.1:80'}]}}
    app-backend-1: {loadBalancer: {servers: [{url: 'http://10.0.0.2:80'}]}}
"""
TRANSPORT = """http:
  routers:
    app: {rule: Host(`app.example.com`), service: one}
  services:
    one: {loadBalancer: {servers: [{url: 'https://10.0.0.1'}]}}
  serversTransports:
    app-transport: {rootCAs: [/ca.pem]}
"""


@pytest.fixture(autouse=True)
def _clean(monkeypatch):
    monkeypatch.setattr(env, 'CONFIG_PATHS', [str(DYNAMIC_PATH), str(OTHER)])
    monkeypatch.setattr(env, 'MULTI_CONFIG', True)
    monkeypatch.setattr(env, 'refresh_config_paths', lambda force=False: None)
    OTHER.write_text('http: {}\n')
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})
    yield
    OTHER.unlink(missing_ok=True)
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})


def _services():
    return read_config()['http']['services']


def _pool(client, name='app', original='app', addresses=('10.0.0.1:80',)):
    return post_json(client, '/api/services', {
        'name': name, 'originalName': original, 'type': 'weighted',
        'children': [{'kind': 'manual', 'address': a, 'weight': 1} for a in addresses]})


def _adopt(client, name='app'):
    assert post_json(client, f'/api/services/{name}/ownership', {'adopt': True}).status_code == 200


def _reference(client, **form):
    return post_form(client, '/save', serviceName='app', protocol='http', isEdit='true', originalId='app',
                     httpRule='Host(`app.example.com`)', serviceRef='one', **form)


def test_a_renamed_load_balancer_keeps_its_settings(client):
    write_config(BALANCER)
    r = post_json(client, '/api/services', {
        'name': 'two', 'originalName': 'one', 'type': 'loadBalancer', 'healthCheck': {'enabled': True, 'path': '/new'},
        'children': [{'kind': 'manual', 'address': '10.0.0.9:80'}]})
    assert r.status_code == 200, r.get_data(as_text=True)
    assert 'one' not in _services()
    balancer = _services()['two']['loadBalancer']
    assert balancer['servers'] == [{'url': 'http://10.0.0.9:80'}]
    assert balancer['sticky'] == {'cookie': {'name': 's'}}
    assert balancer['passHostHeader'] is False and balancer['serversTransport'] == 'mytp'
    assert balancer['healthCheck']['path'] == '/new' and balancer['healthCheck']['custom'] == 'kept'


def test_a_renamed_pool_takes_its_own_backends_along(client):
    assert _pool(client, 'app', '', ('10.0.0.1:80', '10.0.0.2:80')).status_code == 200
    assert _pool(client, 'next', 'app').status_code == 200
    assert sorted(_services()) == ['next', 'next-backend-1']


def test_a_backend_that_was_only_adopted_stays(client):
    write_config(POOL)
    _adopt(client)
    r = _pool(client)
    assert r.status_code == 200, r.get_data(as_text=True)
    assert 'app-backend-2' in _services()


def test_a_backend_used_in_another_file_blocks_the_edit(client):
    assert _pool(client, 'app', '', ('10.0.0.1:80', '10.0.0.2:80')).status_code == 200
    OTHER.write_text(USER)
    r = _pool(client)
    assert r.status_code == 409 and 'app-backend-2' in r.get_json()['error']
    assert 'app-backend-2' in _services()


def test_a_rename_asks_about_backends_used_elsewhere(client):
    assert _pool(client, 'app', '', ('10.0.0.1:80', '10.0.0.2:80')).status_code == 200
    OTHER.write_text(USER)
    r = _pool(client, 'next', 'app')
    assert r.status_code == 409 and 'app-backend-2' in r.get_json()['error']
    assert 'app' in _services() and 'app-backend-2' in _services()


def test_a_backend_that_is_now_named_as_a_service_stays(client):
    assert _pool(client, 'app', '', ('10.0.0.1:80', '10.0.0.2:80')).status_code == 200
    r = post_json(client, '/api/services', {
        'name': 'app', 'originalName': 'app', 'type': 'weighted',
        'children': [{'kind': 'manual', 'address': '10.0.0.1:80'}, {'kind': 'service', 'name': 'app-backend-2'}]})
    assert r.status_code == 200, r.get_data(as_text=True)
    assert sorted(_services()) == ['app', 'app-backend-1', 'app-backend-2']


def test_a_new_backend_does_not_replace_a_service_with_its_name(client):
    write_config(POOL.replace('    app:\n      weighted: {services: [{name: app-backend-1, weight: 1}, {name: app-backend-2, weight: 1}]}\n', ''))
    before = read_config()
    r = _pool(client, 'app', '')
    assert r.status_code == 409 and 'app-backend-1' in r.get_json()['error']
    assert read_config() == before


def test_deleting_a_pool_keeps_backends_that_were_only_adopted(client):
    write_config(POOL)
    _adopt(client)
    assert client.delete('/api/services/app', headers=HEADERS).status_code == 200
    assert sorted(_services()) == ['app-backend-1', 'app-backend-2']


def test_deleting_a_route_keeps_a_service_that_is_not_its_own(client):
    write_config(ROUTE)
    assert post_form(client, '/delete/app').status_code == 200
    assert list(_services()) == ['app-backend-1']


def test_deleting_a_route_takes_its_own_backends_along(client):
    write_config(ROUTE)
    settings_mod.update_settings(managed_middlewares={own.ledger_key('app-backend-1'): {
        'kind': own.LEDGER_KIND, 'type': 'loadBalancer', 'child': True, 'parent': 'app-service'}})
    assert post_form(client, '/delete/app').status_code == 200
    assert 'http' not in read_config()
    assert own.ledger_key('app-backend-1') not in settings_mod.load_settings()['managed_middlewares']


def test_deleting_a_route_keeps_its_backend_when_another_file_uses_it(client):
    write_config(ROUTE)
    OTHER.write_text(USER.replace('app-backend-2', 'app-backend-1'))
    settings_mod.update_settings(managed_middlewares={own.ledger_key('app-backend-1'): {
        'kind': own.LEDGER_KIND, 'type': 'loadBalancer', 'child': True, 'parent': 'app-service'}})
    assert post_form(client, '/delete/app', configFile='dynamic.yml').status_code == 200
    assert list(_services()) == ['app-backend-1']


def test_a_route_edit_keeps_a_service_that_is_not_its_own(client):
    write_config(ROUTE)
    r = post_form(client, '/save', serviceName='app', protocol='http', isEdit='true', originalId='app',
                  httpRule='Host(`app.example.com`)', targetIp='10.0.0.1', targetPort='80',
                  backendsJsonHttp='{"compositeType": "weighted", "children": [{"kind": "service", "name": "app-backend-1", "weight": 1}]}')
    assert r.status_code == 200, r.get_data(as_text=True)
    assert 'app-backend-1' in _services()
    r = post_form(client, '/save', serviceName='app', protocol='http', isEdit='true', originalId='app',
                  httpRule='Host(`app.example.com`)', targetIp='10.0.0.1', targetPort='80',
                  backendsJsonHttp='{"compositeType": "weighted", "children": []}')
    assert r.status_code == 200, r.get_data(as_text=True)
    assert 'app-backend-1' in _services()


def test_a_service_reference_keeps_a_transport_that_is_not_its_own(client):
    write_config(TRANSPORT)
    assert _reference(client).status_code == 200
    assert 'app-transport' in read_config()['http']['serversTransports']


def test_a_service_reference_drops_the_transport_of_the_route(client):
    write_config(TRANSPORT)
    settings_mod.update_settings(managed_middlewares={'tp::app-transport': {'kind': 'route-transport', 'route': 'app'}})
    assert _reference(client).status_code == 200
    assert 'serversTransports' not in read_config()['http']
    assert 'tp::app-transport' not in settings_mod.load_settings()['managed_middlewares']
