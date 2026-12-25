import os
import re

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

UNDOCUMENTED_BY_DESIGN = set()


def _api_routes():
    with open(os.path.join(ROOT, 'contract', 'routes.txt')) as fh:
        routes = {tuple(line.split()) for line in fh if ' /api/' in line}
    assert len(routes) > 100
    return routes


def _normalise(path):
    return re.sub(r'<[^>]+>', '{}', path).replace('//', '/').rstrip('/')


def _present(path, text):
    stripped = re.sub(r'\{[^}]*\}', '{}', text)
    return _normalise(path) in stripped


def test_every_api_route_is_in_openapi():
    spec = open(os.path.join(ROOT, 'static/openapi.yaml')).read()
    missing = sorted(f'{m} {p}' for m, p in _api_routes()
                     if p not in UNDOCUMENTED_BY_DESIGN and not _present(p, spec))
    assert not missing, ('endpoints missing from static/openapi.yaml:\n  '
                         + '\n  '.join(missing))


def test_every_api_route_is_in_api_md():
    doc = open(os.path.join(ROOT, 'docs/api.md')).read()
    missing = sorted(f'{m} {p}' for m, p in _api_routes()
                     if p not in UNDOCUMENTED_BY_DESIGN and not _present(p, doc))
    assert not missing, ('endpoints missing from docs/api.md:\n  '
                         + '\n  '.join(missing))


def test_every_agent_route_is_documented():
    table = open(os.path.join(ROOT, 'internal/agentrole/routes.go')).read()
    routes = {(m, _normalise(p)) for m, p in re.findall(r'method: "(\w+)", path: "([^"]+)"', table)}
    assert len(routes) > 40
    doc = open(os.path.join(ROOT, 'docs/api-agent.md')).read()
    written = {(m, re.sub(r'\{[^}]+\}', '{}', _normalise(p)).replace('router/{}/{}', 'router/{}'))
               for m, p in re.findall(r'^\| (\w+) \| `(/api/[^`]+)`', doc, re.M)}
    assert written == routes, f'docs/api-agent.md and the agent differ: {sorted(written ^ routes)}'


def test_published_openapi_matches_the_served_one():
    served = open(os.path.join(ROOT, 'static/openapi.yaml')).read()
    published = open(os.path.join(ROOT, 'docs/public/openapi.yaml')).read()
    assert served == published, 'static/openapi.yaml and docs/public/openapi.yaml have drifted'


def test_api_docs_state_the_401_contract():
    doc = open(os.path.join(ROOT, 'docs/api.md')).read()
    assert '401' in doc
    assert 'auth_required' in doc
