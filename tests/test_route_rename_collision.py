import copy
import json

import pytest
from conftest import post_form, read_config, write_config

import core.agents_store as store

HTTP = {'routers': {'a': {'rule': 'Host(`a.example.com`)', 'entryPoints': ['https'], 'service': 'a-service'},
                    'b': {'rule': 'Host(`b.example.com`)', 'entryPoints': ['https'], 'service': 'b-service'}},
        'services': {'a-service': {'loadBalancer': {'servers': [{'url': 'http://10.0.0.1:80'}]}},
                     'b-service': {'loadBalancer': {'servers': [{'url': 'http://10.0.0.2:80'}]}}}}
TCP = {'routers': {'ta': {'rule': 'HostSNI(`*`)', 'entryPoints': ['tcp'], 'service': 'ta-service'},
                   'tb': {'rule': 'HostSNI(`*`)', 'entryPoints': ['tcp'], 'service': 'tb-service'}},
       'services': {'ta-service': {'loadBalancer': {'servers': [{'address': '10.0.0.1:22'}]}},
                    'tb-service': {'loadBalancer': {'servers': [{'address': '10.0.0.2:22'}]}}}}
UDP = {'routers': {'ua': {'entryPoints': ['udp'], 'service': 'ua-service'},
                   'ub': {'entryPoints': ['udp'], 'service': 'ub-service'}},
       'services': {'ua-service': {'loadBalancer': {'servers': [{'address': '10.0.0.1:53'}]}},
                    'ub-service': {'loadBalancer': {'servers': [{'address': '10.0.0.2:53'}]}}}}


def _config():
    return {'http': copy.deepcopy(HTTP), 'tcp': copy.deepcopy(TCP), 'udp': copy.deepcopy(UDP)}


@pytest.fixture(params=['host', 'agent'])
def box(request, client, monkeypatch):
    import app as A
    if request.param == 'host':
        write_config(json.dumps(_config()))
        yield client, '', read_config
        return
    files = {'dynamic.yml': _config()}
    store.save_agents_file([{'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}])
    monkeypatch.setattr(A, '_agent_load_configs', lambda agent: copy.deepcopy(files))
    monkeypatch.setattr(A, '_agent_write_config', lambda agent, name, cfg: files.__setitem__(name, copy.deepcopy(cfg)))
    yield client, 'a1', lambda: files['dynamic.yml']
    store.save_agents_file([])


def _form(protocol, **extra):
    form = dict(protocol=protocol, entryPoints=['https', 'tcp'], scheme='http', passHostHeader='true',
                certResolver=['__disabled__', '__disabled__'])
    if protocol == 'http':
        form.update(httpRule='Host(`x.example.com`)', targetIp=['10.0.0.9', '', ''], targetPort=['80', '', ''])
    elif protocol == 'tcp':
        form.update(tcpRule='HostSNI(`*`)', targetIp=['', '10.0.0.9', ''], targetPort=['', '22', ''])
    else:
        form.update(targetIp=['', '', '10.0.0.9'], targetPort=['', '', '53'])
    form.update(extra)
    return form


def _save(box, protocol, **extra):
    client, agent_id, _ = box
    return post_form(client, '/save', agent_id=agent_id, **_form(protocol, **extra))


NAMES = {'http': ('a', 'b'), 'tcp': ('ta', 'tb'), 'udp': ('ua', 'ub')}


@pytest.mark.parametrize('protocol', ['http', 'tcp', 'udp'])
@pytest.mark.parametrize('detach', [False, True])
def test_rename_onto_an_existing_route_is_refused(box, protocol, detach):
    src, dst = NAMES[protocol]
    before = box[2]()
    extra = {'detachServiceRef': 'true'} if detach else {}
    r = _save(box, protocol, isEdit='true', originalId=src, serviceName=dst, **extra)
    assert r.status_code == 409, r.get_data(as_text=True)
    body = r.get_json()
    assert body['ok'] is False
    assert dst in body['message']
    assert box[2]() == before


@pytest.mark.parametrize('protocol', ['http', 'tcp', 'udp'])
def test_new_route_with_an_existing_name_is_refused(box, protocol):
    _, dst = NAMES[protocol]
    before = box[2]()
    r = _save(box, protocol, isEdit='false', originalId='', serviceName=dst)
    assert r.status_code == 409, r.get_data(as_text=True)
    assert box[2]() == before


@pytest.mark.parametrize('protocol', ['http', 'tcp', 'udp'])
def test_rename_onto_a_free_name_works(box, protocol):
    src, dst = NAMES[protocol]
    r = _save(box, protocol, isEdit='true', originalId=src, serviceName='fresh')
    assert r.status_code == 200, r.get_data(as_text=True)
    routers = box[2]()[protocol]['routers']
    assert 'fresh' in routers and src not in routers
    assert routers[dst] == _config()[protocol]['routers'][dst]
    assert box[2]()[protocol]['services'][f'{dst}-service'] == _config()[protocol]['services'][f'{dst}-service']


@pytest.mark.parametrize('protocol', ['http', 'tcp', 'udp'])
def test_save_without_rename_works(box, protocol):
    src, dst = NAMES[protocol]
    r = _save(box, protocol, isEdit='true', originalId=src, serviceName=src)
    assert r.status_code == 200, r.get_data(as_text=True)
    cfg = box[2]()
    assert src in cfg[protocol]['routers']
    assert cfg[protocol]['routers'][dst] == _config()[protocol]['routers'][dst]


@pytest.mark.parametrize('protocol', ['http', 'tcp', 'udp'])
def test_new_route_with_a_free_name_works(box, protocol):
    r = _save(box, protocol, isEdit='false', originalId='', serviceName='brand-new')
    assert r.status_code == 200, r.get_data(as_text=True)
    assert 'brand-new' in box[2]()[protocol]['routers']


def test_same_name_in_another_protocol_is_allowed(box):
    r = _save(box, 'tcp', isEdit='false', originalId='', serviceName='a')
    assert r.status_code == 200, r.get_data(as_text=True)
    assert box[2]()['http']['routers']['a'] == HTTP['routers']['a']


def test_refused_without_fetch_flashes_and_redirects(client):
    write_config(json.dumps(_config()))
    form = _form('http', isEdit='true', originalId='a', serviceName='b', csrf_token='testtoken')
    r = client.post('/save', data=form, headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 302
    with client.session_transaction() as s:
        assert any('b' in m for _, m in s.get('_flashes', []))
    assert read_config() == _config()


def test_name_in_another_host_config_file_is_refused(client, tmp_path, monkeypatch):
    from core import config as C
    from core import env
    write_config(json.dumps(_config()))
    other = tmp_path / 'other.yml'
    other.write_text(json.dumps({'http': {'routers': {'c': {'rule': 'Host(`c.example.com`)', 'service': 'c-service'}},
                                          'services': {'c-service': {'loadBalancer': {'servers': [{'url': 'http://10.0.0.3'}]}}}}}))
    monkeypatch.setattr(env, 'CONFIG_PATHS', list(env.CONFIG_PATHS) + [str(other)])
    before_other = C.load_config(str(other))
    r = post_form(client, '/save', **_form('http', isEdit='true', originalId='a', serviceName='c'))
    assert r.status_code == 409, r.get_data(as_text=True)
    r = post_form(client, '/save', **_form('http', isEdit='false', originalId='', serviceName='c'))
    assert r.status_code == 409, r.get_data(as_text=True)
    assert read_config() == _config()
    assert C.load_config(str(other)) == before_other


def test_name_in_another_agent_config_file_is_refused(client, monkeypatch):
    import app as A
    files = {'dynamic.yml': _config(),
             'other.yml': {'http': {'routers': {'c': {'rule': 'Host(`c.example.com`)', 'service': 'c-service'}}}}}
    store.save_agents_file([{'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}])
    monkeypatch.setattr(A, '_agent_load_configs', lambda agent: copy.deepcopy(files))
    monkeypatch.setattr(A, '_agent_write_config', lambda agent, name, cfg: files.__setitem__(name, copy.deepcopy(cfg)))
    try:
        r = post_form(client, '/save', agent_id='a1', **_form('http', isEdit='true', originalId='a', serviceName='c'))
        assert r.status_code == 409, r.get_data(as_text=True)
        assert files['dynamic.yml'] == _config()
    finally:
        store.save_agents_file([])


def test_name_of_a_disabled_route_is_refused(client):
    from core.settings import load_settings
    write_config(json.dumps(_config()))
    row = next(a for a in client.get('/api/routes').get_json()['apps'] if a['name'] == 'b')
    client.post(f"/api/routes/{row['id']}/toggle", json={'enable': False},
                headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert load_settings()['disabled_routes']
    r = post_form(client, '/save', **_form('http', isEdit='false', originalId='', serviceName='b'))
    assert r.status_code == 409, r.get_data(as_text=True)


def test_saving_a_disabled_route_without_rename_works(client):
    write_config(json.dumps(_config()))
    row = next(a for a in client.get('/api/routes').get_json()['apps'] if a['name'] == 'b')
    client.post(f"/api/routes/{row['id']}/toggle", json={'enable': False},
                headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    r = post_form(client, '/save', **_form('http', isEdit='true', originalId=row['id'], serviceName='b',
                                           configFile=row.get('configFile', '')))
    assert r.status_code == 200, r.get_data(as_text=True)


def test_an_agent_name_does_not_block_the_host(client, monkeypatch):
    import app as A
    write_config(json.dumps({'http': copy.deepcopy(HTTP)}))
    store.save_agents_file([{'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}])
    monkeypatch.setattr(A, '_agent_load_configs', lambda agent: {'dynamic.yml': {'http': {'routers': {'z': {}}}}})
    try:
        r = post_form(client, '/save', **_form('http', isEdit='false', originalId='', serviceName='z'))
        assert r.status_code == 200, r.get_data(as_text=True)
    finally:
        store.save_agents_file([])
