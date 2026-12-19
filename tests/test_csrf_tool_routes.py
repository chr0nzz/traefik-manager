import hashlib

import pytest

import core.settings as settings_mod
from tests.conftest import tm

KEY = 'tm-tools-csrf-key'
HDR = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}

TOOLS = [
    ('/api/tools/htpasswd', {'username': 'u', 'password': 'p'}),
    ('/api/tools/digestauth', {'username': 'u', 'password': 'p', 'realm': 'r'}),
]


@pytest.fixture
def first_run():
    before = settings_mod.load_settings()
    settings_mod.update_settings(setup_complete=False)
    yield
    settings_mod.update_settings(setup_complete=before['setup_complete'])


@pytest.fixture
def no_outbound(monkeypatch):
    calls = []

    def fake_get(*a, **k):
        calls.append(a)
        raise tm.requests.exceptions.ConnectionError('blocked in tests')

    monkeypatch.setattr(tm.http_ua, 'get', fake_get)
    monkeypatch.setattr(tm, '_ssrf_ok', lambda url: True)
    return calls


@pytest.mark.parametrize('path,body', TOOLS)
def test_tool_without_token_is_refused(client, path, body):
    r = client.post(path, json=body)
    assert r.status_code == 403


@pytest.mark.parametrize('path,body', TOOLS)
def test_tool_with_token_works(client, path, body):
    r = client.post(path, json=body, headers=HDR)
    assert r.status_code == 200
    assert r.get_json().get('ok') is not False


@pytest.mark.parametrize('path,body', TOOLS)
def test_tool_with_api_key_needs_no_token(monkeypatch, path, body):
    before = settings_mod.load_settings().get('api_keys', [])
    settings_mod.update_settings(api_keys=[{'name': 't', 'preview': 't',
                                            'hash': 'sha256:' + hashlib.sha256(KEY.encode()).hexdigest()}])
    try:
        r = tm.app.test_client().post(path, json=body, headers={'X-Api-Key': KEY})
    finally:
        settings_mod.update_settings(api_keys=before)
    assert r.status_code == 200


def test_setup_connection_test_without_token_is_refused(client, first_run, no_outbound):
    r = client.post('/api/setup/test-connection', json={'url': 'http://traefik.example:8080'})
    assert r.status_code == 403
    assert no_outbound == []


def test_setup_connection_test_with_token_runs(client, first_run, no_outbound):
    r = client.post('/api/setup/test-connection', json={'url': 'http://traefik.example:8080'}, headers=HDR)
    assert r.status_code == 200
    assert len(no_outbound) == 1


def test_setup_page_sends_the_token():
    src = open(tm.app.root_path + '/templates/login.html').read()
    i = src.index('url_for("api_setup_test_connection")')
    assert "'X-CSRF-Token': '{{ csrf_token }}'" in src[i:i + 300]
