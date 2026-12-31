import json
import os
import shutil
import subprocess
from pathlib import Path

import pytest
import requests
from conftest import post_form, post_json
from ruamel.yaml import YAML

import core.agents_store as store
import core.settings as settings_mod
from core import agent_errors, agents_http

AGENT = {'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}

ROUTES = '''http:
  routers:
    keep:
      rule: Host(`keep.example.com`)
      service: keep-service
  services:
    keep-service:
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


class _Resp:

    def __init__(self, status=200, body=None):
        self.status_code = status
        self._body = body if body is not None else {}
        self.content = json.dumps(self._body).encode()
        self.headers = {'content-type': 'application/json'}

    @property
    def ok(self):
        return self.status_code < 400

    def json(self):
        return self._body

    def raise_for_status(self):
        if self.status_code >= 400:
            raise requests.HTTPError(str(self.status_code), response=self)


class _Agent:

    def __init__(self):
        self.files = {'routes.yml': ROUTES}
        self.single = True
        self.refuses = False
        self.missing = False
        self.sent = []
        self.static = 'entryPoints:\n  https:\n    address: ":443"\n'

    def request(self, agent, method, path, **kwargs):
        body = kwargs.get('json') or {}
        if path == '/api/configs' and method == 'GET':
            if self.missing:
                return _Resp(404, {'code': 'config_path_not_found'})
            out = {'files': [{'name': n, 'content': c} for n, c in self.files.items()]}
            if self.single is not None:
                out['single'] = self.single
            return _Resp(body=out)
        if path == '/api/configs' and method == 'POST':
            self.sent.append(body['name'])
            if self.single is False:
                self.files[body['name']] = body['content']
                return _Resp(body={'ok': True})
            if self.refuses and body['name'] != 'routes.yml':
                return _Resp(404 if self.missing else 409,
                             {'code': 'config_path_not_found' if self.missing else 'single_config_file'})
            self.files = {'routes.yml': body['content']}
            self.missing = False
            return _Resp(body={'ok': True})
        if path == '/api/static' and method == 'GET':
            return _Resp(body={'content': self.static})
        if path == '/api/static' and method == 'POST':
            self.static = body.get('content', '')
            return _Resp(body={'ok': True})
        if path in ('/api/traefik/routers', '/api/traefik/services', '/api/traefik/middlewares'):
            return _Resp(body=[])
        return _Resp(404, {'error': 'not found'})


@pytest.fixture
def agent(monkeypatch):
    import app as A
    store.save_agents_file([AGENT])
    fake = _Agent()
    monkeypatch.setattr(agents_http, '_agent_request', fake.request)
    monkeypatch.setattr(A, '_agent_request', fake.request)
    monkeypatch.setattr(A, '_git_push_agent_if_enabled', lambda *a, **k: None)
    yield fake
    store.save_agents_file([])
    settings_mod.update_settings(disabled_routes={}, managed_middlewares={})


def _save_route(client, **extra):
    form = dict(agent_id='a1', protocol='http', serviceName='extra',
                httpRule='Host(`extra.example.com`)', entryPoints=['https'], scheme='http',
                passHostHeader='true', certResolver=['__disabled__'],
                targetIp=['10.0.0.7'], targetPort=['80'])
    form.update(extra)
    return post_form(client, '/save', **form)


def _save_middleware(client, **extra):
    return post_form(client, '/save-middleware', agent_id='a1', middlewareName='extra', mwProtocol='http',
                     middlewareContent='headers:\n  customRequestHeaders:\n    X-A: b\n', **extra)


def _install(client, **extra):
    return post_json(client, '/api/plugins/install', {
        'server': 'a1',
        'static_yaml': 'experimental:\n  plugins:\n    demo:\n      moduleName: github.com/x/demo\n      version: v1.0.0\n',
        'middleware_yaml': 'http:\n  middlewares:\n    from-plugin:\n      plugin:\n        demo:\n          on: true\n', **extra})


def _kept(fake, *more):
    assert set(fake.files) == {'routes.yml'}
    text = fake.files['routes.yml']
    for part in ('keep:', 'keep-service:', 'auth:', 'strict:') + more:
        assert part in text, (part, text)
    assert set(fake.sent) == {'routes.yml'}, fake.sent


@pytest.mark.parametrize('sent', [{}, {'configFile': 'new.yml'}, {'configFile': 'routes.yml'}])
def test_route_save_keeps_the_other_routes(client, agent, sent):
    r = _save_route(client, **sent)
    assert r.status_code in (200, 302), r.get_data(as_text=True)[:300]
    _kept(agent, 'extra.example.com')


def test_route_edit_under_another_file_name_is_not_a_move(client, agent):
    r = _save_route(client, serviceName='keep', isEdit='true', originalId='old.yml::keep',
                    httpRule='Host(`moved.example.com`)', configFile='new.yml')
    assert r.status_code in (200, 302), r.get_data(as_text=True)[:300]
    _kept(agent, 'moved.example.com')
    assert 'keep.example.com' not in agent.files['routes.yml']


@pytest.mark.parametrize('sent', [{}, {'configFile': 'new.yml'}])
def test_middleware_save_keeps_the_routes(client, agent, sent):
    r = _save_middleware(client, **sent)
    assert r.status_code in (200, 302), r.get_data(as_text=True)[:300]
    _kept(agent, 'extra:')


@pytest.mark.parametrize('sent', [{}, {'configFile': 'new.yml'}])
def test_tls_profile_save_keeps_the_routes(client, agent, sent):
    r = post_json(client, '/api/tls-options', {'name': 'extra', 'minVersion': 'VersionTLS13', 'server': 'a1', **sent})
    assert r.status_code == 200, r.get_json()
    _kept(agent, 'extra:')


@pytest.mark.parametrize('sent', [{}, {'configFile': 'new.yml'}])
def test_service_save_keeps_the_routes(client, agent, sent):
    r = post_json(client, '/api/services', {
        'name': 'extra', 'type': 'loadBalancer', 'agent_id': 'a1',
        'children': [{'kind': 'manual', 'address': '10.0.0.1:80', 'scheme': 'http', 'weight': 1, 'percent': 0}], **sent})
    assert r.status_code == 200, r.get_json()
    _kept(agent, 'extra:')


@pytest.mark.parametrize('sent', [{}, {'middleware_file': 'new.yml'}])
def test_plugin_install_keeps_the_routes(client, agent, sent):
    body = _install(client, **sent).get_json()
    assert not body.get('warning'), body
    assert body['middleware_file'] == 'routes.yml'
    _kept(agent, 'from-plugin:')


def test_toggle_back_keeps_the_routes_after_the_file_was_renamed(client, agent):
    r = post_json(client, '/api/routes/routes.yml::keep/toggle', {'enable': False, 'agent_id': 'a1'})
    assert r.status_code == 200, r.get_json()
    stored = dict(settings_mod.load_settings()['disabled_routes'])
    stored['agent_a1::routes.yml::keep']['configFile'] = 'old.yml'
    settings_mod.update_settings(disabled_routes=stored)
    r = post_json(client, '/api/routes/routes.yml::keep/toggle', {'enable': True, 'agent_id': 'a1'})
    assert r.status_code == 200, r.get_json()
    _kept(agent, 'keep.example.com')


def test_deletes_use_the_real_file(client, agent):
    r = post_form(client, '/delete/old.yml::keep', agent_id='a1', configFile='old.yml')
    assert r.status_code in (200, 302)
    assert 'keep.example.com' not in agent.files['routes.yml']
    r = post_form(client, '/delete-middleware/auth', agent_id='a1', configFile='old.yml')
    assert r.status_code in (200, 302)
    assert 'auth:' not in agent.files['routes.yml']
    r = client.delete('/api/tls-options/strict?server=a1&configFile=old.yml', headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 200, r.get_data(as_text=True)[:300]
    assert 'strict:' not in agent.files['routes.yml']
    assert set(agent.sent) == {'routes.yml'}


def test_deleting_a_disabled_route_keeps_a_live_route_with_the_same_name(client, agent):
    key = 'agent_a1::old.yml::keep'
    settings_mod.update_settings(disabled_routes={key: {
        'protocol': 'tcp', 'router': {'rule': 'HostSNI(`*`)', 'service': 'keep'}, 'service': {}, 'configFile': 'old.yml'}})
    r = post_form(client, '/delete/old.yml::keep', agent_id='a1', configFile='old.yml')
    assert r.status_code == 200, r.get_json()
    assert key not in settings_mod.load_settings()['disabled_routes']
    assert agent.files == {'routes.yml': ROUTES} and agent.sent == []


def test_a_clone_under_an_old_file_name_keeps_the_tls_settings(agent):
    import app as A
    agent.files = {'routes.yml': 'tcp:\n  routers:\n    src:\n      rule: HostSNI(`a.example.com`)\n      service: s\n'
                                 '      tls:\n        passthrough: true\n        options: strict\n'}
    with A.app.test_request_context('/'):
        config = agents_http._agent_load_configs(AGENT)['routes.yml']
        tls = A._clone_source_tls('old.yml::src', 'tcp', AGENT, config, 'routes.yml')
    assert tls == {'passthrough': True, 'options': 'strict'}


def test_a_write_under_another_name_is_never_sent(agent):
    with pytest.raises(agents_http.AgentSingleFile) as refused:
        agents_http._agent_write_config(AGENT, 'new.yml', {'http': {'routers': {'x': {'rule': 'Host(`x`)'}}}})
    assert 'routes.yml' in str(refused.value.message)
    assert agent.sent == [] and agent.files == {'routes.yml': ROUTES}


def test_a_folder_agent_still_gets_new_files(client, agent):
    agent.single = False
    assert _save_route(client, configFile='new.yml').status_code in (200, 302)
    assert _save_middleware(client).status_code in (200, 302)
    assert _install(client).get_json()['middleware_file'] == 'plugin-middlewares.yml'
    assert agent.files['routes.yml'] == ROUTES
    assert set(agent.files) == {'routes.yml', 'new.yml', 'dynamic.yml', 'plugin-middlewares.yml'}


def test_an_older_agent_with_one_file_gets_saves_without_a_name_in_that_file(client, agent):
    agent.single = None
    assert _save_route(client).status_code in (200, 302)
    assert _save_middleware(client, configFile='').status_code in (200, 302)
    assert not _install(client).get_json().get('warning')
    _kept(agent, 'extra.example.com')


def _names(text):
    data = YAML(typ='safe').load(text) or {}
    return {name for block in data.values() for part in block.values() for name in part}


def _tls(name, original):
    return lambda c, f: post_json(c, '/api/tls-options', {'name': name, 'originalName': original, 'minVersion': 'VersionTLS13', 'configFile': f, 'server': 'a1'})


def _middleware(name, **more):
    return lambda c, f: post_form(c, '/save-middleware', agent_id='a1', mwProtocol='http', middlewareName=name, configFile=f,
                                  middlewareContent='stripPrefix:\n  prefixes: [/x]', **more)


def _service(name, original=''):
    child = {'kind': 'manual', 'scheme': 'http', 'weight': 1, 'percent': 0}
    return lambda c, f: post_json(c, '/api/services', {'name': name, 'type': 'weighted', 'agent_id': 'a1', 'configFile': f, 'originalName': original,
                                                       'children': [{**child, 'address': '10.0.0.1:80'}, {**child, 'address': '10.0.0.2:80'}]})


def _plugin(c, f):
    return post_json(c, '/api/plugins/install', {'server': 'a1', 'middleware_file': f,
        'static_yaml': 'experimental: {plugins: {p: {moduleName: github.com/a/b, version: v1.0.0}}}',
        'middleware_yaml': 'http: {middlewares: {fresh: {plugin: {p: {a: b}}}}}'})


EDIT  = {'isMwEdit': 'true', 'originalMwId': 'auth', 'originalMwProtocol': 'http'}
SAVES = {
    'middleware create': (_middleware('fresh'), {'fresh'}, set()),
    'middleware edit':   (_middleware('auth', **EDIT), set(), set()),
    'middleware rename': (_middleware('fresh', **EDIT), {'fresh'}, {'auth'}),
    'middleware delete': (lambda c, f: post_form(c, '/delete-middleware/auth', agent_id='a1', configFile=f), set(), {'auth'}),
    'tls create':        (_tls('fresh', ''), {'fresh'}, set()),
    'tls edit':          (_tls('strict', 'strict'), set(), set()),
    'tls rename':        (_tls('fresh', 'strict'), {'fresh'}, {'strict'}),
    'tls delete':        (lambda c, f: c.delete('/api/tls-options/strict', query_string={'server': 'a1', 'configFile': f}, headers={'X-CSRF-Token': 'testtoken'}), set(), {'strict'}),
    'plugin install':    (_plugin, {'fresh'}, set()),
}


@pytest.fixture
def older(agent):
    agent.single, agent.files = None, {'routes.yml': ROUTES}
    return agent


@pytest.mark.parametrize('name, saved', [('new.yml', False), ('dynamic.yml', True), ('', True), ('routes.yml', True)])
@pytest.mark.parametrize('kind', SAVES)
def test_no_save_replaces_the_only_file_of_an_older_agent(client, older, kind, name, saved):
    save, added, removed = SAVES[kind]
    was, static = dict(older.files), older.static
    reply = save(client, name)
    assert set(older.files) == {'routes.yml'}
    if saved:
        assert reply.status_code == 200, reply.get_json()
        assert _names(older.files['routes.yml']) >= ({'keep', 'keep-service', 'auth', 'strict'} | added) - removed
        assert not removed & _names(older.files['routes.yml'])
    else:
        assert reply.status_code == 409, reply.get_json()
        body = reply.get_json()
        assert 'routes.yml' in (body.get('message') or body.get('error'))
        assert older.files == was and older.static == static and older.sent == []


@pytest.mark.parametrize('name', ['new.yml', 'dynamic.yml', '', 'routes.yml'])
def test_a_service_save_stays_in_the_only_file_of_an_older_agent(client, older, name):
    assert _service('pool')(client, name).status_code == 200
    assert _service('fresh', 'pool')(client, name).status_code == 200
    assert _names(older.files['routes.yml']) >= {'keep', 'keep-service', 'auth', 'strict', 'fresh'}
    reply = client.delete('/api/services/fresh', query_string={'server': 'a1', 'agent_id': 'a1'}, headers={'X-CSRF-Token': 'testtoken'})
    assert reply.status_code == 200, reply.get_json()
    assert 'fresh' not in _names(older.files['routes.yml']) and set(older.files) == {'routes.yml'}


@pytest.mark.parametrize('single', [None, True])
@pytest.mark.parametrize('name', ['new.yml', 'dynamic.yml', '', None])
@pytest.mark.parametrize('path', ['configs', 'configs/', '%2563onfigs'])
def test_a_proxied_config_write_names_the_only_file(client, older, single, name, path):
    older.single, was = single, dict(older.files)
    reply = post_json(client, f'/api/agents/proxy/a1/{path}', {'content': 'http: {}', **({} if name is None else {'name': name})})
    assert reply.status_code == 409, reply.get_json()
    assert reply.get_json()['code'] == 'single_config_file' and reply.get_json()['params'] == {'file': 'routes.yml'}
    assert older.files == was and older.sent == []


def test_a_proxied_config_write_reads_the_name_like_the_agent(client, older):
    was = dict(older.files)
    for body, status in (('{"name": "routes.yml", "NAME": "new.yml", "content": "http: {}"}', 409), ('nothing', 400)):
        reply = client.post('/api/agents/proxy/a1/configs', data=body, content_type='text/plain', headers={'X-CSRF-Token': 'testtoken'})
        assert reply.status_code == status, reply.get_json()
        assert older.files == was and older.sent == []


def test_a_proxied_config_write_still_reaches_the_right_file(client, older):
    assert post_json(client, '/api/agents/proxy/a1/configs', {'name': 'routes.yml', 'content': 'http: {}'}).status_code == 200
    older.single = False
    assert post_json(client, '/api/agents/proxy/a1/configs', {'name': 'new.yml', 'content': 'http: {}'}).status_code == 200
    assert older.files == {'routes.yml': 'http: {}', 'new.yml': 'http: {}'}


@pytest.fixture
def commit(tmp_path, monkeypatch):
    import app as A
    repo = tmp_path / 'clone'
    monkeypatch.setattr(A, '_git_agent_repo_dir', lambda _id: str(repo))

    def make(files):
        for name, text in files.items():
            path = repo / 'dynamic' / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text)
        env = {**os.environ, 'GIT_CONFIG_GLOBAL': os.devnull, 'GIT_CONFIG_NOSYSTEM': '1'}
        for args in (['init', '-q'], ['add', '-A'],
                     ['-c', 'user.name=t', '-c', 'user.email=t@example.com', 'commit', '-q', '-m', 'x']):
            subprocess.run(['git', *args], cwd=repo, env=env, check=True)
        return subprocess.run(['git', 'rev-parse', 'HEAD'], cwd=repo, env=env, check=True,
                              capture_output=True, text=True).stdout.strip()
    return make


OLDER = 'http: {routers: {older: {rule: Host(`older.example.com`), service: s}}}\n'


@pytest.mark.parametrize('refuses', [True, False])
def test_git_restore_writes_only_the_agents_file(client, agent, commit, refuses):
    agent.refuses = refuses
    sha = commit({'a.yml': 'a: 1\n', 'routes.yml': OLDER, 'z.yml': 'z: 1\n'})
    r = post_json(client, f'/api/backup/git/restore/{sha}?agent_id=a1', {})
    assert r.status_code == 200, r.get_json()
    assert agent.files == {'routes.yml': OLDER.strip()} and agent.sent == ['routes.yml']


def test_git_restore_stops_when_the_agent_cannot_list_its_file(client, agent, commit, monkeypatch):
    sha = commit({'a.yml': 'a: 1\n', 'routes.yml': OLDER})
    monkeypatch.setattr(agents_http, '_agent_request', lambda *a, **k: _Resp(500, {'code': 'config_file_unreadable'}))
    r = post_json(client, f'/api/backup/git/restore/{sha}?agent_id=a1', {})
    assert r.status_code == 500, r.get_json()
    assert agent.sent == []


def test_git_restore_without_the_agents_file_changes_nothing(client, agent, commit):
    sha = commit({'a.yml': 'a: 1\n'})
    r = post_json(client, f'/api/backup/git/restore/{sha}?agent_id=a1', {})
    assert r.status_code == 404, r.get_json()
    assert agent.files == {'routes.yml': ROUTES} and agent.sent == []


def test_git_restore_brings_a_deleted_file_back(client, agent, commit):
    agent.missing = agent.refuses = True
    agent.files = {}
    sha = commit({'a.yml': 'a: 1\n', 'routes.yml': OLDER, 'z.yml': 'z: 1\n'})
    r = post_json(client, f'/api/backup/git/restore/{sha}?agent_id=a1', {})
    assert r.status_code == 200, r.get_json()
    assert agent.files == {'routes.yml': OLDER.strip()}


@pytest.mark.parametrize('missing', [False, True])
def test_git_restore_keeps_the_only_file_of_an_older_agent(client, older, commit, missing):
    older.missing = missing
    older.files = {} if missing else older.files
    sha = commit({'a.yml': 'a: 1\n', 'routes.yml': OLDER, 'z.yml': 'z: 1\n'})
    r = post_json(client, f'/api/backup/git/restore/{sha}?agent_id=a1', {})
    assert r.status_code == 200, r.get_json()
    assert older.files == {'routes.yml': OLDER.strip()}
    assert r.get_json()['skipped'] == ['a.yml', 'z.yml']


def test_git_restore_still_fills_a_folder(client, agent, commit):
    agent.single = False
    sha = commit({'a.yml': 'a: 1\n', 'routes.yml': OLDER.strip()})
    r = post_json(client, f'/api/backup/git/restore/{sha}?agent_id=a1', {})
    assert r.status_code == 200, r.get_json()
    assert agent.files == {'a.yml': 'a: 1', 'routes.yml': OLDER.strip()}


def test_the_forms_offer_a_new_file_only_to_folder_agents():
    node = shutil.which('node')
    if not node:
        pytest.skip('node not available')
    script = Path(__file__).resolve().parent.parent / 'scripts' / 'test_agent_single_file.mjs'
    done = subprocess.run([node, str(script)], capture_output=True, text=True, timeout=60)
    assert done.returncode == 0, done.stdout + done.stderr


def test_the_refusal_has_a_translatable_message(client, monkeypatch):
    import app as A
    monkeypatch.setattr(agent_errors.i18n, 'current_tag', lambda: 'de')
    with A.app.test_request_context('/'):
        text = agent_errors.text('single_config_file', {'file': 'routes.yml'}, 'fallback')
    assert 'routes.yml' in text and text != 'fallback'
