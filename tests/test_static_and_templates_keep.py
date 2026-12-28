import pytest

import core.config as cfg_mod
from conftest import STATIC_PATH, post_json

HEADERS = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}
BROKEN = "templates:\n  - id: a\n    name: mine\n    yaml: 'compress: {}'\n  bad: [\n"


@pytest.fixture
def templates(tmp_path, monkeypatch, app_module):
    path = tmp_path / 'templates.yml'
    monkeypatch.setattr(app_module, 'TEMPLATES_PATH', str(path))
    handlers = app_module.app.error_handler_spec[None][None]
    monkeypatch.setitem(handlers, cfg_mod.ConfigUnreadable, app_module._handle_config_unreadable)
    return path


@pytest.fixture
def static(monkeypatch, app_module):
    before = STATIC_PATH.read_text()
    monkeypatch.setattr(app_module, '_get_static_config_path', lambda: str(STATIC_PATH))
    yield STATIC_PATH
    STATIC_PATH.write_text(before)


@pytest.mark.parametrize('where', [{'query': '?server=edge'}, {'query': '?agent_id=edge'}, {'body': {'server': 'edge'}}, {'body': {'agent_id': 'edge'}}])
def test_a_static_save_for_an_agent_never_changes_the_host(client, static, monkeypatch, app_module, where):
    monkeypatch.setattr(app_module, '_agent_by_id', lambda i: {'id': i, 'name': i, 'url': 'http://edge.invalid'})
    before = static.read_text()
    r = post_json(client, '/api/static/config' + where.get('query', ''), {'content': 'log:\n  level: DEBUG\n', **where.get('body', {})})
    assert r.status_code == 400 and '/api/agents/proxy/edge/api/static' in r.get_json()['error']
    assert static.read_text() == before


def test_a_static_save_for_the_host_still_works(client, static):
    assert post_json(client, '/api/static/config?server=', {'content': 'log:\n  level: DEBUG\n'}).status_code == 200
    assert 'DEBUG' in static.read_text()


@pytest.mark.parametrize('content', [BROKEN, 'just text\n', '- a\n', 'templates: text\n', '\x00'])
def test_an_unreadable_templates_file_is_not_replaced(client, templates, content):
    templates.write_text(content)
    for r in (post_json(client, '/api/mw/templates', {'name': 'new', 'yaml': 'compress: {}'}),
              client.put('/api/mw/templates/a', json={'name': 'new'}, headers=HEADERS),
              client.delete('/api/mw/templates/a', headers=HEADERS)):
        assert r.status_code == 409, r.get_data(as_text=True)
        assert 'templates.yml' in r.get_json()['error']
    assert templates.read_text() == content
    assert client.get('/api/mw/templates').get_json() == {'templates': []}


@pytest.mark.parametrize('content', [None, '', 'templates:\n', "templates:\n- id: a\n  name: mine\n  yaml: 'compress: {}'\n"])
def test_a_readable_templates_file_takes_new_ones(client, templates, content):
    if content is not None:
        templates.write_text(content)
    assert post_json(client, '/api/mw/templates', {'name': 'new', 'yaml': 'compress: {}'}).status_code == 200
    names = [t['name'] for t in client.get('/api/mw/templates').get_json()['templates']]
    assert names == (['mine', 'new'] if content and 'mine' in content else ['new'])


def _provider(client, yaml_config, action='edit'):
    return post_json(client, '/api/static/section', {
        'action': action, 'section': 'providers', 'name': 'consul', 'old_name': 'consul',
        'current_raw': 'providers:\n  consul:\n    endpoints: [a]\n', 'data': {'yaml_config': yaml_config}})


@pytest.mark.parametrize('text, why', [('endpoints: [a', 'Invalid YAML'), ('just text', 'YAML mapping'), ('- a', 'YAML mapping')])
def test_a_provider_that_cannot_be_read_is_refused(client, text, why):
    r = _provider(client, text)
    assert r.status_code == 400 and why in r.get_json()['error']


@pytest.mark.parametrize('text, kept', [('endpoints: [b]', {'endpoints': ['b']}), ('', {}), ('# nothing', {})])
def test_a_provider_that_can_be_read_is_taken(client, text, kept):
    r = _provider(client, text)
    assert r.status_code == 200 and r.get_json()['parsed']['providers']['consul'] == kept
