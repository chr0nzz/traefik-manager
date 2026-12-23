import json
import os
import threading

import pytest

from tests.conftest import tm

HDR = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}
AGENT = {'id': 'a1', 'name': 'edge', 'url': 'http://agent.invalid:8090', 'api_key': 'k'}


@pytest.fixture
def restarts(monkeypatch):
    calls = {'n': 0, 'ok': True}

    def fake():
        calls['n'] += 1
        return (True, '') if calls['ok'] else (False, 'docker said no')
    monkeypatch.setattr(tm, 'trigger_traefik_restart', fake)
    monkeypatch.setattr(tm.env, 'RESTART_LIMIT', '3 per minute', raising=False)
    monkeypatch.setattr(tm.env, 'RESTART_TOTAL_LIMIT', '10 per minute', raising=False)
    return calls


def _restart(client, addr='198.51.100.7'):
    return client.post('/api/static/restart', headers=HDR, environ_base={'REMOTE_ADDR': addr})


def test_a_burst_of_restarts_is_limited(client, restarts):
    codes = [_restart(client).status_code for _ in range(4)]
    assert codes == [200, 200, 200, 429], codes
    assert restarts['n'] == 3


def test_the_refusal_says_when_to_retry(client, restarts):
    for _ in range(3):
        _restart(client)
    r = _restart(client)
    body = r.get_json()
    assert r.status_code == 429
    assert body['ok'] is False and body['code'] == 'restart_rate_limited'
    assert 1 <= body['retry_after'] <= 60
    assert r.headers['Retry-After'] == str(body['retry_after'])
    assert str(body['retry_after']) in body['error']


def test_failed_restarts_do_not_use_up_the_limit(client, restarts):
    restarts['ok'] = False
    codes = [_restart(client).status_code for _ in range(6)]
    assert 429 not in codes, codes
    restarts['ok'] = True
    assert _restart(client).status_code == 200


def test_the_limit_is_per_caller(client, restarts):
    for _ in range(3):
        _restart(client, '198.51.100.7')
    assert _restart(client, '198.51.100.7').status_code == 429
    assert _restart(client, '198.51.100.8').status_code == 200


def test_a_restart_is_allowed_again_after_the_window(client, restarts, monkeypatch):
    for _ in range(3):
        _restart(client)
    assert _restart(client).status_code == 429
    import time as _time
    real = _time.time
    monkeypatch.setattr(_time, 'time', lambda: real() + 61)
    assert _restart(client).status_code == 200


def test_the_limit_can_be_turned_off(client, restarts, monkeypatch):
    monkeypatch.setattr(tm.env, 'RESTART_LIMIT', '', raising=False)
    codes = [_restart(client).status_code for _ in range(6)]
    assert codes == [200] * 6


class _Resp:
    def __init__(self, status=200, body=b'{"ok": true, "restarting": true}'):
        self.status_code = status
        self.content = body
        self.headers = {'content-type': 'application/json'}


class _Agent(list):
    status = 200


@pytest.fixture
def agent(monkeypatch):
    seen = _Agent()
    monkeypatch.setattr(tm, '_agent_by_id', lambda agent_id: AGENT if agent_id == 'a1' else None)
    monkeypatch.setattr(tm, '_agent_request', lambda a, method, path, **kw: seen.append(path) or _Resp(seen.status))
    monkeypatch.setattr(tm.env, 'RESTART_LIMIT', '3 per minute', raising=False)
    monkeypatch.setattr(tm.env, 'RESTART_TOTAL_LIMIT', '10 per minute', raising=False)
    return seen


def _agent_restart(client, path='static/restart', addr='198.51.100.9', headers=None):
    return client.post(f'/api/agents/proxy/a1/{path}', headers={**HDR, **(headers or {})}, json={},
                       environ_base={'REMOTE_ADDR': addr})


@pytest.mark.parametrize('path', ['static/restart', 'static//restart',
                                  'static%252Frestart', 'static/restart%3F', 'static/restart%3Fx=1',
                                  'static/restart%23', 'static%25252Frestart',
                                  'static/restart;x'])
def test_agent_restarts_through_the_proxy_are_limited_too(client, agent, path):
    codes = [_agent_restart(client, path).status_code for _ in range(4)]
    assert codes == [200, 200, 200, 429], codes
    assert len(agent) == 3


@pytest.mark.parametrize('path', ['static/./restart', 'static%252F.%252Frestart'])
def test_agent_restarts_with_dot_segments_never_reach_the_agent(client, agent, path):
    codes = [_agent_restart(client, path).status_code for _ in range(4)]
    assert codes == [400] * 4, codes
    assert len(agent) == 0


def test_a_failed_agent_restart_does_not_count(client, agent):
    agent.status = 500
    codes = [_agent_restart(client).status_code for _ in range(5)]
    assert codes == [500] * 5, codes
    agent.status = 200
    codes = [_agent_restart(client).status_code for _ in range(4)]
    assert codes == [200, 200, 200, 429], codes


def test_an_unreachable_agent_does_not_count(client, agent, monkeypatch):
    import requests

    def down(*a, **kw):
        raise requests.exceptions.ConnectionError('down')
    monkeypatch.setattr(tm, '_agent_request', down)
    codes = [_agent_restart(client).status_code for _ in range(5)]
    assert codes == [502] * 5, codes
    monkeypatch.setattr(tm, '_agent_request', lambda a, method, path, **kw: _Resp())
    assert _agent_restart(client).status_code == 200


def test_each_agent_has_its_own_total(client, agent, monkeypatch):
    other = {**AGENT, 'id': 'a2'}
    monkeypatch.setattr(tm, '_agent_by_id', lambda agent_id: {'a1': AGENT, 'a2': other}.get(agent_id))
    for _ in range(3):
        assert _agent_restart(client).status_code == 200
    assert _agent_restart(client).status_code == 429
    r = client.post('/api/agents/proxy/a2/static/restart', headers=HDR, json={},
                    environ_base={'REMOTE_ADDR': '198.51.100.9'})
    assert r.status_code == 200


def test_rotating_forwarded_for_hits_the_total_cap(client, restarts, monkeypatch):
    monkeypatch.setattr(tm.env, 'RESTART_TOTAL_LIMIT', '4 per minute', raising=False)
    codes = [client.post('/api/static/restart', headers={**HDR, 'X-Forwarded-For': f'203.0.113.{i}'},
                         environ_base={'REMOTE_ADDR': '10.0.0.5'}).status_code for i in range(8)]
    assert codes == [200] * 4 + [429] * 4, codes
    assert restarts['n'] == 4


def test_rotating_forwarded_for_hits_the_total_cap_for_agents(client, agent, monkeypatch):
    monkeypatch.setattr(tm.env, 'RESTART_TOTAL_LIMIT', '4 per minute', raising=False)
    codes = [_agent_restart(client, addr='10.0.0.5', headers={'X-Forwarded-For': f'203.0.113.{i}'}).status_code
             for i in range(8)]
    assert codes == [200] * 4 + [429] * 4, codes
    assert len(agent) == 4


def test_simultaneous_restarts_stay_within_the_limit(client, restarts, monkeypatch):
    gate = threading.Event()

    def slow():
        gate.wait(5)
        restarts['n'] += 1
        return True, ''
    monkeypatch.setattr(tm, 'trigger_traefik_restart', slow)
    codes = []

    def one():
        with tm.app.test_client() as c:
            with c.session_transaction() as sess:
                sess['authenticated'] = True
                sess['csrf_token'] = 'testtoken'
            codes.append(c.post('/api/static/restart', headers=HDR,
                                environ_base={'REMOTE_ADDR': '198.51.100.7'}).status_code)
    threads = [threading.Thread(target=one) for _ in range(12)]
    for t in threads:
        t.start()
    for _ in range(50):
        if codes.count(429) == 9:
            break
        threading.Event().wait(0.1)
    gate.set()
    for t in threads:
        t.join(10)
    assert sorted(codes) == [200] * 3 + [429] * 9, codes


@pytest.fixture
def host_certs(tmp_path, monkeypatch, restarts):
    store = tmp_path / 'acme.json'
    store.write_text(json.dumps({'le': {'Account': {'Email': 'a@b.c'}, 'Certificates': [
        {'domain': {'main': f'{n}.example.com'}, 'certificate': 'C', 'key': 'K'} for n in 'abcde']}}))
    store.chmod(0o600)
    monkeypatch.setattr(tm, '_host_cert_manage_state', lambda: {
        'available': True, 'writable': True, 'restart_method': 'poison-pill', 'reason': '', 'paths': [str(store)]})
    monkeypatch.setattr(tm.env, 'RESTART_LIMIT', '2 per minute', raising=False)
    return store


def _domains(store):
    return [c['domain']['main'] for c in json.loads(store.read_text())['le']['Certificates']]


def _drop(client, name):
    return client.post('/api/certs/delete', headers=HDR, json={'certs': [{'resolver': 'le', 'main': name}]},
                       environ_base={'REMOTE_ADDR': '198.51.100.7'})


def test_certificate_removal_uses_the_restart_limit(client, host_certs, restarts):
    from core import env as env_mod
    try:
        for _ in range(3):
            assert _drop(client, 'missing.example.com').status_code == 404
        assert _drop(client, 'a.example.com').status_code == 200
        assert _drop(client, 'b.example.com').status_code == 200
        r = _drop(client, 'c.example.com')
        assert r.status_code == 429, r.get_json()
        assert 'c.example.com' in _domains(host_certs), 'a refused removal changed the store'
        assert restarts['n'] == 2
    finally:
        for f in os.listdir(env_mod.BACKUP_DIR):
            if f.startswith('acme.json.'):
                os.remove(os.path.join(env_mod.BACKUP_DIR, f))


def test_a_failed_restart_after_removal_does_not_count(client, host_certs, restarts):
    from core import env as env_mod
    restarts['ok'] = False
    try:
        for n in 'abc':
            assert _drop(client, f'{n}.example.com').status_code == 200
        restarts['ok'] = True
        assert _drop(client, 'd.example.com').status_code == 200
    finally:
        for f in os.listdir(env_mod.BACKUP_DIR):
            if f.startswith('acme.json.'):
                os.remove(os.path.join(env_mod.BACKUP_DIR, f))


def test_certificate_restore_uses_the_restart_limit(client, host_certs, restarts):
    from core import env as env_mod
    name = 'acme.json.20260914_101010.bak'
    saved = {'le': {'Certificates': [{'domain': {'main': 'restored.example.com'}}]}}
    os.makedirs(env_mod.BACKUP_DIR, exist_ok=True)
    with open(os.path.join(env_mod.BACKUP_DIR, name), 'w') as fh:
        json.dump(saved, fh)
    try:
        for _ in range(2):
            r = client.post('/api/restore/' + name, headers=HDR, environ_base={'REMOTE_ADDR': '198.51.100.7'})
            assert r.status_code == 200, r.get_json()
        host_certs.write_text(json.dumps({'le': {'Certificates': [{'domain': {'main': 'live.example.com'}}]}}))
        r = client.post('/api/restore/' + name, headers=HDR, environ_base={'REMOTE_ADDR': '198.51.100.7'})
        assert r.status_code == 429, r.get_json()
        assert _domains(host_certs) == ['live.example.com'], 'a refused restore changed the store'
    finally:
        for f in os.listdir(env_mod.BACKUP_DIR):
            if f.startswith('acme.json.'):
                os.remove(os.path.join(env_mod.BACKUP_DIR, f))


def test_other_agent_posts_are_not_counted(client, agent):
    for _ in range(5):
        r = client.post('/api/agents/proxy/a1/static', headers=HDR, data=json.dumps({'content': 'a: 1'}),
                        content_type='application/json', environ_base={'REMOTE_ADDR': '198.51.100.9'})
        assert r.status_code == 200


def test_a_refused_caller_does_not_use_up_the_total(client, restarts, monkeypatch):
    monkeypatch.setattr(tm.env, 'RESTART_LIMIT', '2 per minute', raising=False)
    monkeypatch.setattr(tm.env, 'RESTART_TOTAL_LIMIT', '4 per minute', raising=False)
    assert [_restart(client, '198.51.100.20').status_code for _ in range(2)] == [200, 200]
    assert [_restart(client, '198.51.100.20').status_code for _ in range(5)] == [429] * 5
    assert [_restart(client, '198.51.100.21').status_code for _ in range(2)] == [200, 200]


def test_a_give_back_after_the_window_does_not_add_a_slot(client, restarts, monkeypatch):
    import time as _time
    with tm.app.test_request_context(environ_base={'REMOTE_ADDR': '198.51.100.30'}):
        taken, wait = tm._restart_take('host')
    assert taken and not wait
    real = _time.time
    monkeypatch.setattr(_time, 'time', lambda: real() + 61)
    tm._restart_release(taken)
    for item, key, _expires in taken:
        assert tm.limiter.limiter.storage.get(item.key_for('traefik-restart', key)) >= 0
    codes = [_restart(client, '198.51.100.30').status_code for _ in range(4)]
    assert codes == [200, 200, 200, 429], codes


def test_the_shared_store_never_counts_below_zero(tmp_path, monkeypatch):
    from core import rate_store
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path))
    store = rate_store.SharedStorage()
    assert store.incr('k', 60, amount=-1) == 0
    assert store.get('k') == 0
    assert store.incr('k', 60) == 1


class _CertResp:
    def __init__(self, status, body):
        self.status_code = status
        self.content = json.dumps(body).encode()
        self.headers = {'content-type': 'application/json'}

    def json(self):
        return json.loads(self.content)


@pytest.fixture
def old_agent(monkeypatch):
    seen = []
    reply = {'status': 200, 'body': {'ok': True, 'removed': 1, 'restarted': True}}
    monkeypatch.setattr(tm, '_agent_by_id', lambda agent_id: AGENT if agent_id == 'a1' else None)
    monkeypatch.setattr(tm, '_agent_request',
                        lambda a, method, path, **kw: seen.append(path) or _CertResp(reply['status'], reply['body']))
    monkeypatch.setattr(tm.env, 'RESTART_LIMIT', '3 per minute', raising=False)
    monkeypatch.setattr(tm.env, 'RESTART_TOTAL_LIMIT', '10 per minute', raising=False)
    return seen, reply


def _agent_cert_drop(client, addr='198.51.100.40'):
    return client.post('/api/certs/delete', headers=HDR,
                       json={'server': 'a1', 'certs': [{'resolver': 'le', 'main': 'a.example.com'}]},
                       environ_base={'REMOTE_ADDR': addr})


def test_agent_certificate_removal_is_counted_on_the_host(client, old_agent):
    seen, _reply = old_agent
    codes = [_agent_cert_drop(client).status_code for _ in range(4)]
    assert codes == [200, 200, 200, 429], codes
    assert len(seen) == 3


def test_agent_certificate_removal_without_a_restart_does_not_count(client, old_agent):
    seen, reply = old_agent
    reply['status'], reply['body'] = 404, {'error': 'no matching certificate was found'}
    assert [_agent_cert_drop(client).status_code for _ in range(4)] == [404] * 4
    reply['status'], reply['body'] = 200, {'ok': True, 'removed': 1, 'restarted': False}
    assert [_agent_cert_drop(client).status_code for _ in range(4)] == [200] * 4
    reply['body'] = {'ok': True, 'removed': 1, 'restarted': True}
    assert [_agent_cert_drop(client).status_code for _ in range(4)] == [200, 200, 200, 429]


@pytest.mark.parametrize('path', ['restore/acme.json.20260914_101010.bak', 'restore/certs.20260914_101010.bak',
                                  'restore%252Facme.json.20260914_101010.bak',
                                  'traefik/certs/delete', 'traefik//certs/delete', 'traefik%252Fcerts%252Fdelete'])
def test_agent_certificate_changes_through_the_proxy_are_counted_on_the_host(client, old_agent, path):
    seen, reply = old_agent
    reply['body'] = {'ok': True, 'restarted': True}
    codes = [client.post(f'/api/agents/proxy/a1/{path}', headers=HDR, json={},
                         environ_base={'REMOTE_ADDR': '198.51.100.41'}).status_code for _ in range(4)]
    assert codes == [200, 200, 200, 429], codes
    assert len(seen) == 3


def test_agent_certificate_changes_with_dot_segments_never_reach_the_agent(client, old_agent):
    seen, reply = old_agent
    r = client.post('/api/agents/proxy/a1/restore/./ACME.JSON.bak', headers=HDR, json={},
                    environ_base={'REMOTE_ADDR': '198.51.100.43'})
    assert r.status_code == 400
    assert seen == []


@pytest.mark.parametrize('name', ['dynamic.yml.20260914_101010.bak', 'traefik.yaml.20260914_101010.bak',
                                  'rules.toml.bak'])
def test_agent_config_restores_are_not_counted(client, old_agent, name):
    seen, reply = old_agent
    reply['body'] = {'ok': True}
    codes = [client.post(f'/api/agents/proxy/a1/restore/{name}', headers=HDR, json={},
                         environ_base={'REMOTE_ADDR': '198.51.100.42'}).status_code for _ in range(5)]
    assert codes == [200] * 5, codes


def test_an_agent_restore_that_did_not_restart_does_not_count(client, old_agent):
    seen, reply = old_agent
    reply['status'], reply['body'] = 403, {'error': 'acme.json is mounted read only'}
    path = '/api/agents/proxy/a1/restore/acme.json.20260914_101010.bak'
    codes = [client.post(path, headers=HDR, json={}, environ_base={'REMOTE_ADDR': '198.51.100.43'}).status_code
             for _ in range(5)]
    assert codes == [403] * 5, codes


def test_an_expired_slot_is_not_given_back(client, restarts, monkeypatch):
    import time as _time
    with tm.app.test_request_context(environ_base={'REMOTE_ADDR': '198.51.100.31'}):
        taken, _wait = tm._restart_take('host')
    real_time, storage = _time.time, tm.limiter.limiter.storage
    monkeypatch.setattr(_time, 'time', lambda: real_time() + 61)
    calls = []
    real_incr = storage.incr
    monkeypatch.setattr(storage, 'incr', lambda key, expiry, amount=1: calls.append(amount) or real_incr(key, expiry, amount))
    tm._restart_release(taken)
    assert calls == [], calls


def test_an_old_slot_given_back_in_a_new_window_does_not_add_a_restart(client, restarts, monkeypatch):
    import time as _time
    old = []
    for _ in range(2):
        with tm.app.test_request_context(environ_base={'REMOTE_ADDR': '198.51.100.32'}):
            taken, wait = tm._restart_take('host')
        assert taken and not wait
        old.append(taken)
    real = _time.time
    monkeypatch.setattr(_time, 'time', lambda: real() + 61)
    assert [_restart(client, '198.51.100.32').status_code for _ in range(3)] == [200, 200, 200]
    for taken in old:
        tm._restart_release(taken)
    codes = [_restart(client, '198.51.100.32').status_code for _ in range(2)]
    assert codes == [429, 429], codes
    assert restarts['n'] == 3


def test_an_unreachable_agent_gives_the_certificate_removal_slot_back(client, old_agent, monkeypatch):
    import requests
    seen, _reply = old_agent

    def down(*a, **kw):
        raise requests.exceptions.ConnectionError('down')
    monkeypatch.setattr(tm, '_agent_request', down)
    assert [_agent_cert_drop(client).status_code for _ in range(4)] == [502] * 4
    monkeypatch.setattr(tm, '_agent_request',
                        lambda a, method, path, **kw: seen.append(path) or _CertResp(
                            200, {'ok': True, 'removed': 1, 'restarted': True}))
    assert [_agent_cert_drop(client).status_code for _ in range(3)] == [200, 200, 200]
    assert len(seen) == 3


@pytest.mark.parametrize('name', ['dynamic.yml.20260914_101010.bak', 'traefik.yaml.20260914_101010.bak',
                                  'rules.toml.bak'])
def test_a_config_restore_is_not_refused_when_certificate_changes_used_the_limit(client, old_agent, name):
    seen, reply = old_agent
    assert [_agent_cert_drop(client, addr='198.51.100.44').status_code for _ in range(4)] == [200, 200, 200, 429]
    reply['body'] = {'ok': True}
    r = client.post(f'/api/agents/proxy/a1/restore/{name}', headers=HDR, json={},
                    environ_base={'REMOTE_ADDR': '198.51.100.44'})
    assert r.status_code == 200, r.get_json()
    assert seen[-1].endswith(name)


def test_the_memory_fallback_never_counts_below_zero(tmp_path, monkeypatch):
    from core import rate_store
    monkeypatch.setattr(rate_store.env, 'CONFIG_DIR', str(tmp_path / 'missing' / 'config'))
    store = rate_store.SharedStorage()
    assert store.incr('k', 60, amount=-1) == 0
    assert store.get('k') == 0
    assert store.incr('k', 60) == 1


def test_a_window_ending_during_a_give_back_adds_no_restart(client, restarts, monkeypatch, tmp_path):
    import time as _time
    monkeypatch.setattr(tm.env, 'CONFIG_DIR', str(tmp_path / 'missing' / 'config'))
    storage = tm.limiter.limiter.storage
    with tm.app.test_request_context(environ_base={'REMOTE_ADDR': '198.51.100.33'}):
        taken, wait = tm._restart_take('host')
    assert taken and not wait
    real = _time.time
    later = {'on': False}
    monkeypatch.setattr(_time, 'time', lambda: real() + (61 if later['on'] else 0))
    real_get = storage.get

    def get_then_end_window(key):
        value = real_get(key)
        later['on'] = True
        return value
    monkeypatch.setattr(storage, 'get', get_then_end_window)
    tm._restart_release(taken)
    later['on'] = True
    monkeypatch.setattr(storage, 'get', real_get)
    for item, key, _expires in taken:
        assert storage._memory.get(item.key_for('traefik-restart', key)) >= 0
    codes = [_restart(client, '198.51.100.33').status_code for _ in range(4)]
    assert codes == [200, 200, 200, 429], codes


def test_an_agent_that_reports_a_restart_on_an_uncounted_path_is_counted(client, old_agent):
    seen, reply = old_agent
    reply['body'] = {'ok': True, 'restarted': True}
    for _ in range(3):
        r = client.post('/api/agents/proxy/a1/restore/certs.yml.20260914_101010.bak', headers=HDR, json={},
                        environ_base={'REMOTE_ADDR': '198.51.100.45'})
        assert r.status_code == 200, r.get_json()
    r = client.post('/api/agents/proxy/a1/traefik/certs/delete', headers=HDR, json={},
                    environ_base={'REMOTE_ADDR': '198.51.100.45'})
    assert r.status_code == 429, r.get_json()
    assert len(seen) == 3
