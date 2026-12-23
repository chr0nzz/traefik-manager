import copy
import json

import pytest
from conftest import post_form, read_config, write_config

import core.agents_store as store
import core.settings as settings_mod
from core import routes_build as rb

TCP = {'routers': {'db': {'rule': 'HostSNI(`*`)', 'entryPoints': ['tcp'], 'service': 'db-service'},
                   'other': {'rule': 'HostSNI(`*`)', 'entryPoints': ['tcp'], 'service': 'other-service'}},
       'services': {'db-service': {'loadBalancer': {'servers': [{'address': '10.0.0.1:5432'}]}},
                    'other-service': {'loadBalancer': {'servers': [{'address': '10.0.0.2:22'}]}}}}

FULL = dict(tcpBackendTls='true', tcpBackendServerName='db.internal', tcpInsecureSkipVerify='true',
            tcpPeerCertSans='db.internal\nspiffe://example.org/db',
            tcpStMinVersion='VersionTLS12', tcpStMaxVersion='VersionTLS13',
            tcpStCipherSuites='TLS_AES_128_GCM_SHA256', tcpStCurvePreferences='X25519MLKEM768, X25519',
            tcpDialTimeout='10s', tcpDialKeepAlive='30s', tcpTerminationDelay='-1', tcpProxyProtocol='2')

OFF = dict(tcpBackendTls='false', tcpDialTimeout='', tcpDialKeepAlive='', tcpTerminationDelay='', tcpProxyProtocol='')


def _config(transports=None, link=None):
    tcp = copy.deepcopy(TCP)
    if transports is not None:
        tcp['serversTransports'] = copy.deepcopy(transports)
    if link:
        tcp['services']['db-service']['loadBalancer']['serversTransport'] = link
    return {'tcp': tcp}


@pytest.fixture(params=['host', 'agent'])
def box(request, client, monkeypatch):
    import app as A
    state = {}

    def seed(config):
        if request.param == 'host':
            write_config(json.dumps(config))
        else:
            state['files'] = {'dynamic.yml': copy.deepcopy(config)}

    if request.param == 'host':
        seed(_config())
        yield client, '', read_config, seed
        return
    seed(_config())
    store.save_agents_file([{'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}])
    monkeypatch.setattr(A, '_agent_load_configs', lambda agent: copy.deepcopy(state['files']))
    monkeypatch.setattr(A, '_agent_write_config', lambda agent, name, cfg: state['files'].__setitem__(name, copy.deepcopy(cfg)))
    yield client, 'a1', lambda: state['files']['dynamic.yml'], seed
    store.save_agents_file([])


def _ledger():
    return settings_mod.load_settings().get('managed_middlewares', {}) or {}


def _key(agent_id, name='db-transport'):
    return (f'agent_{agent_id}::' if agent_id else '') + f'tcptp::{name}'


@pytest.fixture(autouse=True)
def clean_ledger():
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})
    yield
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})


def _save(box, name='db', original='db', **extra):
    client, agent_id, _, _ = box
    form = dict(protocol='tcp', serviceName=name, entryPoints=['', 'tcp'], certResolver=['__disabled__', '__disabled__'],
                tcpRule='HostSNI(`*`)', targetIp=['', '10.0.0.1', ''], targetPort=['', '5432', ''])
    if original:
        form['isEdit'] = 'true'
        form['originalId'] = original
    form.update(extra)
    return post_form(client, '/save', agent_id=agent_id, **form)


def test_saving_writes_and_links_an_owned_transport(box):
    _, agent_id, cfg, _ = box
    res = _save(box, **FULL)
    assert res.status_code == 200, res.get_data(as_text=True)
    tcp = cfg()['tcp']
    assert tcp['services']['db-service']['loadBalancer']['serversTransport'] == 'db-transport'
    tp = tcp['serversTransports']['db-transport']
    assert tp['dialTimeout'] == '10s' and tp['dialKeepAlive'] == '30s' and tp['terminationDelay'] == -1
    assert tp['proxyProtocol'] == {'version': 2}
    assert tp['tls']['serverName'] == 'db.internal'
    assert tp['tls']['insecureSkipVerify'] is True
    assert tp['tls']['peerCertSANs'] == [{'type': 'DNSName', 'value': 'db.internal'},
                                         {'type': 'URI', 'value': 'spiffe://example.org/db'}]
    assert tp['tls']['minVersion'] == 'VersionTLS12' and tp['tls']['maxVersion'] == 'VersionTLS13'
    assert tp['tls']['curvePreferences'] == ['X25519MLKEM768', 'X25519']
    assert _key(agent_id) in _ledger()


def test_clearing_everything_removes_the_transport_and_link(box):
    _, agent_id, cfg, _ = box
    assert _save(box, **FULL).status_code == 200
    res = _save(box, **OFF)
    assert res.status_code == 200, res.get_data(as_text=True)
    tcp = cfg()['tcp']
    assert 'serversTransport' not in tcp['services']['db-service']['loadBalancer']
    assert 'db-transport' not in (tcp.get('serversTransports') or {})
    assert _key(agent_id) not in _ledger()


def test_a_save_without_transport_fields_keeps_it(box):
    _, _, cfg, _ = box
    assert _save(box, **FULL).status_code == 200
    assert _save(box).status_code == 200
    tcp = cfg()['tcp']
    assert tcp['services']['db-service']['loadBalancer']['serversTransport'] == 'db-transport'
    assert tcp['serversTransports']['db-transport']['dialTimeout'] == '10s'


def test_a_transport_the_user_made_is_not_overwritten(box):
    _, agent_id, cfg, seed = box
    mine = {'db-transport': {'dialTimeout': '99s', 'tls': {'serverName': 'mine.example'}}}
    seed(_config(mine, link='db-transport'))
    assert _save(box, **FULL).status_code == 200
    tcp = cfg()['tcp']
    assert tcp['serversTransports']['db-transport'] == mine['db-transport']
    assert tcp['services']['db-service']['loadBalancer']['serversTransport'] == 'db-transport'
    assert _key(agent_id) not in _ledger()


def test_file_settings_are_kept_on_edit_and_when_tls_is_turned_off(box):
    _, agent_id, cfg, seed = box
    seed(_config({'db-transport': {'tls': {'rootCAs': ['/certs/ca.pem'], 'certificates': ['/certs/c.pem']}}},
                 link='db-transport'))
    settings_mod.update_settings(managed_middlewares={_key(agent_id): {'kind': 'route-transport', 'route': 'db'}})
    assert _save(box, **FULL).status_code == 200
    tls = cfg()['tcp']['serversTransports']['db-transport']['tls']
    assert tls['rootCAs'] == ['/certs/ca.pem'] and tls['certificates'] == ['/certs/c.pem']
    assert tls['serverName'] == 'db.internal'
    assert _save(box, **OFF).status_code == 200
    assert cfg()['tcp']['serversTransports']['db-transport'] == {
        'tls': {'rootCAs': ['/certs/ca.pem'], 'certificates': ['/certs/c.pem']}}


@pytest.mark.parametrize('extra, needle', [
    (dict(tcpDialTimeout='ten seconds'), 'dialTimeout'),
    (dict(tcpDialKeepAlive='-1'), 'dialKeepAlive'),
    (dict(tcpTerminationDelay='1x'), 'terminationDelay'),
    (dict(tcpBackendTls='true', tcpBackendServerName='bad name'), 'server name'),
    (dict(tcpBackendTls='true', tcpPeerCertSans='not a name!'), 'certificate names'),
    (dict(tcpProxyProtocol='3'), 'PROXY'),
    (dict(tcpBackendTls='true', tcpStCipherSuites='TLS_NOT_REAL'), 'cipherSuites'),
    (dict(tcpBackendTls='true', tcpStMinVersion='VersionTLS13', tcpStMaxVersion='VersionTLS12'), 'minimum'),
    (dict(tcpBackendTls='true', tlsPassthrough='true', useTls='true'), 'passthrough'),
])
def test_bad_values_are_refused_and_nothing_is_written(box, extra, needle):
    _, agent_id, cfg, _ = box
    before = copy.deepcopy(cfg())
    res = _save(box, **extra)
    assert res.status_code == 400
    assert needle.lower() in res.get_json()['message'].lower()
    assert cfg() == before
    assert _key(agent_id) not in _ledger()


def test_deleting_the_route_removes_its_transport(box):
    client, agent_id, cfg, _ = box
    assert _save(box, **FULL).status_code == 200
    res = post_form(client, '/delete/db', agent_id=agent_id)
    assert res.status_code == 200, res.get_data(as_text=True)
    tcp = cfg()['tcp']
    assert 'db' not in tcp['routers']
    assert 'db-transport' not in (tcp.get('serversTransports') or {})
    assert _key(agent_id) not in _ledger()


def test_deleting_keeps_a_transport_another_service_uses(box):
    client, agent_id, cfg, seed = box
    assert _save(box, **FULL).status_code == 200
    shared = copy.deepcopy(cfg())
    shared['tcp']['services']['other-service']['loadBalancer']['serversTransport'] = 'db-transport'
    seed(shared)
    assert post_form(client, '/delete/db', agent_id=agent_id).status_code == 200
    assert 'db-transport' in cfg()['tcp']['serversTransports']


def test_renaming_moves_the_owned_transport(box):
    _, agent_id, cfg, _ = box
    assert _save(box, **FULL).status_code == 200
    res = _save(box, name='postgres', original='db', **FULL)
    assert res.status_code == 200, res.get_data(as_text=True)
    tcp = cfg()['tcp']
    assert 'db-transport' not in tcp['serversTransports']
    assert tcp['serversTransports']['postgres-transport']['dialTimeout'] == '10s'
    svc = tcp['routers']['postgres']['service']
    assert tcp['services'][svc]['loadBalancer']['serversTransport'] == 'postgres-transport'
    assert _key(agent_id) not in _ledger()
    assert _key(agent_id, 'postgres-transport') in _ledger()


def test_the_route_row_shows_the_transport():
    config = _config({'db-transport': {'dialTimeout': '10s', 'terminationDelay': -1, 'proxyProtocol': {},
                                       'tls': {'serverName': 'db.internal', 'rootCAs': ['/x'],
                                               'peerCertSANs': [{'type': 'URI', 'value': 'spiffe://a/b'}],
                                               'cipherSuites': 'not-a-list'}}},
                     link='db-transport')
    row = next(r for r in rb._build_apps(config, '') if r['name'] == 'db')
    assert row['tcpTransport'] == 'db-transport'
    assert row['tcpDialTimeout'] == '10s' and row['tcpTerminationDelay'] == '-1'
    assert row['tcpProxyProtocol'] == '2'
    assert row['tcpBackendTls'] is True and row['tcpBackendServerName'] == 'db.internal'
    assert row['tcpPeerCertSans'] == ['spiffe://a/b']
    assert row['tcpStCipherSuites'] == []
    assert row['tcpTransportFiles'] is True
    plain = next(r for r in rb._build_apps(_config(), '') if r['name'] == 'db')
    assert plain['tcpTransport'] == '' and plain['tcpBackendTls'] is False and plain['tcpProxyProtocol'] == ''
