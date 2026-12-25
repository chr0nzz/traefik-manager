import threading

import pytest

import core.settings as settings_mod
from conftest import DYNAMIC_PATH, EMPTY_CONFIG
from test_setup_wizard_fields import BASE, _fresh_setup


def _browser(app_module, **more):
    c = app_module.app.test_client()
    with c.session_transaction() as s:
        s.update({'authenticated': True, 'csrf_token': 'testtoken', **more})
    return c


def _signed_in(c):
    with c.session_transaction() as s:
        return bool(s.get('authenticated'))


def test_one_of_two_setup_forms_is_saved(app_module, monkeypatch):
    first, second = _browser(app_module), _browser(app_module)
    _fresh_setup(first)
    ready = threading.Barrier(2, timeout=30)
    real = app_module._hash_password

    def together(password):
        hashed = real(password)
        ready.wait()
        return hashed

    monkeypatch.setattr(app_module, '_hash_password', together)
    answers = {}

    def send(name, c):
        answers[name] = c.post('/setup', data={**BASE, 'password': f'{name}-password', 'confirm': f'{name}-password',
                                               'domains': f'{name}.example.com', 'self_route_domain': f'tm.{name}.example.com'})

    threads = [threading.Thread(target=send, args=a) for a in (('first', first), ('second', second))]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    saved = settings_mod.load_settings()
    saved_one = saved['domains'][0].split('.')[0]
    other = {'first': 'second', 'second': 'first'}[saved_one]
    assert app_module._check_password(f'{saved_one}-password', saved['password_hash'])
    assert answers[saved_one].headers['Location'] == '/'
    assert answers[other].headers['Location'] == '/setup'
    assert f'tm.{saved_one}.example.com' in DYNAMIC_PATH.read_text()
    assert f'tm.{other}.example.com' not in DYNAMIC_PATH.read_text()
    DYNAMIC_PATH.write_text(EMPTY_CONFIG)


@pytest.mark.parametrize('ended', ['epoch', 'inactivity'])
def test_a_session_that_is_over_does_not_finish_setup(app_module, ended):
    c = _browser(app_module, **({'epoch': 1} if ended == 'epoch' else {'last_active': 1}))
    _fresh_setup(c)
    before = settings_mod.load_settings()
    assert c.get('/setup').headers['Location'] == '/login'
    with c.session_transaction() as s:
        s.update({'authenticated': True, 'csrf_token': 'testtoken', **({'epoch': 1} if ended == 'epoch' else {'last_active': 1})})
    assert c.post('/setup', data=BASE).headers['Location'] == '/login'
    after = settings_mod.load_settings()
    assert not after['setup_complete'] and after['password_hash'] == before['password_hash']


def test_one_temporary_password_sets_one_new_password(app_module, monkeypatch):
    temporary = app_module._hash_password('temporary-password')
    settings_mod.update_settings(password_hash=temporary, must_change_password=True, setup_password_reset=True)
    first, second = _browser(app_module, authenticated=False), _browser(app_module, authenticated=False)
    real = app_module._hash_password

    def slow(password):
        monkeypatch.setattr(app_module, '_hash_password', real)
        r = second.post('/setup', data={'csrf_token': 'testtoken', 'current': 'temporary-password',
                                        'password': 'second-password', 'confirm': 'second-password'})
        assert r.headers['Location'] == '/'
        return real(password)

    monkeypatch.setattr(app_module, '_hash_password', slow)
    r = first.post('/setup', data={'csrf_token': 'testtoken', 'current': 'temporary-password',
                                   'password': 'first-password', 'confirm': 'first-password'})
    assert r.headers['Location'] == '/setup'
    assert not _signed_in(first)
    assert app_module._check_password('second-password', settings_mod.load_settings()['password_hash'])
