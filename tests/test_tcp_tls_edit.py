import copy

import pytest
from conftest import post_form, read_config, write_config

import core.agents_store as store

TLS = {'certResolver': 'letsencrypt', 'options': 'modern',
       'domains': [{'main': 'example.com', 'sans': ['*.example.com']}]}


def _config():
    return {'tcp': {
        'routers': {'mail': {'rule': 'HostSNI(`mail.example.com`)', 'entryPoints': ['smtps'],
                             'service': 'mail-service', 'tls': copy.deepcopy(TLS)}},
        'services': {'mail-service': {'loadBalancer': {'servers': [{'address': '10.0.0.5:465'}]}}}}}


@pytest.fixture(params=['host', 'agent'])
def box(request, client, monkeypatch):
    import json

    import app as A
    if request.param == 'host':
        write_config(json.dumps(_config()))
        yield client, '', lambda: read_config()['tcp']['routers']
        return
    files = {'dynamic.yml': _config()}
    store.save_agents_file([{'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}])
    monkeypatch.setattr(A, '_agent_load_configs', lambda agent: copy.deepcopy(files))
    monkeypatch.setattr(A, '_agent_write_config', lambda agent, name, cfg: files.__setitem__(name, copy.deepcopy(cfg)))
    yield client, 'a1', lambda: files['dynamic.yml']['tcp']['routers']
    store.save_agents_file([])


def _edit(box, **extra):
    client, agent_id, routers = box
    form = dict(isEdit='true', originalId='mail', serviceName='mail', protocol='tcp', agent_id=agent_id,
                tcpRule='HostSNI(`mail.example.com`)', entryPoints=['', 'smtps'],
                targetIp=['', '10.0.0.5', ''], targetPort=['', '465', ''],
                certResolver=['', 'letsencrypt'], useTls='true', tlsPassthrough='')
    form.update(extra)
    r = post_form(client, '/save', **form)
    assert r.status_code < 400, r.get_data(as_text=True)
    return routers()


def test_editing_a_tcp_route_keeps_its_domains_and_options(box):
    assert _edit(box, targetPort=['', '466', ''])['mail']['tls'] == TLS


def test_changing_the_resolver_keeps_the_domains(box):
    tls = _edit(box, certResolver=['', 'other'])['mail']['tls']
    assert tls == {**TLS, 'certResolver': 'other'}


def test_renaming_a_tcp_route_keeps_the_domains(box):
    routers = _edit(box, serviceName='mail2')
    assert 'mail' not in routers
    assert routers['mail2']['tls'] == TLS


def test_switching_to_an_external_cert_keeps_the_domains(box):
    tls = _edit(box, certResolver=['', '__none__'])['mail']['tls']
    assert tls == {'options': 'modern', 'domains': TLS['domains']}


def test_passthrough_drops_the_domains(box):
    assert _edit(box, useTls='', tlsPassthrough='true')['mail']['tls'] == {'passthrough': True}


def test_turning_tls_off_removes_the_block(box):
    assert 'tls' not in _edit(box, useTls='')['mail']


def test_a_no_tls_resolver_is_never_written_as_a_resolver_name(box):
    tls = _edit(box, certResolver=['', '__disabled__'])['mail']['tls']
    assert tls == {'options': 'modern', 'domains': TLS['domains']}


def test_a_new_tcp_route_with_tls_and_no_resolver_gets_an_empty_block(box):
    routers = _edit(box, isEdit='false', originalId='', serviceName='fresh', certResolver=['', '__disabled__'])
    assert routers['fresh']['tls'] == {}
