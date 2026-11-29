import copy
import json

import pytest
from conftest import post_form, read_config, write_config

import core.agents_store as store

DOMAINS = [{'main': 'example.com', 'sans': ['*.example.com']},
           {'main': 'example.org', 'sans': ['*.example.org', 'deep.example.org']},
           {'main': 'example.net'}]
TLS = {'certResolver': 'letsencrypt', 'domains': DOMAINS}


def _config():
    return {'http': {
        'routers': {'web': {'rule': 'Host(`web.example.com`)', 'entryPoints': ['https'],
                            'service': 'web-service', 'tls': copy.deepcopy(TLS)}},
        'services': {'web-service': {'loadBalancer': {'servers': [{'url': 'http://10.0.0.5:80'}]}}}}}


@pytest.fixture(params=['host', 'agent'])
def box(request, client, monkeypatch):
    import app as A
    if request.param == 'host':
        write_config(json.dumps(_config()))
        yield client, '', lambda: read_config()['http']['routers']
        return
    files = {'dynamic.yml': _config()}
    store.save_agents_file([{'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}])
    monkeypatch.setattr(A, '_agent_load_configs', lambda agent: copy.deepcopy(files))
    monkeypatch.setattr(A, '_agent_write_config', lambda agent, name, cfg: files.__setitem__(name, copy.deepcopy(cfg)))
    yield client, 'a1', lambda: files['dynamic.yml']['http']['routers']
    store.save_agents_file([])


def _edit(box, **extra):
    client, agent_id, routers = box
    form = dict(isEdit='true', originalId='web', serviceName='web', protocol='http', agent_id=agent_id,
                httpRule='Host(`web.example.com`)', entryPoints=['https', ''], scheme='http',
                targetIp=['10.0.0.5', '', ''], targetPort=['80', '', ''], passHostHeader='true',
                certResolver=['letsencrypt', ''], tlsWildcardMain='example.com',
                tlsWildcardSans='*.example.com')
    form.update(extra)
    r = post_form(client, '/save', **form)
    assert r.status_code < 400, r.get_data(as_text=True)
    return routers()


def test_editing_a_route_keeps_every_domain(box):
    assert _edit(box, targetPort=['81', '', ''])['web']['tls'] == TLS


def test_changing_the_first_domain_keeps_the_others(box):
    tls = _edit(box, tlsWildcardMain='example.dev', tlsWildcardSans='')['web']['tls']
    assert tls['domains'] == [{'main': 'example.dev'}] + DOMAINS[1:]


def test_renaming_keeps_every_domain(box):
    routers = _edit(box, serviceName='web2')
    assert 'web' not in routers
    assert routers['web2']['tls'] == TLS


def test_changing_the_resolver_keeps_every_domain(box):
    assert _edit(box, certResolver=['other', ''])['web']['tls'] == {**TLS, 'certResolver': 'other'}


def test_the_first_domain_typed_as_one_of_the_others_is_not_doubled(box):
    tls = _edit(box, tlsWildcardMain='example.net', tlsWildcardSans='')['web']['tls']
    assert tls['domains'] == [{'main': 'example.net'}, DOMAINS[1]]


def test_turning_the_domains_off_removes_them(box):
    assert _edit(box, tlsWildcardMain='', tlsWildcardSans='')['web']['tls'] == {'certResolver': 'letsencrypt'}


def test_turning_tls_off_removes_the_block(box):
    assert 'tls' not in _edit(box, certResolver=['__disabled__', ''])['web']


def test_a_new_route_takes_no_domains_from_an_existing_one(box):
    tls = _edit(box, isEdit='false', originalId='', serviceName='other')['other']['tls']
    assert tls['domains'] == DOMAINS[:1]


def test_a_disabled_route_keeps_every_domain(client):
    from core.settings import load_settings
    write_config(json.dumps(_config()))
    row = next(a for a in client.get('/api/routes').get_json()['apps'] if a['name'] == 'web')
    client.post(f"/api/routes/{row['id']}/toggle", json={'enable': False},
                headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    form = dict(isEdit='true', originalId=row['id'], serviceName='web', protocol='http',
                configFile=row['configFile'], httpRule=row['rule'], entryPoints=['https', ''], scheme='http',
                targetIp=['10.0.0.5', '', ''], targetPort=['81', '', ''], passHostHeader='true',
                certResolver=['letsencrypt', ''], tlsWildcardMain='example.com', tlsWildcardSans='*.example.com')
    r = post_form(client, '/save', **form)
    assert r.status_code < 400, r.get_data(as_text=True)
    snaps = list(load_settings()['disabled_routes'].values())
    assert len(snaps) == 1
    assert snaps[0]['router']['tls'] == TLS
