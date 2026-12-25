import os
import subprocess

import pytest

import core.config as config_mod
import core.env as env
import core.settings as settings_mod
from conftest import SETTINGS_PATH
from core import git as git_mod

HEADERS = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}
STORE = '{"le": {"Certificates": []}}'
STAMP = '.20260101_000000.bak'


@pytest.fixture
def folder(monkeypatch, tmp_path):
    inside = tmp_path / 'conf'
    inside.mkdir()
    monkeypatch.setattr(env, 'ACTIVE_CONFIG_DIR', '')
    monkeypatch.setattr(env, 'CONFIG_PATHS', [])
    monkeypatch.setattr(settings_mod, 'get_acme_json_paths', lambda: [str(inside / 'store.yml')])
    os.makedirs(env.BACKUP_DIR, exist_ok=True)
    yield inside
    for name in os.listdir(env.BACKUP_DIR):
        os.unlink(os.path.join(env.BACKUP_DIR, name)) if name.endswith('.bak') else None


def _use(monkeypatch, *paths):
    monkeypatch.setattr(env, 'CONFIG_PATHS', [str(p) for p in paths])
    monkeypatch.setattr(env, 'CONFIG_PATH', str(paths[0]))


def _backup(name, text):
    with open(os.path.join(env.BACKUP_DIR, name + STAMP), 'w') as fh:
        fh.write(text)


def _restore(client, name):
    return client.post(f'/api/restore/{name}{STAMP}', headers=HEADERS)


def _private_files(folder):
    (folder / 'store.yml').write_text(STORE)
    (folder / 'own.yml').symlink_to(SETTINGS_PATH)
    (folder / 'linked-store.yml').symlink_to(folder / 'store.yml')
    (folder / 'key.yml').symlink_to(env.SECRET_KEY_PATH)
    (folder / 'code.yml').symlink_to(config_mod.__file__)
    return [SETTINGS_PATH] + [folder / n for n in ('store.yml', 'own.yml', 'linked-store.yml', 'key.yml', 'code.yml')]


def test_own_files_and_certificate_stores_are_not_restored(client, folder, monkeypatch):
    paths = _private_files(folder)
    before = [p.read_text() for p in paths]
    for path in paths:
        _use(monkeypatch, path)
        _backup(path.name, 'http: {}\n')
        assert _restore(client, path.name).status_code == 400, path
    assert [p.read_text() for p in paths] == before


def _linked_from_elsewhere(folder):
    outside = folder.parent / 'elsewhere' / 'shared.yml'
    outside.parent.mkdir()
    outside.write_text('http: {}\n')
    (folder / 'linked.yml').symlink_to(outside)
    return folder / 'linked.yml', outside


def test_a_config_file_linked_from_elsewhere_is_restored_through_the_link(client, folder, monkeypatch):
    linked, outside = _linked_from_elsewhere(folder)
    _use(monkeypatch, linked)
    _backup('linked.yml', 'tcp: {}\n')
    assert _restore(client, 'linked.yml').status_code == 200
    assert linked.is_symlink() and outside.read_text() == 'tcp: {}\n'


def test_a_link_inside_the_folder_is_followed(client, folder, monkeypatch):
    (folder / 'real').mkdir()
    (folder / 'real' / 'a.yml').write_text('http: {}\n')
    (folder / 'a.yml').symlink_to('real/a.yml')
    _use(monkeypatch, folder / 'a.yml')
    _backup('a.yml', 'tcp: {}\n')
    assert _restore(client, 'a.yml').status_code == 200
    assert (folder / 'a.yml').is_symlink()
    assert (folder / 'real' / 'a.yml').read_text() == 'tcp: {}\n'


def test_a_deleted_file_comes_back_in_a_linked_folder(client, folder, monkeypatch):
    (folder.parent / 'linked').symlink_to(folder)
    _use(monkeypatch, folder.parent / 'linked' / 'a.yml')
    _backup('a.yml', 'tcp: {}\n')
    assert _restore(client, 'a.yml').status_code == 200
    assert (folder / 'a.yml').read_text() == 'tcp: {}\n'


def test_a_link_without_a_file_makes_no_file(client, folder, monkeypatch):
    (folder / 'gone.yml').symlink_to(folder.parent / 'new.yml')
    _use(monkeypatch, folder / 'gone.yml')
    _backup('gone.yml', 'tcp: {}\n')
    assert _restore(client, 'gone.yml').status_code == 400
    assert not (folder.parent / 'new.yml').exists()


@pytest.mark.parametrize('text', ['not json', '[]', 'null', '"text"'])
def test_a_store_backup_must_hold_a_store(client, folder, monkeypatch, app_module, text):
    store = folder / 'acme.json'
    store.write_text(STORE)
    monkeypatch.setattr(app_module, '_host_cert_manage_state', lambda: {'available': True, 'paths': [str(store)], 'reason': ''})
    monkeypatch.setattr(app_module, 'trigger_traefik_restart', lambda: pytest.fail('restarted'))
    _backup('acme.json', text)
    r = _restore(client, 'acme.json')
    assert r.status_code == 400 and 'nothing was changed' in r.get_json()['error']
    assert store.read_text() == STORE


def test_a_backup_that_is_a_link(client, folder, monkeypatch):
    target = folder / 'target.yml'
    target.write_text('kept: true\n')
    link = os.path.join(env.BACKUP_DIR, 'target.yml' + STAMP)
    os.symlink(target, link)
    _use(monkeypatch, folder / 'target.yml')
    assert _restore(client, 'target.yml').status_code == 404
    r = client.post(f'/api/backup/delete/target.yml{STAMP}', headers=HEADERS)
    assert r.status_code == 200
    assert not os.path.lexists(link)
    assert target.read_text() == 'kept: true\n'


def _commit(tmp_path, files, links=()):
    repo = tmp_path / 'repo'
    (repo / 'dynamic').mkdir(parents=True)
    for name, text in files.items():
        (repo / 'dynamic' / name).write_text(text)
    for name in links:
        (repo / 'dynamic' / name).symlink_to('other.yml')
    for args in (['init', '-q'], ['add', '-A'], ['commit', '-qm', 'x']):
        subprocess.run(['git', *args], cwd=repo, check=True, capture_output=True)
    sha = subprocess.run(['git', 'rev-parse', 'HEAD'], cwd=repo, check=True, capture_output=True, text=True).stdout.strip()
    return str(repo), sha


def _notes():
    from core import notifications
    return [n['msg'] for n in notifications.get_notifications()]


def test_a_commit_is_restored_to_config_files_and_the_rest_is_named(client, folder, monkeypatch, app_module, tmp_path):
    paths = _private_files(folder)
    good, linked = folder / 'good.yml', folder / 'link-in-commit.yml'
    elsewhere, outside = _linked_from_elsewhere(folder)
    good.write_text('http: {}\n')
    linked.write_text('http: {}\n')
    (folder / 'not-in-commit.yml').write_text('http: {}\n')
    before = [p.read_text() for p in paths]
    _use(monkeypatch, *paths, good, linked, elsewhere, folder / 'not-in-commit.yml')
    names = [p.name for p in paths] + [good.name, elsewhere.name]
    repo, sha = _commit(tmp_path, {n: 'tcp: {}\n' for n in names}, [linked.name])
    monkeypatch.setattr(app_module, '_git_repo_dir', lambda: repo)
    r = client.post(f'/api/backup/git/restore/{sha}', headers=HEADERS)
    assert r.status_code == 200, r.get_json()
    left = sorted([p.name for p in paths] + [linked.name])
    text = "Cannot write to '" + ', '.join(left) + "'"
    assert r.get_json() == {'ok': True, 'skipped': left, 'warning': text}
    assert text in _notes()
    assert good.read_text().strip() == 'tcp: {}'
    assert not elsewhere.is_symlink() and elsewhere.read_text().strip() == 'tcp: {}'
    assert outside.read_text() == 'http: {}\n'
    assert linked.read_text() == 'http: {}\n'
    assert [p.read_text() for p in paths] == before
    monkeypatch.setattr(app_module, '_get_static_config_path', lambda: '')
    _use(monkeypatch, *paths)
    r = client.post(f'/api/backup/git/restore/{sha}', headers=HEADERS)
    assert r.status_code == 400 and r.get_json()['skipped'] == sorted(p.name for p in paths)
    _use(monkeypatch, good)
    assert client.post(f'/api/backup/git/restore/{sha}', headers=HEADERS).get_json() == {'ok': True}


def test_the_files_an_agent_does_not_take_are_named(client, monkeypatch, app_module, tmp_path):
    class Reply:
        def __init__(self, status, body):
            self.status_code, self.ok, self._body = status, status < 400, body

        def json(self):
            return self._body

        def raise_for_status(self):
            assert self.ok

    sent = []

    def request(agent, method, path, **kwargs):
        sent.append(kwargs['json']['name'])
        return {'b.yml': Reply(409, {'code': 'single_config_file'}),
                'store.yml': Reply(400, {'code': 'invalid_file_name'})}.get(sent[-1]) or Reply(200, {'ok': True})

    repo, sha = _commit(tmp_path, {n: 'tcp: {}\n' for n in ('a.yml', 'b.yml', 'store.yml')}, ['c.yml'])
    monkeypatch.setattr(app_module, '_git_req_agent', lambda: ({'id': 'a1', 'name': 'a1'}, 'a1'))
    monkeypatch.setattr(app_module, '_git_agent_repo_dir', lambda _id: repo)
    monkeypatch.setattr(app_module._agen, '_agent_only_file', lambda agent: '')
    monkeypatch.setattr(app_module, '_agent_request', request)
    r = client.post(f'/api/backup/git/restore/{sha}', headers=HEADERS)
    assert r.status_code == 200 and sent == ['a.yml', 'b.yml', 'store.yml']
    assert r.get_json()['skipped'] == ['b.yml', 'c.yml', 'store.yml']
    assert "Cannot write to 'b.yml, c.yml, store.yml'" in _notes()


def test_only_plain_files_of_a_commit_are_listed():
    rows = '100644 blob aa\tdynamic/a.yml\n120000 blob bb\tdynamic/b.yml\n160000 commit cc\tdynamic/c\n100755 blob dd\tdynamic/d.yml\n'
    assert git_mod._git_plain_files(rows) == ['dynamic/a.yml', 'dynamic/d.yml']
