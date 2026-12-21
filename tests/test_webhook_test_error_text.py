import socket

import pytest
import requests

from conftest import post_json


@pytest.fixture
def failing(monkeypatch):
    import app as app_mod
    monkeypatch.setattr(app_mod, '_ssrf_ok', lambda url: True)

    def use(exc):
        def boom(*a, **kw):
            raise exc
        monkeypatch.setattr(app_mod, '_send_webhook', boom)
    return use


@pytest.mark.parametrize('exc,want', [
    (requests.exceptions.ConnectionError(ConnectionRefusedError(111, 'Connection refused')), 'connection refused'),
    (requests.exceptions.ConnectionError(socket.gaierror(-2, 'Name or service not known')), 'DNS name hook.test does not resolve'),
    (requests.exceptions.ConnectTimeout('timed out'), 'connection timed out'),
])
def test_webhook_test_shows_a_readable_reason(client, failing, exc, want):
    failing(exc)
    r = post_json(client, '/api/settings/webhook-test', {'url': 'https://hook.test/x', 'webhook_type': 'discord'})
    assert r.get_json() == {'ok': False, 'error': want}


def test_webhook_test_reason_keeps_secrets_out(client, failing):
    failing(RuntimeError('failed https://hook.test/api/webhooks/1/PATHSECRETVALUE as hook:LONGPASSWORD'))
    r = post_json(client, '/api/settings/webhook-test', {'url': 'https://hook.test/api/webhooks/1/PATHSECRETVALUE',
                                                         'webhook_type': 'generic', 'username': 'hook',
                                                         'password': 'LONGPASSWORD'})
    body = r.get_data(as_text=True)
    assert r.get_json()['ok'] is False
    assert 'PATHSECRETVALUE' not in body and 'LONGPASSWORD' not in body
