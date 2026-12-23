import threading
import time

import pytest

import core.settings as settings_mod
from core import confirm as confirm_mod
from core import env as env_mod
from core import rate_store
from tests.conftest import CONFIRM_PASSWORD, tm

WORKERS = 20


def _burst(calls):
    barrier = threading.Barrier(len(calls))
    codes = []
    lock = threading.Lock()

    def run(call):
        barrier.wait()
        code = call()
        with lock:
            codes.append(code)

    threads = [threading.Thread(target=run, args=(c,)) for c in calls]
    for t in threads:
        t.start()
    for t in threads:
        t.join(timeout=120)
    return sorted(codes)


class _SlowWrong:
    def __init__(self):
        self.calls = 0
        self.lock = threading.Lock()

    def __call__(self, *args, **kwargs):
        with self.lock:
            self.calls += 1
        time.sleep(0.3)
        return False


@pytest.fixture
def plain_account(confirm_password):
    settings_mod.update_settings(otp_enabled=False, otp_secret='', oidc_enabled=False, auth_enabled=True,
                                 must_change_password=False)
    yield
    settings_mod.update_settings(otp_enabled=False, otp_secret='', oidc_enabled=False, auth_enabled=True)


def _session_client(ip):
    c = tm.app.test_client()
    c.environ_base['REMOTE_ADDR'] = ip
    with c.session_transaction() as s:
        s['authenticated'] = True
        s['csrf_token'] = 'testtoken'
    return c


def test_parallel_wrong_confirmations_are_checked_at_most_the_limit(plain_account, monkeypatch):
    slow = _SlowWrong()
    monkeypatch.setattr(confirm_mod, '_password_ok', slow)
    monkeypatch.setattr(env_mod, 'LOGIN_FAILURE_LIMIT', '')
    clients = [_session_client('203.0.113.77') for _ in range(WORKERS)]
    calls = [lambda c=c: c.post('/api/auth/otp/disable', json={'confirm_password': 'Wrong-pass-1'},
                                headers={'X-CSRF-Token': 'testtoken'}).status_code for c in clients]
    codes = _burst(calls)
    assert slow.calls <= 5, f'{slow.calls} wrong confirmations were checked in one burst, the limit is 5'
    assert codes.count(403) == slow.calls and codes.count(429) == WORKERS - slow.calls, codes


def test_parallel_wrong_sign_ins_are_checked_at_most_the_account_limit(app_module, plain_account, monkeypatch):
    slow = _SlowWrong()
    monkeypatch.setattr(app_module, '_check_password', slow)
    monkeypatch.setattr(env_mod, 'LOGIN_FAILURE_LIMIT', '3 per minute')
    clients = []
    for i in range(WORKERS):
        c = app_module.app.test_client()
        c.environ_base['REMOTE_ADDR'] = f'198.51.100.{i + 1}'
        c.get('/login')
        with c.session_transaction() as s:
            token = s['csrf_token']
        clients.append((c, token))
    calls = [lambda c=c, t=t: c.post('/login', data={'csrf_token': t, 'password': 'wrong'}).status_code
             for c, t in clients]
    codes = _burst(calls)
    assert slow.calls <= 3, f'{slow.calls} wrong passwords were checked in one burst, the limit is 3'
    assert codes.count(429) == WORKERS - slow.calls, codes


def test_requests_that_do_not_fail_leave_no_count(plain_account):
    c = _session_client('203.0.113.78')
    for _ in range(8):
        r = c.post('/api/auth/otp/disable', json={'confirm_password': CONFIRM_PASSWORD},
                   headers={'X-CSRF-Token': 'testtoken'})
        assert r.status_code not in (403, 429), r.get_json()
    assert not tm.limiter.limiter.storage.get('LIMITER/203.0.113.78/confirm-failures/5/1/minute')


def test_refused_attempts_do_not_add_to_the_count(plain_account, monkeypatch):
    monkeypatch.setattr(env_mod, 'LOGIN_FAILURE_LIMIT', '')
    c = _session_client('203.0.113.79')
    codes = [c.post('/api/auth/otp/disable', json={'confirm_password': 'Wrong-pass-1'},
                    headers={'X-CSRF-Token': 'testtoken'}).status_code for _ in range(9)]
    assert codes == [403] * 5 + [429] * 4, codes
    store = tm.limiter.limiter.storage
    assert store.get('LIMITER/203.0.113.79/confirm-failures/5/1/minute') == 5


def test_release_removes_the_last_count(tmp_path, monkeypatch):
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path))
    store = rate_store.SharedStorage()
    count, expires = store.incr_expires('k', 60)
    assert count == 1
    assert not store.release('k', expires + 1), 'a reservation from another window must not be released'
    assert store.release('k', expires)
    assert not (tmp_path / '.rate_limits.json').exists()
    assert not store.release('k', expires)
    store.incr_expires('a', 60)
    _, expires = store.incr_expires('b', 60)
    assert store.release('b', expires)
    assert store.get('a') == 1 and store.get('b') == 0


def test_release_without_a_writable_store(tmp_path, monkeypatch):
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path / 'missing'))
    store = rate_store.SharedStorage()
    store.incr_expires('k', 60)
    _, expires = store.incr_expires('k', 60)
    assert store.release('k', expires)
    assert store.get('k') == 1
    assert store.release('k', expires)
    assert store.get('k') == 0
