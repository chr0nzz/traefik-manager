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


@pytest.mark.parametrize('url', ['ssh://git@host.example/r.git', 'git://host.example/r.git', 'http://10.0.0.5/r.git',
                                 'http://[2001:db8::1]/r.git'])
def test_no_pin_where_git_does_not_resolve_through_curl(url):
    assert reach.git_pin(url) == []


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
