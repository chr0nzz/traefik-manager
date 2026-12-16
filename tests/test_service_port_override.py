import json

import pytest

from conftest import read_config, write_config, post_form


def _write(cfg):
    write_config(json.dumps(cfg))


def _seed_ref(proto, name, ref, extra_services=None):
    cfg = {proto: {'routers': {name: {'service': ref}}}}
    if proto == 'http':
        cfg[proto]['routers'][name].update(rule=f'Host(`{name}.example.com`)', entryPoints=['https'])
    elif proto == 'tcp':
        cfg[proto]['routers'][name].update(rule='HostSNI(`*`)', entryPoints=['tcp'])
    else:
        cfg[proto]['routers'][name].update(entryPoints=['udp'])
    if extra_services:
        cfg[proto]['services'] = extra_services
    _write(cfg)


def _edit_http(client, name, **extra):
    form = dict(serviceName=name, subdomain=name, protocol='http', scheme='http',
                targetIp='172.18.0.5', targetPort='8080', isEdit='true', originalId=name,
                backendsJsonHttp=json.dumps({'servers': [
                    {'scheme': 'http', 'host': '172.18.0.5', 'port': '8080'}]}))
    form.update(extra)
    return post_form(client, '/save', **form)


def test_edit_without_detach_keeps_the_docker_reference(client):
    _seed_ref('http', 'owncast', 'owncast@docker')
    r = _edit_http(client, 'owncast')
    assert r.status_code < 400, r.data[:300]
    cfg = read_config()
    assert cfg['http']['routers']['owncast']['service'] == 'owncast@docker'
    assert 'owncast-service' not in (cfg['http'].get('services') or {})


def test_detach_switches_a_docker_reference_to_its_own_backend(client):
    _seed_ref('http', 'owncast', 'owncast@docker')
    r = _edit_http(client, 'owncast', detachServiceRef='true')
    assert r.status_code < 400, r.data[:300]
    cfg = read_config()
    assert cfg['http']['routers']['owncast']['service'] == 'owncast-service'
    servers = cfg['http']['services']['owncast-service']['loadBalancer']['servers']
    assert [s['url'] for s in servers] == ['http://172.18.0.5:8080']


def test_detach_never_overwrites_a_file_service_with_the_bare_docker_name(client):
    keep = {'owncast': {'loadBalancer': {'servers': [{'url': 'http://10.9.9.9:1'}]}}}
    _seed_ref('http', 'owncast', 'owncast@docker', extra_services=keep)
    r = _edit_http(client, 'owncast', detachServiceRef='true')
    assert r.status_code < 400, r.data[:300]
    cfg = read_config()
    assert cfg['http']['services']['owncast'] == keep['owncast']
    assert cfg['http']['routers']['owncast']['service'] == 'owncast-service'


@pytest.mark.parametrize('ref', ['shared', 'shared@file'])
def test_detach_is_ignored_for_file_services(client, ref):
    bare = ref.split('@')[0]
    shared = {bare: {'loadBalancer': {'servers': [{'url': 'http://10.0.0.7:80'}]}}}
    cfg = {'http': {'routers': {
        'app1': {'rule': 'Host(`app1.example.com`)', 'service': ref},
        'app2': {'rule': 'Host(`app2.example.com`)', 'service': ref},
    }, 'services': shared}}
    _write(cfg)
    r = _edit_http(client, 'app1', detachServiceRef='true')
    assert r.status_code < 400, r.data[:300]
    out = read_config()
    assert out['http']['routers']['app1']['service'] == ref
    assert out['http']['services'][bare] == shared[bare]


def test_detach_with_a_service_ref_posted_keeps_the_posted_ref(client):
    _seed_ref('http', 'owncast', 'owncast@docker')
    r = _edit_http(client, 'owncast', detachServiceRef='true', serviceRef='other@docker')
    assert r.status_code < 400, r.data[:300]
    assert read_config()['http']['routers']['owncast']['service'] == 'other@docker'


def test_detach_on_a_new_route_changes_nothing(client):
    r = post_form(client, '/save', serviceName='fresh', subdomain='fresh', protocol='http',
                  scheme='http', targetIp='10.0.0.1', targetPort='8080', detachServiceRef='true')
    assert r.status_code < 400, r.data[:300]
    cfg = read_config()
    assert cfg['http']['routers']['fresh']['service'] == 'fresh-service'


@pytest.mark.parametrize('proto,slot,port', [('tcp', 1, '5432'), ('udp', 2, '53')])
def test_detach_works_for_tcp_and_udp(client, proto, slot, port):
    _seed_ref(proto, 'svc', 'svc@docker')
    ips, ports = ['', '', ''], ['', '', '']
    ips[slot], ports[slot] = '172.18.0.9', port
    form = dict(serviceName='svc', subdomain='svc', protocol=proto, targetIp=ips, targetPort=ports,
                isEdit='true', originalId='svc', detachServiceRef='true')
    if proto == 'tcp':
        form['tcpRule'] = 'HostSNI(`*`)'
    if proto == 'udp':
        form['udpEntryPoint'] = 'udp'
    r = post_form(client, '/save', **form)
    assert r.status_code < 400, r.data[:300]
    cfg = read_config()
    assert cfg[proto]['routers']['svc']['service'] == 'svc-service'
    assert cfg[proto]['services']['svc-service']['loadBalancer']['servers'][0]['address'] == f'172.18.0.9:{port}'


def test_detach_still_runs_the_normal_backend_validation(client):
    _seed_ref('http', 'owncast', 'owncast@docker')
    r = _edit_http(client, 'owncast', detachServiceRef='true', targetIp='', targetPort='',
                   backendsJsonHttp='')
    assert r.status_code >= 400
    assert read_config()['http']['routers']['owncast']['service'] == 'owncast@docker'
