import os
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SCRIPT = os.path.join(ROOT, 'scripts', 'docker-entrypoint.sh')


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def _run(env_extra, *cmd):
    env = {k: v for k, v in os.environ.items() if k not in ('PUID', 'PGID')}
    env.update(env_extra)
    return subprocess.run(['sh', SCRIPT, *cmd], capture_output=True, text=True, env=env, timeout=20)


def test_the_agent_ships_the_same_entrypoint_as_the_app():
    assert 'COPY --chmod=755 scripts/docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh' in _read('Dockerfile.agent')
    copies = [name for folder, _, names in os.walk(ROOT) if not {'node_modules', '.git'} & set(folder.split(os.sep))
              for name in names if name == 'docker-entrypoint.sh']
    assert len(copies) == 1, 'a second entrypoint can drift, and the two images would drop privileges differently'


def test_both_images_run_through_the_entrypoint_and_keep_their_command():
    app = _read('Dockerfile')
    agent = _read('Dockerfile.agent')
    assert 'ENTRYPOINT ["/app/scripts/docker-entrypoint.sh"]' in app
    assert 'CMD ["traefik-manager"]' in app
    assert 'ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]' in agent
    assert 'CMD ["tma"]' in agent
    for src in (app, agent):
        assert 'su-exec' in src, 'the entrypoint drops privileges with su-exec, which the image must install'
        assert '\nUSER ' not in src, 'a USER line makes every existing install run as non-root on upgrade'


def test_the_build_context_includes_the_entrypoint():
    lines = [ln.strip() for ln in _read('.dockerignore').splitlines()]
    assert lines[0] == '*', 'only named files are in the build context'
    assert '!scripts/docker-entrypoint.sh' in lines, \
        'everything else is excluded from the build context, so the image would have no entrypoint and fail to start'


@pytest.mark.parametrize('env_extra', [{}, {'PUID': '0'}, {'PUID': '0', 'PGID': '0'}],
                         ids=['unset', 'puid-0', 'puid-and-pgid-0'])
def test_without_a_puid_the_command_runs_unchanged(env_extra):
    res = _run(env_extra, 'printf', 'ran as before')
    assert res.returncode == 0, res.stderr
    assert res.stdout == 'ran as before'


@pytest.mark.parametrize('env_extra', [
    {'PUID': 'abc'}, {'PUID': '1000', 'PGID': 'x'}, {'PUID': '-1'}, {'PGID': '10 0'},
], ids=['word', 'bad-pgid', 'negative', 'space'])
def test_a_puid_that_is_not_a_number_is_refused_before_anything_changes(env_extra):
    res = _run(env_extra, 'printf', 'should not run')
    assert res.returncode == 1
    assert 'must be numbers' in res.stderr
    assert res.stdout == ''
