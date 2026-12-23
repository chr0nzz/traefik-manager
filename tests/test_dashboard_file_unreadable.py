import errno
import os

import pytest

from conftest import post_json

GOOD = 'custom_groups:\n  - {name: one, routes: [a]}\nroute_overrides: {}\nservers:\n  a1:\n    custom_groups:\n' \
       '      - {name: two, routes: [b]}\n    route_overrides: {}\n'
UNREADABLE = {
    'broken': b'custom_groups: [{name: one}\nservers: {}\n',
    'question mark': b'{custom_groups: [{name: ? x}]}\n',
    'text': b'just text\n',
    'list': b'- name: one\n',
    'bad bytes': b'custom_groups:\n  - name: "\xff"\n',
}
NEW = {'custom_groups': [{'name': 'new', 'routes': ['c']}], 'route_overrides': {}}


@pytest.fixture
def dash(app_module, tmp_path, monkeypatch):
    path = tmp_path / 'dashboard.yml'
    monkeypatch.setattr(app_module, 'GROUPS_CONFIG_FILE', str(path))
    return path


def _kept(dash):
    return sorted(p for p in dash.parent.iterdir() if p.name.startswith('dashboard.yml.corrupt-'))


def _names(client, server=''):
    return [g['name'] for g in client.get(f'/api/dashboard/config?server={server}').get_json()['custom_groups']]


@pytest.mark.parametrize('server', ['', 'a1'])
@pytest.mark.parametrize('kind', UNREADABLE)
def test_an_unreadable_file_is_kept_beside_the_new_one(client, dash, kind, server):
    dash.write_bytes(UNREADABLE[kind])
    assert post_json(client, '/api/dashboard/config', dict(NEW, server=server)).status_code == 200
    kept = _kept(dash)
    assert [p.read_bytes() for p in kept] == [UNREADABLE[kind]]
    assert _names(client, server) == ['new']
    assert post_json(client, '/api/dashboard/config', dict(NEW, server=server)).status_code == 200
    assert _kept(dash) == kept


def test_reading_leaves_the_file_alone(client, dash):
    dash.write_bytes(UNREADABLE['broken'])
    assert _names(client) == []
    assert dash.read_bytes() == UNREADABLE['broken'] and not _kept(dash)


@pytest.mark.parametrize('content', [None, '', '{}\n', GOOD])
def test_a_readable_file_is_saved_like_before(client, dash, content):
    if content is not None:
        dash.write_text(content)
    assert post_json(client, '/api/dashboard/config', NEW).status_code == 200
    assert _names(client) == ['new'] and _names(client, 'a1') == (['two'] if content == GOOD else [])
    assert not _kept(dash)


@pytest.mark.skipif(os.geteuid() == 0, reason='root reads any file')
def test_a_file_without_read_permission_is_not_replaced(client, dash):
    dash.write_text(GOOD)
    dash.chmod(0o200)
    try:
        res = post_json(client, '/api/dashboard/config', NEW)
        assert _names(client) == []
    finally:
        dash.chmod(0o600)
    assert res.status_code == 409 and 'nothing was saved' in res.get_json()['error']
    assert dash.read_text() == GOOD and not _kept(dash)


def _no_replace(monkeypatch, app_module, dash, code):
    real = os.replace

    def replace(src, dst):
        if str(src) == str(dash):
            raise OSError(code, os.strerror(code))
        return real(src, dst)
    monkeypatch.setattr(app_module.os, 'replace', replace)


def test_a_file_that_cannot_be_moved_is_copied(client, dash, app_module, monkeypatch):
    dash.write_bytes(UNREADABLE['broken'])
    _no_replace(monkeypatch, app_module, dash, errno.EBUSY)
    assert post_json(client, '/api/dashboard/config', NEW).status_code == 200
    assert [p.read_bytes() for p in _kept(dash)] == [UNREADABLE['broken']]
    assert _names(client) == ['new']


def test_the_save_is_refused_when_the_file_cannot_be_kept(client, dash, app_module, monkeypatch):
    dash.write_bytes(UNREADABLE['broken'])
    _no_replace(monkeypatch, app_module, dash, errno.EACCES)
    res = post_json(client, '/api/dashboard/config', NEW)
    assert res.status_code == 409 and 'nothing was saved' in res.get_json()['error']
    assert dash.read_bytes() == UNREADABLE['broken'] and not _kept(dash)
