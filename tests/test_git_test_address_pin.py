import http.server
import shutil
import socket
import threading

import pytest

from core import reachability as reach

HDR = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}
NAME = 'pinned-repo.example.invalid'


def _fake_dns(monkeypatch, answers):
    real = socket.getaddrinfo

    def fake(host, port, *args, **kwargs):
        if host not in answers:
            return real(host, port, *args, **kwargs)
        out = answers[host](port) if callable(answers[host]) else answers[host]
        return [(socket.AF_INET6 if ':' in ip else socket.AF_INET, socket.SOCK_STREAM, 6, '',
                 (ip, port or 0, 0, 0) if ':' in ip else (ip, port or 0)) for ip in out]

    monkeypatch.setattr(socket, 'getaddrinfo', fake)


def test_pin_names_the_checked_addresses(monkeypatch):
    _fake_dns(monkeypatch, {NAME: ['203.0.113.5', '2001:db8::5']})
    assert reach.git_pin(f'https://{NAME}/r.git') == [f'http.curloptResolve={NAME}:443:203.0.113.5,[2001:db8::5]']
    assert reach.git_pin(f'http://{NAME}:8080/r.git') == [f'http.curloptResolve={NAME}:8080:203.0.113.5,[2001:db8::5]']


@pytest.mark.parametrize('ips', [['169.254.169.254'], ['203.0.113.5', '::1'], []])
def test_pin_refuses_blocked_or_missing_addresses(monkeypatch, ips):
    _fake_dns(monkeypatch, {NAME: ips})
    assert reach.git_pin(f'https://{NAME}/r.git') is None


@pytest.mark.parametrize('url', ['git://10.0.0.5/r.git', 'http://10.0.0.5/r.git', 'http://[2001:db8::1]/r.git'])
def test_no_pin_for_address_literals(url):
    assert reach.git_pin(url) == []


@pytest.mark.parametrize('url,ip', [('ssh://git@10.0.0.5/r.git', '10.0.0.5'), ('ssh://git@[2001:db8::1]:2222/r.git', '2001:db8::1')])
def test_ssh_address_literals_are_pinned(url, ip):
    assert reach.git_pin(url, ssh_base='ssh -i /k') == [f'core.sshCommand=ssh -i /k -o HostName={ip}']


@pytest.mark.parametrize('url', ['ssh://203.0.113.5#@169.254.169.254/r', 'ssh://203.0.113.5?@169.254.169.254/r',
                                 'git://203.0.113.5#@169.254.169.254/r', 'https://a@b@203.0.113.5/r',
                                 'ssh://git@203.0.113.5\\x/r', 'ssh://git@203.0.113.5 /r'])
def test_ambiguous_addresses_are_refused(url):
    assert reach.git_pin(url) is None


def test_ambiguous_ssh_address_never_reaches_git(client, monkeypatch):
    import subprocess
    from core import git as git_mod
    ran = []
    monkeypatch.setattr(git_mod.subprocess, 'run', lambda *a, **k: ran.append(a) or subprocess.CompletedProcess(a, 0, '', ''))
    r = client.post('/api/backup/git/test', json={'repo_url': 'ssh://203.0.113.5#@169.254.169.254/r'}, headers=HDR)
    assert r.status_code == 400 and r.get_json()['ok'] is False
    assert not [c for c in ran if 'ls-remote' in c[0]]


@pytest.mark.parametrize('url,want', [
    (f'ssh://git@{NAME}/r.git', f"core.sshCommand=ssh -i /k -o HostName=203.0.113.5 -o HostKeyAlias={NAME}"),
    (f'ssh://git@{NAME}:2222/r.git', f"core.sshCommand=ssh -i /k -o HostName=203.0.113.5 -o HostKeyAlias='[{NAME}]:2222'"),
    (f'git://{NAME}/r.git', f'url.git://203.0.113.5:9418.insteadOf=git://{NAME}'),
    (f'GIT://{NAME}:9000/r.git', f'url.git://203.0.113.5:9000.insteadOf=GIT://{NAME}:9000'),
])
def test_pin_covers_ssh_and_git(monkeypatch, url, want):
    _fake_dns(monkeypatch, {NAME: ['203.0.113.5', '2001:db8::5']})
    assert reach.git_pin(url, ssh_base='ssh -i /k') == [want]


@pytest.mark.parametrize('url', [f'ssh://git@{NAME}/r.git', f'git://{NAME}/r.git', f'ftp://{NAME}/r.git'])
def test_pin_refuses_ssh_git_and_unknown_schemes(monkeypatch, url):
    _fake_dns(monkeypatch, {NAME: ['169.254.169.254']})
    assert reach.git_pin(url) is None


def test_ssh_pin_keeps_the_configured_command_and_overrides_env(monkeypatch):
    import subprocess
    from core import git as git_mod
    _fake_dns(monkeypatch, {NAME: ['203.0.113.5']})
    monkeypatch.setenv('GIT_SSH_COMMAND', 'ssh -i /keys/id')
    monkeypatch.setenv('GIT_SSH', '/usr/bin/ssh')
    seen = []
    monkeypatch.setattr(git_mod.subprocess, 'run',
                        lambda cmd, **k: seen.append((cmd, k['env'])) or subprocess.CompletedProcess(cmd, 0, '', ''))
    git_mod._git_run(['ls-remote', '--', f'ssh://git@{NAME}/r.git'], cwd='/tmp', pin_url=f'ssh://git@{NAME}/r.git')
    cmd, env = seen[-1]
    assert f'core.sshCommand=ssh -i /keys/id -o HostName=203.0.113.5 -o HostKeyAlias={NAME}' in cmd
    assert 'GIT_SSH_COMMAND' not in env and 'GIT_SSH' not in env


def test_a_changed_answer_is_refused_before_git_runs(client, monkeypatch):
    import subprocess
    from core import git as git_mod
    _fake_dns(monkeypatch, {NAME: lambda port: ['203.0.113.5'] if port is None else ['169.254.169.254']})
    ran = []
    monkeypatch.setattr(git_mod.subprocess, 'run', lambda *a, **k: ran.append(a) or subprocess.CompletedProcess(a, 0, '', ''))
    r = client.post('/api/backup/git/test', json={'repo_url': f'https://{NAME}/r.git'}, headers=HDR)
    assert r.status_code == 400 and r.get_json()['ok'] is False
    assert 'not allowed' in r.get_json()['error']
    assert ran == []


def test_git_run_passes_the_pin(monkeypatch):
    import subprocess
    from core import git as git_mod
    _fake_dns(monkeypatch, {NAME: ['203.0.113.5']})
    ran = []
    monkeypatch.setattr(git_mod.subprocess, 'run', lambda cmd, **k: ran.append(cmd) or subprocess.CompletedProcess(cmd, 0, '', ''))
    git_mod._git_run(['ls-remote', '--', f'https://{NAME}/r.git'], cwd='/tmp', extra_config=['http.followRedirects=false'],
                     pin_url=f'https://{NAME}/r.git')
    assert f'http.curloptResolve={NAME}:443:203.0.113.5' in ran[0]
    assert 'http.followRedirects=false' in ran[0]


class _Hit(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.server.hits.append(self.path)
        self.send_response(404)
        self.send_header('Content-Length', '0')
        self.end_headers()

    def log_message(self, *args):
        pass


@pytest.mark.skipif(shutil.which('git') is None, reason='git not installed')
@pytest.mark.parametrize('path', ['/api/backup/git/test'])
def test_git_connects_to_the_checked_address(client, monkeypatch, path):
    server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), _Hit)
    server.hits = []
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        _fake_dns(monkeypatch, {NAME: ['127.0.0.1']})
        port = server.server_address[1]
        r = client.post(path, json={'repo_url': f'http://{NAME}:{port}/r.git'}, headers=HDR)
        assert r.get_json()['ok'] is False
        assert server.hits, 'git did not use the checked address'
    finally:
        server.shutdown()
        server.server_close()


@pytest.mark.skipif(shutil.which('git') is None, reason='git not installed')
def test_setup_git_test_connects_to_the_checked_address(client, monkeypatch):
    from core import settings as settings_mod
    settings_mod.update_settings(setup_complete=False)
    server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), _Hit)
    server.hits = []
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        _fake_dns(monkeypatch, {NAME: ['127.0.0.1']})
        port = server.server_address[1]
        r = client.post('/setup/test-git', json={'repo_url': f'http://{NAME}:{port}/r.git'}, headers=HDR)
        assert r.get_json()['ok'] is False
        assert server.hits, 'git did not use the checked address'
    finally:
        settings_mod.update_settings(setup_complete=True)
        server.shutdown()
        server.server_close()


def _listener():
    srv = socket.socket()
    srv.bind(('127.0.0.1', 0))
    srv.listen(8)
    hits = []

    def run():
        while True:
            try:
                c, _ = srv.accept()
            except OSError:
                return
            hits.append(1)
            c.close()

    threading.Thread(target=run, daemon=True).start()
    return srv, hits


@pytest.mark.skipif(shutil.which('git') is None, reason='git not installed')
@pytest.mark.parametrize('scheme', ['git', 'ssh'])
def test_ssh_and_git_tests_connect_to_the_checked_address(client, monkeypatch, scheme):
    if scheme == 'ssh':
        if shutil.which('ssh') is None:
            pytest.skip('ssh not installed')
        monkeypatch.setenv('GIT_SSH_COMMAND', 'ssh -F /dev/null -o BatchMode=yes -o ConnectTimeout=5')
    srv, hits = _listener()
    try:
        _fake_dns(monkeypatch, {NAME: ['127.0.0.1']})
        port = srv.getsockname()[1]
        r = client.post('/api/backup/git/test', json={'repo_url': f'{scheme}://{NAME}:{port}/r.git'}, headers=HDR)
        assert r.get_json()['ok'] is False
        assert hits, 'git did not use the checked address'
    finally:
        srv.close()


def _set_repo(url):
    from core import settings as settings_mod
    settings_mod.update_settings(git_backup_repo=url, git_backup_branch='main', git_backup_token='')


def test_push_refuses_a_blocked_address(client, monkeypatch, tmp_path):
    import os
    from core import env as env_mod
    from core import git as git_mod
    monkeypatch.setattr(env_mod, 'BACKUP_DIR', str(tmp_path))
    _fake_dns(monkeypatch, {NAME: ['169.254.169.254']})
    _set_repo(f'https://{NAME}/r.git')
    try:
        ok, err = git_mod._git_push_configs('backup')
        assert ok is False and 'not allowed' in str(err)
        assert not os.path.exists(git_mod._git_repo_dir())
    finally:
        _set_repo('')


def test_agent_branch_push_refuses_a_blocked_address(client, monkeypatch):
    from core import git as git_mod
    _fake_dns(monkeypatch, {NAME: ['169.254.169.254']})
    _set_repo(f'https://{NAME}/r.git')
    monkeypatch.setattr(git_mod.agents_http, '_agent_request', lambda *a, **k: (_ for _ in ()).throw(AssertionError('agent called')))
    try:
        ok, err = git_mod._git_push_agent_configs({'id': 'a1', 'name': 'edge'}, 'backup')
        assert ok is False and 'not allowed' in str(err)
    finally:
        _set_repo('')


@pytest.mark.skipif(shutil.which('git') is None, reason='git not installed')
def test_push_connects_to_the_checked_address(client, monkeypatch):
    import shutil as sh
    from core import git as git_mod
    server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), _Hit)
    server.hits = []
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        _fake_dns(monkeypatch, {NAME: ['127.0.0.1']})
        _set_repo(f'http://{NAME}:{server.server_address[1]}/r.git')
        git_mod._git_push_configs('backup')
        assert server.hits, 'git did not use the checked address'
    finally:
        _set_repo('')
        sh.rmtree(git_mod._git_repo_dir(), ignore_errors=True)
        server.shutdown()
        server.server_close()
