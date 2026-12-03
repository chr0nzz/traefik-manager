import json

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


@pytest.fixture
def agent(monkeypatch):
    seen = []
    monkeypatch.setattr(tm, '_agent_by_id', lambda agent_id: AGENT if agent_id == 'a1' else None)
    monkeypatch.setattr(tm, '_agent_request', lambda a, method, path, **kw: seen.append(path) or _Resp())
    monkeypatch.setattr(tm.env, 'RESTART_LIMIT', '3 per minute', raising=False)
    return seen


@pytest.mark.parametrize('path', ['static/restart', 'static//restart', 'static/./restart'])
def test_agent_restarts_through_the_proxy_are_limited_too(client, agent, path):
    codes = [client.post(f'/api/agents/proxy/a1/{path}', headers=HDR, json={},
                         environ_base={'REMOTE_ADDR': '198.51.100.9'}).status_code for _ in range(4)]
    assert codes == [200, 200, 200, 429], codes
    assert len(agent) == 3


def test_other_agent_posts_are_not_counted(client, agent):
    for _ in range(5):
        r = client.post('/api/agents/proxy/a1/static', headers=HDR, data=json.dumps({'content': 'a: 1'}),
                        content_type='application/json', environ_base={'REMOTE_ADDR': '198.51.100.9'})
        assert r.status_code == 200
