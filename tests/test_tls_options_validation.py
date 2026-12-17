import pytest

from conftest import post_json, read_config, write_config


@pytest.fixture(autouse=True)
def _empty_config():
    write_config('http:\n  routers: {}\n')
    yield
    write_config('http:\n  routers: {}\n')


def _profile():
    return ((read_config().get('tls') or {}).get('options') or {}).get('pq')


def test_a_post_quantum_profile_is_saved(client):
    res = post_json(client, '/api/tls-options', {
        'name': 'pq', 'minVersion': 'VersionTLS13',
        'curvePreferences': ['X25519MLKEM768', 'SecP256r1MLKEM768', 'SecP384r1MLKEM1024'],
    })
    assert res.status_code == 200, res.data
    saved = _profile()
    assert saved['minVersion'] == 'VersionTLS13'
    assert list(saved['curvePreferences']) == ['X25519MLKEM768', 'SecP256r1MLKEM768', 'SecP384r1MLKEM1024']


def test_an_empty_curve_list_leaves_traefik_defaults(client):
    res = post_json(client, '/api/tls-options', {'name': 'pq', 'curvePreferences': []})
    assert res.status_code == 200, res.data
    assert 'curvePreferences' not in _profile()


@pytest.mark.parametrize('field,value', [
    ('minVersion', 'VersionTLS14'),
    ('maxVersion', 'tls13'),
    ('cipherSuites', ['TLS_NOT_A_SUITE']),
    ('curvePreferences', ['X25519MLKEM999']),
    ('curvePreferences', 'X25519\n{evil: yaml}'),
    ('curvePreferences', [{'nested': 'object'}]),
    ('clientAuthType', 'TrustEveryone'),
])
def test_unknown_tls_values_are_refused(client, field, value):
    res = post_json(client, '/api/tls-options', {'name': 'pq', field: value})
    assert res.status_code == 400, res.data
    assert _profile() is None, 'a refused profile must not be written'


def test_a_minimum_above_the_maximum_is_refused(client):
    res = post_json(client, '/api/tls-options', {'name': 'pq', 'minVersion': 'VersionTLS13', 'maxVersion': 'VersionTLS12'})
    assert res.status_code == 400
    assert _profile() is None


def test_agent_profiles_are_checked_before_they_are_sent(client, monkeypatch, app_module):
    sent = []
    monkeypatch.setattr(app_module, '_agent_by_id', lambda i: {'id': i, 'name': i, 'url': 'http://x'})
    monkeypatch.setattr(app_module, '_agent_load_configs', lambda a: {'dynamic.yml': {}})
    monkeypatch.setattr(app_module, '_agent_write_config', lambda a, n, c: sent.append(c))
    bad = post_json(client, '/api/tls-options', {'name': 'pq', 'server': 'agent-abc', 'curvePreferences': ['nope']})
    assert bad.status_code == 400
    assert sent == []
    good = post_json(client, '/api/tls-options', {'name': 'pq', 'server': 'agent-abc', 'curvePreferences': ['X25519MLKEM768']})
    assert good.status_code == 200, good.data
    assert list(sent[0]['tls']['options']['pq']['curvePreferences']) == ['X25519MLKEM768']


def test_saving_needs_a_csrf_token(client):
    import json
    res = client.post('/api/tls-options', data=json.dumps({'name': 'pq'}), content_type='application/json',
                      headers={'X-Requested-With': 'fetch'})
    assert res.status_code in (400, 403)
    assert _profile() is None
