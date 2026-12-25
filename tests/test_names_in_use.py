import json

import pytest
from ruamel.yaml import YAML

import core.env as env
import core.settings as settings_mod
from conftest import DYNAMIC_PATH, post_form, post_json, read_config

OTHER = DYNAMIC_PATH.parent / 'other.yml'
HEADERS = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}
FIRST = """http:
  routers:
    web:
      rule: Host(`web.example.com`)
      service: web
      middlewares: [auth]
      tls: {}
  services:
    web:
      loadBalancer:
        servers:
          - url: http://10.0.0.1:80
  middlewares:
    auth:
      basicAuth:
        users: ['a:b']
    small:
      compress: {}
tls:
  options:
    default:
      minVersion: VersionTLS12
    strict:
      minVersion: VersionTLS13
"""
SECOND = """http:
  services:
    api:
      loadBalancer:
        servers:
          - url: http://10.0.0.2:80
  middlewares:
    limit:
      rateLimit:
        average: 5
tls:
  options:
    old:
      minVersion: VersionTLS12
"""


@pytest.fixture(autouse=True)
def _two_files(monkeypatch):
    DYNAMIC_PATH.write_text(FIRST)
    OTHER.write_text(SECOND)
    monkeypatch.setattr(env, 'CONFIG_PATHS', [str(DYNAMIC_PATH), str(OTHER)])
    yield
    OTHER.unlink()


def _same():
    return DYNAMIC_PATH.read_text() == FIRST and OTHER.read_text() == SECOND


def _middleware(client, name, **form):
    return post_form(client, '/save-middleware', middlewareName=name, middlewareContent='compress: {}', **form)


@pytest.mark.parametrize('name', ['auth', 'limit'])
@pytest.mark.parametrize('form', [{}, {'isMwEdit': 'true', 'originalMwId': 'small'}])
def test_a_middleware_does_not_take_a_name_in_use(client, name, form):
    r = _middleware(client, name, **form)
    assert r.status_code == 409 and 'already exists' in r.get_json()['message']
    assert _same()


def test_a_middleware_is_edited_and_renamed(client):
    assert _middleware(client, 'auth', isMwEdit='true', originalMwId='auth').status_code == 200
    assert _middleware(client, 'free', isMwEdit='true', originalMwId='small').status_code == 200
    names = set(read_config()['http']['middlewares'])
    assert names == {'auth', 'free'}


@pytest.mark.parametrize('name', ['web', 'api'])
@pytest.mark.parametrize('original', ['', 'web', 'api'])
def test_a_service_does_not_take_a_name_in_use(client, name, original):
    if name == original:
        return
    r = post_json(client, '/api/services', {'name': name, 'originalName': original, 'type': 'loadBalancer',
                                            'children': [{'address': '10.0.0.9:80'}]})
    assert r.status_code == 409 and 'already exists' in r.get_json()['error']
    assert _same()


def test_a_service_is_edited_and_renamed(client):
    body = {'type': 'loadBalancer', 'children': [{'address': '10.0.0.9:80'}], 'originalName': 'web'}
    assert post_json(client, '/api/services', {**body, 'name': 'web'}).status_code == 200
    assert post_json(client, '/api/services', {**body, 'name': 'free'}).status_code == 200
    assert read_config()['http']['routers']['web']['service'] == 'free'


def test_a_service_is_updated_without_the_original_name(client):
    body = {'name': 'web', 'children': [{'address': '10.0.0.9:80'}]}
    assert post_json(client, '/api/services', {**body, 'type': 'loadBalancer'}).status_code == 200
    assert read_config()['http']['services']['web']['loadBalancer']['servers'] == [{'url': 'http://10.0.0.9:80'}]
    before = DYNAMIC_PATH.read_text()
    r = post_json(client, '/api/services', {**body, 'type': 'weighted'})
    assert r.status_code == 409 and DYNAMIC_PATH.read_text() == before


@pytest.mark.parametrize('name', ['strict', 'old'])
@pytest.mark.parametrize('original', ['', 'default'])
def test_a_tls_profile_does_not_take_a_name_in_use(client, name, original):
    r = post_json(client, '/api/tls-options', {'name': name, 'originalName': original, 'force': True})
    assert r.status_code == 409 and 'already exists' in r.get_json()['message']
    assert _same()


def test_the_default_profile_is_changed_after_a_question(client):
    for send in (lambda **more: post_json(client, '/api/tls-options', {'name': 'free', 'originalName': 'default', **more}),
                 lambda **more: client.delete('/api/tls-options/default' + ('?force=true' if more else ''), headers=HEADERS)):
        DYNAMIC_PATH.write_text(FIRST)
        r = send()
        body = r.get_json()
        assert r.status_code == 409 and body['needsConfirm'] is True and body['covers'] == ['web']
        assert body['message'] == 'default is still used by web' and body['clientCertificates'] is False
        assert _same()
        assert send(force=True).status_code == 200
        assert 'default' not in read_config()['tls']['options']


def test_the_question_counts_client_certificates_and_disabled_routes(client):
    text = FIRST.replace('      tls: {}\n', '').replace('      minVersion: VersionTLS12\n', '      clientAuth:\n        clientAuthType: RequireAndVerifyClientCert\n')
    DYNAMIC_PATH.write_text(text)
    body = client.delete('/api/tls-options/default', headers=HEADERS).get_json()
    assert body['needsConfirm'] and body['covers'] == [] and body['clientCertificates'] is True
    DYNAMIC_PATH.write_text(FIRST.replace('      tls: {}\n', ''))
    settings_mod.update_settings(disabled_routes={'off': {'protocol': 'http', 'router': {'rule': 'Host(`x`)', 'tls': {}}}})
    assert client.delete('/api/tls-options/default', headers=HEADERS).get_json()['covers'] == ['off']
    settings_mod.update_settings(disabled_routes={})
    assert client.delete('/api/tls-options/default', headers=HEADERS).status_code == 200


def test_a_disabled_route_comes_back_only_under_a_free_name(client):
    saved = {'protocol': 'http', 'router': {'rule': 'Host(`old.example.com`)', 'service': 'web'}, 'service': {}, 'configFile': 'dynamic.yml'}
    settings_mod.update_settings(disabled_routes={'other.yml::web': saved, 'free': saved})
    r = post_json(client, '/api/routes/other.yml::web/toggle', {'enable': True})
    assert r.status_code == 409 and r.get_json()['message'] == 'A route named web already exists'
    assert _same()
    assert 'other.yml::web' in settings_mod.load_settings()['disabled_routes']
    assert post_json(client, '/api/routes/free/toggle', {'enable': True}).status_code == 200
    assert 'free' in read_config()['http']['routers']


STATIC = """entryPoints:
  web:
    address: ":80"
  websecure:
    address: ":443"
certificatesResolvers:
  one:
    acme: {email: a@example.com, storage: one.json, tlsChallenge: {}}
  two:
    acme: {email: b@example.com, storage: two.json, tlsChallenge: {}}
experimental:
  plugins:
    one: {moduleName: github.com/a/one, version: v1.0.0}
  localPlugins:
    two: {moduleName: github.com/a/two}
providers:
  redis: {endpoints: ["127.0.0.1:6379"]}
  etcd: {endpoints: ["127.0.0.1:2379"]}
"""


@pytest.mark.parametrize('section, old, new, data', [
    ('entrypoints', 'web', 'websecure', {'address': ':81'}),
    ('resolvers', 'one', 'two', {'email': 'a@example.com', 'storage': 'one.json'}),
    ('plugins', 'one', 'two', {'moduleName': 'github.com/a/one', 'version': 'v1.0.0'}),
    ('providers', 'redis', 'etcd', {'yaml_config': 'endpoints: ["127.0.0.1:1"]'}),
])
def test_a_static_entry_does_not_take_a_name_in_use(client, section, old, new, data):
    def send(name):
        return post_json(client, '/api/static/section', {'action': 'edit', 'section': section, 'name': name,
                                                         'old_name': old, 'data': data, 'current_raw': STATIC})
    r = send(new)
    assert r.status_code == 409 and 'already exists' in r.get_json()['error']
    r = send('free')
    assert r.status_code == 200, r.get_json()
    text = next(v for v in r.get_json().values() if isinstance(v, str) and 'entryPoints' in v)
    assert 'free' in json.dumps(YAML(typ='safe').load(text))


def test_a_plugin_snippet_does_not_take_a_middleware_name(client, app_module, monkeypatch):
    monkeypatch.setattr(app_module, 'ACTIVE_CONFIG_DIR', str(DYNAMIC_PATH.parent))
    static = open(app_module._get_static_config_path()).read()
    r = post_json(client, '/api/plugins/install', {
        'static_yaml': 'experimental:\n  plugins:\n    demo:\n      moduleName: github.com/a/b\n      version: v1.0.0\n',
        'middleware_yaml': 'http:\n  middlewares:\n    limit:\n      plugin:\n        demo: {}\n', 'middleware_file': 'dynamic.yml'})
    assert r.status_code == 409 and 'limit' in r.get_json()['error']
    assert _same() and open(app_module._get_static_config_path()).read() == static
