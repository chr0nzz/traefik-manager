import time

import pytest

import core.settings as settings_mod
from test_oidc_id_token import _Resp, _serve_jwks, _start, _token

__all__ = ['_serve_jwks']


@pytest.fixture(autouse=True)
def _oidc_off():
    yield
    settings_mod.update_settings(oidc_enabled=False, oidc_allowed_emails='')


def _session(client):
    with client.session_transaction() as s:
        return dict(s)


def _finish(client, monkeypatch, start='/auth/oidc/login?reauth=1', state=None, **claims):
    _start(client, monkeypatch)
    client.get(start)
    s = _session(client)
    token = _token(nonce=s['oidc_nonce'], **claims)
    monkeypatch.setattr('app.requests.post', lambda *a, **k: _Resp({'id_token': token, 'access_token': 'x'}))
    return client.get(f"/auth/oidc/callback?code=abc&state={state or s['oidc_state']}")


def test_only_the_finished_sign_in_counts(anon_client, monkeypatch):
    _start(anon_client, monkeypatch)
    anon_client.get('/auth/oidc/login?reauth=1')
    s = _session(anon_client)
    assert 'oidc_reauth_started' in s and 'oidc_reauth' not in s
    assert _finish(anon_client, monkeypatch).headers['Location'] == '/'
    s = _session(anon_client)
    assert s['oidc_reauth'] is True and 'oidc_reauth_started' not in s


@pytest.mark.parametrize('start', ['/auth/oidc/login', '/auth/oidc/login?silent=1', '/auth/oidc/login?silent=1&reauth=1'])
def test_a_normal_sign_in_does_not_count(anon_client, monkeypatch, start):
    _finish(anon_client, monkeypatch, start=start)
    s = _session(anon_client)
    assert s['authenticated'] and 'oidc_reauth' not in s


@pytest.mark.parametrize('path', ['/auth/oidc/login', '/auth/oidc/login?silent=1', '/auth/oidc/callback',
                                  '/auth/oidc/callback?state=wrong&code=x', '/auth/oidc/callback?state=s&error=login_required'])
@pytest.mark.parametrize('enabled', [True, False])
def test_the_marks_end_with_every_start_and_every_answer(anon_client, monkeypatch, path, enabled):
    _start(anon_client, monkeypatch)
    settings_mod.update_settings(oidc_enabled=enabled)
    with anon_client.session_transaction() as s:
        s.update({'oidc_state': 's', 'oidc_reauth': True, 'oidc_reauth_started': int(time.time())})
    anon_client.get(path)
    assert not {'oidc_reauth', 'oidc_reauth_started'} & set(_session(anon_client))


@pytest.mark.parametrize('auth_time', [1, 'x', float('inf'), True])
def test_the_provider_must_have_asked_again(anon_client, monkeypatch, auth_time):
    r = _finish(anon_client, monkeypatch, auth_time=auth_time)
    assert '/login' in r.headers['Location']
    assert not _session(anon_client).get('authenticated')


def test_a_new_auth_time_counts(anon_client, monkeypatch):
    _finish(anon_client, monkeypatch, auth_time=int(time.time()))
    assert _session(anon_client)['oidc_reauth'] is True


def test_a_sign_in_finished_late_is_a_normal_one(anon_client, monkeypatch):
    _start(anon_client, monkeypatch)
    anon_client.get('/auth/oidc/login?reauth=1')
    with anon_client.session_transaction() as s:
        s['oidc_reauth_started'] = int(time.time()) - 601
        state, nonce = s['oidc_state'], s['oidc_nonce']
    monkeypatch.setattr('app.requests.post', lambda *a, **k: _Resp({'id_token': _token(nonce=nonce), 'access_token': 'x'}))
    anon_client.get(f'/auth/oidc/callback?code=abc&state={state}')
    s = _session(anon_client)
    assert s['authenticated'] and 'oidc_reauth' not in s
