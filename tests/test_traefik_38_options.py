import copy
import json

import pytest
from conftest import post_form, post_json, read_config, write_config

import core.agents_store as store

HDR = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}
SVC = {'loadBalancer': {'servers': [{'url': 'http://10.0.0.5:80'}]}}


@pytest.fixture(params=['host', 'agent'])
def box(request, client, monkeypatch):
    import app as A
    if request.param == 'host':
        yield client, '', lambda cfg: write_config(json.dumps(cfg)), \
            lambda: json.loads(json.dumps(read_config()))['http']
        return
    files = {}
    store.save_agents_file([{'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}])
    monkeypatch.setattr(A, '_agent_load_configs', lambda agent: copy.deepcopy(files))
    monkeypatch.setattr(A, '_agent_write_config',
                        lambda agent, name, cfg: files.__setitem__(name, copy.deepcopy(cfg)))
    yield client, 'a1', lambda cfg: files.__setitem__('dynamic.yml', cfg), \
        lambda: json.loads(json.dumps(files['dynamic.yml']))['http']
    store.save_agents_file([])


def _save(box, status=200, **extra):
    client, agent, _put, _http = box
    form = dict(serviceName='web', protocol='http', httpRule='Host(`web.example.com`)', scheme='http',
                targetIp='10.0.0.5', targetPort='80', passHostHeader='true', certResolver='__disabled__',
                agent_id=agent, isEdit='true', originalId='web')
    form.update(extra)
    r = post_form(client, '/save', **form)
    assert r.status_code == status, r.get_data(as_text=True)
    return r


ALL = dict(routerReadTimeout='10s', routerWriteTimeout='1m', backendReadTimeout='5s', backendWriteTimeout='6',
           peerCertSans='backend.example.com\nspiffe://example.org/b\n')
SANS = [{'type': 'DNSName', 'value': 'backend.example.com'}, {'type': 'URI', 'value': 'spiffe://example.org/b'}]


def _new(box, **extra):
    box[2]({'http': {'routers': {}, 'services': {}}})
    _save(box, isEdit='false', originalId='', **extra)


def test_every_route_option_is_written(box):
    _new(box, **ALL)
    http = box[3]()
    assert http['routers']['web']['respondingTimeouts'] == {'readTimeout': '10s', 'writeTimeout': '1m'}
    assert http['serversTransports']['web-transport'] == {
        'forwardingTimeouts': {'readTimeout': '5s', 'writeTimeout': 6}, 'peerCertSANs': SANS}
    assert http['services']['web-service']['loadBalancer']['serversTransport'] == 'web-transport'


def test_a_save_without_the_fields_changes_nothing(box):
    _new(box, **ALL)
    before = box[3]()
    _save(box)
    assert box[3]() == before


def test_empty_fields_remove_the_options(box):
    _new(box, **ALL)
    _save(box, **{k: '' for k in ALL})
    http = box[3]()
    assert 'respondingTimeouts' not in http['routers']['web']
    assert 'serversTransports' not in http


def test_a_rename_keeps_the_options(box):
    _new(box, **ALL)
    _save(box, serviceName='web2', **ALL)
    http = box[3]()
    assert 'web' not in http['routers']
    assert http['routers']['web2']['respondingTimeouts'] == {'readTimeout': '10s', 'writeTimeout': '1m'}


def test_backend_timeouts_and_streaming_live_together(box):
    _new(box, backendReadTimeout='5s', backendWriteTimeout='',
         streamingPresetPresent='true', streamingPresetEnabled='true')
    timeouts = box[3]()['serversTransports']['web-transport']['forwardingTimeouts']
    assert timeouts == {'dialTimeout': '30s', 'responseHeaderTimeout': '0s', 'idleConnTimeout': '90s',
                        'readTimeout': '5s'}
    _save(box, backendReadTimeout='5s', backendWriteTimeout='',
          streamingPresetPresent='true', streamingPresetEnabled='false')
    assert box[3]()['serversTransports']['web-transport']['forwardingTimeouts'] == {'readTimeout': '5s'}


def test_router_timeouts_work_on_a_route_that_uses_a_service(box):
    box[2]({'http': {'routers': {}, 'services': {'pool': copy.deepcopy(SVC)}}})
    _save(box, isEdit='false', originalId='', serviceRef='pool', routerReadTimeout='0', routerWriteTimeout='')
    assert box[3]()['routers']['web']['respondingTimeouts'] == {'readTimeout': 0}


def test_a_transport_that_is_not_ours_is_not_touched(box):
    tp = {'peerCertSANs': [{'type': 'DNSName', 'value': 'x.example.com'}]}
    box[2]({'http': {'routers': {'web': {'rule': 'Host(`web.example.com`)', 'service': 'web-service'}},
                     'services': {'web-service': copy.deepcopy(SVC)},
                     'serversTransports': {'web-transport': copy.deepcopy(tp)}}})
    _save(box, peerCertSans='y.example.com')
    assert box[3]()['serversTransports']['web-transport'] == tp


@pytest.mark.parametrize('bad', [
    {'routerReadTimeout': 'soon'}, {'backendWriteTimeout': '5 s'}, {'peerCertSans': 'bad name`'},
    {'routerReadTimeout': '2m', 'routerWriteTimeout': '90s'}, {'routerReadTimeout': '1500ms', 'routerWriteTimeout': '1'}])
def test_bad_values_are_refused(box, bad):
    box[2]({'http': {'routers': {}, 'services': {}}})
    _save(box, status=400, isEdit='false', originalId='', **bad)


@pytest.mark.parametrize('ok', [
    {'routerReadTimeout': '1h', 'routerWriteTimeout': '0'}, {'routerReadTimeout': '1m30s', 'routerWriteTimeout': '90'}])
def test_a_write_timeout_of_zero_or_the_same_length_is_fine(box, ok):
    _new(box, **ok)


def test_the_route_row_carries_the_values(client):
    box = (client, '', lambda cfg: write_config(json.dumps(cfg)), None)
    _new(box, **ALL)
    row = next(a for a in client.get('/api/routes').get_json()['apps'] if a['name'] == 'web')
    assert {k: row[k] for k in ALL if k != 'peerCertSans'} == {k: v for k, v in ALL.items() if k != 'peerCertSans'}
    assert row['peerCertSans'] == [s['value'] for s in SANS]


def _service(box, **extra):
    client, agent, _put, _http = box
    data = dict(name='m', type='mirroring', agent_id=agent, configFile='dynamic.yml' if agent else '', children=[
        {'kind': 'service', 'name': 'a', 'percent': 0}, {'kind': 'service', 'name': 'b', 'percent': 10}])
    data.update(extra)
    r = client.post('/api/services', json=data, headers=HDR)
    assert r.status_code == 200, r.get_data(as_text=True)
    return box[3]()['services']['m']


def test_stream_body_of_a_mirroring_service(box):
    box[2]({'http': {'services': {'a': copy.deepcopy(SVC), 'b': copy.deepcopy(SVC)}}})
    assert _service(box, streamBody=True)['mirroring']['streamBody'] is True
    assert _service(box, originalName='m')['mirroring']['streamBody'] is True
    assert 'streamBody' not in _service(box, originalName='m', streamBody=False)['mirroring']


def test_stream_body_is_ignored_on_other_types(box):
    box[2]({'http': {'services': {'a': copy.deepcopy(SVC), 'b': copy.deepcopy(SVC)}}})
    assert 'streamBody' not in json.dumps(_service(box, type='weighted', streamBody=True))


def _section(client, raw, section, action, name, data, status=200):
    r = post_json(client, '/api/static/section', {
        'action': action, 'section': section, 'name': name, 'data': data, 'current_raw': raw})
    assert r.status_code == status, r.get_data(as_text=True)
    return r.get_json()


RES = {'email': 'a@example.com', 'storage': '/acme.json', 'challenge_type': 'tlsChallenge'}


def test_reuse_private_key_is_only_written_when_off(client):
    raw = 'certificatesResolvers: {}\n'
    for data, want in (({}, None), ({'reuse_private_key': True}, None), ({'reuse_private_key': False}, False)):
        out = _section(client, raw, 'resolvers', 'add', 'le', {**RES, **data})
        assert out['parsed']['certificatesResolvers']['le']['acme'].get('reusePrivateKey') is want
    kept = _section(client, out['raw'], 'resolvers', 'edit', 'le', RES)
    assert kept['parsed']['certificatesResolvers']['le']['acme']['reusePrivateKey'] is False
    back = _section(client, out['raw'], 'resolvers', 'edit', 'le', {**RES, 'reuse_private_key': True})
    assert 'reusePrivateKey' not in back['parsed']['certificatesResolvers']['le']['acme']


def test_the_plugin_engine(client):
    raw = 'experimental:\n  plugins:\n    p:\n      moduleName: github.com/a/b\n      version: v1\n'
    on = _section(client, raw, 'system', 'set', '', {'plugin_runtime': 'v2'})
    assert on['parsed']['experimental']['defaultRuntimeVersion'] == 'v2'
    assert 'p' in on['parsed']['experimental']['plugins']
    kept = _section(client, on['raw'], 'system', 'set', '', {})
    assert kept['parsed']['experimental']['defaultRuntimeVersion'] == 'v2'
    off = _section(client, on['raw'], 'system', 'set', '', {'plugin_runtime': ''})
    assert 'defaultRuntimeVersion' not in off['parsed']['experimental']
    alone = _section(client, 'experimental:\n  defaultRuntimeVersion: v2\n', 'system', 'set', '', {'plugin_runtime': ''})
    assert 'experimental' not in alone['parsed']
    _section(client, raw, 'system', 'set', '', {'plugin_runtime': 'v3'}, status=400)
