import hashlib
import http.server
import json
import threading
import time
from datetime import datetime, timedelta, timezone

import pyotp
import pytest

import core.agents_store as store
from core import confirm as confirm_mod
from core import env as env_mod
from core import settings as settings_mod
from tests.conftest import CONFIRM_PASSWORD, tm

KEY = 'tm-confirm-test-key'
WRONG = 'Not-the-password-1'

ACTIONS = {
    'otp_disable':      ('post',   '/api/auth/otp/disable',          {}),
    'auth_disable':     ('post',   '/api/auth/toggle',               {'auth_enabled': False}),
    'apikey_create':    ('post',   '/api/auth/apikey/generate',      {'device_name': 'phone'}),
    'agent_create':     ('post',   '/api/agents',                    {'name': 'beta', 'url': 'http://10.0.0.9:8090'}),
    'agent_delete':     ('delete', '/api/agents/a1',                 {}),
    'agent_rotate_key': ('post',   '/api/agents/a1/rotate-key',      {}),
    'agent_key_create': ('post',   '/api/agents/proxy/a1/keys',      {'name': 'extra'}),
}
ALL = list(ACTIONS)
KEY_ACTIONS = [a for a in ALL if a not in ('auth_disable', 'agent_key_create')]


class _Agent(http.server.BaseHTTPRequestHandler):
    def _handle(self):
        length = int(self.headers.get('Content-Length') or 0)
        self.server.hits.append((self.command, self.path, self.rfile.read(length)))
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', '11')
        self.end_headers()
        self.wfile.write(b'{"ok":true}')

    do_GET = do_POST = do_PUT = do_DELETE = do_PATCH = _handle

    def log_message(self, *args):
        pass


@pytest.fixture
def world(confirm_password):
    server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), _Agent)
    server.hits = []
    threading.Thread(target=server.serve_forever, daemon=True).start()
    store.save_agents_file([{'id': 'a1', 'name': 'alpha', 'api_key': 'agent-key-1',
                             'url': f'http://127.0.0.1:{server.server_port}'}])
    settings_mod.update_settings(
        otp_enabled=False, otp_secret='', oidc_enabled=False,
        api_keys=[{'name': 't', 'preview': 't', 'hash': 'sha256:' + hashlib.sha256(KEY.encode()).hexdigest()}])
    yield server
    settings_mod.update_settings(api_keys=[], otp_enabled=False, otp_secret='', oidc_enabled=False,
                                 auth_enabled=True)
    store.save_agents_file([])
    server.shutdown()
    server.server_close()


@pytest.fixture
def two_factor(world):
    secret = pyotp.random_base32()
    settings_mod.update_settings(otp_enabled=True, otp_secret=secret)
    return secret


@pytest.fixture
def oidc_only(world):
    settings_mod.update_settings(oidc_enabled=True, auth_enabled=False)


def _wrong_code(secret):
    right = pyotp.TOTP(secret)
    now = time.time()
    taken = {right.at(now + step * 30) for step in (-1, 0, 1)}
    return next(c for c in ('000000', '111111', '222222', '333333') if c not in taken)


def _session(ip='127.0.0.1', **values):
    c = tm.app.test_client()
    c.environ_base['REMOTE_ADDR'] = ip
    with c.session_transaction() as s:
        s['authenticated'] = True
        s['csrf_token'] = 'testtoken'
        s.update(values)
    return c


def _oidc_session(age_seconds, **values):
    when = datetime.now(timezone.utc) - timedelta(seconds=age_seconds)
    return _session(**dict({'auth_method': 'oidc', 'oidc_email': 'a@example.com', 'login_time': when.isoformat(),
                            'oidc_reauth': True}, **values))


def _keyed(ip='127.0.0.1'):
    c = tm.app.test_client()
    c.environ_base['REMOTE_ADDR'] = ip
    return c


def _call(c, action, extra=None, key=False, csrf='testtoken'):
    method, path, body = ACTIONS[action]
    payload = dict(body, **(extra or {}))
    headers = {'X-Api-Key': KEY} if key else ({'X-CSRF-Token': csrf} if csrf else {})
    return getattr(c, method)(path, json=payload, headers=headers)


def _state(server):
    s = settings_mod.load_settings()
    agents = [(a.get('id'), a.get('api_key')) for a in store.load_agents()]
    return (int(s.get('session_epoch') or 0), bool(s.get('auth_enabled', True)),
            len(s.get('api_keys') or []), agents, len(server.hits))


def _refused(r, code, status=403):
    assert r.status_code == status, (r.status_code, r.get_data(as_text=True))
    body = r.get_json()
    assert body['ok'] is False and body['code'] == code, body
    assert body['error']
    return body


@pytest.mark.parametrize('action', ALL)
def test_a_session_without_confirmation_is_refused(world, action):
    before = _state(world)
    body = _refused(_call(_session(), action), 'confirm_required')
    assert body['confirm']['password'] is True and body['confirm']['required'] is True
    assert _state(world) == before


@pytest.mark.parametrize('action', ALL)
def test_a_session_with_the_password_goes_through(world, action):
    before = _state(world)
    r = _call(_session(), action, {'confirm_password': CONFIRM_PASSWORD})
    assert r.status_code == 200, r.get_data(as_text=True)
    assert _state(world) != before


@pytest.mark.parametrize('action', ALL)
def test_a_session_with_a_wrong_password_is_refused(world, action):
    before = _state(world)
    _refused(_call(_session(), action, {'confirm_password': WRONG}), 'confirm_invalid')
    assert _state(world) == before


@pytest.mark.parametrize('action', ALL)
def test_two_factor_needs_the_code_as_well(two_factor, world, action):
    before = _state(world)
    _refused(_call(_session(), action, {'confirm_password': CONFIRM_PASSWORD}), 'confirm_otp_required')
    _refused(_call(_session(), action, {'confirm_password': CONFIRM_PASSWORD,
                                        'confirm_otp': _wrong_code(two_factor)}), 'confirm_invalid')
    _refused(_call(_session(), action, {'confirm_password': WRONG,
                                        'confirm_otp': pyotp.TOTP(two_factor).now()}), 'confirm_invalid')
    assert _state(world) == before
    r = _call(_session(), action, {'confirm_password': CONFIRM_PASSWORD,
                                   'confirm_otp': pyotp.TOTP(two_factor).now()})
    assert r.status_code == 200, r.get_data(as_text=True)


def test_a_missing_code_does_not_reveal_the_password(two_factor, world):
    right = _call(_session(), 'apikey_create', {'confirm_password': CONFIRM_PASSWORD}).get_json()
    wrong = _call(_session(), 'apikey_create', {'confirm_password': WRONG}).get_json()
    assert right == wrong


@pytest.mark.parametrize('action', KEY_ACTIONS)
def test_an_api_key_without_confirmation_is_refused(world, action):
    before = _state(world)
    body = _refused(_call(_keyed(), action, key=True), 'confirm_required')
    assert body['confirm']['required'] is True
    assert _state(world) == before


def test_api_keys_are_told_confirmation_is_required(world):
    r = _keyed().get('/api/auth/apikey/status', headers={'X-Api-Key': KEY})
    assert r.get_json()['confirm']['required'] is True


@pytest.mark.parametrize('action', KEY_ACTIONS)
def test_an_api_key_with_a_wrong_password_is_refused(world, action):
    before = _state(world)
    _refused(_call(_keyed(), action, {'confirm_password': WRONG}, key=True), 'confirm_invalid')
    assert _state(world) == before


@pytest.mark.parametrize('action', KEY_ACTIONS)
def test_an_api_key_with_the_password_goes_through(world, action):
    r = _call(_keyed(), action, {'confirm_password': CONFIRM_PASSWORD}, key=True)
    assert r.status_code == 200, r.get_data(as_text=True)


@pytest.mark.parametrize('action', KEY_ACTIONS)
def test_an_api_key_with_a_wrong_code_is_refused(two_factor, world, action):
    before = _state(world)
    _refused(_call(_keyed(), action, {'confirm_password': CONFIRM_PASSWORD,
                                      'confirm_otp': _wrong_code(two_factor)}, key=True), 'confirm_invalid')
    assert _state(world) == before


@pytest.mark.parametrize('action', ['auth_disable', 'agent_key_create'])
def test_api_keys_stay_refused_where_they_were(world, action):
    before = _state(world)
    r = _call(_keyed(), action, {'confirm_password': CONFIRM_PASSWORD}, key=True)
    assert r.status_code == 403
    assert _state(world) == before


@pytest.mark.parametrize('action', ALL)
def test_csrf_is_still_checked(world, action):
    before = _state(world)
    r = _call(_session(), action, {'confirm_password': CONFIRM_PASSWORD}, csrf='wrong')
    assert r.status_code == 403
    assert _state(world) == before


@pytest.mark.parametrize('action', ALL)
def test_oidc_sessions_confirm_with_a_recent_sign_in(oidc_only, world, action):
    if action == 'auth_disable':
        settings_mod.update_settings(auth_enabled=True)
    before = _state(world)
    r = _call(_oidc_session(30), action)
    assert r.status_code == 200, r.get_data(as_text=True)
    assert _state(world) != before


@pytest.mark.parametrize('action', ALL)
def test_oidc_sessions_with_an_old_sign_in_must_sign_in_again(oidc_only, world, action):
    before = _state(world)
    body = _refused(_call(_oidc_session(confirm_mod.RECENT_SECONDS + 60), action), 'confirm_required')
    assert body['confirm']['recent_sign_in'] is True and body['confirm']['password'] is False
    assert _state(world) == before


@pytest.mark.parametrize('marks', [{'oidc_reauth': None}, {'oidc_reauth': None, 'oidc_reauth_started': 1},
                                   {'oidc_silent': True}])
@pytest.mark.parametrize('action', ALL)
def test_only_a_new_sign_in_that_was_asked_for_confirms(oidc_only, world, action, marks):
    before = _state(world)
    if marks.get('oidc_reauth_started'):
        marks = dict(marks, oidc_reauth_started=int(time.time()))
    _refused(_call(_oidc_session(5, **marks), action), 'confirm_required')
    assert _state(world) == before


def _replace(c, **confirmation):
    r = c.post('/api/auth/otp/setup', json=confirmation, headers={'X-CSRF-Token': 'testtoken'})
    if r.status_code != 200:
        return r
    code = pyotp.TOTP(r.get_json()['secret']).now()
    return c.post('/api/auth/otp/enable', json={'code': code}, headers={'X-CSRF-Token': 'testtoken'})


def test_the_first_two_factor_setup_needs_no_confirmation(world):
    assert _replace(_session()).status_code == 200
    assert settings_mod.load_settings()['otp_enabled'] is True


def test_two_factor_is_set_up_again_with_the_confirmation_of_switching_it_off(two_factor, world):
    _refused(_replace(_session()), 'confirm_required')
    _refused(_replace(_session(), confirm_password=CONFIRM_PASSWORD), 'confirm_otp_required')
    _refused(_replace(_session(), confirm_password=CONFIRM_PASSWORD, confirm_otp=_wrong_code(two_factor)), 'confirm_invalid')
    assert settings_mod.load_settings()['otp_secret'] == two_factor
    assert _replace(_session(), confirm_password=CONFIRM_PASSWORD, confirm_otp=pyotp.TOTP(two_factor).now()).status_code == 200
    assert settings_mod.load_settings()['otp_secret'] != two_factor


def test_a_setup_from_before_two_factor_was_on_is_not_finished(world):
    c = _session()
    started = c.post('/api/auth/otp/setup', headers={'X-CSRF-Token': 'testtoken'}).get_json()['secret']
    settings_mod.update_settings(otp_enabled=True, otp_secret='JBSWY3DPEHPK3PXP')
    r = c.post('/api/auth/otp/enable', json={'code': pyotp.TOTP(started).now()}, headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 400
    assert settings_mod.load_settings()['otp_secret'] == 'JBSWY3DPEHPK3PXP'


def test_oidc_only_sessions_cannot_use_a_password(oidc_only, world):
    _refused(_call(_oidc_session(confirm_mod.RECENT_SECONDS + 60), 'apikey_create',
                   {'confirm_password': CONFIRM_PASSWORD}), 'confirm_unavailable')


def test_oidc_sessions_may_use_the_password_when_local_login_is_on(world):
    settings_mod.update_settings(oidc_enabled=True)
    c = _oidc_session(confirm_mod.RECENT_SECONDS + 60)
    _refused(_call(c, 'apikey_create'), 'confirm_required')
    assert _call(c, 'apikey_create', {'confirm_password': CONFIRM_PASSWORD}).status_code == 200


def test_a_password_session_is_not_confirmed_by_a_recent_sign_in(world):
    c = _session(login_time=datetime.now(timezone.utc).isoformat())
    _refused(_call(c, 'apikey_create'), 'confirm_required')


@pytest.mark.parametrize('action', KEY_ACTIONS)
def test_oidc_only_api_keys_cannot_confirm(oidc_only, world, action):
    before = _state(world)
    _refused(_call(_keyed(), action, key=True), 'confirm_unavailable')
    _refused(_call(_keyed(), action, {'confirm_password': CONFIRM_PASSWORD}, key=True), 'confirm_unavailable')
    assert _state(world) == before


@pytest.mark.parametrize('path', ['/api/auth/otp/setup', '/api/auth/otp/enable'])
def test_api_keys_cannot_turn_on_two_factor(world, path):
    c = _keyed()
    before = settings_mod.load_settings(fresh=True)
    for _ in range(2):
        r = c.post(path, json={'code': '000000', 'confirm_password': CONFIRM_PASSWORD}, headers={'X-Api-Key': KEY})
        assert r.status_code == 403, r.get_data(as_text=True)
        assert 'secret' not in (r.get_json() or {})
    after = settings_mod.load_settings(fresh=True)
    assert (after['otp_enabled'], after['otp_secret']) == (before['otp_enabled'], before['otp_secret'])


@pytest.mark.parametrize('action', ALL)
def test_auth_off_needs_no_confirmation(world, action):
    settings_mod.update_settings(auth_enabled=False)
    c = tm.app.test_client()
    with c.session_transaction() as s:
        s['csrf_token'] = 'testtoken'
    r = _call(c, action)
    assert r.status_code == 200, r.get_data(as_text=True)


def test_admin_password_confirms_without_a_code(two_factor, world, monkeypatch):
    monkeypatch.setenv('ADMIN_PASSWORD', 'Env-admin-pass-9')
    _refused(_call(_session(), 'apikey_create', {'confirm_password': CONFIRM_PASSWORD}), 'confirm_invalid')
    assert _call(_session(), 'apikey_create', {'confirm_password': 'Env-admin-pass-9'}).status_code == 200


def test_an_unreadable_two_factor_secret_refuses(world):
    settings_mod.update_settings(otp_enabled=True, otp_secret='')
    body = _refused(_call(_session(), 'apikey_create', {'confirm_password': CONFIRM_PASSWORD, 'confirm_otp': '123456'}),
                    'confirm_unavailable')
    assert 'ADMIN_PASSWORD' in body['error']


def test_turning_login_on_needs_no_confirmation(world):
    settings_mod.update_settings(auth_enabled=False, oidc_enabled=True)
    r = _call(_oidc_session(confirm_mod.RECENT_SECONDS + 60), 'auth_disable', {'auth_enabled': True})
    assert r.status_code == 200 and settings_mod.load_settings()['auth_enabled'] is True


@pytest.mark.parametrize('value', [123, ['x'], {'a': 1}, None, True])
def test_odd_password_types_are_refused(world, value):
    _refused(_call(_session(), 'apikey_create', {'confirm_password': value}), 'confirm_required')
    _refused(_call(_keyed(), 'apikey_create', {'confirm_password': value, 'confirm_otp': '1'}, key=True),
             'confirm_invalid')


def test_the_agent_never_receives_the_confirmation(world):
    r = _call(_session(), 'agent_key_create', {'confirm_password': CONFIRM_PASSWORD, 'confirm_otp': '000000'})
    assert r.status_code == 200
    method, path, raw = world.hits[0]
    assert method == 'POST' and path.endswith('/api/keys')
    sent = json.loads(raw)
    assert sent == {'name': 'extra'}
    assert CONFIRM_PASSWORD.encode() not in raw


def test_other_proxy_calls_never_forward_confirmation_fields(world):
    c = _session()
    r = c.post('/api/agents/proxy/a1/configs', json={'x': 1, 'confirm_password': CONFIRM_PASSWORD},
               headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 200
    assert CONFIRM_PASSWORD.encode() not in world.hits[0][2]


def test_revoking_agent_keys_needs_no_confirmation(world):
    r = _session().delete('/api/agents/proxy/a1/keys/abc', headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 200


def test_wrong_confirmations_are_rate_limited_per_address(world):
    c = _session('198.51.100.7')
    for _ in range(5):
        _refused(_call(c, 'agent_create', {'confirm_password': WRONG}), 'confirm_invalid')
    _refused(_call(c, 'apikey_create', {'confirm_password': CONFIRM_PASSWORD}), 'confirm_rate_limited', 429)
    _refused(_call(c, 'agent_create', {'confirm_password': CONFIRM_PASSWORD}), 'confirm_rate_limited', 429)
    _refused(_call(c, 'apikey_create'), 'confirm_required')
    _refused(_call(_keyed('198.51.100.7'), 'apikey_create', key=True), 'confirm_required')
    assert _call(_session('198.51.100.8'), 'apikey_create', {'confirm_password': CONFIRM_PASSWORD}).status_code == 200


def test_right_confirmations_do_not_count(world):
    c = _session('198.51.100.9')
    for _ in range(6):
        assert _call(c, 'agent_create', {'confirm_password': CONFIRM_PASSWORD}).status_code == 200


def test_wrong_passwords_share_the_login_limit(world, monkeypatch):
    monkeypatch.setattr(env_mod, 'LOGIN_FAILURE_LIMIT', '3 per minute')
    codes = [_call(_session(f'203.0.113.{i}'), 'apikey_create', {'confirm_password': WRONG}).status_code
             for i in range(4)]
    assert codes == [403, 403, 403, 429], codes
    login = tm.app.test_client()
    login.environ_base['REMOTE_ADDR'] = '203.0.113.99'
    login.get('/login')
    with login.session_transaction() as s:
        token = s['csrf_token']
    assert login.post('/login', data={'csrf_token': token, 'password': CONFIRM_PASSWORD}).status_code == 429


def test_wrong_codes_share_the_two_factor_limit(two_factor, world, monkeypatch):
    monkeypatch.setattr(env_mod, 'OTP_FAILURE_LIMIT', '2 per minute')
    wrong = _wrong_code(two_factor)
    codes = [_call(_session(f'203.0.113.{i}'), 'apikey_create',
                   {'confirm_password': CONFIRM_PASSWORD, 'confirm_otp': wrong}).status_code for i in range(3)]
    assert codes == [403, 403, 429], codes


def test_the_capability_is_published_for_api_keys(world):
    body = _keyed().get('/api/auth/apikey/status', headers={'X-Api-Key': KEY}).get_json()
    info = body['confirm']
    assert info['version'] == 1 and info['required'] is True and info['password'] is True
    assert info['otp'] is False and info['recent_sign_in'] is False
    assert set(info['actions']) == set(ALL) | {'oidc_change'}


def test_the_capability_reports_two_factor(two_factor, world):
    info = _keyed().get('/api/auth/apikey/status', headers={'X-Api-Key': KEY}).get_json()['confirm']
    assert info['otp'] is True


def test_the_capability_for_oidc_only(oidc_only, world):
    info = _keyed().get('/api/auth/apikey/status', headers={'X-Api-Key': KEY}).get_json()['confirm']
    assert info['password'] is False and info['recent_sign_in'] is False and info['required'] is True
    info = _oidc_session(10).get('/api/auth/apikey/status').get_json()['confirm']
    assert info['recent_sign_in'] is True and info['required'] is True


def test_the_capability_with_auth_off(world):
    settings_mod.update_settings(auth_enabled=False)
    info = tm.app.test_client().get('/api/auth/apikey/status').get_json()['confirm']
    assert info['required'] is False and info['password'] is False


def test_the_capability_for_sessions(world):
    info = _session().get('/api/auth/apikey/status').get_json()['confirm']
    assert info['required'] is True and info['password'] is True


def test_signing_in_again_asks_the_provider_for_a_fresh_login(world, monkeypatch):
    settings_mod.update_settings(oidc_enabled=True, oidc_provider_url='https://idp.example.com',
                                 oidc_client_id='tm')

    class _Disc:
        status_code = 200

        def raise_for_status(self):
            return None

        def json(self):
            return {'issuer': 'https://idp.example.com', 'authorization_endpoint': 'https://idp.example.com/authorize'}

    monkeypatch.setattr(tm.requests, 'get', lambda *a, **k: _Disc())
    try:
        again = tm.app.test_client().get('/auth/oidc/login?reauth=1')
        plain = tm.app.test_client().get('/auth/oidc/login')
    finally:
        settings_mod.update_settings(oidc_provider_url='', oidc_client_id='')
    assert 'prompt=login' in again.headers['Location'] and 'max_age=0' in again.headers['Location']
    assert 'prompt=' not in plain.headers['Location'] and 'max_age' not in plain.headers['Location']


def test_asking_for_confirmation_does_not_use_up_the_key_budget(world):
    c = _session('198.51.100.20')
    for _ in range(5):
        _refused(_call(c, 'apikey_create'), 'confirm_required')
        assert _call(c, 'apikey_create', {'confirm_password': CONFIRM_PASSWORD}).status_code == 200
    settings_mod.update_settings(api_keys=[])
    assert _call(c, 'apikey_create', {'confirm_password': CONFIRM_PASSWORD}).status_code == 429


OIDC_ON = {'oidc_enabled': True, 'oidc_provider_url': 'https://idp.example.com', 'oidc_client_id': 'tm',
           'oidc_allowed_emails': 'a@example.com', 'oidc_groups_claim': 'groups'}


def _save_oidc(c, body):
    return c.post('/api/auth/oidc', json=body, headers={'X-CSRF-Token': 'testtoken'})


@pytest.fixture
def oidc_saved(world):
    settings_mod.update_settings(**OIDC_ON, oidc_allow_any_authenticated=False, oidc_allowed_groups='')
    yield
    settings_mod.update_settings(oidc_enabled=False, oidc_provider_url='', oidc_client_id='',
                                 oidc_allowed_emails='', oidc_allowed_groups='', oidc_client_secret='')


@pytest.mark.parametrize('change', [
    {'oidc_provider_url': 'https://evil.example.com'},
    {'oidc_client_id': 'other'},
    {'oidc_client_secret': 'new-secret'},
    {'oidc_allowed_emails': 'x@evil.example.com'},
    {'oidc_allowed_groups': 'everyone'},
    {'oidc_allow_any_authenticated': True},
    {'oidc_groups_claim': 'roles'},
    {'oidc_enabled': False},
])
def test_changing_who_can_sign_in_through_oidc_needs_confirmation(oidc_saved, change):
    before = settings_mod.load_settings()
    _refused(_save_oidc(_session(), dict(OIDC_ON, **change)), 'confirm_required')
    after = settings_mod.load_settings()
    for key in ('oidc_enabled', 'oidc_provider_url', 'oidc_client_id', 'oidc_allowed_emails',
                'oidc_allowed_groups', 'oidc_allow_any_authenticated', 'oidc_groups_claim', 'oidc_client_secret'):
        assert after.get(key) == before.get(key), key
    r = _save_oidc(_session(), dict(OIDC_ON, **change, confirm_password=CONFIRM_PASSWORD))
    assert r.status_code == 200, r.get_data(as_text=True)


def test_turning_oidc_on_needs_confirmation(world):
    _refused(_save_oidc(_session(), OIDC_ON), 'confirm_required')
    assert settings_mod.load_settings()['oidc_enabled'] is False


def test_cosmetic_oidc_changes_need_no_confirmation(oidc_saved):
    r = _save_oidc(_session(), dict(OIDC_ON, oidc_display_name='Company SSO', oidc_auto_login=True))
    assert r.status_code == 200
    assert settings_mod.load_settings()['oidc_display_name'] == 'Company SSO'


def test_saving_a_disabled_oidc_draft_needs_no_confirmation(world):
    r = _save_oidc(_session(), dict(OIDC_ON, oidc_enabled=False))
    assert r.status_code == 200


def test_oidc_only_cannot_be_switched_off_without_a_fresh_sign_in(oidc_saved):
    settings_mod.update_settings(auth_enabled=False)
    _refused(_save_oidc(_oidc_session(confirm_mod.RECENT_SECONDS + 60), dict(OIDC_ON, oidc_enabled=False)),
             'confirm_required')
    assert settings_mod.load_settings()['oidc_enabled'] is True
    assert _save_oidc(_oidc_session(10), dict(OIDC_ON, oidc_enabled=False)).status_code == 200


def test_a_wrong_password_on_oidc_settings_counts(oidc_saved):
    c = _session('198.51.100.30')
    for _ in range(5):
        _refused(_save_oidc(c, dict(OIDC_ON, oidc_client_id='x', confirm_password=WRONG)), 'confirm_invalid')
    _refused(_save_oidc(c, dict(OIDC_ON, oidc_client_id='x', confirm_password=CONFIRM_PASSWORD)),
             'confirm_rate_limited', 429)


def test_a_silent_oidc_sign_in_is_not_recent(oidc_only, world):
    c = _oidc_session(10)
    with c.session_transaction() as s:
        s['oidc_silent'] = True
    _refused(_call(c, 'apikey_create'), 'confirm_required')


@pytest.mark.parametrize('ctype', ['Application/JSON', 'application/json; charset=utf-8',
                                   'application/vnd.api+json', 'APPLICATION/JSON'])
def test_the_agent_never_receives_the_confirmation_in_any_casing(world, ctype):
    body = json.dumps({'name': 'extra', 'confirm_password': CONFIRM_PASSWORD})
    r = _session().post('/api/agents/proxy/a1/keys', data=body, content_type=ctype,
                        headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 200, r.get_data(as_text=True)
    assert CONFIRM_PASSWORD.encode() not in world.hits[0][2]
    for path in ('configs', 'routes'):
        _session().post(f'/api/agents/proxy/a1/{path}', data=body, content_type=ctype,
                        headers={'X-CSRF-Token': 'testtoken'})
    assert all(CONFIRM_PASSWORD.encode() not in hit[2] for hit in world.hits)

SETUP_GONE = 'This setup is no longer valid. Start again to get a new QR code.'
CLOCKS_OFF = 'The clocks of this server and your device differ. Correct the time and enter a new code.'
WRONG_CODE = 'Invalid code - please try again.'


def _try_code(c, code):
    r = c.post('/api/auth/otp/enable', json={'code': code}, headers={'X-CSRF-Token': 'testtoken'})
    return r.status_code, r.get_json().get('error')


def _open_setup(c):
    return c.post('/api/auth/otp/setup', json={}, headers={'X-CSRF-Token': 'testtoken'}).get_json()['secret']


def test_a_setup_can_be_tried_again_after_a_wrong_code(world):
    c = _session()
    secret = _open_setup(c)
    for _ in range(3):
        assert _try_code(c, 'abcdef') == (400, WRONG_CODE)
    assert not settings_mod.load_settings()['otp_enabled']
    assert _try_code(c, pyotp.TOTP(secret).now())[0] == 200
    assert settings_mod.load_settings()['otp_secret'] == secret
    assert _try_code(c, pyotp.TOTP(secret).now()) == (400, SETUP_GONE)


def test_a_code_without_a_setup_says_so(world):
    assert _try_code(_session(), '123456') == (400, SETUP_GONE)


@pytest.mark.parametrize('minutes', [-9, -2, 2, 9])
def test_a_code_of_another_time_names_the_clocks(world, caplog, minutes):
    c = _session()
    secret = _open_setup(c)
    code = pyotp.TOTP(secret).at(datetime.now() + timedelta(minutes=minutes))
    assert _try_code(c, code) == (400, CLOCKS_OFF)
    assert not settings_mod.load_settings()['otp_enabled']
    assert code not in caplog.text and secret not in caplog.text
    assert _try_code(c, pyotp.TOTP(secret).now())[0] == 200


def test_a_refused_replacement_ends_its_setup(world, two_factor):
    c = _session()
    with c.session_transaction() as s:
        s['otp_pending_secret'], s['otp_pending_replaces'] = 'KRSXG5CTMVRXEZLUKRSXG5CTMVRXEZLU', 'x'
    for _ in range(2):
        assert _try_code(c, pyotp.TOTP('KRSXG5CTMVRXEZLUKRSXG5CTMVRXEZLU').now()) == (400, SETUP_GONE)
    assert settings_mod.load_settings()['otp_secret'] == two_factor


@pytest.mark.parametrize('age,status', [(590, 200), (610, 400)])
def test_an_open_setup_ends_after_ten_minutes(world, age, status):
    c = _session()
    secret = _open_setup(c)
    with c.session_transaction() as s:
        s['otp_pending_since'] -= age
    code = pyotp.TOTP(secret).now()
    assert _try_code(c, code) == ((200, None) if status == 200 else (400, SETUP_GONE))
    assert bool(settings_mod.load_settings()['otp_enabled']) is (status == 200)
    with c.session_transaction() as s:
        assert not [k for k in s if k.startswith('otp_pending')]
