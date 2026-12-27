import copy

import pytest

import core.agents_http as agents_http
import core.config as cfg_mod
import core.env as env
import core.settings as settings_mod
from conftest import DYNAMIC_PATH, post_form, read_config, write_config

OTHER = DYNAMIC_PATH.parent / 'other.yml'
HTTP = """http:
  routers:
    web: {rule: Host(`a.example.com`), service: s, middlewares: [auth]}
  services:
    s: {loadBalancer: {servers: [{url: 'http://10.0.0.1:80'}]}}
  middlewares:
    auth: {basicAuth: {users: ['a:b']}}
"""
TCP = """tcp:
  routers:
    db: {rule: HostSNI(`*`), service: d, middlewares: [auth]}
  services:
    d: {loadBalancer: {servers: [{address: '10.0.0.3:5432'}]}}
  middlewares:
    auth: {ipAllowList: {sourceRange: [10.0.0.0/8]}}
"""


class Files:
    def __init__(self, client, monkeypatch, app, agent):
        self.client, self.agent, self.docs = client, agent, {}
        if agent:
            monkeypatch.setattr(app, '_agent_by_id', lambda i: {'id': 'edge', 'name': 'edge'})
            monkeypatch.setattr(app, '_agent_load_configs', lambda a: copy.deepcopy(self.docs))
            monkeypatch.setattr(app, '_agent_write_config', lambda a, n, c: self.docs.__setitem__(n, copy.deepcopy(c)))
            monkeypatch.setattr(app, '_git_push_agent_if_enabled', lambda *a: None)

    def put(self, first, second):
        if self.agent:
            self.docs = {'dynamic.yml': cfg_mod.load_config_text(first), 'other.yml': cfg_mod.load_config_text(second)}
        else:
            write_config(first)
            OTHER.write_text(second)

    def read(self):
        return self.docs if self.agent else {'dynamic.yml': read_config(), 'other.yml': cfg_mod.load_config(str(OTHER))}

    def delete(self, name='auth', **form):
        if self.agent:
            form['agent_id'] = 'edge'
        return post_form(self.client, f'/delete-middleware/{name}', force='true', **form)


@pytest.fixture(params=['host', 'agent'])
def files(request, client, monkeypatch, app_module):
    monkeypatch.setattr(env, 'CONFIG_PATHS', [str(DYNAMIC_PATH), str(OTHER)])
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})
    yield Files(client, monkeypatch, app_module, request.param == 'agent')
    OTHER.unlink(missing_ok=True)


def test_the_file_decides_which_middleware_is_meant(files):
    files.put(HTTP, TCP)
    assert files.delete(configFile='other.yml').status_code == 200
    now = files.read()
    assert now['dynamic.yml'] == cfg_mod.load_config_text(HTTP)
    assert not now['other.yml']['tcp'].get('middlewares') and 'middlewares' not in now['other.yml']['tcp']['routers']['db']


@pytest.mark.parametrize('first, second, form', [(HTTP, TCP, {}), (HTTP + TCP, 'http: {}\n', {'configFile': 'dynamic.yml'})])
def test_two_that_fit_are_a_question(files, first, second, form):
    files.put(first, second)
    before = copy.deepcopy(files.read())
    r = files.delete(**form)
    assert r.status_code == 409 and 'mwProtocol' in r.get_json()['message']
    assert files.read() == before
    assert files.delete(mwProtocol='tcp', **form).status_code == 200
    now = files.read()
    assert now['dynamic.yml']['http']['routers']['web']['middlewares'] == ['auth']


@pytest.mark.parametrize('first, form', [
    (HTTP, {'configFile': 'other.yml'}), (HTTP, {'mwProtocol': 'tcp'}),
    (HTTP.replace('    auth: {', '    other: {'), {}), (HTTP.replace('    auth: {', '    other: {'), {'mwProtocol': 'http'}),
])
def test_one_that_is_not_there_changes_nothing(files, first, form):
    files.put(first, 'http: {}\n')
    before = copy.deepcopy(files.read())
    r = files.delete(**form)
    assert r.status_code == 404 and 'auth' in r.get_json()['message']
    assert files.read() == before


def test_routes_keep_it_while_another_file_still_has_it(files):
    files.put(HTTP, HTTP.split('  services:')[0].replace('web:', 'api:') + "  middlewares:\n    auth: {basicAuth: {users: ['c:d']}}\n")
    assert files.delete(configFile='dynamic.yml').status_code == 200
    now = files.read()
    assert not now['dynamic.yml']['http'].get('middlewares')
    assert now['dynamic.yml']['http']['routers']['web']['middlewares'] == ['auth']
    assert now['other.yml']['http']['routers']['api']['middlewares'] == ['auth']


def test_an_unknown_file_deletes_nothing(files):
    files.put(HTTP, TCP)
    before = copy.deepcopy(files.read())
    r = files.delete(configFile='/etc/elsewhere.yml')
    assert r.status_code == (404 if files.agent else 400), r.get_json()
    assert files.agent or 'elsewhere.yml' in r.get_json()['message']
    assert files.read() == before


def test_a_file_that_cannot_be_read_stops_the_delete(files):
    files.put(HTTP, 'http: {}\n')
    if files.agent:
        docs = agents_http.AgentConfigs()
        docs.update(files.docs)
        docs.unreadable = {'other.yml': cfg_mod.ConfigUnreadable('other.yml', 'x')}
        files.docs = docs
    else:
        OTHER.write_text('http: [\n')
    r = files.delete(configFile='dynamic.yml')
    assert r.status_code == 409 and 'other.yml' in r.get_json()['message']
    assert files.agent or DYNAMIC_PATH.read_text() == HTTP


def test_a_service_or_profile_that_is_not_there_changes_nothing(files):
    if files.agent:
        pytest.skip('one code path')
    text = HTTP.replace('middlewares: [auth]}', 'tls: {options: strict}}').replace('service: s,', 'service: gone,')
    files.put(text, 'http: {}\n')
    headers = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}
    assert files.client.delete('/api/services/gone?force=1', headers=headers).status_code == 404
    assert files.client.delete('/api/tls-options/strict?force=true', headers=headers).status_code == 404
    assert DYNAMIC_PATH.read_text() == text
