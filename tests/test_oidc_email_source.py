import pytest

import core.settings as settings_mod
from test_oidc_id_token import JWKS_URI, _Resp, _jwks, _serve_jwks, _start, _token

__all__ = ['_serve_jwks']


@pytest.fixture(autouse=True)
def _oidc_off():
    yield
    settings_mod.update_settings(oidc_enabled=False, oidc_allowed_emails='')


@pytest.mark.parametrize('token, userinfo, allowed', [
    ({'email': '', 'email_verified': True}, {'email': 'admin@example.com'}, False),
    ({'email': '', 'email_verified': True}, {'email': 'admin@example.com', 'email_verified': False}, False),
    ({'email': '', 'email_verified': None}, {'email': 'admin@example.com', 'email_verified': True}, True),
    ({'email': '', 'email_verified': False}, {'email': 'Admin@Example.com', 'email_verified': 'true'}, True),
    ({'email': 'admin@example.com', 'email_verified': True}, {}, True),
])
def test_verified_counts_for_the_address_it_came_with(anon_client, monkeypatch, token, userinfo, allowed):
    state, nonce = _start(anon_client, monkeypatch)
    discovery = {'issuer': 'https://idp.example.com', 'authorization_endpoint': 'https://idp.example.com/authorize',
                 'token_endpoint': 'https://idp.example.com/token', 'userinfo_endpoint': 'https://idp.example.com/userinfo',
                 'jwks_uri': JWKS_URI, 'id_token_signing_alg_values_supported': ['RS256']}

    def get(url, *args, **kwargs):
        return _Resp(_jwks() if url == JWKS_URI else {'sub': 'u1', **userinfo} if url.endswith('/userinfo') else discovery)

    monkeypatch.setattr('app.requests.get', get)
    signed = _token(nonce=nonce, sub='u1', **token)
    monkeypatch.setattr('app.requests.post', lambda *a, **k: _Resp({'id_token': signed, 'access_token': 'x'}))
    r = anon_client.get(f'/auth/oidc/callback?code=abc&state={state}')
    assert ('/login' not in r.headers['Location']) is allowed


def test_the_callback_has_a_limit_per_address(app_module):
    settings_mod.update_settings(oidc_enabled=True)
    c = app_module.app.test_client()

    def ask(ip):
        return c.get('/auth/oidc/callback?state=x&code=y', environ_overrides={'REMOTE_ADDR': ip}).status_code

    assert [ask('10.0.0.1') for _ in range(31)] == [302] * 30 + [429]
    assert ask('10.0.0.2') == 302
