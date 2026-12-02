import copy
import json

import pytest
from conftest import read_config, write_config, post_form

import core.agents_store as store
import core.settings as settings_mod

HDR = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}
SVC = {'loadBalancer': {'servers': [{'url': 'http://10.0.0.5:80'}]}}
MIDDLEWARES = {
    'errors': lambda name: {'errors': {'service': name, 'status': ['500'], 'query': '/'}},
    'tap-request': lambda name: {'tap': {'request': {'service': name, 'path': '/r'}}},
    'tap-response': lambda name: {'tap': {'response': {'service': name, 'path': '/r'}}},
}


@pytest.fixture(params=sorted(MIDDLEWARES))
def build(request):
    def _config(service='audit-service', ref=None):
        return {'http': {
            'routers': {'audit': {'rule': 'Host(`audit.example.com`)', 'service': service},
                        'web': {'rule': 'Host(`web.example.com`)', 'service': 'web-service', 'middlewares': ['m']}},
            'services': {service: copy.deepcopy(SVC), 'web-service': copy.deepcopy(SVC)},
            'middlewares': {'m': MIDDLEWARES[request.param](ref or service)}}}
    return _config


@pytest.fixture(params=['host', 'agent'])
def box(request, client, monkeypatch):
    import app as A
    if request.param == 'host':
        yield client, '', lambda cfg: write_config(json.dumps(cfg)), lambda: read_config()['http']
        return
    files = {}
    store.save_agents_file([{'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}])
    monkeypatch.setattr(A, '_agent_load_configs', lambda agent: copy.deepcopy(files))
    monkeypatch.setattr(A, '_agent_write_config',
                        lambda agent, name, cfg: files.__setitem__(name, copy.deepcopy(cfg)))
    yield client, 'a1', lambda cfg: files.__setitem__('dynamic.yml', cfg), lambda: files['dynamic.yml']['http']
    store.save_agents_file([])


def _delete_service(client, agent, name, force=False):
    q = [p for p in ('agent_id=' + agent if agent else '', 'force=1' if force else '') if p]
    return client.delete('/api/services/%s%s' % (name, '?' + '&'.join(q) if q else ''), headers=HDR)


def test_deleting_a_route_keeps_a_service_a_middleware_uses(box, build):
    client, agent, put, http = box
    put(build())
    r = post_form(client, '/delete/audit', agent_id=agent, configFile='dynamic.yml' if agent else '')
    assert r.status_code < 400, r.get_data(as_text=True)
    assert 'audit' not in http()['routers']
    assert 'audit-service' in http()['services']


def test_deleting_a_route_still_removes_an_unused_service(box, build):
    client, agent, put, http = box
    put(build(ref='web-service'))
    post_form(client, '/delete/audit', agent_id=agent, configFile='dynamic.yml' if agent else '')
    assert 'audit-service' not in http()['services']


@pytest.mark.parametrize('force', [False, True])
def test_a_service_a_middleware_uses_is_not_deleted(box, build, force):
    client, agent, put, http = box
    put(build())
    r = _delete_service(client, agent, 'audit-service', force)
    assert r.status_code == 409, r.get_data(as_text=True)
    assert r.get_json()['middlewares'] == ['m']
    assert 'inUseBy' not in r.get_json()
    assert 'audit-service' in http()['services']
    assert 'audit' in http()['routers']


@pytest.mark.parametrize('ref,blocked', [('audit-service@file', True), ('audit-service@docker', False)])
def test_only_a_file_service_counts(client, build, ref, blocked):
    cfg = build(ref=ref)
    del cfg['http']['routers']['audit']
    write_config(json.dumps(cfg))
    r = _delete_service(client, '', 'audit-service')
    assert r.status_code == (409 if blocked else 200), r.get_data(as_text=True)


def test_force_stops_at_an_emptied_parent_a_middleware_uses(client, build):
    cfg = build(ref='wrap')
    cfg['http']['services']['wrap'] = {'weighted': {'services': [{'name': 'audit-service', 'weight': 1}]}}
    write_config(json.dumps(cfg))
    r = _delete_service(client, '', 'audit-service', force=True)
    assert r.status_code == 409, r.get_data(as_text=True)
    assert r.get_json()['middlewares'] == ['m']
    assert {'audit-service', 'wrap'} <= set(read_config()['http']['services'])
    assert 'audit' in read_config()['http']['routers']


def test_disabling_a_route_keeps_a_service_a_middleware_uses(client, build):
    write_config(json.dumps(build()))
    row = next(a for a in client.get('/api/routes').get_json()['apps'] if a['name'] == 'audit')
    client.post('/api/routes/%s/toggle' % row['id'], json={'enable': False}, headers=HDR)
    assert 'audit' not in read_config()['http']['routers']
    assert 'audit-service' in read_config()['http']['services']
    assert list(settings_mod.load_settings()['disabled_routes'].values())[0]['service']
    client.post('/api/routes/%s/toggle' % row['id'], json={'enable': True}, headers=HDR)
    assert read_config()['http']['routers']['audit']['service'] == 'audit-service'
    assert json.loads(json.dumps(read_config()['http']['services']['audit-service'])) == SVC


def test_the_backend_of_a_route_is_still_editable(client, build):
    write_config(json.dumps(build(service='pages')))
    r = post_form(client, '/save', isEdit='true', originalId='audit', serviceName='audit', protocol='http',
                  httpRule='Host(`audit.example.com`)', scheme='http', targetIp='10.0.0.9', targetPort='81',
                  passHostHeader='true', certResolver='__disabled__')
    assert r.status_code < 400, r.get_data(as_text=True)
    http = read_config()['http']
    assert http['routers']['audit']['service'] == 'pages'
    assert http['services']['pages']['loadBalancer']['servers'][0]['url'] == 'http://10.0.0.9:81'


def test_renaming_a_service_updates_the_middleware(app_module, build):
    cfg = build()
    assert app_module._retarget_service(cfg, 'audit-service', 'pages') is True
    assert 'audit-service' not in json.dumps(cfg['http']['middlewares'])
    assert 'pages' in json.dumps(cfg['http']['middlewares'])


def test_a_missing_service_is_reported(app_module, config_path, build):
    cfg = build(ref='gone')
    missing = app_module._missing_route_references(cfg, {}, str(config_path))
    assert ('services', 'gone') in missing
