import os

import pytest

import core.env as env
from conftest import DYNAMIC_PATH, STATIC_PATH, post_form, post_json

CONFIG = """http:
  routers:
    web:
      rule: Host(`web.example.com`)
      service: web
  services:
    web:
      loadBalancer:
        servers:
          - url: http://10.0.0.1:80
  middlewares:
    auth:
      basicAuth:
        users: ['a:b']
tls:
  options:
    strict:
      minVersion: VersionTLS13
"""
PLUGIN = 'experimental:\n  plugins:\n    demo:\n      moduleName: github.com/a/b\n      version: v1.0.0\n'
HEADERS = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}

EDITS = {
    'middleware save':   lambda c, a: post_form(c, '/save-middleware', middlewareName='auth', middlewareContent='compress: {}', isMwEdit='true', originalMwId='auth', agent_id=a),
    'middleware delete': lambda c, a: post_form(c, '/delete-middleware/auth', agent_id=a, force='1'),
    'route save':        lambda c, a: post_form(c, '/save', serviceName='new', protocol='http', targetIp='10.0.0.2', targetPort='80', httpRule='Host(`n.example.com`)', agent_id=a),
    'route delete':      lambda c, a: post_form(c, '/delete/web', agent_id=a),
    'route toggle':      lambda c, a: post_json(c, '/api/routes/web/toggle', {'enable': False, 'agent_id': a}),
    'route toggle by server': lambda c, a: post_json(c, '/api/routes/web/toggle', {'enable': False, 'server': a}),
    'tls save':          lambda c, a: post_json(c, '/api/tls-options', {'name': 'strict', 'server': a}),
    'tls save by agent': lambda c, a: post_json(c, '/api/tls-options', {'name': 'strict', 'agent_id': a}),
    'tls delete':        lambda c, a: c.delete(f'/api/tls-options/strict?server={a}', headers=HEADERS),
    'service save':      lambda c, a: post_json(c, '/api/services', {'name': 'web', 'originalName': 'web', 'type': 'loadBalancer', 'children': [{'url': 'http://10.0.0.9'}], 'agent_id': a}),
    'plugin install':    lambda c, a: post_json(c, '/api/plugins/install', {'static_yaml': PLUGIN, 'agent_id': a}),
}


@pytest.fixture(autouse=True)
def _host():
    static = STATIC_PATH.read_text()
    DYNAMIC_PATH.write_text(CONFIG)
    yield
    STATIC_PATH.write_text(static)


@pytest.mark.parametrize('edit', list(EDITS))
def test_an_edit_for_an_unknown_agent_changes_nothing(client, edit):
    static = STATIC_PATH.read_text()
    r = EDITS[edit](client, 'nobody')
    assert r.status_code == 404, r.get_data(as_text=True)[:200]
    assert r.get_json()['error'] == r.get_json()['message'] == 'Agent not found'
    assert DYNAMIC_PATH.read_text() == CONFIG
    assert STATIC_PATH.read_text() == static


@pytest.mark.parametrize('edit', list(EDITS))
def test_an_edit_waits_for_a_readable_agent_list(client, edit):
    static = STATIC_PATH.read_text()
    with open(env.AGENTS_PATH, 'w') as fh:
        fh.write('agents: [unclosed\n')
    try:
        r = EDITS[edit](client, 'a1')
    finally:
        os.unlink(env.AGENTS_PATH)
    assert r.status_code == 409 and 'agents.yml' in r.get_json()['message']
    assert DYNAMIC_PATH.read_text() == CONFIG
    assert STATIC_PATH.read_text() == static


@pytest.mark.parametrize('edit', ['route toggle by server', 'tls save by agent', 'plugin install'])
def test_an_edit_goes_to_the_agent_it_names(client, app_module, monkeypatch, edit):
    sent = []

    class Reply:
        status_code, ok = 200, True

        def json(self):
            return {'files': [{'name': 'dynamic.yml', 'content': CONFIG}], 'content': 'api: {}\n', 'ok': True}

        def raise_for_status(self):
            return None

    def request(agent, method, path, **kwargs):
        sent.append((method, path))
        return Reply()

    monkeypatch.setattr(app_module, '_agent_by_id', lambda i: {'id': i, 'name': i, 'url': 'http://agent.invalid', 'api_key': 'k'})
    monkeypatch.setattr(app_module, '_agent_request', request)
    monkeypatch.setattr(app_module._agen, '_agent_request', request)
    static = STATIC_PATH.read_text()
    r = EDITS[edit](client, 'a1')
    assert r.status_code == 200, r.get_data(as_text=True)[:300]
    assert any(method == 'POST' for method, _path in sent)
    assert DYNAMIC_PATH.read_text() == CONFIG
    assert STATIC_PATH.read_text() == static
