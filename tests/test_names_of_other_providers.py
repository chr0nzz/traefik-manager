import json

import pytest

import core.settings as settings_mod
from conftest import post_form, post_json, read_config, write_config

HEADERS = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}
MIDDLEWARES = """http:
  routers:
    mine: {rule: Host(`a.example.com`), service: s, middlewares: [auth]}
    named: {rule: Host(`n.example.com`), service: s, middlewares: [auth@file]}
    docker: {rule: Host(`b.example.com`), service: s, middlewares: [auth@docker]}
  services:
    s: {loadBalancer: {servers: [{url: 'http://10.0.0.1:80'}]}}
  middlewares:
    auth: {basicAuth: {users: ['a:b']}}
    spare: {compress: {}}
tcp:
  routers:
    db: {rule: HostSNI(`*`), entryPoints: [db], service: d, middlewares: [auth]}
  services:
    d: {loadBalancer: {servers: [{address: '10.0.0.3:5432'}]}}
  middlewares:
    auth: {ipAllowList: {sourceRange: [10.0.0.0/8]}}
"""
CHAIN = """http:
  routers:
    a: {rule: Host(`a.example.com`), service: s, middlewares: [all]}
  services:
    s: {loadBalancer: {servers: [{url: 'http://10.0.0.1:80'}]}}
  middlewares:
    auth: {basicAuth: {users: ['a:b']}}
    small: {compress: {}}
    all: {chain: {middlewares: [auth, small]}}
"""
SERVICES = """http:
  routers:
    mine: {rule: Host(`a.example.com`), service: one}
    docker: {rule: Host(`b.example.com`), service: one@docker}
  services:
    one: {loadBalancer: {servers: [{url: 'http://10.0.0.1:80'}]}}
    pool: {weighted: {services: [{name: one, weight: 1}, {name: one@docker, weight: 1}]}}
tcp:
  routers:
    db: {rule: HostSNI(`*`), entryPoints: [db], service: one}
  services:
    one: {loadBalancer: {servers: [{address: '10.0.0.3:5432'}]}}
"""
PROFILE = """http:
  routers:
    a: {rule: Host(`a.example.com`), service: s, tls: {options: strict}}
    b: {rule: Host(`b.example.com`), service: s, tls: {options: strict@kubernetescrd}}
  services:
    s: {loadBalancer: {servers: [{url: 'http://10.0.0.1:80'}]}}
tls:
  options:
    strict: {minVersion: VersionTLS13}
"""


@pytest.fixture(autouse=True)
def _quiet(monkeypatch, app_module):
    monkeypatch.setattr(app_module, 'traefik_api_get_all', lambda *a, **k: [])
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})
    yield
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})


def _rename_middleware(client):
    return post_form(client, '/save-middleware', middlewareName='login', originalMwId='auth', isMwEdit='true',
                     mwProtocol='http', originalMwProtocol='http', middlewareContent="basicAuth: {users: ['a:b']}")


def _rename_service(client):
    return post_json(client, '/api/services', {'name': 'two', 'originalName': 'one', 'type': 'loadBalancer',
                                               'children': [{'kind': 'manual', 'address': '10.0.0.1:80'}]})


def _switch_off(client, name):
    assert post_json(client, f'/api/routes/{name}/toggle', {'enable': False}).status_code == 200


def test_a_forced_delete_only_touches_references_to_that_middleware(client):
    write_config(MIDDLEWARES)
    r = post_form(client, '/delete-middleware/auth', force='1', mwProtocol='http')
    assert r.status_code == 200, r.get_data(as_text=True)
    doc = read_config()
    assert 'auth' not in doc['http']['middlewares']
    assert 'middlewares' not in doc['http']['routers']['mine']
    assert 'middlewares' not in doc['http']['routers']['named']
    assert doc['http']['routers']['docker']['middlewares'] == ['auth@docker']
    assert doc['tcp']['routers']['db']['middlewares'] == ['auth']
    assert 'auth' in doc['tcp']['middlewares']


def test_the_protocol_picks_the_middleware(client):
    write_config(MIDDLEWARES)
    assert post_form(client, '/delete-middleware/auth', force='1', mwProtocol='tcp').status_code == 200
    doc = read_config()
    assert 'auth' in doc['http']['middlewares'] and 'middlewares' not in doc['tcp']
    assert doc['http']['routers']['mine']['middlewares'] == ['auth']
    assert 'middlewares' not in doc['tcp']['routers']['db']


def test_without_a_protocol_the_only_middleware_is_taken(client):
    write_config(MIDDLEWARES.replace('    auth: {ipAllowList: {sourceRange: [10.0.0.0/8]}}', '    tcponly: {ipAllowList: {sourceRange: [10.0.0.0/8]}}'))
    assert post_form(client, '/delete-middleware/auth', force='1').status_code == 200
    doc = read_config()
    assert 'auth' not in doc['http']['middlewares']
    assert doc['tcp']['routers']['db']['middlewares'] == ['auth']


def test_the_question_names_only_routes_of_that_middleware(client):
    write_config(MIDDLEWARES)
    r = post_form(client, '/delete-middleware/auth', mwProtocol='http')
    assert r.status_code == 409 and r.get_json()['inUseBy'] == ['mine', 'named']


def test_a_rename_only_touches_references_to_that_middleware(client):
    write_config(MIDDLEWARES)
    assert _rename_middleware(client).status_code == 200
    doc = read_config()
    assert doc['http']['routers']['mine']['middlewares'] == ['login']
    assert doc['http']['routers']['docker']['middlewares'] == ['auth@docker']
    assert doc['tcp']['routers']['db']['middlewares'] == ['auth']


def test_a_rename_reaches_chains(client):
    write_config(CHAIN)
    assert _rename_middleware(client).status_code == 200
    assert read_config()['http']['middlewares']['all']['chain']['middlewares'] == ['login', 'small']


def test_a_member_of_a_chain_is_not_deleted_without_a_question(client):
    write_config(CHAIN)
    r = post_form(client, '/delete-middleware/small')
    assert r.status_code == 409 and r.get_json()['inUseBy'] == ['all']
    assert 'small' in read_config()['http']['middlewares']


def test_a_chain_keeps_its_list_when_the_last_member_goes(client):
    write_config(CHAIN)
    for name in ('small', 'auth'):
        assert post_form(client, f'/delete-middleware/{name}', force='1').status_code == 200
    assert read_config()['http']['middlewares']['all'] == {'chain': {'middlewares': []}}


def test_a_forced_delete_only_deletes_routes_of_that_service(client):
    write_config(SERVICES)
    r = client.delete('/api/services/one?force=1', headers=HEADERS)
    assert r.status_code == 200, r.get_data(as_text=True)
    doc = read_config()
    assert list(doc['http']['routers']) == ['docker']
    assert doc['http']['services'] == {'pool': {'weighted': {'services': [{'name': 'one@docker', 'weight': 1}]}}}
    assert list(doc['tcp']['routers']) == ['db'] and list(doc['tcp']['services']) == ['one']


def test_a_service_rename_only_touches_references_to_it(client):
    write_config(SERVICES.split('tcp:')[0])
    r = _rename_service(client)
    assert r.status_code == 200, r.get_data(as_text=True)
    doc = read_config()['http']
    assert doc['routers']['mine']['service'] == 'two'
    assert doc['routers']['docker']['service'] == 'one@docker'
    assert [c['name'] for c in doc['services']['pool']['weighted']['services']] == ['two', 'one@docker']


@pytest.mark.parametrize('send', [
    lambda c: c.delete('/api/services/one@docker?force=1', headers=HEADERS),
    lambda c: post_json(c, '/api/services/pool@docker/ownership', {'adopt': True}),
])
def test_a_service_of_another_provider_is_not_found_here(client, send):
    write_config(SERVICES)
    before = read_config()
    assert send(client).status_code == 404
    assert read_config() == before


def test_a_profile_rename_only_touches_references_to_it(client):
    write_config(PROFILE)
    r = post_json(client, '/api/tls-options', {'name': 'tight', 'originalName': 'strict', 'minVersion': 'VersionTLS13'})
    assert r.status_code == 200, r.get_data(as_text=True)
    routers = read_config()['http']['routers']
    assert routers['a']['tls']['options'] == 'tight'
    assert routers['b']['tls']['options'] == 'strict@kubernetescrd'


def test_a_switched_off_route_counts_for_its_middleware(client):
    write_config(MIDDLEWARES)
    for name in ('mine', 'named'):
        _switch_off(client, name)
    r = post_form(client, '/delete-middleware/auth', mwProtocol='http')
    assert r.status_code == 409 and r.get_json()['inUseBy'] == ['mine', 'named']


def test_a_switched_off_route_counts_for_its_service(client):
    write_config(SERVICES.replace('    pool: {weighted: {services: [{name: one, weight: 1}, {name: one@docker, weight: 1}]}}\n', '')
                 .replace('    docker:', '    other: {rule: Host(`c.example.com`), service: one}\n    docker:'))
    for name in ('mine', 'other'):
        _switch_off(client, name)
    r = client.delete('/api/services/one', headers=HEADERS)
    assert r.status_code == 409 and r.get_json()['inUseBy'] == ['mine', 'other']


def test_a_switched_off_route_counts_for_its_profile(client):
    write_config(PROFILE)
    _switch_off(client, 'a')
    r = client.delete('/api/tls-options/strict', headers=HEADERS)
    assert r.status_code == 409 and 'a' in r.get_json()['message']


def test_switched_off_routes_of_an_agent_do_not_count_here(client):
    write_config(MIDDLEWARES.replace('[auth]}', '[spare]}').replace('auth@file', 'spare'))
    settings_mod.update_settings(disabled_routes={'agent_x::dynamic.yml::far': {
        'protocol': 'http', 'router': {'service': 's', 'middlewares': ['auth'], 'tls': {'options': 'strict'}}, 'service': {}}})
    assert post_form(client, '/delete-middleware/auth', mwProtocol='http').status_code == 200


def test_the_page_sends_the_protocol_of_the_card():
    import subprocess
    from conftest import ROOT
    out = subprocess.run(['node', 'scripts/test_mw_delete_protocol.mjs'], cwd=ROOT, capture_output=True, text=True)
    assert out.returncode == 0, out.stderr
    assert json.loads(out.stdout) == {'sent': ['tcp', 'tcp'], 'forced': [None, 'true'], 'cards': 2}
