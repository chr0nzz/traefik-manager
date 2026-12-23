import os

import pytest

from core import agents_http, env, git
from core import settings as settings_mod
from test_core_git import _run, bare_remote  # noqa: F401

CONFIG = 'http:\n  routers:\n    current: {}\n'
STATIC = 'entryPoints:\n  web:\n    address: ":80"\n'


@pytest.fixture
def setup(tmp_path, monkeypatch, bare_remote):  # noqa: F811
    cfg = tmp_path / 'cfg'
    cfg.mkdir()
    (cfg / 'dynamic.yml').write_text(CONFIG)
    (cfg / 'traefik.yml').write_text(STATIC)
    outside = tmp_path / 'outside'
    outside.mkdir()
    (outside / 'keep.yml').write_text('keep')
    settings = dict(settings_mod.load_settings(), git_backup_repo='file://' + bare_remote,
                    git_backup_branch='main', git_backup_token='')
    monkeypatch.setattr(git, '_GIT_ALLOWED_SCHEMES', git._GIT_ALLOWED_SCHEMES + ('file://',))
    monkeypatch.setattr(git, '_git_pin', lambda url, cwd=None: [])
    monkeypatch.setattr(settings_mod, 'load_settings', lambda: dict(settings))
    monkeypatch.setattr(settings_mod, '_get_static_config_path', lambda: str(cfg / 'traefik.yml'))
    monkeypatch.setattr(env, 'BACKUP_DIR', str(tmp_path / 'backups'))
    monkeypatch.setattr(env, 'ACTIVE_CONFIG_DIR', '')
    monkeypatch.setattr(env, 'CONFIG_PATHS', [str(cfg / 'dynamic.yml')])
    monkeypatch.setattr(agents_http, '_agent_request', _agent)
    return tmp_path


class _Answer:
    status_code = 200

    def __init__(self, body):
        self.body = body

    def json(self):
        return self.body

    def raise_for_status(self):
        pass


def _agent(agent, method, path, **kw):
    if path == '/api/static':
        return _Answer({'content': STATIC})
    return _Answer({'files': [{'name': 'dynamic.yml', 'content': CONFIG}]})


def _commit_links(tmp_path, remote, branch, links):
    work = tmp_path / ('work-' + branch)
    _run('git', 'clone', '-q', remote, str(work))
    _run('git', 'checkout', '-q', '-B', branch, cwd=work)
    for name, target in links.items():
        path = work / name
        path.parent.mkdir(parents=True, exist_ok=True)
        os.symlink(target, path)
    _run('git', 'add', '-A', cwd=work)
    _run('git', 'commit', '-q', '-m', 'links', cwd=work)
    out = _run('git', 'push', '-q', 'origin', branch, cwd=work)
    assert out.returncode == 0, out.stderr


def _push(kind):
    if kind == 'host':
        return git._git_push_configs('test'), git._git_repo_dir(), 'main'
    agent = {'id': 'a1', 'name': 'edge', 'git_host_branch': 'edge'}
    return git._git_push_agent_configs(agent, 'test'), git._git_agent_repo_dir('a1'), 'edge'


def _links(tmp_path):
    keep = str(tmp_path / 'outside' / 'keep.yml')
    out = str(tmp_path / 'outside')
    return {
        'config-file': {'dynamic/dynamic.yml': keep},
        'static-file': {'static/traefik.yml': keep},
        'dynamic-folder': {'dynamic': out},
        'static-folder': {'static': out},
        'inside-the-clone': {'dynamic/dynamic.yml': '../.git/config', 'static/traefik.yml': '../.git/HEAD'},
        'missing-target': {'dynamic/dynamic.yml': out + '/new.yml', 'static': out + '/newdir'},
    }


@pytest.mark.parametrize('kind', ['host', 'agent'])
@pytest.mark.parametrize('case', ['config-file', 'static-file', 'dynamic-folder', 'static-folder',
                                  'inside-the-clone', 'missing-target'])
def test_the_backup_is_written_as_regular_files_of_the_clone(setup, bare_remote, kind, case):  # noqa: F811
    branch = 'main' if kind == 'host' else 'edge'
    _commit_links(setup, bare_remote, branch, _links(setup)[case])
    (ok, err), repo, _ = _push(kind)
    assert ok, str(err)
    assert (setup / 'outside' / 'keep.yml').read_text() == 'keep'
    assert os.listdir(setup / 'outside') == ['keep.yml']
    for name, text in (('dynamic/dynamic.yml', CONFIG), ('static/traefik.yml', STATIC)):
        entry = _run('git', '--git-dir', bare_remote, 'ls-tree', branch, name).stdout
        assert entry.startswith('100644 '), entry
        assert _run('git', '--git-dir', bare_remote, 'show', f'{branch}:{name}').stdout == text


def test_a_sub_folder_of_the_clone_is_a_real_folder(setup, bare_remote, monkeypatch):  # noqa: F811
    root = setup / 'cfg'
    paths = []
    for name in ('one', 'two'):
        f = root / name / 'routes.yml'
        f.parent.mkdir()
        f.write_text(f'http:\n  routers:\n    {name}: {{}}\n')
        paths.append(str(f))
    monkeypatch.setattr(env, 'CONFIG_PATHS', paths)
    _commit_links(setup, bare_remote, 'main', {'dynamic/one': str(setup / 'outside')})
    (ok, err), repo, _ = _push('host')
    assert ok, str(err)
    assert os.listdir(setup / 'outside') == ['keep.yml']
    for name in ('one', 'two'):
        shown = _run('git', '--git-dir', bare_remote, 'show', f'main:dynamic/{name}/routes.yml').stdout
        assert name in shown


def test_config_files_that_are_links_are_backed_up_with_their_content(setup, bare_remote):  # noqa: F811
    cfg = setup / 'cfg'
    for name in ('dynamic.yml', 'traefik.yml'):
        real = setup / ('real-' + name)
        os.rename(cfg / name, real)
        os.symlink(real, cfg / name)
    (ok, err), repo, _ = _push('host')
    assert ok, str(err)
    for name, text in (('dynamic/dynamic.yml', CONFIG), ('static/traefik.yml', STATIC)):
        assert _run('git', '--git-dir', bare_remote, 'show', f'main:{name}').stdout == text
    assert os.path.islink(cfg / 'dynamic.yml') and os.path.islink(cfg / 'traefik.yml')


def test_a_config_name_outside_the_dynamic_folder_is_skipped(setup, bare_remote, monkeypatch):  # noqa: F811
    path = str(setup / 'cfg' / 'dynamic.yml')
    monkeypatch.setattr(git.backups, 'config_keys', lambda: {path: '../../up.yml'})
    (ok, err), repo, _ = _push('host')
    assert ok, str(err)
    assert not os.path.exists(os.path.join(repo, '..', 'up.yml'))


@pytest.mark.parametrize('kind', ['host', 'agent'])
@pytest.mark.parametrize('name', ['dynamic', 'static', 'dynamic/dynamic.yml/kept'])
def test_a_name_that_is_taken_by_something_else_is_reported(setup, bare_remote, kind, name):  # noqa: F811
    branch = 'main' if kind == 'host' else 'edge'
    work = setup / 'work'
    _run('git', 'clone', '-q', bare_remote, str(work))
    _run('git', 'checkout', '-q', '-B', branch, cwd=work)
    (work / name).parent.mkdir(parents=True, exist_ok=True)
    (work / name).write_text('kept')
    _run('git', 'add', '-A', cwd=work)
    _run('git', 'commit', '-q', '-m', 'files', cwd=work)
    assert _run('git', 'push', '-q', 'origin', branch, cwd=work).returncode == 0
    (ok, err), repo, _ = _push(kind)
    assert not ok
    assert str(err).startswith('Commit failed: ')
    assert _run('git', '--git-dir', bare_remote, 'show', f'{branch}:{name}').stdout == 'kept'


def test_the_mode_of_a_config_file_is_kept(setup, bare_remote):  # noqa: F811
    (setup / 'cfg' / 'dynamic.yml').chmod(0o755)
    (ok, err), repo, _ = _push('host')
    assert ok, str(err)
    assert _run('git', '--git-dir', bare_remote, 'ls-tree', 'main', 'dynamic/dynamic.yml').stdout.startswith('100755 ')


@pytest.mark.parametrize('name', ['.git', '.gitattributes', '.gitmodules', 'notes.txt', 'run.sh', 'folder/.git'])
def test_an_agent_backup_holds_config_files_only(setup, bare_remote, monkeypatch, name):  # noqa: F811
    files = [{'name': name, 'content': 'x'}, {'name': 'dynamic.yml', 'content': CONFIG}, {'name': 'b.TOML', 'content': ''}]
    monkeypatch.setattr(agents_http, '_agent_request', lambda agent, method, path, **kw:
                        _Answer({'content': STATIC} if path == '/api/static' else {'files': files}))
    (ok, err), repo, branch = _push('agent')
    assert ok, str(err)
    listed = _run('git', '--git-dir', bare_remote, 'ls-tree', '-r', '--name-only', branch).stdout.split()
    assert listed == ['dynamic/b.TOML', 'dynamic/dynamic.yml', 'static/traefik.yml']
    assert not os.path.lexists(os.path.join(repo, 'dynamic', os.path.basename(name)))


def test_the_agent_static_file_is_a_config_file(setup, bare_remote):  # noqa: F811
    agent = {'id': 'a1', 'name': 'edge', 'git_host_branch': 'edge', 'static_config_path': '/etc/traefik/.git'}
    ok, err = git._git_push_agent_configs(agent, 'test')
    assert ok, str(err)
    listed = _run('git', '--git-dir', bare_remote, 'ls-tree', '-r', '--name-only', 'edge').stdout.split()
    assert listed == ['dynamic/dynamic.yml']
    assert os.listdir(os.path.join(git._git_agent_repo_dir('a1'), 'static')) == []


@pytest.mark.parametrize('kind', ['host', 'agent'])
def test_a_push_is_only_done_when_the_remote_has_it(setup, bare_remote, kind):  # noqa: F811
    away = bare_remote + '.away'
    (ok, err), repo, branch = _push(kind)
    assert ok, str(err)
    (setup / 'cfg' / 'traefik.yml').write_text(STATIC + 'log: {}\n')
    if kind == 'agent':
        _run('git', 'commit', '-q', '--allow-empty', '-m', 'waiting', cwd=repo)
    os.rename(bare_remote, away)
    for _ in range(2):
        (ok, err), _, _ = _push(kind)
        assert not ok and str(err).startswith('Push failed: '), str(err)
    os.rename(away, bare_remote)
    (ok, err), repo, _ = _push(kind)
    assert ok, str(err)
    want = STATIC + 'log: {}\n' if kind == 'host' else STATIC
    assert _run('git', '--git-dir', bare_remote, 'show', f'{branch}:static/traefik.yml').stdout == want


@pytest.mark.parametrize('kind', ['host', 'agent'])
def test_a_first_push_to_a_remote_that_is_away_fails(setup, bare_remote, kind):  # noqa: F811
    os.rename(bare_remote, bare_remote + '.away')
    (ok, err), _, _ = _push(kind)
    assert not ok and str(err).startswith('Push failed: '), str(err)


@pytest.mark.parametrize('kind', ['host', 'agent'])
def test_an_unchanged_backup_is_still_no_change(setup, bare_remote, kind):  # noqa: F811
    assert _push(kind)[0][0]
    (ok, err), _, branch = _push(kind)
    assert ok and str(err) == 'No changes'
    assert _run('git', '--git-dir', bare_remote, 'rev-list', '--count', branch).stdout.strip() == '1'


@pytest.mark.parametrize('kind', ['host', 'agent'])
def test_files_git_cannot_add_stop_the_push(setup, bare_remote, monkeypatch, kind):  # noqa: F811
    run = git._git_run
    monkeypatch.setattr(git, '_git_run', lambda args, **kw: ('', 'cannot add', 128) if args[0] == 'add' else run(args, **kw))
    (ok, err), _, _ = _push(kind)
    assert not ok and str(err) == 'Commit failed: cannot add'
