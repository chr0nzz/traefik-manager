import copy
import json

import pytest
from conftest import post_form, read_config, write_config

import core.agents_store as store
import core.settings as settings_mod

HTTP = {'routers': {'keep': {'rule': 'Host(`keep.example.com`)', 'entryPoints': ['https'], 'service': 'keep-service'}},
        'services': {'keep-service': {'loadBalancer': {'servers': [{'url': 'http://10.0.0.2:80'}]}}}}


@pytest.fixture(params=['host', 'agent'])
def box(request, client, monkeypatch):
    import app as A
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})
    if request.param == 'host':
        write_config(json.dumps({'http': copy.deepcopy(HTTP)}))
        yield client, '', read_config
    else:
        files = {'dynamic.yml': {'http': copy.deepcopy(HTTP)}}
        store.save_agents_file([{'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}])
        monkeypatch.setattr(A, '_agent_load_configs', lambda agent: copy.deepcopy(files))
        monkeypatch.setattr(A, '_agent_write_config', lambda agent, name, cfg: files.__setitem__(name, copy.deepcopy(cfg)))
        yield client, 'a1', lambda: files['dynamic.yml']
        store.save_agents_file([])
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})


def _key(agent_id, name):
    return (f'agent_{agent_id}::' if agent_id else '') + f'tp::{name}'


def _ledger():
    return settings_mod.load_settings().get('managed_middlewares', {}) or {}


def _save(box, name, original=''):
    client, agent_id, _ = box
    form = dict(protocol='http', serviceName=name, entryPoints=['https', ''], scheme='https', passHostHeader='true',
                certResolver=['__disabled__', '__disabled__'], httpRule=f'Host(`{name}.example.com`)',
                targetIp=['10.0.0.9', '', ''], targetPort=['443', '', ''], insecureSkipVerify='true')
    if original:
        form.update(isEdit='true', originalId=original)
    return post_form(client, '/save', agent_id=agent_id, **form)


def test_deleting_a_route_made_in_the_form_removes_its_transport(box):
    client, agent_id, cfg = box
    assert _save(box, 'web').status_code == 200
    assert 'web-transport' in cfg()['http']['serversTransports']
    assert _key(agent_id, 'web-transport') in _ledger()
    res = post_form(client, '/delete/web', agent_id=agent_id)
    assert res.status_code == 200, res.get_data(as_text=True)
    assert 'web-transport' not in (cfg()['http'].get('serversTransports') or {})
    assert _key(agent_id, 'web-transport') not in _ledger()


def test_renaming_a_route_removes_the_old_transport(box):
    _, agent_id, cfg = box
    assert _save(box, 'web').status_code == 200
    res = _save(box, 'site', original='web')
    assert res.status_code == 200, res.get_data(as_text=True)
    transports = cfg()['http']['serversTransports']
    assert 'web-transport' not in transports
    assert transports['site-transport'] == {'insecureSkipVerify': True}
    assert _key(agent_id, 'web-transport') not in _ledger()
    assert _key(agent_id, 'site-transport') in _ledger()


def test_a_transport_another_service_uses_is_kept_on_delete(box):
    client, agent_id, cfg = box
    assert _save(box, 'web').status_code == 200
    shared = copy.deepcopy(cfg())
    shared['http']['services']['keep-service']['loadBalancer']['serversTransport'] = 'web-transport'
    if agent_id:
        import app as A
        A._agent_write_config(None, 'dynamic.yml', shared)
    else:
        write_config(json.dumps(shared))
    assert post_form(client, '/delete/web', agent_id=agent_id).status_code == 200
    assert 'web-transport' in cfg()['http']['serversTransports']
