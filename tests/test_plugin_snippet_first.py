import pytest

import core.agents_http as agents_http
import core.config as cfg_mod
import core.env as env
from conftest import STATIC_PATH, post_json

STATIC = 'experimental:\n  plugins:\n    demo:\n      moduleName: github.com/a/b\n      version: v1.0.0\n'
SNIPPET = 'http:\n  middlewares:\n    p:\n      plugin:\n        demo:\n          k: %s\n'
HOST = 'providers:\n  docker: {}\n'


@pytest.fixture(params=['host', 'agent'])
def place(request, tmp_path, monkeypatch, app_module):
    folder = tmp_path / 'dyn'
    folder.mkdir()
    (folder / 'a.yml').write_text('http: {}\n')
    before = STATIC_PATH.read_text()
    STATIC_PATH.write_text(HOST)
    monkeypatch.setattr(app_module, '_get_static_config_path', lambda: str(STATIC_PATH))
    monkeypatch.setattr(app_module, 'ACTIVE_CONFIG_DIR', str(folder))
    monkeypatch.setattr(env, 'ACTIVE_CONFIG_DIR', str(folder))
    monkeypatch.setattr(env, 'CONFIG_PATHS', [str(folder / 'a.yml')])
    monkeypatch.setattr(env, 'refresh_config_paths', lambda force=False: None)
    monkeypatch.setattr(cfg_mod, 'is_safe_path', lambda p: True)
    writes, body = [], {}
    if request.param == 'agent':
        class Answer:
            status_code, ok = 200, True

            def json(self):
                return {'content': HOST}

        def ask(agent, method, path, **kw):
            if method != 'GET':
                writes.append(path)
            return Answer()
        monkeypatch.setattr(app_module, '_agent_by_id', lambda i: {'id': 'edge', 'name': 'edge'})
        monkeypatch.setattr(app_module, '_agent_load_configs', lambda a: {'a.yml': {}})
        monkeypatch.setattr(app_module, '_agent_request', ask)
        body = {'server': 'edge'}

    def changed():
        files = [p.read_text() for p in folder.iterdir()]
        return bool(writes) or STATIC_PATH.read_text() != HOST or files != ['http: {}\n']
    yield body, changed
    STATIC_PATH.write_text(before)


@pytest.mark.parametrize('value', ['"{{ env `X` }}"', '"\\x7b\\x7b env `X` \\x7d\\x7d"', '["\\u007b{ env `X` }}"]',
                                   '{"\\x7b\\x7b": 1}', '"__TM_\\x54PL_x"'])
def test_a_snippet_with_a_template_changes_nothing(client, place, value):
    body, changed = place
    r = post_json(client, '/api/plugins/install', {**body, 'static_yaml': STATIC, 'middleware_yaml': SNIPPET % value})
    assert r.status_code == 400 and 'template placeholders' in r.get_json()['error'], r.get_json()
    assert not changed()


def test_a_snippet_that_holds_itself_is_no_endless_loop(app_module):
    assert app_module._has_template('a: &a [*a, "x"]') is False
    assert app_module._has_template('a: &a [*a, "\\x7b\\x7b"]') is True


def test_a_plain_snippet_is_installed(client, place):
    body, changed = place
    r = post_json(client, '/api/plugins/install', {**body, 'static_yaml': STATIC, 'middleware_yaml': SNIPPET % '"{ x }"'})
    assert r.status_code == 200 and not r.get_json().get('warning'), r.get_json()
    assert changed()


@pytest.mark.parametrize('snippet, file', [
    ('http:\n  middlewares: [\n', {}), ('just text', {}), ('- a\n', {}), ('http:\n  middlewares: [a]\n', {}),
    (SNIPPET % '"x"', {'host': '/etc/passwd', 'agent': 'bad..yml'}),
])
def test_a_snippet_that_cannot_be_written_changes_nothing(client, place, snippet, file):
    body, changed = place
    r = post_json(client, '/api/plugins/install', {**body, 'static_yaml': STATIC, 'middleware_yaml': snippet, 'middleware_file': file.get('agent' if body else 'host', '')})
    assert r.status_code == 400 and r.get_json()['ok'] is False and r.get_json()['error'], r.get_json()
    assert not changed()


def test_a_middleware_file_that_cannot_be_read_changes_nothing(client, place, monkeypatch, app_module):
    body, changed = place
    if body:
        configs = agents_http.AgentConfigs()
        configs.update({'a.yml': {}})
        configs.unreadable['a.yml'] = cfg_mod.ConfigUnreadable('a.yml', 'x')
        monkeypatch.setattr(app_module, '_agent_load_configs', lambda a: configs)
    else:
        real = app_module.load_config

        def load(path=None):
            if str(path).endswith('a.yml'):
                raise cfg_mod.ConfigUnreadable('a.yml', 'x')
            return real(path)
        monkeypatch.setattr(app_module, 'load_config', load)
    r = post_json(client, '/api/plugins/install', {**body, 'static_yaml': STATIC, 'middleware_yaml': SNIPPET % '"x"', 'middleware_file': 'a.yml'})
    assert r.status_code == 409 and 'a.yml' in r.get_json()['error'], r.get_json()
    assert not changed()
