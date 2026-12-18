import hashlib

import pytest

from core import settings as settings_mod
from tests.conftest import post_json, tm

KEY = 'tm-session-only-key'
HEADERS = {'X-Api-Key': KEY}
ENDPOINTS = [
    ('/api/auth/toggle', {'auth_enabled': False}),
    ('/api/auth/external-ack', {'auth_external_ack': True}),
    ('/api/auth/oidc', {'oidc_enabled': True, 'oidc_provider_url': 'https://id.example.com'}),
]
WATCHED = ('auth_enabled', 'auth_external_ack', 'oidc_enabled', 'oidc_provider_url', 'password_hash', 'must_change_password')


@pytest.fixture
def keyed():
    settings_mod.update_settings(
        api_keys=[{'name': 't', 'preview': 't', 'hash': 'sha256:' + hashlib.sha256(KEY.encode()).hexdigest()}])
    before = {k: settings_mod.load_settings().get(k) for k in WATCHED}
    yield tm.app.test_client()
    settings_mod.update_settings(api_keys=[], **before)


def _state():
    return {k: settings_mod.load_settings().get(k) for k in WATCHED}


@pytest.mark.parametrize('path,body', ENDPOINTS)
def test_a_valid_key_is_refused_and_nothing_changes(keyed, path, body):
    before = _state()
    r = keyed.post(path, json=body, headers=HEADERS)
    assert r.status_code == 403 and r.get_json()['error']
    assert _state() == before


@pytest.mark.parametrize('path,body', ENDPOINTS)
def test_a_key_next_to_a_session_is_refused(keyed, client, path, body):
    before = _state()
    assert client.post(path, json=dict(body, csrf_token='testtoken'), headers=HEADERS).status_code == 403
    assert _state() == before


@pytest.mark.parametrize('method', ['get', 'post'])
def test_a_key_cannot_complete_a_forced_change(keyed, method):
    settings_mod.update_settings(must_change_password=True)
    before = _state()
    r = getattr(keyed, method)('/force-change-password', headers=HEADERS)
    assert r.status_code == 403
    assert _state() == before


def test_a_key_still_reads_oidc_and_tests_a_provider(keyed):
    assert keyed.get('/api/auth/oidc', headers=HEADERS).status_code == 200
    assert keyed.post('/api/auth/oidc/test', json={}, headers=HEADERS).status_code == 200


@pytest.mark.parametrize('path', ['/api/auth/otp/disable', '/api/auth/apikey/generate'])
def test_mobile_endpoints_accept_a_key_with_confirmation(keyed, path, confirm_password):
    r = keyed.post(path, json={'device_name': 'phone'}, headers=HEADERS)
    assert r.status_code == 403 and r.get_json()['code'] == 'confirm_required'
    assert keyed.post(path, json={'device_name': 'phone', **confirm_password}, headers=HEADERS).status_code != 403


def test_a_session_still_saves(keyed, client, confirm_password):
    assert post_json(client, '/api/auth/oidc', {'oidc_enabled': False, 'oidc_provider_url': 'https://id.example.com',
                                                **confirm_password}).status_code == 200
    assert settings_mod.load_settings()['oidc_provider_url'] == 'https://id.example.com'
    assert post_json(client, '/api/auth/toggle', {'auth_enabled': True}).status_code == 200


def test_an_invalid_key_is_still_unauthenticated(keyed):
    r = keyed.post('/api/auth/toggle', json={'auth_enabled': False}, headers={'X-Api-Key': 'nope'})
    assert r.status_code in (401, 403) and settings_mod.load_settings()['auth_enabled'] is True


def test_without_sign_in_a_browser_still_changes_settings(keyed, client):
    settings_mod.update_settings(auth_enabled=False, oidc_enabled=False)
    assert post_json(client, '/api/auth/external-ack', {'auth_external_ack': True}).status_code == 200
    assert post_json(client, '/api/auth/toggle', {'auth_enabled': True}).status_code == 200
