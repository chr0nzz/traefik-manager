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


def test_template_key_loads_as_written_and_keeps_its_place():
    data = cfg_mod.load_config_text(ROUTES)
    routers = data['http']['routers']
    assert list(routers) == ['app', 'quoted', '{{ env "PREFIX" }}-api', 'last']
    assert not any('__TM_' in k for k in routers)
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


def _forged(text):
    return '__TM_TPL_' + text.encode('utf-8').hex() + '__'


INJECTED = 'x`)\n    evil:\n      rule: Host(`evil.example.com`)\n      service: app-service\n    tail:\n      rule: Host(`y'


def test_agent_route_save_with_placeholder_text_adds_no_router(client, agent):
    rule = 'Host(`' + _forged(INJECTED) + '`)'
    r = post_form(client, '/save', agent_id='a1', configFile='dynamic.yml', protocol='http',
                  serviceName='extra', httpRule=rule, entryPoints=['https'],
                  scheme='http', passHostHeader='true', certResolver=['__disabled__'],
                  targetIp=['10.0.0.7'], targetPort=['80'])
    assert r.status_code in (200, 302), r.get_data(as_text=True)[:400]
    after = agent.files['dynamic.yml']
    assert 'evil' not in after, after
    routers = cfg_mod.load_config_text(after)['http']['routers']
    assert set(routers) == set(cfg_mod.load_config_text(ROUTES)['http']['routers']) | {'extra'}, after
    assert routers['extra']['rule'] == rule


def test_agent_plugin_snippet_with_placeholder_text_adds_nothing(client, agent):
    value = _forged('x\n    evil:\n      headers: {}\n  routers:\n    evil-rtr:\n      rule: Host(`e`)\n      service: s\n#')
    snippet = 'http:\n  middlewares:\n    added:\n      plugin:\n        demo:\n          on: "' + value + '"\n'
    r = post_json(client, '/api/plugins/install', dict(PLUGIN, server='a1', middleware_file='plain.yml',
                                                       middleware_yaml=snippet))
    assert r.status_code == 400, r.get_json()
    assert agent.files['plain.yml'] == PLAIN


@pytest.mark.parametrize('text', [
    'a: ' + _forged('x\nb: c'),
    'a: ' + _forged('{{ x }}'),
    'a: ' + _forged('__TM_TPL_'),
    'a: __TM_TPL_41{{ .x }}\n',
    'a: __TM_TPL_{{ .x }}__\n',
    'a: {{ .x }}TM_TPL_41__\n',
    'a: __TM_TPL___TM_TPL_41__ __TM_TPL_zz__\n',
])
def test_placeholder_like_text_round_trips(text):
    raw = text if text.endswith('\n') else text + '\n'
    data = cfg_mod.load_config_text(raw)
    assert list(data) == ['a']
    assert cfg_mod.dump_config_text(data) == raw
    data['b'] = data['a']
    out = cfg_mod.dump_config_text(data)
    assert list(cfg_mod.load_config_text(out)) == ['a', 'b'], out
    assert cfg_mod.load_config_text(out)['b'] == data['a']


def test_forged_placeholder_value_is_written_as_text():
    data = cfg_mod.load_config_text(PLAIN)
    data['http']['routers']['plain']['rule'] = _forged('x\n    evil:\n      rule: y')
    out = cfg_mod.dump_config_text(data)
    assert set(cfg_mod.load_config_text(out)['http']['routers']) == {'plain'}, out
    assert cfg_mod.load_config_text(out)['http']['routers']['plain']['rule'] == data['http']['routers']['plain']['rule']


LITERAL_ROUTES = ROUTES.replace('rule: {{ .LastRule }}', 'rule: Host(`' + _forged('{{ .Other }}') + '`)')
LITERAL_LAST = LAST_BLOCK.replace('rule: {{ .LastRule }}', 'rule: Host(`' + _forged('{{ .Other }}') + '`)')


def test_agent_toggle_keeps_literal_placeholder_text(client, agent):
    agent.files['dynamic.yml'] = LITERAL_ROUTES
    _toggle(client, 'dynamic.yml::last', False)
    assert agent.files['dynamic.yml'] == _without(LITERAL_ROUTES, LITERAL_LAST, LAST_SERVICE)
    stored = settings_mod.load_settings()['disabled_routes']['agent_a1::dynamic.yml::last']
    assert stored['router']['rule'] == 'Host(`' + _forged('{{ .Other }}') + '`)'
    _toggle(client, 'dynamic.yml::last', True)
    assert agent.files['dynamic.yml'] == LITERAL_ROUTES


def test_agent_edit_of_disabled_route_keeps_literal_placeholder_text(client, agent):
    agent.files['dynamic.yml'] = LITERAL_ROUTES
    _toggle(client, 'dynamic.yml::last', False)
    r = post_form(client, '/save', agent_id='a1', configFile='dynamic.yml', protocol='http',
                  isEdit='true', originalId='dynamic.yml::last', serviceName='last',
                  httpRule='Host(`' + _forged('{{ .Other }}') + '`)', entryPoints=['https'], scheme='http',
                  passHostHeader='true', certResolver=['__disabled__'],
                  targetIp=['10.0.0.7'], targetPort=['80'], serviceRef='last-service')
    assert r.status_code in (200, 302), r.get_data(as_text=True)[:400]
    stored = settings_mod.load_settings()['disabled_routes']['agent_a1::dynamic.yml::last']
    assert stored['router']['rule'] == 'Host(`' + _forged('{{ .Other }}') + '`)', stored
    _toggle(client, 'dynamic.yml::last', True)
    after = cfg_mod.load_config_text(agent.files['dynamic.yml'])
    assert after['http']['routers']['last']['rule'] == 'Host(`' + _forged('{{ .Other }}') + '`)'
    assert '{{ .Other }}' not in agent.files['dynamic.yml']


QUOTED = 'a: "{{ .x }}"\nb: \'{{ .y }}\'\nc: {{ .z }}\nd: "pre {{ .w }} post"\n"{{ .k }}": 1\n'


def test_quoted_template_values_keep_their_quotes():
    assert cfg_mod.dump_config_text(cfg_mod.load_config_text(QUOTED)) == QUOTED


def test_template_scan_matches_the_regex_on_random_input():
    import random
    import re
    template = re.compile(r'\{\{[^}]*\}\}')
    portable = re.compile(r'\{\{[^}]*\}\}|__TM_TPL_')
    rng = random.Random(369)
    pieces = ['{', '}', '{{', '}}', 'a', ' ', '\n', '_', '__TM_TPL_', 'TM_TPL', '"', '41__']
    for _ in range(4000):
        text = ''.join(rng.choice(pieces) for _ in range(rng.randint(0, 40)))
        assert cfg_mod._template_spans(text) == [m.span() for m in template.finditer(text)], text
        assert cfg_mod._template_spans(text, literals=True) == [m.span() for m in portable.finditer(text)], text
        sanitized, mapping = cfg_mod.sanitize_go_templates(text)
        assert list(mapping.values()) == template.findall(text), text
        assert cfg_mod.show_go_templates(cfg_mod.hide_go_templates(text, 'n0'), 'n0') == text, text


@pytest.mark.parametrize('text', [
    '{' * 160000,
    '{{' * 400000 + '}',
    '{{ a }' * 150000,
    '__TM_TPL_' + 'a' * 800000,
    '__TM_TPL_a' * 80000,
], ids=['braces', 'open-pairs', 'unclosed', 'long-hex', 'prefixes'])
def test_template_scan_is_fast_on_long_input(text):
    import time
    started = time.monotonic()
    cfg_mod.sanitize_go_templates(text)
    cfg_mod.show_go_templates(cfg_mod.hide_go_templates(text, 'n0'), 'n0')
    cfg_mod.show_go_templates_in({'a': [text]}, 'n0')
    cfg_mod.hide_go_templates_in({'a': [text]}, 'n0')
    assert time.monotonic() - started < 1.0


def _token(text, nonce='n0'):
    return '__TM_TPL_' + nonce + '_' + text.encode('utf-8').hex() + '__'


def test_only_template_or_escape_placeholders_decode():
    for text in ['x\nb: c', 'x', '{{ a }} b', '{{ a } }}', '{{ a }}\n{{ b }}', '__TM_TPL_41__', '\n']:
        for forged in (_forged(text), _token(text)):
            assert cfg_mod.show_go_templates('a: ' + forged, 'n0') == 'a: ' + forged, text
    for text in ['{{ a }}', '{{\n a }}', '__TM_TPL_', '{{}}']:
        assert cfg_mod.show_go_templates('a: ' + _token(text), 'n0') == 'a: ' + text, text
        assert cfg_mod.show_go_templates('a: ' + _token(text, 'n1'), 'n0') == 'a: ' + _token(text, 'n1'), text
        assert cfg_mod.show_go_templates('a: ' + _forged(text), 'n0') == 'a: ' + _forged(text), text


@pytest.mark.parametrize('escaped', [
    '\\x5f_TM_TPL_7b7b202e78207d7d__',
    '_\\x5fTM_TPL_7b7b202e78207d7d__',
    '\\u005f_TM_TPL_7b7b202e78207d7d__',
    '__TM\\x5fTPL_7b7b202e78207d7d\\x5f_',
])
def test_placeholder_made_by_a_yaml_escape_stays_text(escaped):
    raw = 'a: "' + escaped + '"\n'
    data = cfg_mod.load_config_text(raw)
    assert data['a'] == '__TM_TPL_7b7b202e78207d7d__', data
    out = cfg_mod.dump_config_text(data)
    assert '{{' not in out, out
    assert cfg_mod.load_config_text(out)['a'] == '__TM_TPL_7b7b202e78207d7d__'


LOCAL_TEMPLATED = '''http:
  routers:
    app:
      rule: {{ env "APP_RULE" }}
      service: app-service
  services:
    app-service:
      loadBalancer:
        servers:
          - url: {{ env "APP_URL" }}
'''


def test_local_save_writes_template_placeholder_text_literally(tmp_path):
    target = tmp_path / 'dynamic.yml'
    target.write_text(LOCAL_TEMPLATED)
    data = cfg_mod.load_config(str(target))
    cfg_mod.save_config(data, str(target))
    assert target.read_text() == LOCAL_TEMPLATED
    data = cfg_mod.load_config(str(target))
    data['http']['routers']['extra'] = {'rule': 'Host(`__TM_TEMPLATE_0__`)', 'service': '__TM_TEMPLATE_1__'}
    data['http']['routers']['__TM_TEMPLATE_0__'] = {'service': 'x'}
    cfg_mod.save_config(data, str(target))
    text = target.read_text()
    assert text.count('{{ env "APP_RULE" }}') == 1 and text.count('{{ env "APP_URL" }}') == 1, text
    again = cfg_mod.load_config(str(target))
    routers = cfg_mod.restore_go_templates(again, cfg_mod.sanitize_go_templates(text)[1])['http']['routers']
    assert routers['extra'] == {'rule': 'Host(`__TM_TEMPLATE_0__`)', 'service': '__TM_TEMPLATE_1__'}
    assert '__TM_TEMPLATE_0__' in routers


def test_local_route_save_with_template_placeholder_text(client, monkeypatch, tmp_path):
    from conftest import DYNAMIC_PATH
    original = DYNAMIC_PATH.read_text()
    DYNAMIC_PATH.write_text(LOCAL_TEMPLATED)
    try:
        r = post_form(client, '/save', configFile='', protocol='http', serviceName='extra',
                      httpRule='Host(`__TM_TEMPLATE_0__.example.com`)', entryPoints=['https'],
                      scheme='http', passHostHeader='true', certResolver=['__disabled__'],
                      targetIp=['10.0.0.7'], targetPort=['80'])
        assert r.status_code in (200, 302), r.get_data(as_text=True)[:400]
        text = DYNAMIC_PATH.read_text()
    finally:
        DYNAMIC_PATH.write_text(original)
    assert 'Host(`__TM_TEMPLATE_0__.example.com`)' in text, text
    assert text.count('{{ env "APP_RULE" }}') == 1, text
    for line in LOCAL_TEMPLATED.splitlines():
        assert line in text.splitlines(), (line, text)


@pytest.mark.parametrize('marker', ['__TM_TEMPLATE_0__', '__TM_TPL_7b7b20787d7d__'])
def test_host_plugin_snippet_with_placeholder_text_is_refused(client, monkeypatch, tmp_path, marker):
    import app as A
    from conftest import STATIC_PATH
    original = STATIC_PATH.read_text()
    monkeypatch.setattr(A, 'ACTIVE_CONFIG_DIR', str(tmp_path))
    target = tmp_path / 'plugin-middlewares.yml'
    target.write_text(ROUTES)
    snippet = 'http:\n  middlewares:\n    added:\n      plugin:\n        demo:\n          ' + marker + ': on\n'
    try:
        r = post_json(client, '/api/plugins/install', dict(PLUGIN, middleware_yaml=snippet))
    finally:
        STATIC_PATH.write_text(original)
    assert r.status_code == 400, r.get_json()
    assert target.read_text() == ROUTES


def test_raw_route_save_scans_long_input_quickly(client):
    import time
    content = 'http:\n  routers:\n    r:\n      rule: "' + '{' * 160000 + '"\n'
    started = time.monotonic()
    r = post_json(client, '/api/routes/r/raw', {'content': content})
    assert time.monotonic() - started < 2.0
    assert r.status_code < 500, r.get_json()


def test_raw_route_save_keeps_typed_templates(client):
    from conftest import DYNAMIC_PATH
    original = DYNAMIC_PATH.read_text()
    DYNAMIC_PATH.write_text(PLAIN)
    try:
        content = PLAIN.replace('rule: Host(`plain.example.com`)', 'rule: {{ env "R" }}{{ x } }}')
        r = post_json(client, '/api/routes/plain/raw', {'content': content})
        assert r.status_code == 200, r.get_json()
        text = DYNAMIC_PATH.read_text()
    finally:
        DYNAMIC_PATH.write_text(original)
    assert 'rule: {{ env "R" }}{{ x } }}' in text, text


NAMED = '''http:
  routers:
    plain:
      rule: Host(`plain.example.com`)
      service: plain-service
    {{ env "P" }}-api:
      rule: Host(`api.example.com`)
      service: api-service
  services:
    plain-service:
      loadBalancer:
        servers:
          - url: http://10.0.0.9:80
    api-service:
      loadBalancer:
        servers:
          - url: http://10.0.0.5:80
'''


@pytest.fixture
def named_local(client, monkeypatch):
    from conftest import DYNAMIC_PATH
    original = DYNAMIC_PATH.read_text()
    DYNAMIC_PATH.write_text(NAMED)
    yield DYNAMIC_PATH
    DYNAMIC_PATH.write_text(original)
    settings_mod.update_settings(disabled_routes={})


def _route_ids(client):
    r = client.get('/api/routes')
    assert r.status_code == 200
    body = r.get_json()
    apps = body.get('apps') if isinstance(body, dict) else body
    return {a.get('name'): a.get('id') for a in apps or []}


def test_templated_router_name_is_shown_as_written(client, named_local):
    ids = _route_ids(client)
    assert '{{ env "P" }}-api' in ids, ids
    assert not any('__TM_' in str(i) for i in ids.values()), ids


def test_templated_router_toggle_survives_a_new_process(client, named_local, monkeypatch):
    rid = _route_ids(client)['{{ env "P" }}-api']
    r = post_json(client, f'/api/routes/{rid}/toggle', {'enable': False})
    assert r.status_code == 200, r.get_json()
    assert '{{ env "P" }}-api' not in named_local.read_text()
    assert not any('__TM_' in k for k in settings_mod.load_settings()['disabled_routes'])
    monkeypatch.setattr(cfg_mod, '_TEMPLATE_NONCE', 'f' * 16)
    r = post_json(client, f'/api/routes/{rid}/toggle', {'enable': True})
    assert r.status_code == 200, r.get_json()
    assert named_local.read_text() == NAMED


def test_templated_router_raw_works_from_another_process(client, named_local, monkeypatch):
    rid = _route_ids(client)['{{ env "P" }}-api']
    monkeypatch.setattr(cfg_mod, '_TEMPLATE_NONCE', 'e' * 16)
    r = client.get(f'/api/routes/{rid}/raw')
    assert r.status_code == 200, r.get_json()


def test_templated_router_raw_round_trip_keeps_the_file(client, named_local):
    rid = _route_ids(client)['{{ env "P" }}-api']
    raw = client.get(f'/api/routes/{rid}/raw').get_json()['raw']
    assert '    {{ env "P" }}-api:\n' in raw, raw
    r = post_json(client, f'/api/routes/{rid}/raw', {'content': raw})
    assert r.status_code == 200, r.get_json()
    assert named_local.read_text() == NAMED


USER_MARKER = '''http:
  routers:
    plain:
      rule: Host(`plain.example.com`)
      service: plain-service
    other:
      rule: Host(`__TM_USER_0__.example.com`)
      service: plain-service
  services:
    plain-service:
      loadBalancer:
        servers:
          - url: http://10.0.0.9:80
'''


def test_raw_route_save_leaves_marker_text_in_other_routers(client):
    from conftest import DYNAMIC_PATH
    original = DYNAMIC_PATH.read_text()
    DYNAMIC_PATH.write_text(USER_MARKER)
    try:
        content = ('http:\n  routers:\n    plain:\n      rule: {{ env "R" }}\n      service: plain-service\n'
                   '  services:\n    plain-service:\n      loadBalancer:\n        servers:\n'
                   '          - url: http://10.0.0.9:80\n')
        r = post_json(client, '/api/routes/plain/raw', {'content': content})
        assert r.status_code == 200, r.get_json()
        text = DYNAMIC_PATH.read_text()
    finally:
        DYNAMIC_PATH.write_text(original)
    assert 'rule: Host(`__TM_USER_0__.example.com`)' in text, text
    assert 'rule: {{ env "R" }}' in text, text


@pytest.mark.parametrize('marker', ['__TM_USER_0__', '__TM_TEMPLATE_0__', '__TM_TPL_41__'])
def test_raw_route_save_refuses_marker_text(client, marker):
    from conftest import DYNAMIC_PATH
    original = DYNAMIC_PATH.read_text()
    DYNAMIC_PATH.write_text(PLAIN)
    try:
        content = PLAIN.replace('plain.example.com', marker + '.example.com')
        r = post_json(client, '/api/routes/plain/raw', {'content': content})
        text = DYNAMIC_PATH.read_text()
    finally:
        DYNAMIC_PATH.write_text(original)
    assert r.status_code == 400, r.get_json()
    assert text == PLAIN


@pytest.mark.parametrize('escaped', ['"\\x7b\\x7b env \\"X\\" \\x7d\\x7d"', '"\\x5f_TM_TEMPLATE_0__"',
                                     '"\\x5f_TM_USER_0__"', '"__TM\\x5fTPL_41__"'])
@pytest.mark.parametrize('where', ['value', 'key'])
def test_plugin_snippet_with_escaped_marker_is_refused(client, agent, escaped, where):
    body = (f'on: {escaped}' if where == 'value' else f'{escaped}: on')
    snippet = 'http:\n  middlewares:\n    added:\n      plugin:\n        demo:\n          ' + body + '\n'
    r = post_json(client, '/api/plugins/install', dict(PLUGIN, server='a1', middleware_file='plain.yml',
                                                       middleware_yaml=snippet))
    assert r.status_code == 400, r.get_json()
    assert agent.files['plain.yml'] == PLAIN
