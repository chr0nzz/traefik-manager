import pytest
import requests
from conftest import DYNAMIC_PATH, post_form, post_json

import core.agents_store as store
import core.settings as settings_mod
from core import agents_http
from core import config as cfg_mod

AGENT = {'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}

PLAIN = '''http:
  routers:
    plain:
      rule: Host(`plain.example.com`)
      service: plain-service
  services:
    plain-service:
      loadBalancer:
        servers:
          - url: http://10.0.0.9:80
  middlewares:
    auth:
      basicAuth:
        users:
          - u:x
tls:
  options:
    strict:
      minVersion: VersionTLS12
'''

UNREADABLE = {
    'broken': 'http:\n  routers:\n    keep:\n      rule: Host(`keep.example.com`)\n      service: [\n',
    'list': '- http:\n    routers:\n      keep:\n        rule: Host(`keep.example.com`)\n',
    'scalar': 'keep everything here\n',
    'duplicate': ('http:\n  routers:\n    keep:\n      rule: Host(`a.example.com`)\n'
                  '      service: s\n    keep:\n      rule: Host(`b.example.com`)\n      service: s\n'),
}


class _Resp:

    def __init__(self, status=200, body=None):
        self.status_code = status
        self._body = body if body is not None else {}

    @property
    def ok(self):
        return self.status_code < 400

    def json(self):
        return self._body

    def raise_for_status(self):
        if self.status_code >= 400:
            raise requests.HTTPError(str(self.status_code))


class _FakeAgent:

    def __init__(self, files):
        self.files = dict(files)
        self.writes = []
        self.single = None
        self.static = 'entryPoints:\n  https:\n    address: ":443"\n'

    def request(self, agent, method, path, **kwargs):
        if path == '/api/configs' and method == 'GET':
            body = {'files': [{'name': n, 'content': c} for n, c in self.files.items()]}
            if self.single is not None:
                body['single'] = self.single
            return _Resp(body=body)
        if path == '/api/configs' and method == 'POST':
            body = kwargs.get('json') or {}
            self.files[body['name']] = body['content']
            self.writes.append(body['name'])
            return _Resp(body={'ok': True})
        if path == '/api/static' and method == 'GET':
            return _Resp(body={'content': self.static})
        if path == '/api/static' and method == 'POST':
            self.static = (kwargs.get('json') or {}).get('content', '')
            return _Resp(body={'ok': True})
        if path in ('/api/traefik/routers', '/api/traefik/services', '/api/traefik/middlewares'):
            return _Resp(body=[])
        return _Resp(404, {'error': 'not found'})


@pytest.fixture(params=sorted(UNREADABLE))
def bad(request):
    return UNREADABLE[request.param]


@pytest.fixture
def agent(monkeypatch, bad):
    import app as A
    store.save_agents_file([AGENT])
    fake = _FakeAgent({'plain.yml': PLAIN, 'bad.yml': bad})
    monkeypatch.setattr(agents_http, '_agent_request', fake.request)
    monkeypatch.setattr(A, '_agent_request', fake.request)
    monkeypatch.setattr(A, '_git_push_agent_if_enabled', lambda *a, **k: None)
    yield fake
    store.save_agents_file([])
    settings_mod.update_settings(disabled_routes={}, managed_middlewares={})


def _refused(r, fake, bad):
    body = r.get_json() or {}
    assert r.status_code == 409, (r.status_code, body)
    text = body.get('message') or body.get('error') or ''
    assert 'bad.yml' in text and 'could not be parsed' in text, body
    assert fake.files['bad.yml'] == bad
    assert 'bad.yml' not in fake.writes, fake.writes


def _route(**extra):
    form = dict(agent_id='a1', configFile='bad.yml', protocol='http', serviceName='extra',
                httpRule='Host(`extra.example.com`)', entryPoints=['https'], scheme='http',
                passHostHeader='true', certResolver=['__disabled__'],
                targetIp=['10.0.0.7'], targetPort=['80'])
    form.update(extra)
    return form


def test_route_save_into_unreadable_file_is_refused(client, agent, bad):
    _refused(post_form(client, '/save', **_route()), agent, bad)


def test_route_move_into_unreadable_file_keeps_both_files(client, agent, bad):
    r = post_form(client, '/save', **_route(isEdit='true', originalId='plain.yml::plain',
                                            serviceName='plain', httpRule='Host(`plain.example.com`)'))
    _refused(r, agent, bad)
    assert agent.files['plain.yml'] == PLAIN
    assert agent.writes == []


def test_route_move_out_of_unreadable_file_is_refused(client, agent, bad):
    r = post_form(client, '/save', **_route(configFile='plain.yml', isEdit='true',
                                            originalId='bad.yml::keep', serviceName='keep'))
    _refused(r, agent, bad)
    assert agent.files['plain.yml'] == PLAIN


def test_route_toggle_back_into_unreadable_file_is_refused(client, agent, bad):
    r = post_json(client, '/api/routes/plain.yml::plain/toggle', {'enable': False, 'agent_id': 'a1'})
    assert r.status_code == 200, r.get_json()
    stored = dict(settings_mod.load_settings()['disabled_routes'])
    stored['agent_a1::plain.yml::plain']['configFile'] = 'bad.yml'
    settings_mod.update_settings(disabled_routes=stored)
    agent.writes.clear()
    r = post_json(client, '/api/routes/plain.yml::plain/toggle', {'enable': True, 'agent_id': 'a1'})
    _refused(r, agent, bad)
    assert 'agent_a1::plain.yml::plain' in settings_mod.load_settings()['disabled_routes']


def test_middleware_save_into_unreadable_file_is_refused(client, agent, bad):
    r = post_form(client, '/save-middleware', agent_id='a1', middlewareName='extra-mw',
                  mwProtocol='http', configFile='bad.yml',
                  middlewareContent="headers:\n  customRequestHeaders:\n    X-A: b\n")
    _refused(r, agent, bad)


def test_tls_option_save_into_unreadable_file_is_refused(client, agent, bad):
    r = post_json(client, '/api/tls-options', {'name': 'modern', 'minVersion': 'VersionTLS13',
                                               'server': 'a1', 'configFile': 'bad.yml'})
    _refused(r, agent, bad)


def test_service_save_into_unreadable_file_is_refused(client, agent, bad):
    r = post_json(client, '/api/services', {
        'name': 'pool', 'type': 'weighted', 'agent_id': 'a1', 'configFile': 'bad.yml',
        'children': [{'kind': 'manual', 'address': '10.0.0.1:80', 'scheme': 'http', 'weight': 1, 'percent': 0},
                     {'kind': 'manual', 'address': '10.0.0.2:80', 'scheme': 'http', 'weight': 1, 'percent': 0}]})
    _refused(r, agent, bad)


def test_plugin_middleware_write_into_unreadable_file_is_refused(client, agent, bad):
    r = post_json(client, '/api/plugins/install', {
        'server': 'a1', 'middleware_file': 'bad.yml',
        'static_yaml': 'experimental:\n  plugins:\n    demo:\n      moduleName: github.com/x/demo\n      version: v1.0.0\n',
        'middleware_yaml': 'http:\n  middlewares:\n    added:\n      plugin:\n        demo:\n          on: true\n'})
    assert r.status_code == 409 and 'bad.yml' in r.get_json()['error'], r.get_json()
    assert agent.files['bad.yml'] == bad


def test_direct_write_into_unreadable_file_is_refused(agent, bad):
    with pytest.raises(cfg_mod.ConfigUnreadable):
        agents_http._agent_write_config(AGENT, 'bad.yml', {'http': {'routers': {'x': {'rule': 'Host(`x`)'}}}})
    assert agent.files['bad.yml'] == bad


@pytest.mark.parametrize('single', [None, True])
def test_single_unreadable_file_refuses_writes_under_other_names(agent, bad, single):
    agent.files.pop('plain.yml')
    agent.single = single
    with pytest.raises(cfg_mod.ConfigUnreadable):
        agents_http._agent_write_config(AGENT, 'dynamic.yml', {'http': {'routers': {'x': {'rule': 'Host(`x`)'}}}})
    assert agent.files == {'bad.yml': bad}


def test_directory_agent_with_one_unreadable_file_can_create_a_new_file(agent, bad):
    agent.files.pop('plain.yml')
    agent.single = False
    agents_http._agent_write_config(AGENT, 'new.yml', {'http': {'routers': {'x': {'rule': 'Host(`x`)'}}}})
    assert agent.files['bad.yml'] == bad
    assert 'x:' in agent.files['new.yml']
    with pytest.raises(cfg_mod.ConfigUnreadable):
        agents_http._agent_write_config(AGENT, 'bad.yml', {'http': {'routers': {'x': {'rule': 'Host(`x`)'}}}})
    assert agent.files['bad.yml'] == bad


def test_route_delete_in_unreadable_file_leaves_it_alone(client, agent, bad):
    post_form(client, '/delete/bad.yml::keep', agent_id='a1', configFile='bad.yml')
    assert agent.files['bad.yml'] == bad
    assert 'bad.yml' not in agent.writes, agent.writes


def test_other_files_stay_writable(client, agent, bad):
    r = post_form(client, '/save', **_route(configFile='plain.yml'))
    assert r.status_code in (200, 302), r.get_data(as_text=True)[:400]
    assert 'extra:' in agent.files['plain.yml']
    was, edit = agent.files['plain.yml'], dict(agent_id='a1', isMwEdit='true', originalMwId='auth', mwProtocol='http', originalMwProtocol='http',
                                               configFile='plain.yml', middlewareContent="basicAuth:\n  users: ['u:x']\n")
    r = post_form(client, '/save-middleware', middlewareName='renamed', **edit)
    assert r.status_code == 409 and 'bad.yml' in r.get_json()['message'], r.get_json()
    assert agent.files['plain.yml'] == was
    r = post_form(client, '/save-middleware', middlewareName='auth', **edit)
    assert r.status_code in (200, 302), r.get_data(as_text=True)[:400]
    assert 'u:x' in agent.files['plain.yml']
    r = post_form(client, '/delete/plain.yml::plain', agent_id='a1', configFile='plain.yml')
    assert r.status_code in (200, 302), r.get_data(as_text=True)[:400]
    assert 'plain:' not in agent.files['plain.yml']
    assert agent.files['bad.yml'] == bad
    assert 'bad.yml' not in agent.writes


def test_unreadable_file_still_lists_as_empty(client, agent, bad):
    configs = agents_http._agent_load_configs(AGENT)
    assert configs['bad.yml'] == {}
    assert 'plain' in configs['plain.yml']['http']['routers']
    r = client.get('/api/agents/a1/routes')
    assert r.status_code == 200, r.get_json()


@pytest.fixture
def local(bad):
    DYNAMIC_PATH.write_text(bad)
    yield bad


def test_local_route_save_into_unreadable_file_is_refused(client, local):
    r = post_form(client, '/save', **_route(agent_id='', configFile=''))
    assert r.status_code == 409, r.get_json()
    assert DYNAMIC_PATH.read_text() == local


def test_local_tls_option_save_into_unreadable_file_is_refused(client, local):
    r = post_json(client, '/api/tls-options', {'name': 'modern', 'minVersion': 'VersionTLS13'})
    assert r.status_code == 409, r.get_json()
    assert DYNAMIC_PATH.read_text() == local


def test_local_save_config_refuses_unreadable_file(local):
    with pytest.raises(cfg_mod.ConfigUnreadable):
        cfg_mod.save_config({'http': {'routers': {}}}, str(DYNAMIC_PATH))
    assert DYNAMIC_PATH.read_text() == local


def test_setup_with_self_route_into_unreadable_file_shows_the_error(client, local, monkeypatch):
    import core.env as env_mod
    from test_setup_wizard_fields import BASE, _fresh_setup
    monkeypatch.setattr(env_mod, 'ACTIVE_CONFIG_DIR', '')
    _fresh_setup(client)
    r = client.post('/setup', data={**BASE, 'self_route_domain': 'tm.example.com',
                                    'self_route_service_url': 'http://tm:5000'})
    assert r.status_code == 200, (r.status_code, r.get_data(as_text=True)[:300])
    assert 'text/html' in r.content_type
    assert 'could not be parsed' in r.get_data(as_text=True)
    assert DYNAMIC_PATH.read_text() == local
    assert not settings_mod.load_settings().get('setup_complete')


def test_self_route_api_into_unreadable_file_is_refused(client, local, monkeypatch):
    import core.env as env_mod
    monkeypatch.setattr(env_mod, 'ACTIVE_CONFIG_DIR', '')
    r = post_json(client, '/api/settings/self-route', {'domain': 'tm.example.com'})
    assert r.status_code == 409, r.get_json()
    assert 'could not be parsed' in r.get_json()['message']
    assert DYNAMIC_PATH.read_text() == local


ROUTE_YAML = ('http:\n  routers:\n    extra:\n      rule: Host(`extra.example.com`)\n      service: extra-service\n'
              '  services:\n    extra-service:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.7:80\n')


def test_local_raw_route_save_into_unreadable_file_is_refused(client, local):
    r = post_json(client, '/api/routes/dynamic.yml::extra/raw', {'content': ROUTE_YAML})
    assert r.status_code == 409, (r.status_code, r.get_json())
    assert 'could not be parsed' in (r.get_json() or {}).get('error', '') + (r.get_json() or {}).get('message', '')
    assert DYNAMIC_PATH.read_text() == local


def test_local_shared_definition_write_into_unreadable_file_is_refused(client, local, tmp_path):
    import app as A
    first = tmp_path / 'a-first.yml'
    first.write_text(PLAIN)
    with pytest.raises(cfg_mod.ConfigUnreadable):
        A._write_shared_definitions([
            {'path': str(first), 'scope': 'http', 'kind': 'middlewares', 'name': 'm', 'value': {'headers': {}}},
            {'path': str(DYNAMIC_PATH), 'scope': 'http', 'kind': 'middlewares', 'name': 'm', 'value': {'headers': {}}},
        ], {})
    assert DYNAMIC_PATH.read_text() == local
    assert first.read_text() == PLAIN
