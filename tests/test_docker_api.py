import os
import re



ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def test_every_proxy_example_pins_the_same_image():
    pinned = set()
    for base, _, names in [*os.walk(os.path.join(ROOT, 'docs')), *os.walk(os.path.join(ROOT, 'static', 'js'))]:
        if any(part in ('node_modules', 'dist', 'cache') for part in base.split(os.sep)):
            continue
        for name in names:
            if not name.endswith(('.md', '.js', '.vue')):
                continue
            with open(os.path.join(base, name), encoding='utf-8') as fh:
                text = fh.read()
            for ref in re.findall(r"image: '?tecnativa/docker-socket-proxy([^\s'\\]*)", text):
                assert re.fullmatch(r':3\.4@sha256:[0-9a-f]{64}', ref), (name, ref)
                pinned.add(ref)
    assert len(pinned) == 1


def test_every_proxy_example_uses_the_restart_only_settings():
    found = [os.path.join('docs', n) for n in os.listdir(os.path.join(ROOT, 'docs')) if n.endswith('.md')]
    found += [os.path.join('static', 'js', n) for n in os.listdir(os.path.join(ROOT, 'static', 'js')) if n.endswith('.js')]
    found.append(os.path.join('docs', '.vitepress', 'theme', 'components', 'ComposeUpgrader.vue'))
    checked = 0
    for rel in found:
        with open(os.path.join(ROOT, rel), encoding='utf-8') as fh:
            text = fh.read()
        if 'docker-socket-proxy' not in text:
            continue
        assert 'CONTAINERS: 1' not in text and 'CONTAINERS=1' not in text, rel
        if 'ALLOW_RESTARTS' in text:
            checked += 1
    assert checked >= 6


def test_tm_cli_finds_restart_support_in_the_image():
    with open(os.path.join(ROOT, 'scripts', 'image', 'docker_api.txt'), encoding='utf-8') as fh:
        assert re.search(r'^def restart\(container\b', fh.read(), re.M)
    with open(os.path.join(ROOT, 'Dockerfile'), encoding='utf-8') as fh:
        assert 'COPY scripts/image/docker_api.txt ./core/docker_api.py' in fh.read()
