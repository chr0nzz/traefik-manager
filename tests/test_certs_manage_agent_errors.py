import json

import pytest
import requests

from tests.conftest import tm

AGENT = {'id': 'a1', 'name': 'edge', 'url': 'http://agent.invalid:8090', 'api_key': 'k'}
TOO_OLD = 'this agent is too old to manage certificates'


class _Resp:
    def __init__(self, status, body):
        self.status_code = status
        self.content = body if isinstance(body, bytes) else json.dumps(body).encode()

    def json(self):
        return json.loads(self.content)


@pytest.fixture
def agent_reply(monkeypatch):
    reply = {}
    monkeypatch.setattr(tm, '_agent_by_id', lambda agent_id: AGENT if agent_id == 'a1' else None)

    def fake(agent, method, path, **kw):
        if isinstance(reply['resp'], Exception):
            raise reply['resp']
        return reply['resp']
    monkeypatch.setattr(tm, '_agent_request', fake)
    return reply


def _reason(client):
    body = client.get('/api/certs/manage?server=a1').get_json()
    assert body['available'] is False
    return body['reason']


def test_only_a_missing_route_means_too_old(client, agent_reply):
    agent_reply['resp'] = _Resp(404, {'error': 'not found', 'code': 'not_found', 'ok': False})
    assert _reason(client) == TOO_OLD


def test_a_refused_key_is_not_called_too_old(client, agent_reply):
    agent_reply['resp'] = _Resp(401, {'error': 'unauthorized', 'code': 'unauthorized', 'ok': False})
    reason = _reason(client)
    assert reason != TOO_OLD
    assert 'API key' in reason


def test_a_server_error_is_not_called_too_old(client, agent_reply):
    agent_reply['resp'] = _Resp(500, b'boom')
    reason = _reason(client)
    assert reason != TOO_OLD
    assert '500' in reason


def test_an_unreachable_agent_says_so(client, agent_reply):
    agent_reply['resp'] = requests.exceptions.ConnectionError('refused')
    assert 'Cannot reach agent' in _reason(client)


def test_a_working_agent_passes_its_state_through(client, agent_reply):
    agent_reply['resp'] = _Resp(200, {'available': True, 'writable': True, 'restart_method': 'proxy',
                                      'reason': '', 'paths': ['/acme.json']})
    body = client.get('/api/certs/manage?server=a1').get_json()
    assert body['available'] is True and body['restart_method'] == 'proxy'
