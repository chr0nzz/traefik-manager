import json

import pytest
from conftest import post_json

PATH = '/api/agents/proxy/a1/routes/dynamic.yml::web/raw'


class Reply:
    ok, headers = True, {'Content-Type': 'application/json'}

    def __init__(self, status, body):
        self.status_code, self.body = status, body
        self.content = json.dumps(body).encode()
        self.text = self.content.decode()

    def json(self):
        return self.body


@pytest.fixture
def agent(app_module, monkeypatch):
    seen = {'proto': 'http', 'posts': 0, 'gets': 0}

    def ask(agent, method, path, **kwargs):
        if method == 'POST':
            seen['posts'] += 1
            return Reply(200, {'ok': True})
        seen['gets'] += 1
        if not seen['proto']:
            return Reply(404, {'ok': False, 'code': 'route_not_found', 'error': 'Route not found'})
        return Reply(200, {'raw': 'x: 1', 'proto': seen['proto']})

    monkeypatch.setattr(app_module, '_agent_by_id', lambda i: {'id': i, 'name': i, 'url': 'http://agent.invalid', 'api_key': 'k'})
    monkeypatch.setattr(app_module, '_agent_request', ask)
    return seen


def test_an_agent_that_ignores_the_type_is_not_trusted(client, agent):
    for reply in (client.get(PATH + '?protocol=tcp'), post_json(client, PATH, {'content': 'x: 1', 'protocol': 'tcp'})):
        assert reply.status_code == 409, reply.get_data(as_text=True)
        assert reply.get_json()['code'] == 'route_type_unsupported' and 'the name web' in reply.get_json()['error']
    assert agent['posts'] == 0
    assert client.get(PATH + '?protocol=http').status_code == 200
    agent['proto'] = 'tcp'
    assert client.get(PATH + '?protocol=TCP').status_code == 200
    assert post_json(client, PATH, {'content': 'x: 1', 'protocol': 'tcp'}).status_code == 200
    agent['proto'] = ''
    assert post_json(client, PATH, {'content': 'x: 1', 'protocol': 'tcp'}).status_code == 404
    assert agent['posts'] == 1


def test_a_save_without_the_type_goes_straight_to_the_agent(client, agent):
    for body in ({'content': 'x: 1'}, {'content': 'x: 1', 'protocol': 'other'}):
        assert post_json(client, PATH, body).status_code == 200
    assert agent['gets'] == 0 and agent['posts'] == 2
