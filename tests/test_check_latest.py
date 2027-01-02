import importlib.util
import io
import json
import os
import re
import shutil
import subprocess
import urllib.error

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
A, B = 'a' * 40, 'b' * 40
DIGEST, REBUILT = 'sha256:' + '1' * 64, 'sha256:' + '2' * 64


@pytest.fixture
def check(monkeypatch):
    spec = importlib.util.spec_from_file_location('check_latest', os.path.join(ROOT, 'scripts', 'check-latest.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)

    def no_network(*_args, **_more):
        raise AssertionError('a test asked the network')

    monkeypatch.setattr(module.urllib.request, 'build_opener', no_network)
    monkeypatch.setattr('sys.argv', ['check-latest.py'])
    return module


@pytest.fixture
def web(check, monkeypatch):
    answers = {}

    def fetch(url, headers=None, method='GET', follow=True):
        if url not in answers:
            raise check.Missing(f'{url}: 404')
        answer = answers[url]
        if isinstance(answer, Exception):
            raise answer
        if isinstance(answer, tuple):
            return answer
        return (answer if isinstance(answer, bytes) else json.dumps(answer).encode()), {}

    monkeypatch.setattr(check, 'fetch', fetch)
    return answers


def _tracked(*patterns):
    return subprocess.run(['git', 'ls-files', *patterns], cwd=ROOT, capture_output=True, text=True, check=True).stdout.split()


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def test_every_kind_of_pin_of_this_repository_is_found(check):
    found = check.pins(check.ROOT)
    names = {(p.kind, p.name) for p in found}
    assert {('go', 'go'), ('module', 'golang.org/x/crypto'), ('module', 'golang.org/x/vuln'), ('pypi', 'pytest'), ('npm', 'vitepress'), ('npm', 'vite'),
            ('npm', 'acorn'), ('npm', 'monaco-editor'), ('npm', '@scalar/api-reference'), ('cdnjs', 'qrcodejs'), ('release', 'tailwindlabs/tailwindcss'),
            ('action', 'actions/checkout'), ('ci', 'node'), ('image', 'alpine'), ('image', 'golang')} <= names
    assert {p.kind for p in found} == set(check.LOOKUP)
    assert not [p for p in found if any(where.startswith(tuple(check.FROZEN)) for where in p.where.split(', '))]
    assert all(os.path.isdir(os.path.join(ROOT, path)) for path in check.FROZEN)


def test_no_pin_of_the_repository_is_overlooked(check):
    found = check.pins(check.ROOT)
    known = {(p.kind, p.name) for p in found}
    for path in _tracked('.github/workflows/*.yml'):
        for name in re.findall(r'uses: ([^./\s][^@\s]*)@', _read(path)):
            assert ('action', name) in known, f'{path}: {name}'
    required = re.findall(r'(?m)^(?:require)?\s+(\S+\.\S+/\S+) v\d', _read('go.mod'))
    assert required and all(('module', name) in known for name in required)
    assert len([p for p in found if p.kind == 'pypi']) == len(_read('requirements-dev.txt').split())
    for path in ('Dockerfile', 'Dockerfile.agent'):
        for name in re.findall(r'(?m)^FROM (?:--platform=\S+ )?([^:\s]+):', _read(path)):
            assert ('image', name) in known, f'{path}: {name}'


def test_an_unknown_download_stops_the_check(check, tmp_path):
    (tmp_path / 'scripts').mkdir()
    (tmp_path / 'scripts' / 'vendor-assets.sha256').write_text(f'{"0" * 64}  https://example.com/x-1.0.js\n')
    with pytest.raises(SystemExit, match='example.com'):
        list(check.browser_pins(tmp_path))


@pytest.mark.parametrize('line', ['actions/checkout@v7', f'actions/checkout@{A}', f'actions/checkout@{A} # v7', 'actions/checkout@main # v7.0.1'])
def test_an_action_without_commit_and_full_version_stops_the_check(check, tmp_path, line):
    (tmp_path / '.github' / 'workflows').mkdir(parents=True)
    (tmp_path / '.github' / 'workflows' / 'x.yml').write_text(f'jobs:\n  a:\n    steps:\n      - uses: {line}\n')
    with pytest.raises(SystemExit, match='needs a commit'):
        list(check.workflow_pins(tmp_path))


def test_versions_are_compared_as_numbers_and_only_stable_ones(check):
    assert check.newest(['1.9.0', '1.10.0', '2.0.0-rc.1', '1.10.0-beta']) == '1.10.0'
    with pytest.raises(check.Silent):
        check.newest(['1.0.0-rc.1'])


def test_a_new_major_version_of_a_module_is_seen(check, web):
    pin = check.Pin('module', 'example.org/Big/yaml/v3', 'v3.0.1', 'go.mod')
    web['https://proxy.golang.org/example.org/!big/yaml/v3/@latest'] = {'Version': 'v3.0.1'}
    assert check.latest_module(pin) == 'v3.0.1'
    web['https://proxy.golang.org/example.org/!big/yaml/v4/@latest'] = {'Version': 'v4.0.0-rc.1'}
    assert check.latest_module(pin) == 'v3.0.1'
    web['https://proxy.golang.org/example.org/!big/yaml/v4/@latest'] = {'Version': 'v4.0.0'}
    assert check.latest_module(pin) == 'v4.0.0'


def test_an_action_must_be_the_commit_of_its_tag(check, web):
    web['https://github.com/a/b.git/info/refs?service=git-upload-pack'] = (
        f'001e# service=git-upload-pack\n0000015b{A} HEAD\0symref\n003d{B} refs/tags/v1.2.3\n0040{A} refs/tags/v1.2.3^{{}}\n0000'.encode())
    web['https://github.com/a/b/releases/latest'] = (b'', {'Location': 'https://github.com/a/b/releases/tag/v1.2.3'})
    assert check.latest_action(check.Pin('action', 'a/b', 'v1.2.3', 'x', A)) == 'v1.2.3'
    assert 'another commit' in check.latest_action(check.Pin('action', 'a/b', 'v1.2.3', 'x', B))
    with pytest.raises(check.Silent, match='no tag v9'):
        check.latest_action(check.Pin('action', 'a/b', 'v9.0.0', 'x', A))


def test_a_release_is_read_from_the_address_github_leads_to(check, web):
    pin = check.Pin('release', 'a/b', 'v1.0.0', 'x')
    web['https://github.com/a/b/releases/latest'] = (b'', {'Location': 'https://github.com/a/b/releases/tag/v1.1.0'})
    assert check.latest_release(pin) == 'v1.1.0'
    web['https://github.com/a/b/releases/latest'] = (b'', {'Location': 'https://github.com/a/b/releases'})
    with pytest.raises(check.Silent):
        check.latest_release(pin)


def _hub(web, tags, digest):
    web['https://auth.docker.io/token?service=registry.docker.io&scope=repository:library/alpine:pull'] = {'token': 't'}
    web['https://registry-1.docker.io/v2/library/alpine/tags/list'] = {'tags': tags}
    for tag in tags:
        web[f'https://registry-1.docker.io/v2/library/alpine/manifests/{tag}'] = (b'', {'Docker-Content-Digest': digest})


def test_an_image_is_compared_by_tag_and_digest(check, web):
    pin = check.Pin('image', 'alpine', '3.25.1', 'Dockerfile', DIGEST)
    _hub(web, ['3.9.6', '3.25.1', '3.25', 'latest', '3.26.0_rc1', '20261201'], DIGEST)
    assert check.latest_image(pin) == '3.25.1'
    _hub(web, ['3.25.1', '3.26.0'], DIGEST)
    assert check.latest_image(pin) == '3.26.0'
    _hub(web, ['3.25.1'], REBUILT)
    assert 'built again' in check.latest_image(pin)


def test_a_held_version_must_still_be_the_newest_of_its_line(check, web, monkeypatch):
    monkeypatch.setattr(check, 'ALLOWED', {('npm', 'vite'): check.Hold('6.4.6', 'why', '6')})
    pin = check.Pin('npm', 'vite', '6.4.6', 'x')
    web['https://registry.npmjs.org/-/package/vite/dist-tags'] = {'latest': '8.4.6'}
    web['https://registry.npmjs.org/vite'] = {'versions': {'6.4.6': {}, '6.4.7-beta.1': {}, '8.4.6': {}}}
    assert check.judge(pin, check.latest_npm(pin)) == 'allowed'
    web['https://registry.npmjs.org/vite']['versions']['6.4.7'] = {}
    assert check.judge(pin, check.latest_npm(pin)) == 'BEHIND'


def test_the_allow_list_is_bound_to_one_version(check, monkeypatch):
    monkeypatch.setattr(check, 'ALLOWED', {('npm', 'x'): check.Hold('1.0.0', 'why')})
    assert check.judge(check.Pin('npm', 'x', '1.0.0', ''), '2.0.0') == 'allowed'
    assert check.judge(check.Pin('npm', 'x', '1.1.0', ''), '2.0.0') == 'BEHIND'
    assert check.judge(check.Pin('npm', 'x', '1.0.0', ''), '1.0.0') == 'not needed'
    assert check.judge(check.Pin('npm', 'y', '1.0.0', ''), '2.0.0') == 'BEHIND'


def test_every_allowed_entry_has_a_reason_and_is_used(check):
    pins = {p[:3] for p in check.pins(check.ROOT)}
    for (kind, name), held in check.ALLOWED.items():
        assert (kind, name, held.version) in pins and len(held.reason) > 20


@pytest.mark.parametrize('latest, code, said', [('1.0.0', 0, '1 are the latest release, 0 are allowed'), ('1.0.1', 1, 'npm x 1.0.0, latest: 1.0.1'), (None, 2, 'nothing is known')])
def test_the_exit_code_says_what_was_found(check, monkeypatch, capsys, latest, code, said):
    def look(_pin):
        if latest is None:
            raise check.Silent('https://registry.example: timed out')
        return latest

    monkeypatch.setattr(check, 'pins', lambda root: [check.Pin('npm', 'x', '1.0.0', 'here')])
    monkeypatch.setattr(check, 'ALLOWED', {})
    monkeypatch.setitem(check.LOOKUP, 'npm', look)
    assert check.main() == code
    out = capsys.readouterr()
    assert said in out.out + out.err


def test_an_allowed_entry_nobody_uses_fails(check, monkeypatch, capsys):
    monkeypatch.setattr(check, 'pins', lambda root: [])
    monkeypatch.setattr(check, 'ALLOWED', {('npm', 'gone'): check.Hold('1', 'why')})
    assert check.main() == 1
    assert 'npm gone is not used any more' in capsys.readouterr().err


def test_a_strange_answer_is_no_answer(check, web):
    web['https://pypi.org/pypi/x/json'] = {'message': 'maintenance'}
    _pin, latest, error = check.look_up(check.Pin('pypi', 'x', '1', ''))
    assert latest == '' and 'nobody expected' in error


class _Opener:
    def __init__(self, *answers):
        self.answers, self.timeouts = list(answers), []

    def open(self, _request, timeout):
        self.timeouts.append(timeout)
        answer = self.answers.pop(0)
        if isinstance(answer, Exception):
            raise answer
        return answer


class _Answer(io.BytesIO):
    headers = {}


def test_a_request_has_a_time_limit_a_size_limit_and_three_tries(check, monkeypatch):
    opener = _Opener(TimeoutError('slow'), urllib.error.HTTPError('https://x', 503, 'x', {}, None), _Answer(b'{}'))
    monkeypatch.setattr(check.urllib.request, 'build_opener', lambda *_: opener)
    assert check.read_json('https://x') == {}
    assert opener.timeouts == [check.SECONDS] * 3
    opener.answers = [TimeoutError('slow')] * 3
    with pytest.raises(check.Silent, match='slow'):
        check.fetch('https://x')
    monkeypatch.setattr(check, 'LIMIT', 4)
    opener.answers = [_Answer(b'12345')]
    with pytest.raises(check.Silent, match='too large'):
        check.fetch('https://x')


def test_a_redirect_to_an_unencrypted_address_is_refused(check):
    request = check.urllib.request.Request('https://x')
    with pytest.raises(check.Silent, match='leads to http://y'):
        check.SecureRedirect().redirect_request(request, None, 302, '', {}, 'http://y')
    assert check.SecureRedirect().redirect_request(request, None, 302, '', {}, 'https://y').full_url == 'https://y'


def test_the_workflow_only_reads_and_is_no_check_of_a_pull_request():
    from ruamel.yaml import YAML
    flow = YAML(typ='safe').load(_read('.github', 'workflows', 'latest.yml'))
    assert set(flow['on']) == {'schedule', 'workflow_dispatch'}
    assert flow['permissions'] == {'contents': 'read'}
    assert 'secrets.' not in _read('.github', 'workflows', 'latest.yml') and 'github.token' not in _read('.github', 'workflows', 'latest.yml')
    assert flow['jobs']['check']['steps'][-1]['run'] == 'python3 -I scripts/check-latest.py'
    assert 'scripts/check-latest.py' in _read('docs', 'development.md')


def test_the_client_table_is_looked_at_before_a_release(check, tmp_path):
    day = check.datetime.date.fromisoformat(check.re.search(r'ClientsChecked = "([\d-]+)"', _read('internal', 'readiness', 'clients.go')).group(1))
    later = check.datetime.timedelta(days=check.TABLE_DAYS)
    assert check.old_table(ROOT, day) == [] == check.old_table(ROOT, day + later)
    assert 'clients.go' in check.old_table(ROOT, day + later + check.datetime.timedelta(days=1))[0]
    assert check.old_table(ROOT, day - check.datetime.timedelta(days=1))
    table = tmp_path / 'internal' / 'readiness' / 'clients.go'
    table.parent.mkdir(parents=True)
    table.write_text('package readiness\n')
    assert check.old_table(tmp_path, day)


@pytest.mark.skipif(not shutil.which('python3'), reason='needs python3')
def test_it_runs_without_any_package():
    done = subprocess.run(['python3', '-I', '-S', os.path.join(ROOT, 'scripts', 'check-latest.py'), '--help'], capture_output=True, text=True)
    assert done.returncode == 0 and 'latest stable release' in done.stdout
