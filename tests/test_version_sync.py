import os
import re

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def _app_version():
    m = re.search(r'^const App = "(\d+\.\d+\.\d+(?:-beta\.\d+)?)"$', _read('internal', 'version', 'version.go'), re.M)
    assert m, 'App not found in internal/version/version.go'
    return m.group(1)


def _find(label, pattern, *parts):
    m = re.search(pattern, _read(*parts), re.M)
    assert m, '%s: no version found in %s' % (label, os.path.join(*parts))
    return m.group(1)


def test_every_version_string_matches_app_version():
    want = _app_version()
    found = {
        'static/sw.js': _find('sw.js', r"^const CACHE_NAME = 'traefik-manager-v([^']+)'", 'static', 'sw.js'),
        'static/openapi.yaml': _find('openapi', r'^  version:\s*(\S+)', 'static', 'openapi.yaml'),
        'docs/public/openapi.yaml': _find('docs openapi', r'^  version:\s*(\S+)', 'docs', 'public', 'openapi.yaml'),
        'docs/.vitepress/config.ts': _find('docs nav', r"^\s+text: 'v(\d+\.\d+\.\d+(?:-beta\.\d+)?)',", 'docs', '.vitepress', 'config.ts'),
        'docs nav release link': _find('docs nav link', r"releases/tag/v(\d+\.\d+\.\d+(?:-beta\.\d+)?)", 'docs', '.vitepress', 'config.ts'),
    }
    stale = {k: v for k, v in found.items() if v != want}
    assert not stale, (
        'internal/version/version.go says %s, but these disagree:\n  ' % want
        + '\n  '.join('%s = %s' % (k, v) for k, v in sorted(stale.items())))
