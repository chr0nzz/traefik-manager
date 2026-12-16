import logging

import pytest

import app as app_module
from tests.conftest import post_json

GUID = '9188040d-6c67-4c5b-b112-36a304b66dad'
MS = 'https://login.microsoftonline.com'


class _Disc:
    def __init__(self, url, issuer):
        self.url = url
        self.status_code = 200
        self.headers = {}
        self._issuer = issuer

    def json(self):
        return {'issuer': self._issuer, 'authorization_endpoint': 'https://x/authorize', 'token_endpoint': 'https://x/token'}

    def raise_for_status(self):
        pass


def _serve(monkeypatch, issuer, final_url=None):
    seen = []

    def _get(url, **kw):
        seen.append(url)
        return _Disc(final_url or url, issuer)

    monkeypatch.setattr(app_module.http_ua, 'get', _get)
    return seen


ACCEPTED = [
    (f'{MS}/contoso.onmicrosoft.com/v2.0', f'{MS}/{GUID}/v2.0'),
    (f'{MS}/contoso.com', f'https://sts.windows.net/{GUID}/'),
    (f'{MS}/{GUID}/v2.0', f'{MS}/{GUID}/v2.0'),
]

REFUSED = [
    (f'{MS}/common/v2.0', f'{MS}/{{tenantid}}/v2.0'),
    (f'{MS}/organizations/v2.0', f'{MS}/{{tenantid}}/v2.0'),
    ('https://idp.example.com', f'{MS}/{GUID}/v2.0'),
    ('https://login.microsoftonline.com.evil.test/contoso.com', f'{MS}/{GUID}/v2.0'),
    ('https://evil.test/login.microsoftonline.com', f'{MS}/{GUID}/v2.0'),
    ('https://user@login.microsoftonline.com/contoso.com', f'{MS}/{GUID}/v2.0'),
    ('https://login.microsoftonline.com:8443/contoso.com', f'{MS}/{GUID}/v2.0'),
    ('http://login.microsoftonline.com/contoso.com', f'{MS}/{GUID}/v2.0'),
    ('https://login.microsoftonline.com./contoso.com', f'{MS}/{GUID}/v2.0'),
    ('https://evil.test\\@login.microsoftonline.com/contoso.com', f'{MS}/{GUID}/v2.0'),
    ('https://login.microsoftonline.com\\@evil.test/contoso.com', f'{MS}/{GUID}/v2.0'),
    ('https://login.microsoftonline.com.evil.test', f'{MS}/{GUID}/v2.0'),
    (f'{MS}/contoso.com', f'{MS}/{GUID[:-1]}/v2.0'),
    (f'{MS}/contoso.com', f'{MS}/{GUID[:-1]}g/v2.0'),
    (f'{MS}/contoso.com', f'{MS}/{GUID.replace("-", "")}/v2.0'),
    (f'{MS}/contoso.com', f'{MS}/{GUID}/v2.0/extra'),
    (f'{MS}/contoso.com', f'https://sts.windows.net/{GUID}'),
    (f'{MS}/contoso.com', f'https://evil.test/{GUID}/v2.0'),
    (f'{MS}/contoso.com', f'{MS}/{GUID}/v2.0\n'),
    (f'{MS}/contoso.com', ''),
    (f'{MS}/contoso.com/v2.0', f'{MS}/{GUID.upper()}/v2.0'),
]


@pytest.mark.parametrize('provider, issuer', ACCEPTED)
def test_oidc_discovery_accepts_entra_tenant_urls(provider, issuer, monkeypatch, caplog):
    _serve(monkeypatch, issuer)
    with caplog.at_level(logging.INFO, logger='traefik-manager'):
        cfg = app_module._oidc_discovery(provider)
    assert cfg['issuer'] == issuer
    if provider != issuer:
        assert any('Microsoft Entra issuer' in r.getMessage() for r in caplog.records)


@pytest.mark.parametrize('provider, issuer', REFUSED)
def test_oidc_discovery_refuses_other_issuers(provider, issuer, monkeypatch):
    _serve(monkeypatch, issuer)
    with pytest.raises(ValueError):
        app_module._oidc_discovery(provider)


def test_oidc_discovery_entra_fallback_needs_a_string_issuer(monkeypatch):
    _serve(monkeypatch, [f'{MS}/{GUID}/v2.0'])
    with pytest.raises(ValueError):
        app_module._oidc_discovery(f'{MS}/contoso.com')


def test_oidc_test_button_accepts_an_entra_domain_tenant(client, monkeypatch):
    monkeypatch.setattr(app_module, '_ssrf_ok', lambda url: True)
    _serve(monkeypatch, f'https://sts.windows.net/{GUID}/')
    body = post_json(client, '/api/auth/oidc/test', {'provider_url': f'{MS}/contoso.com'}).get_json()
    assert body['ok'] is True
    assert f'{MS}/{GUID}/v2.0' in body['note']


def test_oidc_test_button_refuses_the_fallback_after_a_redirect(client, monkeypatch):
    monkeypatch.setattr(app_module, '_ssrf_ok', lambda url: True)
    _serve(monkeypatch, f'{MS}/{GUID}/v2.0', final_url='https://elsewhere.test/.well-known/openid-configuration')
    body = post_json(client, '/api/auth/oidc/test', {'provider_url': f'{MS}/contoso.com'}).get_json()
    assert body['ok'] is False


@pytest.mark.parametrize('provider, issuer', REFUSED[:3])
def test_oidc_test_button_refuses_other_issuers(provider, issuer, client, monkeypatch):
    monkeypatch.setattr(app_module, '_ssrf_ok', lambda url: True)
    _serve(monkeypatch, issuer)
    body = post_json(client, '/api/auth/oidc/test', {'provider_url': provider}).get_json()
    assert body['ok'] is False
