import hashlib
import http.server
import os
import shutil
import ssl
import subprocess
import threading

import pytest

from test_setup_assets import FETCH, ROOT, TAILWIND, _executable, _shells

VERSION = '2.3.4-beta.1'
FOLDER = f'/chr0nzz/traefik-manager/releases/download/v{VERSION}'
SCRIPT = os.path.join(ROOT, 'scripts', 'setup-assets.sh')
OLD = '#!/bin/sh\necho 2.3.3\n'


def _program(version=VERSION, more=''):
    return f'#!/bin/sh\n[ "$1" = --version ] && echo {version}\n{more}'.encode()


class Releases:
    def __init__(self, folder):
        self.files, self.asked, self.moved = {}, [], {}
        subprocess.run(['openssl', 'req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:prime256v1', '-nodes', '-days', '2', '-subj', '/CN=github.com',
                        '-addext', 'subjectAltName=DNS:github.com', '-keyout', folder / 'k.pem', '-out', folder / 'c.pem'], check=True, capture_output=True)
        self.ca = folder / 'c.pem'
        self.secure, self.plain = self._serve(folder), self._serve(None)

    def _serve(self, tls):
        releases = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                releases.asked.append(('https' if tls else 'http') + ' ' + self.path)
                if tls and self.path in releases.moved:
                    self.send_response(302)
                    self.send_header('Location', releases.moved[self.path])
                    self.send_header('Content-Length', '0')
                    self.end_headers()
                    return
                body = releases.files.get(self.path)
                self.send_response(200 if body is not None else 404)
                body = b'Not Found' if body is None else body
                self.send_header('Content-Length', str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *_):
                pass

        server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Handler)
        if tls:
            context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            context.load_cert_chain(tls / 'c.pem', tls / 'k.pem')
            server.socket = context.wrap_socket(server.socket, server_side=True)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        return server

    def offer(self, body, arch='amd64', sums=None):
        name = f'traefik-manager-linux-{arch}'
        self.files = {f'{FOLDER}/{name}': body, f'{FOLDER}/SHA256SUMS': sums if sums is not None else (
            f'{"0" * 64}  tma-linux-{arch}\n{hashlib.sha256(body).hexdigest()}  {name}\n{"1" * 64}  {name}-old\n'.encode())}

    def close(self):
        for server in (self.secure, self.plain):
            server.shutdown()
            server.server_close()


@pytest.fixture
def releases(tmp_path):
    where = tmp_path / 'release'
    where.mkdir()
    made = Releases(where)
    yield made
    made.close()


@pytest.fixture
def repo(tmp_path, releases):
    repo, bin_dir = tmp_path / 'a repo', tmp_path / 'bin'
    (repo / 'scripts').mkdir(parents=True)
    (repo / 'internal' / 'version').mkdir(parents=True)
    (repo / 'internal' / 'version' / 'version.go').write_text(f'package version\n\nconst App = "{VERSION}"\n')
    shutil.copy(SCRIPT, repo / 'scripts' / 'setup-assets.sh')
    _executable(repo / 'scripts' / 'fetch-asset.sh', FETCH)
    _executable(bin_dir / 'tailwindcss', TAILWIND)
    _executable(bin_dir / 'uname', '#!/bin/sh\necho "${ARCH:-x86_64}"\n')
    _executable(bin_dir / 'curl', f'#!/bin/sh\nexec {shutil.which("curl")} --connect-to github.com:443:127.0.0.1:{releases.secure.server_port} '
                                  f'--cacert "{releases.ca}" "$@" --retry 0\n')
    _executable(repo / 'traefik-manager', OLD)
    return repo


def _setup(repo, *options, shell=('sh',), **env):
    tmp = repo.parent / 'tmp'
    tmp.mkdir(exist_ok=True)
    env = {**os.environ, 'PATH': f"{repo.parent / 'bin'}:{os.environ['PATH']}", 'TMPDIR': str(tmp), 'REPO_LOG': str(repo.parent / 'log'), **env}
    done = subprocess.run([*shell, str(repo / 'scripts' / 'setup-assets.sh'), *options], env=env, capture_output=True, text=True, cwd='/')
    assert not list(tmp.iterdir()) and not list(repo.glob('.traefik-manager.*')), 'something is left behind'
    return done


def _refused(repo, text, **env):
    program = repo / 'traefik-manager'
    before = os.lstat(program)
    done = _setup(repo, **env)
    assert done.returncode == 1 and text in done.stderr, done.stderr
    assert 'Do not restart Traefik Manager now' in done.stderr and 'scripts/setup-assets.sh' in done.stderr
    assert os.lstat(program).st_ino == before.st_ino, 'the program was replaced'
    assert not (repo / 'static' / 'vendor' / 'phosphor.css').exists(), 'the page files were changed before the program was there'


@pytest.mark.parametrize('shell', _shells(), ids=lambda s: s[0])
def test_the_program_of_this_version_is_put_in_place(repo, releases, shell):
    releases.offer(_program())
    done = _setup(repo, shell=shell)
    program = repo / 'traefik-manager'
    assert done.returncode == 0, done.stderr
    assert program.read_bytes() == _program() and program.stat().st_mode & 0o7777 == 0o755
    assert releases.asked == [f'https {FOLDER}/SHA256SUMS', f'https {FOLDER}/traefik-manager-linux-amd64']
    assert (repo / 'static' / 'vendor' / 'phosphor.css').exists()
    inode = program.stat().st_ino
    program.chmod(0o775)
    done = _setup(repo, shell=shell)
    assert done.returncode == 0 and 'there already' in done.stdout
    assert program.stat().st_ino == inode and program.stat().st_mode & 0o7777 == 0o755
    assert len(releases.asked) == 3, 'the program was downloaded again'


@pytest.mark.parametrize('machine, arch', [('x86_64', 'amd64'), ('aarch64', 'arm64'), ('arm64', 'arm64'), ('armv7l', 'armv7'), ('armv8l', 'armv7')])
def test_every_machine_gets_its_program(repo, releases, machine, arch):
    releases.offer(_program(more=f'# {arch}'), arch)
    assert _setup(repo, ARCH=machine).returncode == 0
    assert (repo / 'traefik-manager').read_bytes().endswith(arch.encode())


def test_an_unknown_machine_is_refused(repo, releases):
    releases.offer(_program())
    _refused(repo, 'There is no program for riscv64', ARCH='riscv64')
    _refused(repo, 'There is no program for armv6l', ARCH='armv6l')
    assert not releases.asked


def test_what_does_not_match_is_refused(repo, releases):
    name, good = 'traefik-manager-linux-amd64', _program()
    right = hashlib.sha256(good).hexdigest()
    releases.offer(good, sums=f'{"0" * 64}  {name}\n'.encode())
    _refused(repo, 'does not match its checksum')
    for sums in ('', f'{right}  tma-linux-amd64\n', f'{right[:-1]}  {name}\n', f'{right}\n{right}  {name}\n{right}  {name}\n', f'$(touch /tmp/x)  {name}\n', f'{right}x  {name}\n'):
        releases.offer(good, sums=sums.encode())
        _refused(repo, f'has no checksum for {name}')
    releases.offer(good)
    del releases.files[f'{FOLDER}/SHA256SUMS']
    _refused(repo, 'Could not download the checksums')
    releases.offer(good)
    del releases.files[f'{FOLDER}/{name}']
    _refused(repo, 'Could not download')


def test_another_version_is_refused(repo, releases):
    releases.offer(_program('2.3.3'))
    _refused(repo, 'says it is version 2.3.3, not 2.3.4-beta.1')
    releases.offer(b'\x7fELF for another machine')
    _refused(repo, 'does not run on this machine')


def test_a_move_to_http_is_refused(repo, releases):
    releases.offer(_program())
    plain = f'http://127.0.0.1:{releases.plain.server_port}'
    for name in ('SHA256SUMS', 'traefik-manager-linux-amd64'):
        releases.moved = {f'{FOLDER}/{name}': f'{plain}{FOLDER}/{name}'}
        _refused(repo, 'Could not download')
    assert not [a for a in releases.asked if a.startswith('http ')]


def test_a_certificate_of_somebody_else_is_refused(repo, releases):
    releases.offer(_program())
    curl = repo.parent / 'bin' / 'curl'
    curl.write_text(curl.read_text().replace('--cacert', '--resolve x:1:127.0.0.1 --stderr'))
    _refused(repo, 'Could not download the checksums')
    assert not releases.asked


@pytest.mark.parametrize('text', ['', 'const App = "2.0"', 'const App = "../../../evil"', 'const App = "2.0.0-$(id)"', 'const App = "latest"'])
def test_a_folder_without_a_version_is_refused(repo, releases, text):
    (repo / 'internal' / 'version' / 'version.go').write_text(text + '\n')
    _refused(repo, 'No version')
    assert not releases.asked


def test_a_link_is_replaced_and_its_target_is_left_alone(repo, releases, tmp_path):
    program, target, folder = repo / 'traefik-manager', tmp_path / 'target', tmp_path / 'folder'
    folder.mkdir()
    target.write_bytes(_program())
    releases.offer(_program())
    for to in (target, folder, tmp_path / 'nowhere'):
        program.unlink()
        program.symlink_to(to)
        assert _setup(repo).returncode == 0
        assert not program.is_symlink() and program.read_bytes() == _program()
    assert not list(folder.iterdir())
    program.unlink()
    program.mkdir()
    shutil.rmtree(repo / 'static')
    _refused(repo, 'is a folder')


def test_page_files_that_fail_keep_the_old_program(repo, releases):
    releases.offer(_program())
    done = _setup(repo, FAIL_FETCH='monaco')
    assert done.returncode != 0 and (repo / 'traefik-manager').read_text() == OLD


def test_a_folder_everyone_can_change_is_reported(repo, releases):
    releases.offer(_program())
    assert 'WARNING' not in _setup(repo).stderr
    repo.chmod(0o777)
    done = _setup(repo)
    assert done.returncode == 0 and 'WARNING: every user of this machine can change' in done.stderr


def test_an_own_program_stays(repo, releases):
    for options, code in ((['--no-program'], 0), (['--program'], 2), (['--no-program', 'x'], 2), ([''], 2)):
        assert _setup(repo, *options).returncode == code, options
    assert not releases.asked and (repo / 'traefik-manager').read_text() == OLD


def test_an_old_tm_finds_the_reset_command(repo, releases):
    releases.offer(_program(more='[ "$1" = --version ] || echo "$0 $*"\n'))
    flask = repo / 'venv' / 'bin' / 'flask'
    assert _setup(repo).returncode == 0 and not flask.exists()
    flask.parent.mkdir(parents=True)
    assert _setup(repo).returncode == 0
    assert os.readlink(flask) == '../../traefik-manager'
    assert subprocess.run([flask, 'reset-password'], capture_output=True, text=True).stdout == f'{flask} reset-password\n'
    flask.unlink()
    flask.write_text('of the venv')
    assert _setup(repo).returncode == 0 and flask.read_text() == 'of the venv'
