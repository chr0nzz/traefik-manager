import os
import shutil
import subprocess
from urllib.parse import parse_qs, urlparse

import pytest

import core.settings as settings_mod
from conftest import ROOT, post_json
from test_oidc_id_token import _serve_jwks, _start

__all__ = ['_serve_jwks']
ACCENTS = 'Pässwörd-ñ-12345€'


def _login(client, password):
    client.get('/login')
    with client.session_transaction() as s:
        token = s['csrf_token']
    return client.post('/login', data={'password': password, 'csrf_token': token})


@pytest.mark.parametrize('admin, typed, status', [
    ('Plain-pass-12345', ACCENTS, 200), (ACCENTS, 'Plain-pass-12345', 200), (ACCENTS, ACCENTS, 302),
    ('Plain-pass-12345', 'Plain-pass-12345', 302),
])
def test_a_password_with_accents_is_compared(anon_client, monkeypatch, admin, typed, status):
    monkeypatch.setenv('ADMIN_PASSWORD', admin)
    assert _login(anon_client, typed).status_code == status
    with anon_client.session_transaction() as s:
        assert bool(s.get('authenticated')) is (status == 302)


def test_changing_the_password_with_accents_is_no_error(client, monkeypatch):
    monkeypatch.setenv('ADMIN_PASSWORD', 'Plain-pass-12345')
    r = post_json(client, '/api/auth/change-password', {'current_password': ACCENTS, 'new_password': 'Next-pass-12345', 'confirm_password': 'Next-pass-12345'})
    assert 400 <= r.status_code < 500, r.get_data(as_text=True)


@pytest.fixture
def oidc(anon_client, monkeypatch):
    _start(anon_client, monkeypatch)
    yield anon_client
    settings_mod.update_settings(oidc_enabled=False, oidc_allowed_emails='')


@pytest.mark.parametrize('root, language, address', [
    ('', '', 'https://tm.example.com/auth/oidc/callback'),
    ('/de', 'de', 'https://tm.example.com/auth/oidc/callback'),
    ('/tm/de', 'de', 'https://tm.example.com/tm/auth/oidc/callback'),
    ('/de/de', 'de', 'https://tm.example.com/de/auth/oidc/callback'),
    ('/tm', '', 'https://tm.example.com/tm/auth/oidc/callback'),
])
def test_the_callback_address_has_no_language(oidc, root, language, address):
    r = oidc.get('/auth/oidc/login', base_url='https://tm.example.com' + root,
                 environ_overrides={'tm.url_locale': language} if language else {})
    assert parse_qs(urlparse(r.headers['Location']).query)['redirect_uri'] == [address]


def test_a_401_an_agent_passed_on_is_not_a_lost_session():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed')
    out = subprocess.run([node, os.path.join(ROOT, 'scripts', 'test_agent_401.mjs')], capture_output=True, text=True, timeout=120)
    assert out.returncode == 0, out.stdout + out.stderr
