import pytest
import requests

import core.agents_store as store
from core import config as cfg_mod
from core import env
from core import traefik as traefik_mod

SECRET = 'tm-secret-value-9f3a'

GOOD = (
    "http:\n  routers:\n"
    "    good:\n      rule: Host(`good.example.com`)\n      service: goodsvc\n"
    "  services:\n"
    "    goodsvc:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.1:80\n"
    "tcp:\n  routers:\n"
    "    gooddb:\n      rule: HostSNI(`db.example.com`)\n      service: gooddbsvc\n"
    "  services:\n"
    "    gooddbsvc:\n      loadBalancer:\n        servers:\n          - address: 10.0.0.2:5432\n"
)

BAD = {
    'broken': f"http:\n  routers:\n    x:\n      rule: \"{SECRET}\n  services: [\n",
    'duplicate_key': (f"http:\n  routers:\n    dup:\n      rule: Host(`{SECRET}.example.com`)\n      service: goodsvc\n"
                      f"    dup:\n      rule: Host(`{SECRET}2.example.com`)\n      service: goodsvc\n"),
    'services_list': f"http:\n  services:\n    - {SECRET}\n    - b\n",
    'http_scalar': f"http: {SECRET}\n",
    'top_list': f"- {SECRET}\n",
    'empty': "",
}

ERRORS = {
    'broken': 'while scanning a quoted scalar',
    'duplicate_key': 'while constructing a mapping',
    'services_list': 'http.services is not a map, so it is not shown',
    'http_scalar': 'http is not a map, so it is not shown',
    'top_list': 'The file is not a map of sections, so nothing in it is shown',
    'empty': None,
}


@pytest.fixture
def host_files(tmp_path, monkeypatch):
    def setup(kind):
        good = tmp_path / 'good.yml'
        bad = tmp_path / 'bad.yml'
        good.write_text(GOOD)
        bad.write_text(BAD[kind])
        env.CONFIG_PATHS[:] = [str(good), str(bad)]
    saved = list(env.CONFIG_PATHS)
    monkeypatch.setattr(env, 'MULTI_CONFIG', True)
    monkeypatch.setattr(traefik_mod, 'traefik_api_get_all', lambda path, complete=None: [])
    monkeypatch.setattr(traefik_mod, '_fetch_traefik_routers_and_services', lambda complete=None: ({}, {}))
    yield setup
    env.CONFIG_PATHS[:] = saved


def _names(body):
    return {a['name'] for a in body['apps'] if a.get('configFile') in ('good.yml', 'bad.yml')}


def _check_errors(body, kind):
    want = ERRORS[kind]
    expected = [] if want is None else [{'file': 'bad.yml', 'error': want}]
    assert body['configErrors'] == expected
    assert SECRET not in str(body['configErrors'])


@pytest.mark.parametrize('kind', sorted(BAD))
@pytest.mark.parametrize('path', ['/api/routes', '/api/routes/all'])
def test_host_routes_skip_a_bad_file_and_report_it(client, host_files, kind, path):
    host_files(kind)
    r = client.get(path)
    assert r.status_code == 200
    body = r.get_json()
    names = _names(body)
    assert {'good', 'gooddb'} <= names
    if kind == 'duplicate_key':
        assert 'dup' in names
    else:
        assert names == {'good', 'gooddb'}
    assert 'goodsvc' in body['services']['http']
    assert 'gooddbsvc' in body['services']['tcp']
    _check_errors(body, kind)


@pytest.mark.parametrize('kind', sorted(BAD))
def test_main_page_loads_with_a_bad_file(client, host_files, kind):
    host_files(kind)
    r = client.get('/')
    assert r.status_code == 200
    assert b'good.example.com' in r.data


@pytest.mark.parametrize('kind', sorted(BAD))
def test_host_parse_errors_list_the_bad_file(host_files, kind):
    host_files(kind)
    errors = cfg_mod._get_config_parse_errors()
    want = ERRORS[kind]
    assert errors == ([] if want is None else [{'file': 'bad.yml', 'error': want}])


def test_unreadable_file_is_reported_without_its_path(host_files, tmp_path):
    host_files('empty')
    folder = tmp_path / 'folder.yml'
    folder.mkdir()
    env.CONFIG_PATHS.append(str(folder))
    errors = cfg_mod._get_config_parse_errors()
    assert errors == [{'file': 'folder.yml', 'error': 'Could not read this file'}]
    assert str(tmp_path) not in str(errors)


class _Resp:
    def __init__(self, status, payload):
        self.status_code = status
        self.ok = status < 400
        self._payload = payload
        self.headers = {}
        self.text = ''

    def json(self):
        return self._payload

    def raise_for_status(self):
        if self.status_code >= 400:
            raise requests.exceptions.HTTPError(f'{self.status_code} Error')


def _fake_agent(kind):
    def answer(method, url, **kw):
        if url.endswith('/api/configs'):
            return _Resp(200, {'files': [{'name': 'good.yml', 'content': GOOD},
                                         {'name': 'bad.yml', 'content': BAD[kind]}]})
        if url.endswith('/api/traefik/routers'):
            return _Resp(200, {'http': [], 'tcp': [], 'udp': [], 'complete': True})
        if url.endswith('/api/traefik/services'):
            return _Resp(200, {'http': [], 'tcp': [], 'udp': []})
        return _Resp(404, {})
    return answer


@pytest.fixture
def agent():
    store.save_agents_file([{'id': 'a1', 'name': 'A', 'url': 'http://agent.invalid:5000', 'api_key': 'k'}])
    yield
    store.save_agents_file([])


@pytest.mark.parametrize('kind', sorted(BAD))
def test_agent_routes_skip_a_bad_file_and_report_it(client, agent, monkeypatch, kind):
    monkeypatch.setattr(requests, 'request', _fake_agent(kind))
    r = client.get('/api/agents/a1/routes')
    assert r.status_code == 200
    body = r.get_json()
    names = _names(body)
    assert {'good', 'gooddb'} <= names
    if kind == 'duplicate_key':
        assert 'dup' in names
    else:
        assert names == {'good', 'gooddb'}
    _check_errors(body, kind)


@pytest.mark.parametrize('kind', sorted(BAD))
def test_host_and_agent_report_the_same(client, host_files, agent, monkeypatch, kind):
    host_files(kind)
    host = client.get('/api/routes').get_json()
    monkeypatch.setattr(requests, 'request', _fake_agent(kind))
    remote = client.get('/api/agents/a1/routes').get_json()
    assert host['configErrors'] == remote['configErrors']
    assert _names(host) == _names(remote)


def test_agent_routes_still_need_a_session(anon_client, agent, monkeypatch):
    calls = []
    monkeypatch.setattr(requests, 'request', lambda *a, **kw: calls.append(a) or _fake_agent('broken')(*a, **kw))
    r = anon_client.get('/api/agents/a1/routes')
    assert r.status_code in (401, 302)
    assert calls == []


def _alias_bomb(levels=7):
    lines = ['a0: &a0 ["{{ env \\"X\\" }}", b, c, d, e, f, g, h, i, j]']
    for i in range(1, levels + 1):
        refs = ', '.join([f'*a{i - 1}'] * 10)
        lines.append(f'a{i}: &a{i} [{refs}]')
    return '\n'.join(lines) + '\n' + GOOD


def test_agent_alias_bomb_with_a_template_is_not_expanded(client, agent, monkeypatch):
    import time
    text = _alias_bomb()
    start = time.monotonic()
    parsed = cfg_mod.parse_config_text('bomb.yml', text)
    assert time.monotonic() - start < 2
    assert parsed.display['a0'][0] == '{{ env "X" }}'
    assert parsed.display['a7'][0] is parsed.display['a7'][1]

    def answer(method, url, **kw):
        if url.endswith('/api/configs'):
            return _Resp(200, {'files': [{'name': 'bomb.yml', 'content': text}]})
        return _Resp(200, {'http': [], 'tcp': [], 'udp': [], 'complete': True})
    monkeypatch.setattr(requests, 'request', answer)
    start = time.monotonic()
    r = client.get('/api/agents/a1/routes')
    assert time.monotonic() - start < 5
    assert r.status_code == 200
    assert {'good', 'gooddb'} <= _names_any(r.get_json())


def _names_any(body):
    return {a['name'] for a in body['apps']}
