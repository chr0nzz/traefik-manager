import logging

import pytest
import requests

from conftest import post_json
from core import http_ua
from core import notify_providers
from core import settings as settings_mod

SECRET_CHAR = '\u0101'
TEXT = 'the username, password or key has characters that cannot be sent'


@pytest.fixture
def no_network(monkeypatch):
    def refuse(*a, **kw):
        raise AssertionError('a request was sent')
    monkeypatch.setattr(requests, 'get', refuse)
    monkeypatch.setattr(requests, 'post', refuse)
    monkeypatch.setattr(requests, 'request', refuse)


@pytest.mark.parametrize('auth', [('u', 'p' + SECRET_CHAR), ('u' + SECRET_CHAR, 'p'), ('u', '\U0001f600')])
def test_unsendable_credentials_never_reach_requests_or_the_text(no_network, auth):
    with pytest.raises(http_ua.CredentialEncodingError) as err:
        http_ua.get('https://hook.test/', auth=auth)
    assert str(err.value) == TEXT and err.value.__context__ is None and err.value.__cause__ is None
    with pytest.raises(http_ua.CredentialEncodingError):
        http_ua.guarded_post('https://hook.test/', auth=auth)


def test_latin1_credentials_still_work(monkeypatch):
    seen = {}
    monkeypatch.setattr(requests, 'get', lambda url, **kw: seen.update(kw) or 'ok')
    assert http_ua.get('https://hook.test/', auth=('\u00fcser', 'p\u00e4ss')) == 'ok'
    assert seen['auth'] == ('\u00fcser', 'p\u00e4ss')


def test_connection_test_with_a_typed_credential(client, no_network, monkeypatch):
    import app as app_mod
    monkeypatch.setattr(app_mod, '_ssrf_ok', lambda url: True)
    r = post_json(client, '/api/settings/test-connection',
                  {'url': 'http://traefik.test:8080', 'user': 'u', 'password': 'p' + SECRET_CHAR})
    assert r.get_json() == {'ok': False, 'error': TEXT}


def test_connection_test_with_the_stored_password(client, no_network, monkeypatch, caplog):
    import app as app_mod
    monkeypatch.setattr(app_mod, '_ssrf_ok', lambda url: True)
    s = settings_mod.load_settings()
    settings_mod.save_settings(domains=s['domains'], cert_resolver=s['cert_resolver'],
                               traefik_api_url='http://traefik.test:8080', auth_enabled=s['auth_enabled'],
                               password_hash=s['password_hash'], visible_tabs=s['visible_tabs'],
                               traefik_api_user='admin', traefik_api_password='pa' + SECRET_CHAR + 'ss')
    try:
        with caplog.at_level(logging.DEBUG):
            r = post_json(client, '/api/settings/test-connection', {'url': 'http://traefik.test:8080'})
        assert r.get_json() == {'ok': False, 'error': TEXT}
        assert SECRET_CHAR not in r.get_data(as_text=True)
        assert all(SECRET_CHAR not in rec.getMessage() and 'position' not in rec.getMessage() for rec in caplog.records)
    finally:
        settings_mod.save_settings(domains=s['domains'], cert_resolver=s['cert_resolver'],
                                   traefik_api_url=s['traefik_api_url'], auth_enabled=s['auth_enabled'],
                                   password_hash=s['password_hash'], visible_tabs=s['visible_tabs'],
                                   traefik_api_user='', traefik_api_password='')


def test_channel_send_with_legacy_auth(no_network):
    ok, err = notify_providers.send({'kind': 'generic', 'url': 'https://hook.test/x', 'username': 'u',
                                     'password': 'p' + SECRET_CHAR}, 'info', 't', 'm', 'ts')
    assert ok is False and err == TEXT


def test_webhook_test_with_typed_credentials(client, no_network, monkeypatch):
    import app as app_mod
    monkeypatch.setattr(app_mod, '_ssrf_ok', lambda url: True)
    r = post_json(client, '/api/settings/webhook-test', {'url': 'https://hook.test/x', 'webhook_type': 'generic',
                                                         'username': 'u', 'password': 'p' + SECRET_CHAR})
    assert r.get_json() == {'ok': False, 'error': TEXT}


def test_connection_tests_show_the_translated_reason(client, no_network, monkeypatch):
    import app as app_mod
    monkeypatch.setattr(app_mod, '_ssrf_ok', lambda url: True)
    monkeypatch.setattr(app_mod._reach, 'failure_reason', lambda e, url='': 'TRANSLATED')
    r = post_json(client, '/api/settings/test-connection',
                  {'url': 'http://traefik.test:8080', 'user': 'u', 'password': 'p' + SECRET_CHAR})
    assert r.get_json() == {'ok': False, 'error': 'TRANSLATED'}


def test_the_reason_is_a_translatable_message():
    from core import i18n
    from core import reachability
    reason = reachability.failure_reason(http_ua.CredentialEncodingError())
    assert isinstance(reason, i18n.Message) and str(reason) == TEXT



@pytest.mark.parametrize('name', ['X-Api-Key', 'authorization', 'X-Gotify-Key', 'Access-Token'])
def test_secret_headers_are_checked_too(no_network, name):
    with pytest.raises(http_ua.CredentialEncodingError) as err:
        http_ua.request('GET', 'https://cs.test/', headers={name: 'key' + SECRET_CHAR})
    assert str(err.value) == TEXT and err.value.__context__ is None


def test_other_headers_are_left_alone(monkeypatch):
    seen = {}
    monkeypatch.setattr(requests, 'request', lambda method, url, **kw: seen.update(kw) or 'ok')
    assert http_ua.request('GET', 'https://cs.test/', headers={'X-Title': 'caf\u00e9', 'X-Api-Key': 'k\u00e4y'}) == 'ok'
    assert seen['headers']['X-Api-Key'] == 'k\u00e4y'


def test_crowdsec_with_a_stored_key_shows_no_character(no_network, monkeypatch, caplog):
    from core import crowdsec
    monkeypatch.setenv('CROWDSEC_API_KEY', 'key' + SECRET_CHAR)
    monkeypatch.setenv('CROWDSEC_LAPI_URL', 'http://cs.test:8080')
    with caplog.at_level(logging.DEBUG):
        try:
            crowdsec._cs_request('GET', '/v1/decisions')
        except Exception as e:
            assert SECRET_CHAR not in str(e)
    assert all(SECRET_CHAR not in rec.getMessage() and 'position' not in rec.getMessage() for rec in caplog.records)
