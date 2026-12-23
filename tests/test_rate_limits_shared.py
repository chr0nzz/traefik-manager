import os
import subprocess
import sys
import textwrap

import flask

from core import rate_store

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

WORKER = textwrap.dedent("""
    import sys
    from core.rate_store import SharedStorage
    store = SharedStorage()
    for _ in range(int(sys.argv[1])):
        store.incr('login-failures/account', 60)
""")


def test_workers_share_one_count(tmp_path, monkeypatch):
    script = tmp_path / 'worker.py'
    script.write_text(WORKER)
    env = dict(os.environ)
    env.update({
        'PYTHONPATH': REPO,
        'SETTINGS_PATH': str(tmp_path / 'manager.yml'),
        'CONFIG_PATH': str(tmp_path / 'dynamic.yml'),
    })
    procs = [subprocess.Popen([sys.executable, str(script), '40'], env=env, cwd=REPO)
             for _ in range(2)]
    for p in procs:
        assert p.wait(timeout=60) == 0
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path))
    assert rate_store.SharedStorage().get('login-failures/account') == 80, \
        'each worker kept its own count, so two workers doubled every limit'


def test_the_app_limiter_uses_the_shared_store():
    import app as tm
    assert isinstance(tm.limiter.storage, rate_store.SharedStorage)


def test_wrong_codes_count_across_workers(tmp_path, monkeypatch):
    import app as tm
    from core import auth
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path))
    with tm.app.test_request_context():
        auth.start_otp_attempt()
        nonce = flask.session['otp_nonce']
        for _ in range(auth.OTP_MAX_ATTEMPTS - 1):
            auth.record_otp_failure()
        assert not auth.otp_attempt_expired()
        rate_store.SharedStorage().incr(auth._otp_key(nonce), auth.OTP_PENDING_SECONDS)
        assert auth.otp_attempt_expired(), 'a wrong code sent to the other worker must count'
        auth.forget_otp_attempt()
        assert rate_store.SharedStorage().get(auth._otp_key(nonce)) == 0


def test_an_unwritable_config_dir_still_limits(tmp_path, monkeypatch):
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path / 'missing'))
    store = rate_store.SharedStorage()
    assert [store.incr('k', 60) for _ in range(3)] == [1, 2, 3]
    assert store.get('k') == 3, 'a failed write must not reset the count to what the file says'


def test_a_corrupt_file_starts_over(tmp_path, monkeypatch):
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path))
    (tmp_path / '.rate_limits.json').write_text('{not json')
    store = rate_store.SharedStorage()
    assert store.incr('k', 60) == 1
    assert store.get('k') == 1


def test_expired_counts_are_dropped(tmp_path, monkeypatch):
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path))
    store = rate_store.SharedStorage()
    store.incr('old', 60)
    now = rate_store.time.time()
    monkeypatch.setattr(rate_store.time, 'time', lambda: now + 61)
    assert store.get('old') == 0
    assert store.incr('old', 60) == 1


def test_a_full_store_keeps_the_account_wide_counts(tmp_path, monkeypatch):
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path))
    monkeypatch.setattr(rate_store, 'MAX_KEYS', 50)
    store = rate_store.SharedStorage()
    store.incr('LIMITER/account/login-failures/3/1/minute', 60, 2)
    store.incr('LIMITER/traefik-restart/all/host/5/1/hour', 3600, 1)
    for i in range(200):
        store.incr(f'LIMITER/203.0.113.{i}/login/5/1/minute', 60, 9)
    assert store.get('LIMITER/account/login-failures/3/1/minute') == 2, \
        'many client addresses pushed the account-wide count out of the store'
    assert store.get('LIMITER/traefik-restart/all/host/5/1/hour') == 1
    assert len(store._read()) == 50


def test_a_full_store_drops_the_lowest_client_counts(tmp_path, monkeypatch):
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path))
    monkeypatch.setattr(rate_store, 'MAX_KEYS', 3)
    store = rate_store.SharedStorage()
    for i, count in enumerate((5, 1, 7, 3)):
        store.incr(f'LIMITER/10.0.0.{i}/login/5/1/minute', 60, count)
    assert sorted(v[0] for v in store._read().values()) == [3, 5, 7]


def test_account_lockout_survives_many_addresses(app_module, tmp_path, monkeypatch):
    from core import env as env_mod
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path))
    monkeypatch.setattr(rate_store, 'MAX_KEYS', 20)
    monkeypatch.setattr(env_mod, 'LOGIN_FAILURE_LIMIT', '2 per minute')
    store = app_module.limiter.limiter.storage
    store.incr('LIMITER/account/login-failures/2/1/minute', 60, 2)
    for i in range(60):
        store.incr(f'LIMITER/198.51.100.{i}/login/5/1/minute', 60, 50)
    c = app_module.app.test_client()
    c.environ_base['REMOTE_ADDR'] = '192.0.2.200'
    c.get('/login')
    with c.session_transaction() as s:
        token = s['csrf_token']
    r = c.post('/login', data={'csrf_token': token, 'password': 'wrong-password'})
    assert r.status_code == 429, 'the account lockout was reset by filling the store from other addresses'


def test_look_alike_keys_are_not_kept(tmp_path, monkeypatch):
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path))
    monkeypatch.setattr(rate_store, 'MAX_KEYS', 10)
    store = rate_store.SharedStorage()
    for i in range(30):
        store.incr(f'LIMITER/account/{i}/login/5/1/minute', 60, 50)
        store.incr(f'LIMITER/account/login-failures/{i}/login/5/1/minute', 60, 50)
    store.incr('LIMITER/198.51.100.1/login/5/1/minute', 60, 60)
    data = store._read()
    assert len(data) == 10
    assert store.get('LIMITER/198.51.100.1/login/5/1/minute') == 60


def test_kept_keys_are_capped(tmp_path, monkeypatch):
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path))
    monkeypatch.setattr(rate_store, 'MAX_KEYS', 10)
    monkeypatch.setattr(rate_store, 'MAX_KEPT', 4)
    store = rate_store.SharedStorage()
    for i in range(1, 21):
        store.incr(f'LIMITER/account/login-failures/{i}/1/minute', 60, i)
    data = store._read()
    assert len(data) <= 10
    assert sorted(v[0] for v in data.values())[-4:] == [17, 18, 19, 20]


def _remote_seen_by_login(app_module, peer, forwarded):
    seen = {}

    def probe(environ, start_response):
        seen['addr'] = environ.get('REMOTE_ADDR')
        start_response('200 OK', [])
        return [b'']
    mw = app_module._TrustedProxyFix(probe, 1)
    mw({'REMOTE_ADDR': peer, 'HTTP_X_FORWARDED_FOR': forwarded, 'REQUEST_METHOD': 'GET',
        'PATH_INFO': '/', 'wsgi.url_scheme': 'http', 'SERVER_NAME': 'tm', 'SERVER_PORT': '80'},
       lambda *a: None)
    return seen['addr']


def test_a_forwarded_address_must_be_an_ip(app_module):
    assert _remote_seen_by_login(app_module, '10.0.0.5', '203.0.113.9') == '203.0.113.9'
    assert _remote_seen_by_login(app_module, '10.0.0.5', '2001:db8::1') == '2001:db8::1'
    for bad in ('account/abc123', 'all', 'not an ip', '203.0.113.9:443', '../x', '1.2.3.4%x', '1.2.3.4%',
                'fe80::1%eth0', 'fe80::1%' + 'a' * 5000):
        assert _remote_seen_by_login(app_module, '10.0.0.5', bad) == '10.0.0.5', bad


def test_a_spoofed_forwarded_value_cannot_name_a_shared_key(app_module, tmp_path, monkeypatch):
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path))
    c = app_module.app.test_client()
    c.environ_base['REMOTE_ADDR'] = '10.0.0.5'
    c.get('/login')
    with c.session_transaction() as s:
        token = s['csrf_token']
    c.post('/login', data={'csrf_token': token, 'password': 'wrong'}, headers={'X-Forwarded-For': 'account/abc123'})
    keys = list(app_module.limiter.limiter.storage._read())
    assert keys and not any(k.startswith('LIMITER/account/abc123') for k in keys), keys
    assert any(k.startswith('LIMITER/10.0.0.5/') for k in keys), keys


def test_kept_keys_beyond_the_cap_are_dropped(tmp_path, monkeypatch):
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path))
    monkeypatch.setattr(rate_store, 'MAX_KEYS', 10)
    monkeypatch.setattr(rate_store, 'MAX_KEPT', 3)
    store = rate_store.SharedStorage()
    for i in range(1, 12):
        store.incr(f'LIMITER/198.51.100.{i}/login/5/1/minute', 60, 1)
    for i in range(1, 7):
        store.incr(f'LIMITER/account/login-failures/{i}/1/minute', 60, 100 + i)
    kept = [k for k in store._read() if rate_store.KEPT_KEY.fullmatch(k)]
    assert len(kept) == 3, kept
