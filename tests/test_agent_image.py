import importlib.util
import io
import os
import re
import tarfile

import pytest
from ruamel.yaml import YAML

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WORLD = 'alpine-baselayout\nalpine-keys\nalpine-release\napk-tools\nbusybox\nca-certificates\ncurl\ngit\nmusl-utils\nsu-exec\ntzdata\n'
DB = 'P:git\nF:usr/bin\nR:git\nF:usr/share/git-core/templates\n'
PROGRAM = b'\x7fELF\npath\tgithub.com/chr0nzz/traefik-manager/cmd/tma\n'
GOOD = {
    'lib/apk/db/installed': DB.encode(), 'etc/apk/world': WORLD.encode(), 'usr/bin/git': b'x',
    'usr/share/git-core/templates/': None, 'app/': None, 'app/config/': None, 'app/backups/': None,
    'usr/local/bin/tma': PROGRAM, 'usr/local/bin/docker-entrypoint.sh': b'entry',
    'bin/sh': '/bin/busybox', 'etc/ssl/certs/a.pem': '/usr/share/ca-certificates/a.crt',
}
CONFIG = {
    'Entrypoint': ['/usr/local/bin/docker-entrypoint.sh'], 'Cmd': ['tma'], 'User': '', 'Env': ['PATH=/bin'],
    'ExposedPorts': {'8090/tcp': {}}, 'Healthcheck': {'Test': ['CMD-SHELL', 'curl "http://localhost:${TMA_PORT:-8090}/health"']},
}


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


@pytest.fixture(scope='module')
def check():
    spec = importlib.util.spec_from_file_location('check_agent_image', os.path.join(ROOT, 'scripts', 'check-agent-image.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def _image(**changes):
    files = {**GOOD, **{k: v for k, v in changes.get('files', {}).items()}}
    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode='w') as archive:
        for name, body in files.items():
            info = tarfile.TarInfo(name.rstrip('/'))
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
    assert check.content_problems(_image(), b'entry') == []
    assert check.config_problems(CONFIG) == []


@pytest.mark.parametrize('name, body', [
    ('app/app.py', b'x'), ('app/core/', None), ('app/templates/', None), ('app/static/', None), ('app/locale/', None),
    ('usr/local/bin/traefik-manager', b'x'), ('usr/local/bin/python3', b'x'), ('app/config/manager.yml', b'x'),
    ('root/.docker/config.json', b'x'), ('usr/local/bin/python', '/usr/bin/python3'),
    ('usr/local/bin/tma', b'\x7fELF\npath\texample.com/other\n'),
    ('usr/local/bin/tma', PROGRAM + b'github.com/chr0nzz/traefik-manager/internal/launcher.Run'),
    ('usr/local/bin/tma', PROGRAM + b'github.com/chr0nzz/traefik-manager/cmd/traefik-manager'),
    ('usr/local/bin/docker-entrypoint.sh', b'other'),
    ('lib/apk/db/installed', (DB + 'P:python3\n').encode()), ('lib/apk/db/installed', (DB + 'P:openssh-client\n').encode()),
    ('etc/apk/world', (WORLD + 'jq\n').encode()), ('etc/apk/world', WORLD.replace('git\n', '').encode()),
])
def test_anything_else_in_the_image_is_refused(check, name, body):
    assert len(check.content_problems(_image(files={name: body}), b'entry')) == 1


@pytest.mark.parametrize('key, value', [
    ('Entrypoint', None), ('Cmd', ['traefik-manager']), ('User', '1000'), ('ExposedPorts', {'5000/tcp': {}}),
    ('Env', ['PATH=/bin', 'TMA_API_KEY=x']), ('Healthcheck', {'Test': ['CMD-SHELL', 'curl http://localhost:8090/health']}), ('Healthcheck', None),
])
def test_a_changed_image_setting_is_refused(check, key, value):
    assert len(check.config_problems({**CONFIG, key: value})) == 1


def test_the_agent_is_built_from_pinned_images_and_the_checked_module_list():
    src = _read('Dockerfile.agent')
    bases = re.findall(r'^FROM (?:--platform=\S+ )?(\S+)', src, re.M)
    assert len(bases) == 2
    assert all(re.search(r':[\w.-]+@sha256:[0-9a-f]{64}$', base) for base in bases), bases
    assert 'go mod tidy' not in src and '-mod=mod' not in src and 'GOFLAGS' not in src and 'GONOSUM' not in src
    assert 'go mod verify' in src and '-mod=readonly' in src
    assert 'COPY go.mod go.sum ./' in src


def test_the_agent_image_uses_the_go_version_of_the_module():
    wanted = re.search(r'^go (\S+)$', _read('go.mod'), re.M).group(1)
    assert f'golang:{wanted}-alpine' in _read('Dockerfile.agent')


def test_the_agent_build_sees_only_what_it_needs():
    lines = [ln for ln in _read('Dockerfile.agent.dockerignore').splitlines() if ln]
    assert lines[0] == '*'
    assert {ln for ln in lines if ln.startswith('!')} == {
        '!go.mod', '!go.sum', '!third_party', '!cmd/tma', '!internal', '!scripts/docker-entrypoint.sh'}


def test_the_release_files_keep_the_names_tm_downloads():
    src = _read('.github', 'workflows', 'release-binaries.yml')
    assert 'for arch in amd64 arm64 arm; do' in src and 'name="${arch/%arm/armv7}"' in src
    assert '-o "dist/tma-linux-$name" ./cmd/tma' in src
    assert 'assets=(dist/tma-linux-* dist/traefik-manager-linux-* dist/tailwind.css dist/SHA256SUMS)' in src


def test_the_published_agent_is_checked_before_the_push():
    src = _read('.github', 'workflows', 'docker.yml')
    job = src[src.index('  build-agent:'):src.index('  release:')]
    assert job.index('check-agent-image.py tma-check:arm64') < job.index('push: true')
    assert job.count('file: Dockerfile.agent') == 3 and 'images: ${{ env.REGISTRY }}/chr0nzz/traefik-manager-agent' in job


def test_both_images_are_built_on_every_pull_request_whatever_file_changes():
    flow = YAML(typ='safe').load(_read('.github', 'workflows', 'tests.yml'))
    assert flow['on']['pull_request'] is None and flow['on']['push'] == {'branches': ['dev']}
    for job, build in (('image', 'docker build -t tm-check .'), ('agent-image', 'docker build -f Dockerfile.agent -t tma-check .')):
        assert 'if' not in flow['jobs'][job]
        assert build in [step.get('run') for step in flow['jobs'][job]['steps']]
