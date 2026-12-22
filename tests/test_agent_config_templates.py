import json

import pytest
import requests
from conftest import post_form, post_json

import core.agents_store as store
import core.settings as settings_mod
from core import agents_http
from core import config as cfg_mod

AGENT = {'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}

ROUTES = '''# edge routes
http:
  routers:
    app:
      rule: {{ env "APP_RULE" }}
      entryPoints:
        - https
      service: app-service
    quoted:
      rule: 'Host(`{{ env "QUOTED_HOST" }}`)'
      service: app-service
    {{ env "PREFIX" }}-api:
      rule: "Host(`api.example.com`)"
      service: app-service
    last:
      rule: {{ .LastRule }}
      service: last-service
  services:
    app-service:
      loadBalancer:
        servers:
          - url: {{ env "APP_URL" }}
    last-service:
      loadBalancer:
        servers:
          - url: {{ env "LAST_URL" }}
'''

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
'''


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
        self.static = 'entryPoints:\n  https:\n    address: ":443"\n'

    def request(self, agent, method, path, **kwargs):
        if path == '/api/configs' and method == 'GET':
            return _Resp(body={'files': [{'name': n, 'content': c} for n, c in self.files.items()]})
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


@pytest.fixture
def agent(monkeypatch):
    import app as A
    store.save_agents_file([AGENT])
    fake = _FakeAgent({'dynamic.yml': ROUTES, 'plain.yml': PLAIN})
    monkeypatch.setattr(agents_http, '_agent_request', fake.request)
    monkeypatch.setattr(A, '_agent_request', fake.request)
    monkeypatch.setattr(A, '_git_push_agent_if_enabled', lambda *a, **k: None)
    yield fake
    store.save_agents_file([])
    settings_mod.update_settings(disabled_routes={})


def _without(text, *blocks):
    for block in blocks:
        assert block in text, block
        text = text.replace(block, '', 1)
    return text


LAST_BLOCK = '''    last:
      rule: {{ .LastRule }}
      service: last-service
'''

LAST_SERVICE = '''    last-service:
      loadBalancer:
        servers:
          - url: {{ env "LAST_URL" }}
'''


def test_agent_config_with_unquoted_template_loads(agent):
    import app as A
    cfg = A._agent_load_configs(AGENT)['dynamic.yml']
    routers = cfg['http']['routers']
    assert {'app', 'quoted', 'last'} <= set(routers), sorted(routers)
    assert len(routers) == 4


def test_agent_write_of_unchanged_config_is_byte_identical(agent):
    import app as A
    for name in ('dynamic.yml', 'plain.yml'):
        cfg = A._agent_load_configs(AGENT)[name]
        A._agent_write_config(AGENT, name, cfg)
    assert agent.files['dynamic.yml'] == ROUTES
    assert agent.files['plain.yml'] == PLAIN


def test_agent_route_list_shows_templated_routes(client, agent):
    r = client.get('/api/agents/a1/routes')
    assert r.status_code == 200, r.get_json()
    body = r.get_json()
    rules = {a.get('name'): a.get('rule') for a in body.get('apps') or []}
    assert rules.get('app') == '{{ env "APP_RULE" }}', rules
    assert rules.get('quoted') == 'Host(`{{ env "QUOTED_HOST" }}`)', rules
    assert 'plain' in rules, rules
    file_errors = [e for e in body.get('configErrors') or [] if e.get('file') in ('dynamic.yml', 'plain.yml')]
    assert not file_errors, file_errors


def _toggle(client, rid, enable):
    r = post_json(client, f'/api/routes/{rid}/toggle', {'enable': enable, 'agent_id': 'a1'})
    assert r.status_code == 200, r.get_json()


def test_agent_toggle_off_and_on_keeps_file_and_templates(client, agent):
    _toggle(client, 'dynamic.yml::last', False)
    off = agent.files['dynamic.yml']
    assert off == _without(ROUTES, LAST_BLOCK, LAST_SERVICE), off
    stored = settings_mod.load_settings()['disabled_routes']['agent_a1::dynamic.yml::last']
    assert stored['router']['rule'] == '{{ .LastRule }}'
    assert stored['service']['loadBalancer']['servers'][0]['url'] == '{{ env "LAST_URL" }}'
    _toggle(client, 'dynamic.yml::last', True)
    assert agent.files['dynamic.yml'] == ROUTES


def test_agent_toggle_in_another_file_leaves_templated_file_alone(client, agent):
    _toggle(client, 'plain.yml::plain', False)
    _toggle(client, 'plain.yml::plain', True)
    assert agent.files['dynamic.yml'] == ROUTES
    assert agent.writes == ['plain.yml', 'plain.yml']


def test_agent_route_save_adds_only_the_new_route(client, agent):
    r = post_form(client, '/save', agent_id='a1', configFile='dynamic.yml', protocol='http',
                  serviceName='extra', httpRule='Host(`extra.example.com`)', entryPoints=['https'],
                  scheme='http', passHostHeader='true', certResolver=['__disabled__'],
                  targetIp=['10.0.0.7'], targetPort=['80'])
    assert r.status_code in (200, 302), r.get_data(as_text=True)[:400]
    after = agent.files['dynamic.yml']
    assert 'extra:' in after and 'extra-service:' in after, after
    for line in ROUTES.splitlines():
        assert line in after.splitlines(), (line, after)
    assert '__TM_' not in after


def test_agent_route_edit_keeps_unquoted_template(client, agent):
    r = post_form(client, '/save', agent_id='a1', configFile='dynamic.yml', protocol='http',
                  isEdit='true', originalId='dynamic.yml::app', serviceName='app',
                  httpRule='{{ env "APP_RULE" }}', entryPoints=['https'], scheme='http',
                  passHostHeader='true', certResolver=['__disabled__'],
                  targetIp=['10.0.0.7'], targetPort=['80'], serviceRef='app-service')
    assert r.status_code in (200, 302), r.get_data(as_text=True)[:400]
    after = agent.files['dynamic.yml']
    assert '      rule: {{ env "APP_RULE" }}\n' in after, after
    assert '{{ env "PREFIX" }}-api:' in after, after
    assert "'Host(`{{ env \"QUOTED_HOST\" }}`)'" in after, after
    assert '__TM_' not in after


def test_agent_route_delete_keeps_other_templates(client, agent):
    r = post_form(client, '/delete/dynamic.yml::last', agent_id='a1', configFile='dynamic.yml')
    assert r.status_code in (200, 302), r.get_data(as_text=True)[:400]
    assert agent.files['dynamic.yml'] == _without(ROUTES, LAST_BLOCK, LAST_SERVICE)


PLUGIN = {'static_yaml': 'experimental:\n  plugins:\n    demo:\n      moduleName: github.com/x/demo\n      version: v1.0.0\n',
          'middleware_yaml': 'http:\n  middlewares:\n    added:\n      plugin:\n        demo:\n          on: true\n'}

ADDED = '''  middlewares:
    added:
      plugin:
        demo:
          on: true
'''


def test_agent_plugin_middleware_write_keeps_templated_file(client, agent):
    r = post_json(client, '/api/plugins/install', dict(PLUGIN, server='a1', middleware_file='dynamic.yml'))
    body = r.get_json()
    assert r.status_code == 200 and not body.get('warning'), body
    assert agent.files['dynamic.yml'] == ROUTES + ADDED


def test_agent_plugin_middleware_write_refuses_unreadable_file(client, agent):
    broken = 'http:\n  middlewares: [\n'
    agent.files['dynamic.yml'] = broken
    r = post_json(client, '/api/plugins/install', dict(PLUGIN, server='a1', middleware_file='dynamic.yml'))
    assert r.get_json().get('warning'), r.get_json()
    assert agent.files['dynamic.yml'] == broken


def test_host_plugin_middleware_write_keeps_templated_file(client, monkeypatch, tmp_path):
    import app as A
    from conftest import STATIC_PATH
    original = STATIC_PATH.read_text()
    monkeypatch.setattr(A, 'ACTIVE_CONFIG_DIR', str(tmp_path))
    target = tmp_path / 'plugin-middlewares.yml'
    target.write_text(ROUTES)
    try:
        r = post_json(client, '/api/plugins/install', PLUGIN)
    finally:
        STATIC_PATH.write_text(original)
    body = r.get_json()
    assert r.status_code == 200 and not body.get('warning'), body
    assert target.read_text() == ROUTES + ADDED


def test_literal_placeholder_text_survives():
    raw = 'http:\n  routers:\n    r:\n      rule: Host(`__TM_TPL_41__.example.com`)\n'
    assert cfg_mod.dump_config_text(cfg_mod.load_config_text(raw)) == raw


def test_template_typed_into_a_value_is_written_unquoted():
    data = cfg_mod.load_config_text(PLAIN)
    data['http']['routers']['plain']['rule'] = '{{ env "NEW" }}'
    text = cfg_mod.dump_config_text(data)
    assert '      rule: {{ env "NEW" }}\n' in text, text
    assert data['http']['routers']['plain']['rule'] == '{{ env "NEW" }}'


def test_unparseable_agent_file_still_loads_empty(agent):
    import app as A
    agent.files['broken.yml'] = 'http:\n  routers: [\n'
    assert A._agent_load_configs(AGENT)['broken.yml'] == {}
    assert json.dumps(A._agent_load_configs(AGENT)['plain.yml'])


def test_restored_template_key_keeps_its_place():
    data = cfg_mod.load_config_text(ROUTES)
    routers = data['http']['routers']
    hidden = next(k for k in routers if k.startswith('__TM_TPL_'))
    pos = list(routers).index(hidden)
    value = routers.pop(hidden)
    routers.insert(pos, cfg_mod.show_go_templates(hidden), value)
    assert cfg_mod.dump_config_text(data) == ROUTES


def test_agent_edit_of_disabled_route_stores_real_templates(client, agent):
    _toggle(client, 'dynamic.yml::app', False)
    r = post_form(client, '/save', agent_id='a1', configFile='dynamic.yml', protocol='http',
                  isEdit='true', originalId='dynamic.yml::app', serviceName='app',
                  httpRule='{{ env "APP_RULE2" }}', entryPoints=['https'], scheme='http',
                  passHostHeader='true', certResolver=['__disabled__'],
                  targetIp=['10.0.0.7'], targetPort=['80'], serviceRef='app-service')
    assert r.status_code in (200, 302), r.get_data(as_text=True)[:400]
    stored = settings_mod.load_settings()['disabled_routes']['agent_a1::dynamic.yml::app']
    text = json.dumps(stored)
    assert '__TM_' not in text, text
    assert stored['router']['rule'] == '{{ env "APP_RULE2" }}', stored
    assert '{{ env "PREFIX" }}-api:' in agent.files['dynamic.yml']
    assert '__TM_' not in agent.files['dynamic.yml']
