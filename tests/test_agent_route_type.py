import json

import pytest
import requests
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

    def raise_for_status(self):
        return None


@pytest.fixture
def agent(app_module, monkeypatch):
    seen = {'proto': 'http', 'posts': 0, 'gets': 0, 'files': 'tcp: {routers: {web: {service: a}}}'}

    def ask(agent, method, path, **kwargs):
        if method == 'POST':
            seen['posts'] += 1
            return Reply(200, {'ok': True})
        seen['gets'] += 1
        if path == '/api/configs':
            return Reply(200, {'files': [{'name': 'dynamic.yml', 'content': seen['files']}]})
        if not seen['proto']:
            return Reply(404, {'ok': False, 'code': 'route_not_found', 'error': 'Route not found'})
        known = str((kwargs.get('params') or {}).get('protocol', '')) if isinstance(kwargs.get('params'), dict) else ''
        return Reply(200, {'raw': 'x: 1', 'proto': known if seen['proto'] == 'any' else seen['proto']})

    monkeypatch.setattr(app_module, '_agent_by_id', lambda i: {'id': i, 'name': i, 'url': 'http://agent.invalid', 'api_key': 'k'})
    monkeypatch.setattr(app_module, '_agent_request', ask)
    monkeypatch.setattr(app_module._agen, '_agent_request', ask)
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
    assert agent['gets'] == 2 and agent['posts'] == 2


BOTH = """http:
  routers:
    web: {rule: Host(`a`), service: web}
tcp:
  routers:
    web: {rule: HostSNI(`*`), service: web}
"""
TCP = '"content": "tcp: {routers: {db: {service: web}}}"'


@pytest.mark.parametrize('ctype, body, files, proto, status, code', [
    ('application/json', '{%s}' % TCP, BOTH, 'http', 409, 'route_type_needed'),
    ('text/plain', '{%s}' % TCP, BOTH, 'http', 409, 'route_type_needed'),
    ('text/plain', '{"protocol": "tcp", %s}' % TCP, BOTH, 'http', 409, 'route_type_unsupported'),
    ('application/json', '{"Protocol": "tcp", %s}' % TCP, BOTH, 'http', 409, 'route_type_unsupported'),
    ('text/plain', '{"protocol": "http", "protocol": "tcp", %s}' % TCP, BOTH, 'http', 409, 'route_type_unsupported'),
    ('application/json', '{"protocol": "http", %s}' % TCP, BOTH, 'http', 409, 'route_type_unsupported'),
    ('application/json', '{"protocol": "http", %s}' % TCP, BOTH, 'any', 200, ''),
    ('application/json', '{"protocol": "http", %s}' % TCP, BOTH.split('tcp:')[0], 'http', 200, ''),
    ('text/plain', 'content: x', BOTH, 'http', 409, 'route_type_needed'),
    ('text/plain', '{%s, "Content": null}' % TCP, BOTH, 'http', 409, 'route_type_needed'),
    ('text/plain', '{%s, "content": null}' % TCP, BOTH, 'http', 409, 'route_type_needed'),
    ('text/plain', '{"content": "x: 1", %s}' % TCP, BOTH, 'http', 409, 'route_type_needed'),
    ('text/plain', '{%s, "CONTENT": "x: 1", "content": null}' % TCP, BOTH, 'http', 409, 'route_type_needed'),
    ('text/plain', '{%s, "Content": 5}' % TCP, BOTH, 'http', 409, 'route_type_needed'),
    ('text/plain', '{"protocol": "tcp", "Protocol": null, %s}' % TCP, BOTH, 'http', 409, 'route_type_needed'),
    ('text/plain', '{%s, "content": ""}' % TCP, BOTH, 'http', 200, ''),
    ('application/json', '{%s}' % TCP, BOTH.split('tcp:')[0], 'http', 200, ''),
    ('application/json', '{%s}' % TCP, 'http: {}', 'http', 200, ''),
    ('application/json', '{}', BOTH, 'http', 200, ''),
    ('application/json', '{"content": "x"}', BOTH, 'http', 200, ''),
    ('application/json', '{"content": "{}"}', BOTH, 'http', 409, 'route_type_needed'),
    ('application/json', '{%s}' % TCP, BOTH, 'any', 200, ''),
    ('text/plain', '{"PROTOCOL": "tcp", %s}' % TCP, BOTH, 'any', 200, ''),
])
@pytest.mark.parametrize('path', ['web/raw', 'dynamic.yml::web/raw', 'dynamic.yml::web/%2572aw'])
def test_a_save_without_the_type_is_not_guessed(client, agent, path, ctype, body, files, proto, status, code):
    agent.update(files=files, proto=proto)
    reply = client.post('/api/agents/proxy/a1/routes/' + path, data=body, content_type=ctype,
                        headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert reply.status_code == status, reply.get_data(as_text=True)
    assert (reply.get_json().get('code') or '') == code
    assert agent['posts'] == (1 if status == 200 else 0)


def test_an_agent_that_cannot_list_its_files_gets_no_save_without_the_type(client, agent, app_module, monkeypatch):
    posts = []

    def broken(agent, method, path, **kwargs):
        reply = requests.Response()
        reply.status_code = 500
        posts.extend([path] if method == 'POST' else [])
        return reply

    monkeypatch.setattr(app_module, '_agent_request', broken)
    monkeypatch.setattr(app_module._agen, '_agent_request', broken)
    assert post_json(client, PATH, {'content': 'x: 1'}).status_code == 502
    assert posts == []


HTTP = 'http: {routers: {web: {service: a}}}'


@pytest.mark.parametrize('typed', [True, False])
@pytest.mark.parametrize('rid, files, single, read, save, code', [
    ('a.yml::web', {'a.yml': HTTP, 'b.yml': HTTP}, False, 200, 200, ''),
    ('gone.yml::web', {'a.yml': HTTP, 'b.yml': ''}, False, 200, 404, 'route_not_found'),
    ('gone.yml::web', {'a.yml': HTTP}, False, 200, 404, 'route_not_found'),
    ('gone.yml::web', {'a.yml': HTTP}, None, 200, 404, 'route_not_found'),
    ('locked.yml::web', {'a.yml': HTTP}, False, 200, 409, ''),
    ('old.yml::web', {'main.yml': HTTP}, True, 200, 200, ''),
    ('web', {'a.yml': '', 'b.yml': HTTP}, False, 200, 200, ''),
    ('web', {'a.yml': HTTP, 'b.yml': HTTP}, False, 409, 409, 'route_file_needed'),
])
def test_an_older_agent_gets_no_raw_save_for_an_unclear_file(client, app_module, monkeypatch, rid, files, single, read, save, code, typed):
    posts = []

    def ask(agent, method, path, **kwargs):
        if method == 'POST':
            posts.append(path)
            return Reply(200, {'ok': True})
        if path == '/api/configs':
            return Reply(200, {'files': [{'name': n, 'content': c} for n, c in files.items()], **({} if single is None else {'single': single}),
                               'unreadable': [{'name': 'locked.yml', 'code': 'file_unreadable', 'error': 'no'}]})
        return Reply(200, {'raw': 'x: 1', 'proto': 'http'})

    monkeypatch.setattr(app_module, '_agent_by_id', lambda i: {'id': i, 'name': i, 'url': 'http://agent.invalid', 'api_key': 'k'})
    monkeypatch.setattr(app_module, '_agent_request', ask)
    monkeypatch.setattr(app_module._agen, '_agent_request', ask)
    path = f'/api/agents/proxy/a1/routes/{rid}/raw'
    shown = client.get(path + ('?protocol=http' if typed else ''))
    saved = post_json(client, path, {'content': HTTP, **({'protocol': 'http'} if typed else {})})
    assert (shown.status_code, saved.status_code) == (read, save), saved.get_data(as_text=True)
    if save != 200:
        assert (saved.get_json().get('code') or '') == code and saved.get_json()['error']
    assert len(posts) == (1 if save == 200 else 0)


@pytest.mark.parametrize('rid, file, files, want', [
    ('web', 'b.yml', ['a.yml', 'b.yml'], 'b.yml::web'),
    ('::web', 'b.yml', ['a.yml', 'b.yml'], 'b.yml::web'),
    ('b.yml::web', 'b.yml', ['a.yml', 'b.yml'], 'b.yml::web'),
    ('web', 'a.yml', ['a.yml'], 'web'),
    ('a.yml::web', 'a.yml', ['a.yml'], 'web'),
    ('a.yml::web', 'b.yml', ['a.yml', 'b.yml'], ''),
    ('web', '../b.yml', ['a.yml', 'b.yml'], ''),
    ('web', 'b.yml/../../configs?x=', ['a.yml', 'b.yml'], ''),
    ('web', '..%2fb.yml', ['a.yml', 'b.yml'], ''),
    ('web', 'x::b.yml', ['a.yml', 'b.yml'], ''),
])
def test_the_sent_file_chooses_the_route_on_the_agent(client, app_module, monkeypatch, rid, file, files, want):
    asked, http = [], 'http: {routers: {web: {rule: "Host(`a`)", service: a}}}'

    def ask(agent, method, path, **kwargs):
        if path == '/api/configs':
            return Reply(200, {'files': [{'name': f, 'content': http} for f in files]})
        asked.append(path)
        return Reply(200, {'raw': 'x: 1', 'proto': 'http', 'ok': True})

    monkeypatch.setattr(app_module, '_agent_by_id', lambda i: {'id': i, 'name': i, 'url': 'http://agent.invalid', 'api_key': 'k'})
    monkeypatch.setattr(app_module, '_agent_request', ask)
    monkeypatch.setattr(app_module._agen, '_agent_request', ask)
    path = f'/api/agents/proxy/a1/routes/{rid}/raw'
    read = client.get(path, query_string={'protocol': 'http', 'configFile': file})
    save = post_json(client, path, {'content': http, 'protocol': 'http', 'configFile': file})
    assert (read.status_code, save.status_code) == ((200, 200) if want else (404, 404)), read.get_data(as_text=True)
    assert set(asked) == ({f'/api/routes/{want}/raw'} if want else set())
