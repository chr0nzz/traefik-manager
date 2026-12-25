import os
import subprocess

import pytest
import ruamel.yaml

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
GH = '''#!/bin/sh
echo "$*" >> "$GH_LOG"
[ "$2" = view ] || exit 0
[ -n "$DRAFT" ] || exit 1
echo "$DRAFT"
'''


def _workflow(name):
    with open(os.path.join(ROOT, '.github', 'workflows', name), encoding='utf-8') as fh:
        return ruamel.yaml.YAML(typ='safe').load(fh)


def _step(start):
    steps = _workflow('release-binaries.yml')['jobs']['build-binaries']['steps']
    return next(s for s in steps if s.get('name', '').startswith(start))


def _bash(text, cwd, **env):
    return subprocess.run(['bash', '-e', '-o', 'pipefail', '-c', text], cwd=cwd, env={**os.environ, **env}, capture_output=True, text=True)


@pytest.mark.parametrize('tag, draft', [(t, d) for t in ('v2.0.0', 'v2.0.0-beta.1', 'v2.0.0-rc.1') for d in ('', 'true', 'false')])
def test_a_beta_never_becomes_the_latest_release(tmp_path, tag, draft):
    (tmp_path / 'gh').write_text(GH)
    (tmp_path / 'gh').chmod(0o755)
    (tmp_path / 'dist').mkdir()
    for name in ('tma-linux-amd64', 'traefik-manager-linux-amd64', 'tailwind.css', 'SHA256SUMS'):
        (tmp_path / 'dist' / name).write_text('x')
    done = _bash(_step('Attach')['run'], tmp_path, PATH=f"{tmp_path}:{os.environ['PATH']}", GH_LOG=str(tmp_path / 'log'), DRAFT=draft, TAG=tag)
    assert done.returncode == 0, done.stderr
    asked = (tmp_path / 'log').read_text().splitlines()[1:]
    assert 'dist/tma-linux-amd64 dist/traefik-manager-linux-amd64 dist/tailwind.css dist/SHA256SUMS' in asked[0]
    publishes = [a for a in asked if 'create' in a or 'edit' in a]
    assert len(publishes) == (0 if draft == 'false' else 1)
    for line in publishes:
        flags = line.split()
        assert ('--prerelease' in flags and '--latest=false' in flags and '--latest' not in flags) == ('-' in tag), line
        assert ('--latest' in flags) == ('-' not in tag), line


def test_a_tag_that_is_not_the_version_stops(tmp_path):
    (tmp_path / 'internal' / 'version').mkdir(parents=True)
    (tmp_path / 'internal' / 'version' / 'version.go').write_text('package version\n\nconst App = "2.0.0-beta.1"\n')
    check = _step('Check that the tag')['run']
    assert _bash(check, tmp_path, TAG='v2.0.0-beta.1').returncode == 0
    for tag in ('v2.0.0', '2.0.0-beta.1', 'v2.0.0-beta.10', ''):
        assert _bash(check, tmp_path, TAG=tag).returncode == 1, tag


def test_every_program_is_built_summed_and_attested(tmp_path):
    (tmp_path / 'go').write_text('#!/bin/sh\nwhile [ "$1" != -o ]; do shift; done\necho "$GOOS $GOARCH $GOARM $CGO_ENABLED $3" > "$2"\n')
    (tmp_path / 'go').chmod(0o755)
    (tmp_path / 'docker').write_text('#!/bin/sh\n[ "$*" = "build --target stylesheet --output dist ." ] && mkdir -p dist && echo styles > dist/tailwind.css\n')
    (tmp_path / 'docker').chmod(0o755)
    assert _bash(_step('Build the stylesheet')['run'], tmp_path, PATH=f"{tmp_path}:{os.environ['PATH']}").returncode == 0
    step = _step('Build the host')
    done = _bash(step['run'], tmp_path, PATH=f"{tmp_path}:{os.environ['PATH']}", **step['env'])
    assert done.returncode == 0, done.stderr
    built = {p.name: p.read_text().split() for p in (tmp_path / 'dist').iterdir() if p.name != 'SHA256SUMS'}
    assert built.pop('tailwind.css') == ['styles']
    assert built == {f'{name}-linux-{arch}': ['linux', go, '7', '0', f'./cmd/{name}']
                     for name in ('tma', 'traefik-manager') for arch, go in (('amd64', 'amd64'), ('arm64', 'arm64'), ('armv7', 'arm'))}
    sums = dict(reversed(line.split()) for line in (tmp_path / 'dist' / 'SHA256SUMS').read_text().splitlines())
    assert set(sums) == {*built, 'tailwind.css'}
    assert _step('Attest')['with']['subject-path'].split() == ['dist/tma-linux-*', 'dist/traefik-manager-linux-*', 'dist/tailwind.css']


def _image_tags(rules, tag):
    version, out = tag[1:], []
    for rule in rules.split():
        kind, value, *rest = rule.split(',', 2)
        when = rest[0] if rest else ''
        on = {'': True, "enable=${{contains(github.ref_name,'-beta.')}}": '-beta.' in tag,
              "enable=${{!contains(github.ref_name,'-')}}": '-' not in tag}[when]
        number = version.split('-')[0].split('.')
        named = {'pattern={{version}}': version, 'pattern={{major}}.{{minor}}': '.'.join(number[:2]), 'pattern={{major}}': number[0]}
        if on:
            out.append(named[value] if kind == 'type=semver' else value.removeprefix('value='))
    return out


@pytest.mark.parametrize('job', ['build', 'build-agent'])
def test_which_tags_an_image_gets(job):
    steps = _workflow('docker.yml')['jobs'][job]['steps']
    meta = next(s for s in steps if s.get('uses', '').startswith('docker/metadata-action@'))['with']
    rules = '\n'.join(line.replace(' ', '') for line in meta['tags'].splitlines())
    assert meta['flavor'] == 'latest=false'
    assert _image_tags(rules, 'v2.0.0-beta.1') == ['2.0.0-beta.1', 'beta']
    assert _image_tags(rules, 'v2.0.0') == ['2.0.0', 'latest', '2.0', '2']


def test_only_a_tag_publishes(tmp_path):
    flow = _workflow('docker.yml')
    assert flow['on'] == {'push': {'tags': ['v*.*.*']}, 'workflow_dispatch': None}
    jobs = flow['jobs']
    assert jobs['audit']['needs'] == 'tag' and jobs['build']['needs'] == jobs['build-agent']['needs'] == 'audit'
    assert jobs['release']['needs'] == ['build', 'build-agent']
    assert not [name for name, job in jobs.items() if 'if' in job]
    (tmp_path / 'internal' / 'version').mkdir(parents=True)
    for version, tag, kind, code in (
            ('2.0.0-beta.1', 'v2.0.0-beta.1', 'tag', 0), ('2.0.0', 'v2.0.0', 'tag', 0), ('2.0.0-beta.1', 'dev', 'branch', 1),
            ('2.0.0-beta.1', 'v2.0.0', 'tag', 1), ('2.0.0', 'v2.0.0-beta.1', 'tag', 1), ('2.0.0-rc.1', 'v2.0.0-rc.1', 'tag', 1),
            ('2.0.0-beta.1', 'v2.0.0-beta.1', 'branch', 1)):
        (tmp_path / 'internal' / 'version' / 'version.go').write_text(f'package version\n\nconst App = "{version}"\n')
        assert _bash(jobs['tag']['steps'][-1]['run'], tmp_path, TAG=tag, KIND=kind).returncode == code, (version, tag, kind)


@pytest.mark.parametrize('base, code', [('dev', 0), ('v1-dev', 0), ('main', 1), ('v2', 1)])
def test_pull_requests_go_to_a_development_branch(tmp_path, base, code):
    step = _workflow('pr-base.yml')['jobs']['enforce-dev-base']['steps'][0]
    done = _bash(step['run'], tmp_path, BASE=base)
    assert done.returncode == code and ('v1-dev' in done.stdout) == (code == 1 or base == 'v1-dev')


@pytest.mark.parametrize('name', sorted(os.listdir(os.path.join(ROOT, '.github', 'workflows'))))
def test_every_job_ends_and_a_pull_request_gets_no_secret(name):
    flow = _workflow(name)
    assert flow['permissions'] in ({}, {'contents': 'read'}) or name == 'release-binaries.yml'
    assert not [job for job, spec in flow['jobs'].items() if 'uses' not in spec and 'timeout-minutes' not in spec]
    assert 'pull_request_target' not in flow['on']
    if 'pull_request' in flow['on']:
        with open(os.path.join(ROOT, '.github', 'workflows', name), encoding='utf-8') as fh:
            text = fh.read()
        assert 'secrets.' not in text and 'write' not in str([j.get('permissions') for j in flow['jobs'].values()])


def test_every_go_package_is_tested_in_one_part(tmp_path):
    job = _workflow('tests.yml')['jobs']['go-tests']
    module = 'github.com/chr0nzz/traefik-manager/'
    packages = [module + os.path.relpath(folder, ROOT).replace(os.sep, '/') for top in ('cmd', 'internal', 'scripts')
                for folder, _, files in os.walk(os.path.join(ROOT, top)) if 'node_modules' not in folder and any(f.endswith('.go') for f in files)]
    (tmp_path / 'go').write_text('#!/bin/sh\nif [ "$1" = list ]; then echo "$PACKAGES"; else shift 3; printf "%s\\n" "$@" >> "$ASKED"; fi\n')
    (tmp_path / 'go').chmod(0o755)
    step = next(s for s in job['steps'] if s['name'] == 'Test host and agent')
    for part in job['strategy']['matrix']['part']:
        done = _bash(step['run'], tmp_path, PART=part, PACKAGES='\n'.join(packages), ASKED=str(tmp_path / 'asked'), PATH=f"{tmp_path}:{os.environ['PATH']}")
        assert done.returncode == 0, done.stderr
    alone = next(s for s in job['steps'] if s['name'].startswith('Measure'))['run'].split()[-1]
    assert sorted((tmp_path / 'asked').read_text().split() + [module + alone.removeprefix('./')]) == sorted(packages)
