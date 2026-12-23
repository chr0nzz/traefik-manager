import http.server
import os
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


_PROXY_VARS = ('http_proxy', 'HTTP_PROXY', 'https_proxy', 'HTTPS_PROXY', 'all_proxy', 'ALL_PROXY', 'no_proxy', 'NO_PROXY',
               'GIT_PROXY_COMMAND', 'GIT_SSH_COMMAND', 'GIT_SSH')


@pytest.fixture
def no_proxy_env(monkeypatch, tmp_path):
    for name in _PROXY_VARS:
        monkeypatch.delenv(name, raising=False)
    cfg = tmp_path / 'gitconfig'
    cfg.write_text('')
    monkeypatch.setenv('GIT_CONFIG_GLOBAL', str(cfg))
    monkeypatch.setenv('GIT_CONFIG_NOSYSTEM', '1')
    return cfg


P = 'http://proxy.example.test:3128'


@pytest.mark.parametrize('env,url,want', [
    ({}, f'https://{NAME}/r.git', None),
    ({'https_proxy': P}, f'https://{NAME}/r.git', P),
    ({'HTTPS_PROXY': P}, f'https://{NAME}/r.git', P),
    ({'HTTPS_PROXY': 'http://upper:1', 'https_proxy': P}, f'https://{NAME}/r.git', P),
    ({'all_proxy': P}, f'http://{NAME}/r.git', P),
    ({'ALL_PROXY': 'http://upper:1', 'all_proxy': P}, f'http://{NAME}/r.git', P),
    ({'http_proxy': P}, f'http://{NAME}/r.git', P),
    ({'http_proxy': P}, f'https://{NAME}/r.git', None),
    ({'https_proxy': P}, f'http://{NAME}/r.git', None),
    ({'HTTP_PROXY': P}, f'http://{NAME}/r.git', None),
    ({'https_proxy': P, 'no_proxy': 'example.invalid'}, f'https://{NAME}/r.git', None),
    ({'https_proxy': P, 'NO_PROXY': '*'}, f'https://{NAME}/r.git', None),
    ({'https_proxy': ' '}, f'https://{NAME}/r.git', None),
    ({'HTTPS_PROXY': P, 'https_proxy': ''}, f'https://{NAME}/r.git', None),
    ({'https_proxy': '', 'ALL_PROXY': P}, f'https://{NAME}/r.git', None),
    ({'http_proxy': '', 'all_proxy': P}, f'http://{NAME}/r.git', None),
    ({'https_proxy': 'proxy.example.test:3128'}, f'https://{NAME}/r.git', None),
    ({'https_proxy': 'socks-proxy:1080'}, f'https://{NAME}/r.git', None),
    ({'https_proxy': 'socks5.corp.test:1080'}, f'https://{NAME}/r.git', None),
    ({'https_proxy': 'SOCKS5h://p:1080'}, f'https://{NAME}/r.git', None),
    ({'https_proxy': 'HTTP://p:1'}, f'https://{NAME}/r.git', None),
    ({'https_proxy': 'socks5h://p:1080'}, f'https://{NAME}/r.git', 'socks5h://p:1080'),
    ({'https_proxy': 'socks4a://p:1080'}, f'https://{NAME}/r.git', 'socks4a://p:1080'),
    ({'https_proxy': 'socks5://p:1080'}, f'https://{NAME}/r.git', None),
    ({'https_proxy': 'socks4://p:1080'}, f'https://{NAME}/r.git', None),
    ({'https_proxy': 'http://p:1\nx'}, f'https://{NAME}/r.git', None),
    ({'GIT_PROXY_COMMAND': '/usr/bin/proxy'}, f'git://{NAME}/r.git', None),
    ({'https_proxy': P}, f'ssh://git@{NAME}/r.git', None),
    ({'https_proxy': P}, 'file:///tmp/r.git', None),
])
def test_push_proxy_value(no_proxy_env, monkeypatch, env, url, want):
    from core import git as git_mod
    for k, v in env.items():
        monkeypatch.setenv(k, v)
    assert git_mod._push_proxy(url) == want


def test_git_config_proxy_wins_and_can_turn_it_off(no_proxy_env, monkeypatch):
    from core import git as git_mod
    monkeypatch.setenv('https_proxy', 'http://env:1')
    no_proxy_env.write_text(f'[http "https://{NAME}"]\n\tproxy = {P}\n')
    assert git_mod._push_proxy(f'https://{NAME}/r.git') == P
    assert git_mod._push_proxy('https://other.example.test/r.git') == 'http://env:1'
    no_proxy_env.write_text('[http]\n\tproxy =\n')
    assert git_mod._push_proxy(f'https://{NAME}/r.git') is None
    no_proxy_env.write_text('[http\n')
    assert git_mod._push_proxy(f'https://{NAME}/r.git') is None


@pytest.mark.parametrize('url,answers', [
    ('https://2852039166/r.git', {'2852039166': ['169.254.169.254']}),
    ('https://169.254.169.254/r.git', {}),
    ('https://metadata.google.internal./r.git', {'metadata.google.internal.': ['169.254.169.254']}),
    (f'https://{NAME}/r.git', {NAME: ['169.254.169.254']}),
    ('https://%31%36%39.254.169.254/r.git', {}),
    ('https://%61a.invalid/r.git', {}),
    ('https://\uff11\uff16\uff19.\uff12\uff15\uff14.\uff11\uff16\uff19.\uff12\uff15\uff14/r.git', {}),
    ('https://stra\u00dfe.invalid/r.git', {}),
    ('https://unresolved.example.invalid#@169.254.169.254/r', {}),
    ('ssh://git@unresolved.example.invalid/r.git', {}),
    ('git://unresolved.example.invalid/r.git', {}),
])
def test_a_proxy_never_lets_a_blocked_address_through(client, no_proxy_env, monkeypatch, tmp_path, url, answers):
    from core import env as env_mod
    from core import git as git_mod
    monkeypatch.setattr(env_mod, 'BACKUP_DIR', str(tmp_path))
    monkeypatch.setenv('https_proxy', 'http://127.0.0.1:1')
    monkeypatch.setenv('GIT_SSH_COMMAND', 'ssh -o ProxyCommand="nc %h %p"')
    monkeypatch.setenv('GIT_PROXY_COMMAND', '/bin/false')
    _fake_dns(monkeypatch, answers)
    assert git_mod._push_pin(url) == (None, None)
    _set_repo(url)
    try:
        ok, err = git_mod._git_push_configs('backup')
        assert ok is False and ('not allowed' in str(err) or 'scheme' in str(err).lower())
    finally:
        _set_repo('')


def test_push_through_a_proxy_names_the_proxy(client, no_proxy_env, monkeypatch, tmp_path):
    import subprocess
    from core import env as env_mod
    from core import git as git_mod
    monkeypatch.setattr(env_mod, 'BACKUP_DIR', str(tmp_path))
    proxy = 'http://user:proxy-secret@127.0.0.1:1'
    monkeypatch.setenv('https_proxy', proxy)
    monkeypatch.setenv('no_proxy', 'other.example.test')
    monkeypatch.setenv('NO_PROXY', 'other.example.test')
    monkeypatch.setenv('GIT_CONFIG_COUNT', '1')
    monkeypatch.setenv('GIT_CONFIG_KEY_0', 'user.name')
    monkeypatch.setenv('GIT_CONFIG_VALUE_0', 'kept')
    want = {'no_proxy': '', 'NO_PROXY': '', 'GIT_CONFIG_KEY_1': 'http.proxy', 'GIT_CONFIG_VALUE_1': proxy,
            'GIT_CONFIG_KEY_2': 'remote.origin.proxy', 'GIT_CONFIG_VALUE_2': proxy, 'GIT_CONFIG_COUNT': '3'}
    assert git_mod._push_pin(f'https://{NAME}/r.git') == ([], want)
    real = subprocess.run
    network = []

    def spy(cmd, *a, **k):
        if cmd and cmd[0] == 'git' and any(x in cmd for x in ('clone', 'pull', 'fetch', 'push')):
            network.append((cmd, k['env']))
        return real(cmd, *a, **k)

    monkeypatch.setattr(git_mod.subprocess, 'run', spy)
    _set_repo(f'https://{NAME}/r.git')
    try:
        ok, err = git_mod._git_push_configs('backup')
        assert 'not allowed' not in str(err)
        assert network
        for cmd, e in network:
            assert all(e[k] == v for k, v in want.items())
            assert not any('proxy-secret' in part for part in cmd)
            if 'clone' in cmd:
                assert cmd[cmd.index('clone') + 1:cmd.index('clone') + 3] == ['--origin', 'origin']
    finally:
        _set_repo('')


@pytest.mark.parametrize('count', ['x', '-1'])
def test_a_bad_git_config_count_refuses(no_proxy_env, monkeypatch, count):
    from core import git as git_mod
    monkeypatch.setenv('https_proxy', 'http://127.0.0.1:1')
    monkeypatch.setenv('GIT_CONFIG_COUNT', count)
    assert git_mod._push_pin(f'https://{NAME}/r.git') == (None, None)


@pytest.mark.skipif(not os.path.exists('/usr/bin/git'), reason='git not installed')
@pytest.mark.parametrize('env,config', [
    ({'https_proxy': '{P}'}, ''),
    ({'https_proxy': '{P}', 'no_proxy': '*'}, '[http]\n\tproxy = {P}\n[remote "origin"]\n\tproxy =\n'),
    ({'https_proxy': '{P}', 'NO_PROXY': NAME}, '[http]\n\tproxy = {P}\n[clone]\n\tdefaultRemoteName = other\n'),
])
def test_real_git_uses_the_named_proxy(no_proxy_env, monkeypatch, tmp_path, env, config):
    import subprocess
    from core import git as git_mod
    srv, hits = _listener()
    try:
        proxy = f'http://127.0.0.1:{srv.getsockname()[1]}'
        for k, v in env.items():
            monkeypatch.setenv(k, v.replace('{P}', proxy))
        no_proxy_env.write_text(config.replace('{P}', proxy))
        url = f'https://{NAME}/r.git'
        forced = git_mod._proxy_env(proxy)
        run_env = dict(os.environ, **forced, GIT_TERMINAL_PROMPT='0')
        repo = tmp_path / 'repo'
        repo.mkdir()
        subprocess.run(['/usr/bin/git', 'clone', '--origin', 'origin', '--', url, '.'], cwd=repo, env=run_env,
                       capture_output=True, timeout=30)
        assert hits, 'git did not go through the named proxy'
    finally:
        srv.close()


@pytest.mark.parametrize('env', [{}, {'https_proxy': 'http://127.0.0.1:1', 'no_proxy': NAME}])
def test_push_without_a_proxy_keeps_the_address_check(client, no_proxy_env, monkeypatch, tmp_path, env):
    from core import env as env_mod
    from core import git as git_mod
    monkeypatch.setattr(env_mod, 'BACKUP_DIR', str(tmp_path))
    for k, v in env.items():
        monkeypatch.setenv(k, v)
    _set_repo(f'https://{NAME}/r.git')
    try:
        ok, err = git_mod._git_push_configs('backup')
        assert ok is False and 'not allowed' in str(err)
    finally:
        _set_repo('')


def test_a_temporary_dns_failure_is_not_unresolvable(monkeypatch):
    import socket as s

    def fail(host, port, *a, **k):
        raise s.gaierror(s.EAI_AGAIN, 'Temporary failure in name resolution')
    monkeypatch.setattr(s, 'getaddrinfo', fail)
    assert reach.git_unresolvable(f'https://{NAME}/r.git') is False

    def missing(host, port, *a, **k):
        raise s.gaierror(s.EAI_NONAME, 'Name or service not known')
    monkeypatch.setattr(s, 'getaddrinfo', missing)
    assert reach.git_unresolvable(f'https://{NAME}/r.git') is True
    assert reach.git_unresolvable(f'https://{NAME.upper()}/r.git') is True
    assert reach.git_unresolvable(f'https://u@{NAME}:8443/r.git') is True


@pytest.mark.parametrize('host', ['2852039166', '0xa9fea9fe', '169.254.43518', '0251.0376.0251.0376', '127.0.0.2.', '127.1',
                                  '0x7f.1', '0'])
def test_numeric_hosts_are_never_unresolvable(monkeypatch, host):
    import socket as s

    def missing(h, port, *a, **k):
        raise s.gaierror(s.EAI_NONAME, 'Name or service not known')
    monkeypatch.setattr(s, 'getaddrinfo', missing)
    assert reach.git_unresolvable(f'https://{host}/r.git') is False


@pytest.mark.parametrize('url', [f'ssh://git@{NAME}/r.git', f'git://{NAME}/r.git'])
def test_only_http_hosts_can_be_unresolvable(monkeypatch, url):
    import socket as s

    def missing(h, port, *a, **k):
        raise s.gaierror(s.EAI_NONAME, 'Name or service not known')
    monkeypatch.setattr(s, 'getaddrinfo', missing)
    assert reach.git_unresolvable(url) is False


@pytest.mark.parametrize('params', ["'remote.origin.proxy'=''", "'remote.origin.proxy'='socks5://p:1080'"])
def test_an_overriding_git_config_parameter_refuses(no_proxy_env, monkeypatch, params):
    from core import git as git_mod
    monkeypatch.setenv('https_proxy', 'http://127.0.0.1:1')
    assert git_mod._push_pin(f'https://{NAME}/r.git')[0] == []
    monkeypatch.setenv('GIT_CONFIG_PARAMETERS', params)
    assert git_mod._push_pin(f'https://{NAME}/r.git') == (None, None)


def _askpass(monkeypatch, tmp_path, prompt, url):
    import subprocess
    from core import env as env_mod
    from core import git as git_mod
    monkeypatch.setattr(env_mod, 'BACKUP_DIR', str(tmp_path))
    scheme, host = git_mod._askpass_target(url)
    env = dict(os.environ, GIT_ASKPASS_USER='repo-user', GIT_ASKPASS_PASS='REPO-TOKEN', GIT_ASKPASS_SCHEME=scheme,
               GIT_ASKPASS_HOST=host)
    return subprocess.run([git_mod._git_askpass_path(), prompt], env=env, capture_output=True, text=True).stdout


@pytest.mark.parametrize('url,prompt,want', [
    ('https://git.example.test/r.git', "Username for 'https://git.example.test': ", 'repo-user'),
    ('https://git.example.test/r.git', "Password for 'https://git.example.test': ", 'REPO-TOKEN'),
    ('https://git.example.test/r.git', "Password for 'https://repo-user@git.example.test': ", 'REPO-TOKEN'),
    ('https://Git.Example.TEST:8443/r.git', "Password for 'https://Git.Example.TEST:8443': ", 'REPO-TOKEN'),
    ('https://git.example.test/r.git', "Password for 'https://git.example.test/r.git': ", 'REPO-TOKEN'),
    ('https://u@git.example.test/r.git', "Username for 'https://git.example.test/r.git': ", 'repo-user'),
    ('https://git.example.test/r.git', "Password for 'http://puser@proxy.example.test:3128': ", ''),
    ('https://git.example.test/r.git', "Username for 'http://proxy.example.test:3128': ", ''),
    ('https://git.example.test/r.git', "Password for 'https://git.example.test.evil.test': ", ''),
    ('https://git.example.test/r.git', "Password for 'https://evil.test/git.example.test': ", ''),
    ('https://git.example.test/r.git', "Password for 'http://git.example.test': ", ''),
    ('https://git.example.test:8443/r.git', "Password for 'https://git.example.test': ", ''),
    ('https://git.example.test/r.git', "Enter passphrase for key '/root/.ssh/id_ed25519': ", ''),
    ('https://[2001:DB8::1]:8443/r.git', "Password for 'https://[2001:db8::1]:8443': ", 'REPO-TOKEN'),
    ('https://[2001:db8::1]/r.git', "Password for 'https://[2001:db8::2]': ", ''),
])
def test_askpass_answers_only_the_repository(monkeypatch, tmp_path, url, prompt, want):
    assert _askpass(monkeypatch, tmp_path, prompt, url) == want


@pytest.mark.parametrize('url', ['https://ho*st/r', "https://ho'st/r", 'https://h st/r', 'https://[::1/r', 'https://a[b]/r',
                                 'https://[x]/r', 'nourl', ''])
def test_askpass_refuses_odd_hosts(url):
    from core import git as git_mod
    assert git_mod._askpass_target(url) is None


def test_askpass_script_is_rewritten(monkeypatch, tmp_path):
    from core import env as env_mod
    from core import git as git_mod
    monkeypatch.setattr(env_mod, 'BACKUP_DIR', str(tmp_path))
    old = tmp_path / '.git-askpass.sh'
    old.write_text('#!/bin/sh\nprintf "%s" "$GIT_ASKPASS_PASS"\n')
    old.chmod(0o755)
    path = git_mod._git_askpass_path()
    assert open(path).read() == git_mod.ASKPASS_SCRIPT
    assert os.stat(path).st_mode & 0o777 == 0o700


class _Auth(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.server.seen.append(self.headers.get('Authorization') or self.headers.get('Proxy-Authorization') or '')
        proxy = self.path.startswith('http')
        self.send_response(407 if proxy else 401)
        self.send_header('Proxy-Authenticate' if proxy else 'WWW-Authenticate', 'Basic realm="x"')
        self.send_header('Content-Length', '0')
        self.end_headers()

    def log_message(self, *args):
        pass


@pytest.mark.skipif(not os.path.exists('/usr/bin/git'), reason='git not installed')
def test_real_git_sends_the_token_only_to_the_repository(no_proxy_env, monkeypatch, tmp_path):
    import base64
    from core import env as env_mod
    from core import git as git_mod
    monkeypatch.setattr(env_mod, 'BACKUP_DIR', str(tmp_path))
    servers = []
    for _ in range(2):
        srv = http.server.ThreadingHTTPServer(('127.0.0.1', 0), _Auth)
        srv.seen = []
        threading.Thread(target=srv.serve_forever, daemon=True).start()
        servers.append(srv)
    repo, proxy = servers
    try:
        creds = {'username': 'repo-user', 'token': 'REPO-TOKEN', 'url': f'http://127.0.0.1:{repo.server_address[1]}/r.git'}
        git_mod._git_run(['ls-remote', '--', creds['url']], cwd=str(tmp_path), credentials=creds)
        token = 'Basic ' + base64.b64encode(b'repo-user:REPO-TOKEN').decode()
        assert token in repo.seen
        url = 'http://repo.example.invalid/r.git'
        creds = dict(creds, url=url)
        git_mod._git_run(['ls-remote', '--', url], cwd=str(tmp_path), credentials=creds,
                         extra_config=[f'http.proxy=http://puser@127.0.0.1:{proxy.server_address[1]}'])
        assert proxy.seen and not any('REPO-TOKEN' in base64.b64decode(h.split()[-1] + '==').decode('latin1', 'replace')
                                      for h in proxy.seen if h)
    finally:
        for srv in servers:
            srv.shutdown()
            srv.server_close()


def test_askpass_symlink_is_replaced(monkeypatch, tmp_path):
    from core import env as env_mod
    from core import git as git_mod
    monkeypatch.setattr(env_mod, 'BACKUP_DIR', str(tmp_path))
    real = tmp_path / 'elsewhere.sh'
    real.write_text(git_mod.ASKPASS_SCRIPT)
    real.chmod(0o700)
    (tmp_path / '.git-askpass.sh').symlink_to(real)
    path = git_mod._git_askpass_path()
    assert not os.path.islink(path) and open(path).read() == git_mod.ASKPASS_SCRIPT


def test_unwritable_askpass_runs_without_credentials(monkeypatch, tmp_path):
    import subprocess
    from core import git as git_mod
    monkeypatch.setattr(git_mod, '_git_askpass_path', lambda: (_ for _ in ()).throw(PermissionError('ro')))
    seen = []
    monkeypatch.setattr(git_mod.subprocess, 'run', lambda cmd, **k: seen.append(k['env']) or subprocess.CompletedProcess(cmd, 1, '', ''))
    git_mod._git_run(['ls-remote'], cwd=str(tmp_path), credentials={'username': 'u', 'token': 'T', 'url': 'https://h/r'})
    assert seen[0]['GIT_ASKPASS'] == '' and 'GIT_ASKPASS_PASS' not in seen[0]


@pytest.mark.parametrize('url', ['ssh://git@[2001:db8::1%a;b]/r.git', 'ssh://git@[2001:db8::1%3]/r.git',
                                 'https://[2001:db8::1%eth0]/r.git', 'git://[2001:db8::1%eth0]/r.git'])
def test_only_plain_addresses_are_pinned(url):
    assert reach.git_pin(url) is None
