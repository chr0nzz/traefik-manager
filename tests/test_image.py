import importlib.util
import io
import os
import re
import tarfile

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WORLD = 'alpine-baselayout\nalpine-keys\nalpine-release\napk-tools\nbusybox\nca-certificates\ncurl\ngit\nmusl-utils\nsu-exec\ntzdata\n'
DB = 'P:git\nF:usr/bin\nR:git\nF:usr/share/git-core/templates\n'
PROGRAM = b'\x7fELF\npath\tgithub.com/chr0nzz/traefik-manager/cmd/traefik-manager\n'


def _bytes(*parts):
    with open(os.path.join(ROOT, *parts), 'rb') as fh:
        return fh.read()


def _read(*parts):
    return _bytes(*parts).decode()


NOTICES = ('phosphor/LICENSE', 'dagre-LICENSE', 'monaco/LICENSE', 'monaco/ThirdPartyNotices.txt', 'monaco-themes/LICENSE', 'scalar/LICENSE',
           'scalar/THIRD_PARTY_NOTICES', 'fonts/inter/LICENSE', 'fonts/jetbrains-mono/LICENSE', 'fonts/TwemojiCountryFlags-LICENSE.md')
GOOD = {
    'lib/apk/db/installed': DB.encode(), 'etc/apk/world': WORLD.encode(), 'usr/bin/git': b'x', 'usr/share/git-core/templates/': None,
    'app/': None, 'app/config/': None, 'app/backups/': None, 'app/static/css/': None, 'app/static/css/tailwind.css': b'x',
    'app/static/vendor/phosphor.css': b'x', 'app/static/vendor/monaco/vs/loader.js': b'x', 'app/static/vendor/fonts/inter.css': b'x',
    'app/static/vendor/scalar/standalone.js': b'x', 'app/locale/LINGUAS': b'de\n', 'app/locale/de/LC_MESSAGES/messages.po': b'x',
    **{f'app/static/vendor/{name}': b'x' for name in NOTICES},
    'app/core/docker_api.py': _bytes('scripts', 'image', 'docker_api.txt'), 'app/scripts/docker-entrypoint.sh': _bytes('scripts', 'docker-entrypoint.sh'),
    'usr/local/bin/traefik-manager': PROGRAM, 'usr/local/bin/flask': 'traefik-manager', 'usr/local/bin/gunicorn': 'traefik-manager',
    'usr/local/bin/python': 'traefik-manager', 'usr/local/bin/python3': 'traefik-manager',
    'bin/sh': '/bin/busybox', 'etc/ssl/certs/a.pem': '/usr/share/ca-certificates/a.crt',
}
LABELS = {'org.opencontainers.image.source': 'https://github.com/chr0nzz/traefik-manager'}
CONFIG = {
    'Entrypoint': ['/app/scripts/docker-entrypoint.sh'], 'Cmd': ['traefik-manager'], 'User': '', 'WorkingDir': '/app', 'Labels': LABELS,
    'Env': ['PATH=/bin', 'CERT_RESOLVER=cloudflare', 'DOMAINS=example.com', 'TRAEFIK_API_URL=http://traefik:8080', 'HOME=/tmp', 'LANG=C.UTF-8'],
    'ExposedPorts': {'5000/tcp': {}}, 'Healthcheck': {'Test': ['CMD', 'traefik-manager', 'healthcheck']},
}


@pytest.fixture(scope='module')
def check():
    spec = importlib.util.spec_from_file_location('check_image', os.path.join(ROOT, 'scripts', 'check-image.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def _image(without='', modes=None, **files):
    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode='w') as archive:
        for name, body in {**GOOD, **files.get('files', {})}.items():
            if name == without:
                continue
            info = tarfile.TarInfo(name.rstrip('/'))
            info.mode = (modes or {}).get(name, 0o755 if body is None else 0o644)
            if body is None:
                info.type = tarfile.DIRTYPE
            elif isinstance(body, str):
                info.type, info.linkname = tarfile.SYMTYPE, body
            else:
                info.size = len(body)
            archive.addfile(info, io.BytesIO(body) if isinstance(body, bytes) else None)
    out.seek(0)
    return tarfile.open(fileobj=out)


def test_the_expected_image_passes(check):
    assert check.content_problems(_image()) == []
    assert check.config_problems(CONFIG) == []


@pytest.mark.parametrize('name, body', [
    ('app/app.py', b'x'), ('app/core/auth.py', b'x'), ('app/templates/', None), ('app/templates/index.html', b'x'), ('app/requirements.txt', b'x'),
    ('app/locale/de/LC_MESSAGES/messages.mo', b'x'), ('app/config/manager.yml', b'x'), ('app/.env.example', b'x'), ('app/static/x.sh', b'x'),
    ('usr/local/bin/python3.11', b'x'), ('usr/local/bin/python3', '/usr/bin/python3'), ('usr/local/bin/tailwindcss', b'x'), ('root/.netrc', b'x'),
    ('usr/local/bin/traefik-manager', b'\x7fELF\npath\texample.com/other\n'), ('app/scripts/docker-entrypoint.sh', b'other'),
    ('app/core/docker_api.py', b'nothing'), ('lib/apk/db/installed', (DB + 'P:python3\n').encode()),
    ('lib/apk/db/installed', (DB + 'P:openssh-client\n').encode()), ('etc/apk/world', (WORLD + 'jq\n').encode()),
])
def test_anything_else_in_the_image_is_refused(check, name, body):
    assert check.content_problems(_image(files={name: body}))


@pytest.mark.parametrize('name', ['app/static/css/tailwind.css', 'app/static/vendor/monaco/vs/loader.js', 'app/locale/de/LC_MESSAGES/messages.po',
                                  'usr/local/bin/flask', 'usr/local/bin/gunicorn', 'app/core/docker_api.py', 'usr/local/bin/traefik-manager',
                                  *(f'app/static/vendor/{name}' for name in NOTICES)])
def test_a_missing_part_is_refused(check, name):
    assert check.content_problems(_image(without=name))


@pytest.mark.parametrize('name, mode', [('app/static/css/tailwind.css', 0o600), ('app/config/', 0o644), ('app/static/css/', 0o700), ('app/locale/LINGUAS', 0o666),
                                        ('usr/bin/git', 0o4755), ('usr/local/bin/traefik-manager', 0o777)])
def test_a_wrong_mode_is_refused(check, name, mode):
    assert len(check.content_problems(_image(modes={name: mode}))) == 1


@pytest.mark.parametrize('key, value', [
    ('Entrypoint', None), ('Cmd', ['gunicorn']), ('User', '1000'), ('ExposedPorts', {'8090/tcp': {}}), ('WorkingDir', '/'), ('Labels', None),
    ('Env', ['PATH=/bin']), ('Env', [*CONFIG['Env'], 'ADMIN_PASSWORD=x']), ('Healthcheck', None),
])
def test_a_changed_image_setting_is_refused(check, key, value):
    assert len(check.config_problems({**CONFIG, key: value})) == 1


def test_the_image_is_built_from_pinned_images_and_the_checked_module_list():
    src = _read('Dockerfile')
    bases = re.findall(r'^FROM (?:--platform=\S+ )?(\S+)', src, re.M)
    assert bases.pop(2) == 'scratch' and src.index('AS stylesheet') < src.rindex('\nFROM ')
    assert len(bases) == 3
    assert all(re.search(r':[\w.-]+@sha256:[0-9a-f]{64}$', base) for base in bases), bases
    assert set(bases) == set(re.findall(r'^FROM (?:--platform=\S+ )?(\S+)', _read('Dockerfile.agent'), re.M)), 'both images use the same bases'
    assert 'go mod tidy' not in src and '-mod=mod' not in src and 'GOFLAGS' not in src and 'GONOSUM' not in src
    assert 'go mod verify' in src and '-mod=readonly' in src
    assert f"golang:{re.search(r'^go (.+)$', _read('go.mod'), re.M).group(1)}-alpine" in src


def test_every_download_of_the_image_has_a_checksum():
    src = _read('Dockerfile')
    urls = set(re.findall(r'"(https://[^"]+)"', src)) - set(LABELS.values())
    assert len(urls) == 11
    sums = dict(reversed(ln.split()) for ln in _read('scripts', 'vendor-assets.sha256').splitlines() if ln and not ln.startswith('#'))
    assert urls <= set(sums)
    assert all(re.search(r'fetch-asset\.sh (?:--tar-xz )?(?:\\\n\s*)?"' + re.escape(url), src) for url in urls)
    assert not re.search(r'\b(?:curl|wget) (?!tar\b|tzdata\b)', src)


def test_the_build_sees_only_what_it_needs():
    lines = [ln for ln in _read('.dockerignore').splitlines() if ln]
    assert lines[0] == '*'
    assert {ln for ln in lines if ln.startswith('!')} == {
        '!go.mod', '!go.sum', '!third_party', '!cmd/traefik-manager', '!internal', '!static', '!locale', '!scripts/image',
        '!scripts/docker-entrypoint.sh', '!scripts/fetch-asset.sh', '!scripts/vendor-assets.sha256'}


def test_the_published_image_is_checked_before_the_push():
    src = _read('.github', 'workflows', 'docker.yml')
    job = src[src.index('  build:'):src.index('  build-agent:')]
    assert job.index('check-image.py tm-check:amd64 --platform linux/amd64 --start') < job.index('check-image.py tm-check:arm64') < job.index('push: true')
    assert 'check-image.py tm-check --start' in _read('.github', 'workflows', 'tests.yml')
