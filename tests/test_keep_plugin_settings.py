import pytest
from test_endpoints import _static_section

SETTINGS = {'envs': ['API_KEY'], 'mounts': ['/data'], 'useUnsafe': True}
RAW = '''experimental:
  plugins:
    one:
      moduleName: github.com/a/b
      version: v1.0.0
      hash: abc
      settings:
        envs:
          - API_KEY
        mounts:
          - /data
        useUnsafe: true
  localPlugins:
    two:
      moduleName: github.com/c/d
      settings:
        envs:
          - API_KEY
        mounts:
          - /data
        useUnsafe: true
'''


def _edit(client, name, **data):
    old = data.pop('old_name', name)
    res = client.post('/api/static/section', json={
        'action': 'edit', 'section': 'plugins', 'name': name, 'old_name': old, 'data': data, 'current_raw': RAW,
    }, headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert res.status_code == 200, res.get_data(as_text=True)
    return res.get_json()['parsed']['experimental']


def test_a_version_change_keeps_the_settings_and_drops_the_hash(client):
    exp = _edit(client, 'one', moduleName='github.com/a/b', version='v2.0.0')
    assert exp['plugins']['one'] == {'moduleName': 'github.com/a/b', 'version': 'v2.0.0', 'settings': SETTINGS}


def test_an_unchanged_plugin_keeps_its_hash(client):
    exp = _edit(client, 'one', moduleName='github.com/a/b', version='v1.0.0')
    assert exp['plugins']['one'] == {
        'moduleName': 'github.com/a/b', 'version': 'v1.0.0', 'hash': 'abc', 'settings': SETTINGS}


def test_a_rename_keeps_the_settings(client):
    exp = _edit(client, 'renamed', old_name='one', moduleName='github.com/a/b', version='v1.0.0')
    assert 'one' not in exp['plugins']
    assert exp['plugins']['renamed']['settings'] == SETTINGS


@pytest.mark.parametrize('name', ['two', 'three'])
def test_a_local_plugin_keeps_its_settings(client, name):
    exp = _edit(client, name, old_name='two', moduleName='github.com/c/d', version='', local=True)
    assert exp['localPlugins'] == {name: {'moduleName': 'github.com/c/d', 'settings': SETTINGS}}


def test_moving_a_plugin_to_local_keeps_the_settings(client):
    exp = _edit(client, 'one', moduleName='github.com/a/b', version='', local=True)
    assert 'plugins' not in exp
    assert exp['localPlugins']['one'] == {'moduleName': 'github.com/a/b', 'settings': SETTINGS}


def test_adding_a_plugin_takes_nothing_from_one_with_the_same_name(client):
    res = _static_section(client, RAW, 'plugins', 'add', 'one', {'moduleName': 'github.com/x/y', 'version': 'v1'})
    assert res.get_json()['parsed']['experimental']['plugins']['one'] == {
        'moduleName': 'github.com/x/y', 'version': 'v1'}


@pytest.fixture
def install(client, monkeypatch, tmp_path):
    import app as A
    path = tmp_path / 'traefik.yml'
    path.write_text(RAW)
    monkeypatch.setattr(A, '_get_static_config_path', lambda: str(path))
    monkeypatch.setattr(A, 'create_backup', lambda p: None)

    def _install(snippet):
        res = client.post('/api/plugins/install', json={'static_yaml': snippet},
                          headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
        assert res.status_code == 200, res.get_data(as_text=True)
        return A.yaml.load(path.read_text())['experimental']['plugins']
    return _install


def test_installing_an_update_keeps_the_settings(install):
    plugins = install('plugins:\n  one:\n    moduleName: github.com/a/b\n    version: v2.0.0\n')
    assert dict(plugins['one']) == {'moduleName': 'github.com/a/b', 'version': 'v2.0.0', 'settings': SETTINGS}


def test_installing_takes_the_settings_and_hash_from_the_snippet(install):
    plugins = install('plugins:\n  new:\n    moduleName: github.com/e/f\n    version: v1\n    hash: xyz\n'
                      '    settings:\n      useUnsafe: true\n')
    assert dict(plugins['new']) == {
        'moduleName': 'github.com/e/f', 'version': 'v1', 'hash': 'xyz', 'settings': {'useUnsafe': True}}
