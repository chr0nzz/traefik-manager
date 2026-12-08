import builtins
import json
import threading
import time

import pytest
import requests

import app as A
import core.agents_store as store
from core import config as cfg_mod
from core import env
from core import routes_build as rb
from core import settings as settings_mod
from core import traefik as traefik_mod

DELAY = 0.3
AGENT = {'id': 'a1', 'name': 'A', 'url': 'http://agent.invalid:5000', 'api_key': 'k'}


def _file(i, tls=True):
    tls_block = "      tls:\n        certResolver: le\n" if tls else ""
    return (
        "http:\n  routers:\n"
        f"    web{i}:\n      rule: Host(`web{i}.example.com`)\n      service: svc{i}\n{tls_block}"
        f"    plain{i}:\n      rule: Host(`plain{i}.example.com`)\n      service: comp{i}\n"
        "  services:\n"
        f"    svc{i}:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.{i}:80\n"
        f"    comp{i}:\n      weighted:\n        services:\n          - name: svc{i}\n            weight: 2\n"
        "  middlewares:\n"
        f"    web{i}-headers:\n      headers:\n        frameDeny: true\n"
        "tcp:\n  routers:\n"
        f"    db{i}:\n      rule: HostSNI(`db{i}.example.com`)\n      service: dbsvc{i}\n"
        "  services:\n"
        f"    dbsvc{i}:\n      loadBalancer:\n        servers:\n          - address: 10.0.1.{i}:5432\n"
    )


@pytest.fixture
def files(tmp_path, monkeypatch):
    paths = []
    for i in range(6):
        p = tmp_path / f'f{i}.yml'
        p.write_text(_file(i))
        paths.append(str(p))
    saved = list(env.CONFIG_PATHS)
    env.CONFIG_PATHS[:] = paths
    monkeypatch.setattr(env, 'MULTI_CONFIG', True)
    monkeypatch.setattr(traefik_mod, 'traefik_api_get_all', lambda path, complete=None: [])
    ledger = {f'svc::comp{i}': {'kind': 'composite-service', 'type': 'weighted', 'children': [f'svc{i}'],
                                'file': f'f{i}.yml'} for i in range(6)}
    ledger['web1-headers'] = {'file': 'f1.yml'}
    A.update_settings(managed_middlewares=ledger, disabled_routes={
        'f0.yml::off': {'protocol': 'http', 'router': {'rule': 'Host(`off.example.com`)', 'service': 'svc0'},
                        'service': None, 'configFile': 'f0.yml', 'serviceConfigFile': 'f0.yml'}})
    yield paths
    env.CONFIG_PATHS[:] = saved


def _legacy_routes():
    apps, middlewares = rb._build_all_apps(include_external=False, live_tls=True)
    return {'apps': apps, 'middlewares': middlewares,
            'configErrors': cfg_mod._get_config_parse_errors(),
            'services': A._collect_file_services(cfg_mod.load_config(p) for p in env.CONFIG_PATHS)}


def _legacy_routes_all():
    apps, middlewares = rb._build_all_apps(include_external=True, include_internal=True)
    return {'apps': apps, 'middlewares': middlewares,
            'services': A._collect_file_services(cfg_mod.load_config(p) for p in env.CONFIG_PATHS),
            'configErrors': cfg_mod._get_config_parse_errors()}


def _same(client, path, legacy):
    expected = json.loads(A.app.json.dumps(legacy()))
    r = client.get(path)
    assert r.status_code == 200
    assert r.get_json() == expected


def _reported(client, path):
    r = client.get(path)
    assert r.status_code == 200
    assert [e['file'] for e in r.get_json()['configErrors']] == ['f2.yml']


def test_routes_parse_each_config_file_once(client, files, monkeypatch):
    opened = {p: 0 for p in files}
    real_open = builtins.open

    def counting_open(file, *args, **kwargs):
        if file in opened:
            opened[file] += 1
        return real_open(file, *args, **kwargs)

    monkeypatch.setattr(builtins, 'open', counting_open)
    r = client.get('/api/routes')
    assert r.status_code == 200
    assert len(r.get_json()['apps']) == 19
    assert opened == {p: 1 for p in files}


def test_routes_read_the_ownership_ledger_once(client, files, monkeypatch):
    calls = []
    real = settings_mod.load_settings
    monkeypatch.setattr(settings_mod, 'load_settings', lambda *a, **kw: calls.append(1) or real(*a, **kw))
    assert client.get('/api/routes').status_code == 200
    http_routes = 2 * len(files) + 1
    assert len(calls) < http_routes


@pytest.mark.parametrize('case', ['plain', 'no_tls', 'template', 'broken', 'duplicate', 'empty', 'missing',
                                  'services_list', 'bad_section'])
def test_routes_match_the_previous_response(client, files, monkeypatch, case):
    lists = {'http': [{'name': 'web2@file', 'rule': 'Host(`live.example.com`)', 'tls': {'options': 'modern@file'}}],
             'tcp': [{'name': 'db3@file', 'rule': 'x', 'tls': {}}],
             'udp': []}
    monkeypatch.setattr(traefik_mod, 'traefik_api_get_all',
                        lambda path, complete=None: lists.get(path.split('/')[2], []) if 'routers' in path else [])
    target = files[2]
    edits = {
        'plain': lambda t: t,
        'no_tls': lambda t: _file(2, tls=False),
        'template': lambda t: t.replace('Host(`web2.example.com`)', 'Host(`{{ env "X" }}.example.com`)'),
        'broken': lambda t: 'http: [\n  bad',
        'duplicate': lambda t: t.replace('    plain2:', '    web2:'),
        'empty': lambda t: '',
        'services_list': lambda t: 'http:\n  services: [a, b]\n',
        'bad_section': lambda t: 'http: [a]\n',
    }
    if case == 'missing':
        import os
        os.unlink(target)
    else:
        with open(target) as f:
            text = edits[case](f.read())
        with open(target, 'w') as f:
            f.write(text)
    for path, legacy in (('/api/routes', _legacy_routes), ('/api/routes/all', _legacy_routes_all)):
        if case in ('broken', 'duplicate', 'services_list', 'bad_section'):
            _reported(client, path)
        else:
            _same(client, path, legacy)


def test_routes_report_the_same_parse_errors_as_before(files):
    texts = ['http: [\n  bad', 'a: b\na: c\n', 'http:\n  routers:\n    x: {rule: "unterminated\n',
             '\t- tab', 'key: "{{ .Value }}"\nother: [', 'k: &a 1\nj: *b\n', 'ok: 1\n']
    for text in texts:
        with open(files[0], 'w') as f:
            f.write(text)
        parsed = [cfg_mod.parse_config_file(p) for p in env.CONFIG_PATHS]
        assert cfg_mod.parse_errors_from(parsed) == cfg_mod._get_config_parse_errors(), text
        assert parsed[0].display == cfg_mod._load_config_display(files[0]), text


def test_live_router_lists_are_fetched_once_and_concurrently(client, files, monkeypatch):
    with open(files[0], 'w') as f:
        f.write(_file(0, tls=False))
    calls = []
    lock = threading.Lock()
    active = [0, 0]

    def slow(path, complete=None):
        with lock:
            calls.append(path)
            active[0] += 1
            active[1] = max(active[1], active[0])
        time.sleep(DELAY)
        with lock:
            active[0] -= 1
        return []

    monkeypatch.setattr(traefik_mod, 'traefik_api_get_all', slow)
    start = time.monotonic()
    assert client.get('/api/routes').status_code == 200
    took = time.monotonic() - start
    assert sorted(calls) == ['/api/http/routers', '/api/tcp/routers']
    assert active[1] == 2
    assert took < 2 * DELAY


class _Resp:
    def __init__(self, status, payload):
        self.status_code = status
        self.ok = status < 400
        self._payload = payload
        self.headers = {}
        self.text = json.dumps(payload) if not isinstance(payload, Exception) else 'not json'

    def json(self):
        if isinstance(self._payload, Exception):
            raise self._payload
        return self._payload

    def raise_for_status(self):
        if self.status_code >= 400:
            raise requests.exceptions.HTTPError(f'{self.status_code} Error')


class _FakeAgent:
    def __init__(self, mode='ok', delay=0.0):
        self.mode = mode
        self.delay = delay
        self.calls = []
        self.lock = threading.Lock()
        self.active = 0
        self.peak = 0

    def __call__(self, method, url, **kw):
        with self.lock:
            self.calls.append((method, url, kw.get('allow_redirects'), kw.get('timeout'),
                               (kw.get('headers') or {}).get('X-Api-Key')))
            self.active += 1
            self.peak = max(self.peak, self.active)
        try:
            if self.delay:
                time.sleep(self.delay)
            return self._answer(url)
        finally:
            with self.lock:
                self.active -= 1

    def _answer(self, url):
        mode = self.mode
        if mode == 'offline':
            raise requests.exceptions.ConnectionError('Connection refused')
        if mode == 'traefik_timeout' and '/api/traefik/' in url:
            raise requests.exceptions.ReadTimeout('timed out')
        if mode == 'configs_timeout' and url.endswith('/api/configs'):
            raise requests.exceptions.ReadTimeout('timed out')
        if mode == 'redirect':
            return _Resp(302, {})
        if url.endswith('/api/configs'):
            if mode == 'configs_500':
                return _Resp(500, {})
            return _Resp(200, {'files': [{'name': f'f{i}.yml', 'content': _file(i, tls=i % 2 == 0)}
                                         for i in range(4)]})
        if url.endswith('/api/traefik/routers'):
            if mode == 'traefik502':
                return _Resp(502, {'error': 'traefik unavailable at http://t:8080: refused'})
            if mode == 'incomplete':
                return _Resp(200, {'http': [], 'tcp': [], 'udp': [], 'complete': False, 'tcp_error': 'tcp down'})
            return _Resp(200, {'http': [{'name': 'plain1@file', 'rule': 'x', 'tls': {'options': 'modern@file'}}],
                               'tcp': [], 'udp': [], 'complete': True})
        if url.endswith('/api/traefik/services'):
            if mode == 'services_bad':
                return _Resp(200, ValueError('bad json'))
            return _Resp(200, {'http': [{'name': 'x@docker', 'loadBalancer': {'servers': [{'url': 'http://1.2.3.4'}]}}],
                               'tcp': [], 'udp': []})
        return _Resp(404, {})


@pytest.fixture
def agent():
    store.save_agents_file([AGENT])
    yield
    store.save_agents_file([])


def test_agent_route_requests_run_concurrently(client, agent, monkeypatch):
    fake = _FakeAgent(delay=DELAY)
    monkeypatch.setattr(requests, 'request', fake)
    start = time.monotonic()
    r = client.get('/api/agents/a1/routes')
    took = time.monotonic() - start
    assert r.status_code == 200
    assert len(fake.calls) == 3
    assert fake.peak == 3
    assert took < 2 * DELAY


def test_agent_route_requests_keep_their_guards(client, agent, monkeypatch):
    fake = _FakeAgent()
    monkeypatch.setattr(requests, 'request', fake)
    assert client.get('/api/agents/a1/routes').status_code == 200
    assert sorted(c[1] for c in fake.calls) == ['http://agent.invalid:5000/api/configs',
                                                'http://agent.invalid:5000/api/traefik/routers',
                                                'http://agent.invalid:5000/api/traefik/services']
    assert {(c[0], c[2], c[3], c[4]) for c in fake.calls} == {('GET', False, 15, 'k')}


def test_agent_route_requests_need_a_session(anon_client, agent, monkeypatch):
    fake = _FakeAgent()
    monkeypatch.setattr(requests, 'request', fake)
    r = anon_client.get('/api/agents/a1/routes')
    assert r.status_code in (401, 302)
    assert fake.calls == []


class _InlinePool:
    def __init__(self, max_workers=None):
        pass

    def submit(self, fn, *args):
        from concurrent.futures import Future
        fut = Future()
        try:
            fut.set_result(fn(*args))
        except BaseException as e:
            fut.set_exception(e)
        return fut

    def shutdown(self, wait=True, cancel_futures=False):
        pass


def _agent_answer(client, monkeypatch, mode, inline):
    monkeypatch.setattr(requests, 'request', _FakeAgent(mode))
    if inline:
        monkeypatch.setattr(A, 'ThreadPoolExecutor', _InlinePool, raising=False)
    r = client.get('/api/agents/a1/routes')
    return r.status_code, r.get_json()


EXPECTED_AGENT = {
    'ok': (200, []),
    'offline': (502, None),
    'traefik_timeout': (200, ['timed out waiting for a response']),
    'configs_timeout': (504, None),
    'configs_500': (500, None),
    'redirect': (502, None),
    'traefik502': (200, ['traefik unavailable at http://t:8080: refused']),
    'incomplete': (200, ['tcp down']),
    'services_bad': (200, ['bad json']),
}


@pytest.mark.parametrize('mode', sorted(EXPECTED_AGENT))
def test_agent_routes_answer_as_before(client, agent, monkeypatch, mode):
    status, body = _agent_answer(client, monkeypatch, mode, inline=False)
    want_status, want_errors = EXPECTED_AGENT[mode]
    assert status == want_status
    if want_errors is None:
        assert set(body) == {'error'}
    else:
        assert [e['error'] for e in body['configErrors']] == want_errors
        assert len(body['apps']) == 12
    with monkeypatch.context() as m:
        assert _agent_answer(client, m, mode, inline=True) == (status, body)
