import copy
import json

import pytest
from conftest import post_form, post_json, read_config, write_config

import core.agents_store as store
from core import transport_tls

SVC = {'loadBalancer': {'servers': [{'url': 'http://10.0.0.5:80'}]}}
ALL = dict(stMinVersion='VersionTLS12', stMaxVersion='VersionTLS13',
           stCipherSuites='TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384\nTLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384\nTLS_AES_128_GCM_SHA256\n',
           stCurvePreferences='X25519MLKEM768\nX25519')
WRITTEN = {'minVersion': 'VersionTLS12', 'maxVersion': 'VersionTLS13',
           'cipherSuites': ['TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384', 'TLS_AES_128_GCM_SHA256'],
           'curvePreferences': ['X25519MLKEM768', 'X25519']}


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
    form = dict(serviceName='web', protocol='http', httpRule='Host(`web.example.com`)', scheme='https',
                targetIp='10.0.0.5', targetPort='443', passHostHeader='true', certResolver='__disabled__',
                agent_id=agent, isEdit='true', originalId='web')
    form.update(extra)
    r = post_form(client, '/save', **form)
    assert r.status_code == status, r.get_data(as_text=True)
    return r


def _new(box, **extra):
    box[2]({'http': {'routers': {}, 'services': {}}})
    _save(box, isEdit='false', originalId='', **extra)


def test_route_transport_gets_all_four_fields(box):
    _new(box, **ALL)
    http = box[3]()
    assert http['serversTransports']['web-transport'] == WRITTEN
    assert http['services']['web-service']['loadBalancer']['serversTransport'] == 'web-transport'


def test_route_save_without_the_fields_keeps_them(box):
    _new(box, **ALL)
    before = box[3]()
    _save(box)
    assert box[3]() == before


def test_older_traefik_form_keeps_values_written_by_hand(box):
    box[2]({'http': {'routers': {}, 'services': {}}})
    _save(box, isEdit='false', originalId='', insecureSkipVerify='true', **ALL)
    _save(box, insecureSkipVerify='true', stMinVersion='VersionTLS12', stMaxVersion='VersionTLS13', stCipherSuites='')
    tp = box[3]()['serversTransports']['web-transport']
    assert tp['curvePreferences'] == ['X25519MLKEM768', 'X25519']
    assert 'cipherSuites' not in tp


def test_empty_fields_remove_the_keys_and_the_transport(box):
    _new(box, **ALL)
    _save(box, **{k: '' for k in ALL})
    assert 'serversTransports' not in box[3]()


def test_other_transport_keys_survive(box):
    _new(box, insecureSkipVerify='true', backendServerName='b.example.com', **ALL)
    _save(box, insecureSkipVerify='true', backendServerName='b.example.com', stCurvePreferences='MLKEM1024')
    tp = box[3]()['serversTransports']['web-transport']
    assert tp['insecureSkipVerify'] is True and tp['serverName'] == 'b.example.com'
    assert tp['curvePreferences'] == ['MLKEM1024'] and tp['minVersion'] == 'VersionTLS12'


def test_a_transport_that_is_not_ours_is_not_touched(box):
    tp = {'minVersion': 'VersionTLS13', 'curvePreferences': ['X25519']}
    box[2]({'http': {'routers': {'web': {'rule': 'Host(`web.example.com`)', 'service': 'web-service'}},
                     'services': {'web-service': copy.deepcopy(SVC)},
                     'serversTransports': {'web-transport': copy.deepcopy(tp)}}})
    _save(box, stMinVersion='VersionTLS10', stMaxVersion='VersionTLS11', stCurvePreferences='')
    assert box[3]()['serversTransports']['web-transport'] == tp


def test_the_route_row_carries_the_values(client):
    box = (client, '', lambda cfg: write_config(json.dumps(cfg)), None)
    _new(box, **ALL)
    row = next(a for a in client.get('/api/routes').get_json()['apps'] if a['name'] == 'web')
    assert row['stMinVersion'] == 'VersionTLS12' and row['stMaxVersion'] == 'VersionTLS13'
    assert row['stCipherSuites'] == WRITTEN['cipherSuites']
    assert row['stCurvePreferences'] == WRITTEN['curvePreferences']


@pytest.mark.parametrize('bad', [
    {'stMinVersion': 'VersionTLS14'},
    {'stMaxVersion': 'TLS1.3'},
    {'stCipherSuites': 'TLS_NOT_A_CIPHER'},
    {'stCurvePreferences': 'P256'},
    {'stCurvePreferences': 'X25519\nfoo: bar'},
    {'stCurvePreferences': 'X25519MLKEM768`}'},
    {'stCipherSuites': '<script>alert(1)</script>'},
    {'stMinVersion': 'VersionTLS13', 'stMaxVersion': 'VersionTLS12'},
])
def test_bad_route_values_are_refused(box, bad):
    box[2]({'http': {'routers': {}, 'services': {}}})
    r = _save(box, status=400, isEdit='false', originalId='', **bad)
    assert r.get_json()['ok'] is False
    assert box[3]() == {'routers': {}, 'services': {}}


def test_min_above_the_max_already_in_the_file_is_refused(box):
    _new(box, stMinVersion='VersionTLS10', stMaxVersion='VersionTLS11')
    _save(box, status=400, stMinVersion='VersionTLS13')
    assert box[3]()['serversTransports']['web-transport'] == {'minVersion': 'VersionTLS10', 'maxVersion': 'VersionTLS11'}


def test_a_save_without_the_fields_ignores_a_bad_range_in_the_file(box):
    _new(box, stMinVersion='VersionTLS12', stMaxVersion='VersionTLS13')
    cfg = {'http': box[3]()}
    cfg['http']['serversTransports']['web-transport'] = {'minVersion': 'VersionTLS13', 'maxVersion': 'VersionTLS12'}
    box[2](cfg)
    _save(box, **MOBILE_ROUTE)
    tp = box[3]()['serversTransports']['web-transport']
    assert tp['minVersion'] == 'VersionTLS13' and tp['maxVersion'] == 'VersionTLS12'

def test_the_refusal_message_names_the_field_and_value(client):
    box = (client, '', lambda cfg: write_config(json.dumps(cfg)), None)
    box[2]({'http': {'routers': {}, 'services': {}}})
    form = dict(serviceName='web', protocol='http', httpRule='Host(`web.example.com`)', scheme='https',
                targetIp='10.0.0.5', targetPort='443', certResolver='__disabled__', isEdit='false',
                stCurvePreferences='nope')
    r = post_form(client, '/save', **form)
    assert r.status_code == 400
    assert 'curvePreferences' in r.get_json()['message'] and "'nope'" in r.get_json()['message']


def test_anonymous_and_missing_csrf_are_refused(anon_client, client):
    write_config(json.dumps({'http': {'routers': {}, 'services': {}}}))
    form = dict(serviceName='web', protocol='http', httpRule='Host(`w.example.com`)', scheme='http',
                targetIp='10.0.0.5', targetPort='80', certResolver='__disabled__', isEdit='false', **ALL)
    r = post_form(anon_client, '/save', **form)
    assert r.status_code in (302, 401, 403)
    r = client.post('/save', data=form, headers={'X-Requested-With': 'fetch'})
    assert r.status_code in (400, 403)
    assert 'serversTransports' not in json.dumps(read_config())


def _section(client, raw, data, status=200):
    r = post_json(client, '/api/static/section', {
        'action': 'set', 'section': 'system', 'name': '', 'data': data, 'current_raw': raw})
    assert r.status_code == status, r.get_data(as_text=True)
    return r.get_json()


STATIC_ALL = {
    'st_min_version': 'VersionTLS12', 'st_max_version': 'VersionTLS13',
    'st_cipher_suites': ['TLS_AES_128_GCM_SHA256', 'TLS_AES_128_GCM_SHA256'],
    'st_curve_preferences': ['SecP256r1MLKEM768', 'X25519'],
    'tcp_st_min_version': 'VersionTLS13', 'tcp_st_max_version': '',
    'tcp_st_cipher_suites': [], 'tcp_st_curve_preferences': ['X25519MLKEM768'],
    'strict_http_st': True,
}
RAW = 'entryPoints:\n  web:\n    address: ":80"\n'


def test_static_defaults_are_written(client):
    out = _section(client, RAW, STATIC_ALL)['parsed']
    assert out['serversTransport'] == {'minVersion': 'VersionTLS12', 'maxVersion': 'VersionTLS13',
                                       'cipherSuites': ['TLS_AES_128_GCM_SHA256'],
                                       'curvePreferences': ['SecP256r1MLKEM768', 'X25519']}
    assert out['tcpServersTransport'] == {'tls': {'minVersion': 'VersionTLS13', 'curvePreferences': ['X25519MLKEM768']}}
    assert out['core'] == {'strictHTTPServersTransport': True}


def test_static_save_without_the_fields_keeps_them(client):
    on = _section(client, RAW, STATIC_ALL)
    kept = _section(client, on['raw'], {'st_insecure': False})
    assert kept['parsed']['tcpServersTransport'] == on['parsed']['tcpServersTransport']
    assert kept['parsed']['core'] == {'strictHTTPServersTransport': True}
    for key in ('minVersion', 'maxVersion', 'cipherSuites', 'curvePreferences'):
        assert kept['parsed']['serversTransport'][key] == on['parsed']['serversTransport'][key]


def test_static_empty_fields_remove_the_keys(client):
    on = _section(client, RAW, STATIC_ALL)
    off = _section(client, on['raw'], {k: ('' if isinstance(v, str) else [] if isinstance(v, list) else False)
                                       for k, v in STATIC_ALL.items()})
    assert 'serversTransport' not in off['parsed']
    assert 'tcpServersTransport' not in off['parsed']
    assert 'core' not in off['parsed']


def test_static_tcp_keeps_its_other_keys(client):
    raw = RAW + 'tcpServersTransport:\n  dialTimeout: 5s\n  tls:\n    insecureSkipVerify: true\n'
    out = _section(client, raw, {'tcp_st_min_version': 'VersionTLS12', 'tcp_st_max_version': '',
                                 'tcp_st_cipher_suites': [], 'tcp_st_curve_preferences': []})['parsed']
    assert out['tcpServersTransport'] == {'dialTimeout': '5s', 'tls': {'insecureSkipVerify': True, 'minVersion': 'VersionTLS12'}}
    off = _section(client, raw, {'tcp_st_min_version': '', 'tcp_st_max_version': '',
                                 'tcp_st_cipher_suites': [], 'tcp_st_curve_preferences': []})['parsed']
    assert off['tcpServersTransport'] == {'dialTimeout': '5s', 'tls': {'insecureSkipVerify': True}}


def test_static_empty_tcp_tls_written_by_hand_is_left_alone(client):
    raw = RAW + 'tcpServersTransport:\n  tls: {}\n'
    out = _section(client, raw, {'tcp_st_min_version': '', 'tcp_st_max_version': '',
                                 'tcp_st_cipher_suites': [], 'tcp_st_curve_preferences': []})['parsed']
    assert out['tcpServersTransport'] == {'tls': {}}


def test_static_strict_toggle_keeps_the_other_core_keys(client):
    raw = RAW + 'core:\n  strictTLSOptions: true\n'
    on = _section(client, raw, {'strict_http_st': True})['parsed']
    assert on['core'] == {'strictTLSOptions': True, 'strictHTTPServersTransport': True}
    off = _section(client, raw, {'strict_http_st': False})['parsed']
    assert off['core'] == {'strictTLSOptions': True}
    truthy = _section(client, raw, {'strict_http_st': 'yes'})['parsed']
    assert 'strictHTTPServersTransport' not in truthy['core']


@pytest.mark.parametrize('bad', [
    {'st_min_version': 'VersionSSL30'},
    {'st_cipher_suites': ['TLS_NOPE']},
    {'st_cipher_suites': 'TLS_AES_128_GCM_SHA256'.lower()},
    {'st_curve_preferences': [['X25519']]},
    {'st_curve_preferences': {'a': 'X25519'}},
    {'st_curve_preferences': 7},
    {'tcp_st_curve_preferences': ['X25519', 'evil\n  injected: true']},
    {'tcp_st_min_version': 13},
    {'st_min_version': 'VersionTLS13', 'st_max_version': 'VersionTLS10'},
    {'tcp_st_min_version': 'VersionTLS13', 'tcp_st_max_version': 'VersionTLS12'},
])
def test_static_bad_values_are_refused(client, bad):
    _section(client, RAW, bad, status=400)


def test_static_min_above_the_max_in_the_file_is_refused(client):
    raw = RAW + 'serversTransport:\n  maxVersion: VersionTLS12\n'
    _section(client, raw, {'st_min_version': 'VersionTLS13'}, status=400)


def test_static_save_without_the_fields_ignores_a_bad_range_in_the_file(client):
    raw = (RAW + 'serversTransport:\n  minVersion: VersionTLS13\n  maxVersion: VersionTLS12\n'
           'tcpServersTransport:\n  tls:\n    minVersion: VersionTLS13\n    maxVersion: VersionTLS12\n')
    out = _section(client, raw, MOBILE_SYSTEM)['parsed']
    assert out['serversTransport'] == {'minVersion': 'VersionTLS13', 'maxVersion': 'VersionTLS12'}
    assert out['tcpServersTransport'] == {'tls': {'minVersion': 'VersionTLS13', 'maxVersion': 'VersionTLS12'}}


def test_static_section_needs_a_session_and_csrf(anon_client, client):
    body = {'action': 'set', 'section': 'system', 'name': '', 'data': STATIC_ALL, 'current_raw': RAW}
    r = anon_client.post('/api/static/section', json=body, headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code in (302, 401, 403)
    r = client.post('/api/static/section', json=body, headers={'X-Requested-With': 'fetch'})
    assert r.status_code in (400, 403)


def test_allowlists_match_traefik_3722_and_382():
    assert len(transport_tls.CIPHER_SUITES) == 28
    assert set(transport_tls.VERSIONS) == {'VersionTLS10', 'VersionTLS11', 'VersionTLS12', 'VersionTLS13'}
    assert {'X25519MLKEM768', 'SecP256r1MLKEM768', 'SecP384r1MLKEM1024', 'MLKEM1024'} <= set(transport_tls.CURVES)
    assert len(transport_tls.CURVES) == 16


MOBILE_ROUTE = dict(insecureSkipVerify='true', backendServerName='b.example.com', peerCertSans='b.example.com')
MOBILE_SYSTEM = {'check_new_version': True, 'send_usage': False, 'rule_syntax': '', 'st_insecure': False,
                 'st_root_cas': '', 'st_max_idle': '', 'st_dial': '', 'st_resp_header': '', 'st_idle_conn': ''}
STATIC_FULL = (RAW + 'core:\n  strictHTTPServersTransport: true\n'
               'serversTransport:\n  minVersion: VersionTLS12\n  maxVersion: VersionTLS13\n'
               '  cipherSuites: [TLS_AES_128_GCM_SHA256]\n  curvePreferences: [X25519MLKEM768]\n'
               'tcpServersTransport:\n  tls:\n    minVersion: VersionTLS13\n    maxVersion: VersionTLS13\n'
               '    cipherSuites: [TLS_AES_256_GCM_SHA384]\n    curvePreferences: [MLKEM1024]\n')


def test_a_mobile_route_save_keeps_the_tls_fields(box):
    _new(box, **MOBILE_ROUTE, **ALL)
    _save(box, **MOBILE_ROUTE)
    tp = box[3]()['serversTransports']['web-transport']
    assert {k: tp[k] for k in WRITTEN} == WRITTEN
    _save(box, insecureSkipVerify='false')
    tp = box[3]()['serversTransports']['web-transport']
    assert {k: tp[k] for k in WRITTEN} == WRITTEN and 'insecureSkipVerify' not in tp


def test_a_mobile_static_save_keeps_the_tls_fields(client):
    out = _section(client, STATIC_FULL, MOBILE_SYSTEM)['parsed']
    assert out['core'] == {'strictHTTPServersTransport': True}
    assert out['serversTransport'] == {'minVersion': 'VersionTLS12', 'maxVersion': 'VersionTLS13',
                                       'cipherSuites': ['TLS_AES_128_GCM_SHA256'], 'curvePreferences': ['X25519MLKEM768']}
    assert out['tcpServersTransport'] == {'tls': {'minVersion': 'VersionTLS13', 'maxVersion': 'VersionTLS13',
                                                  'cipherSuites': ['TLS_AES_256_GCM_SHA384'], 'curvePreferences': ['MLKEM1024']}}


def test_the_mobile_checks_catch_absent_treated_as_empty(client, monkeypatch):
    import app as A
    real = transport_tls.parse
    monkeypatch.setattr(A._tp_tls, 'parse', lambda source, keys: real({**{k: '' for k in keys.values()}, **source}, keys))
    out = _section(client, STATIC_FULL, MOBILE_SYSTEM)['parsed']
    assert 'serversTransport' not in out and 'tcpServersTransport' not in out
    box = (client, '', lambda cfg: write_config(json.dumps(cfg)), lambda: json.loads(json.dumps(read_config()))['http'])
    _new(box, **MOBILE_ROUTE, **ALL)
    _save(box, **MOBILE_ROUTE)
    assert 'minVersion' not in box[3]()['serversTransports']['web-transport']
