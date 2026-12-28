import copy
import json

import pytest
from conftest import post_form

import core.agents_store as store
import core.settings as settings_mod

SOURCE = '''http:
  routers:
    web:
      rule: Host(`web.example.com`)
      entryPoints:
        - https
      service: web-service
      middlewares:
        - web-headers
  services:
    web-service:
      loadBalancer:
        servers:
          - url: https://10.0.0.5:443
        serversTransport: web-transport
  middlewares:
    web-headers:
      headers:
        frameDeny: true
  serversTransports:
    web-transport:
      insecureSkipVerify: true
'''

TARGET = '''http:
  routers:
    keep:
      rule: Host(`keep.example.com`)
      service: keep-service
  services:
    keep-service:
      loadBalancer:
        servers:
          - url: http://10.0.0.9:80
'''

LEDGER = {'web-headers': {'kind': 'route-headers', 'route': 'web'},
          'tp::web-transport': {'kind': 'route-transport', 'route': 'web'}}


def _agent_ledger():
    return {f'agent_a1::{k}': v for k, v in LEDGER.items()}


@pytest.fixture(params=['multi', 'dir', 'agent'])
def box(request, client, monkeypatch, tmp_path):
    import app as A
    from core import env
    mode = request.param
    writes = []
    if mode == 'agent':
        from core import config as C
        files = {'a.yml': C.yaml.load(SOURCE), 'b.yml': C.yaml.load(TARGET)}
        store.save_agents_file([{'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}])
        monkeypatch.setattr(A, '_agent_load_configs', lambda agent: copy.deepcopy(files))

        def _write(agent, name, cfg):
            writes.append(name)
            files[name] = copy.deepcopy(cfg)
        monkeypatch.setattr(A, '_agent_write_config', _write)
        monkeypatch.setattr(A, '_git_push_agent_if_enabled', lambda *a, **k: None)
        settings_mod.update_settings(managed_middlewares=_agent_ledger(), disabled_routes={})

        def snapshot():
            return json.dumps(files, sort_keys=True, default=str)

        def put(name, text):
            files[name] = C.yaml.load(text)

        def get(name):
            return files[name]
        yield client, 'a1', snapshot, writes, mode, put, get
        store.save_agents_file([])
    else:
        a, b = tmp_path / 'a.yml', tmp_path / 'b.yml'
        a.write_text(SOURCE)
        b.write_text(TARGET)
        paths = [str(a), str(b)]
        monkeypatch.setattr(env, 'CONFIG_PATHS', paths)
        monkeypatch.setattr(env, 'CONFIG_PATH', paths[0])
        monkeypatch.setattr(env, 'MULTI_CONFIG', True)
        monkeypatch.setattr(env, 'refresh_config_paths', lambda: None)
        if mode == 'dir':
            monkeypatch.setattr(env, 'ACTIVE_CONFIG_DIR', str(tmp_path))
            monkeypatch.setattr(A, 'ACTIVE_CONFIG_DIR', str(tmp_path))
        monkeypatch.setattr(A, '_git_push_if_enabled', lambda *a, **k: None)
        settings_mod.update_settings(managed_middlewares=dict(LEDGER), disabled_routes={})

        def snapshot():
            return a.read_text() + '\n---\n' + b.read_text()

        def put(name, text):
            (tmp_path / name).write_text(text)

        def get(name):
            return A.load_config(str(tmp_path / name))
        yield client, '', snapshot, writes, mode, put, get
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})


def _move(box, **extra):
    client, agent_id = box[0], box[1]
    form = dict(isEdit='true', originalId='a.yml::web', configFile='b.yml', serviceName='web',
                protocol='http', agent_id=agent_id, httpRule='Host(`web.example.com`)',
                entryPoints=['https', ''], scheme='https', targetIp=['10.0.0.5', '', ''],
                targetPort=['443', '', ''], passHostHeader='true', certResolver=['__disabled__', ''],
                insecureSkipVerify='true', headersPresetPresent='true', headersPresetEnabled='true',
                headersFrameDeny='true')
    form.update(extra)
    return post_form(client, '/save', **form)


def _children(kind, *rows):
    return json.dumps({'compositeType': kind, 'children': list(rows)})


def _manual(addr):
    return {'kind': 'manual', 'address': addr, 'scheme': 'http', 'weight': 1, 'percent': 0}


BAD = {
    'server-name': ({'backendServerName': 'not a host!'}, 'Backend server name must be a hostname'),
    'timeout': ({'routerReadTimeout': 'soon'}, 'Invalid duration for readTimeout'),
    'failover': ({'backendsJsonHttp': _children('failover', _manual('10.0.0.1:80'), _manual('10.0.0.2:80'),
                                                _manual('10.0.0.3:80'))}, 'Failover takes two backends'),
    'cycle': ({'backendsJsonHttp': _children('weighted', _manual('10.0.0.1:80'),
                                             {'kind': 'service', 'name': 'web-service', 'weight': 1,
                                              'percent': 0})}, 'cannot use itself as a backend'),
}


@pytest.mark.parametrize('case', sorted(BAD))
def test_a_refused_move_changes_nothing(box, case):
    client, agent_id, snapshot, writes, mode = box[:5]
    before = snapshot()
    ledger = dict(settings_mod.load_settings().get('managed_middlewares') or {})
    extra, message = BAD[case]
    r = _move(box, **extra)
    assert r.status_code == 400, (r.status_code, r.get_data(as_text=True)[:300])
    assert message in (r.get_json() or {}).get('message', ''), r.get_json()
    assert snapshot() == before
    assert writes == []
    assert (settings_mod.load_settings().get('managed_middlewares') or {}) == ledger
    assert not settings_mod.load_settings().get('disabled_routes')


def test_a_valid_move_still_moves_the_route(box):
    client, agent_id, snapshot, writes, mode = box[:5]
    r = _move(box)
    assert r.status_code < 400, r.get_data(as_text=True)[:300]
    if mode == 'agent':
        assert writes == ['b.yml', 'a.yml'], writes


SAME_NAME = '''http:
  routers:
    web:
      rule: Host(`old.example.com`)
      service: common
    keep:
      rule: Host(`keep.example.com`)
      service: keep-service
  services:
    keep-service:
      loadBalancer:
        servers:
          - url: http://10.0.0.9:80
    common:
      loadBalancer:
        servers:
          - url: http://10.0.0.7:80
'''


def test_a_move_onto_a_same_named_route_frees_the_service_only_it_used(box):
    put, get = box[5], box[6]
    put('a.yml', 'http:\n  routers:\n    web:\n      rule: Host(`web.example.com`)\n      service: common\n')
    put('b.yml', SAME_NAME)
    settings_mod.update_settings(managed_middlewares={})
    r = _move(box, serviceRef='keep-service', headersPresetPresent='', headersPresetEnabled='',
              insecureSkipVerify='', scheme='http', targetPort=['80', '', ''])
    assert r.status_code < 400, r.get_data(as_text=True)[:300]
    services = get('b.yml')['http']['services']
    assert 'common' not in services and 'keep-service' in services, services
    assert get('b.yml')['http']['routers']['web']['service'] == 'keep-service'
    assert not (get('a.yml').get('http') or {}).get('routers')


def test_a_failed_target_write_keeps_the_source_file(box, monkeypatch):
    import app as A
    client, agent_id, snapshot, writes, mode = box[:5]
    get = box[6]
    if mode == 'agent':
        real = A._agent_write_config

        def _refuse(agent, name, cfg):
            if name == 'b.yml':
                raise RuntimeError('agent refused the write')
            return real(agent, name, cfg)
        monkeypatch.setattr(A, '_agent_write_config', _refuse)
    else:
        real = A._cfg.write_config_text

        def _refuse(content, path):
            if str(path).endswith('b.yml'):
                raise OSError('disk full')
            return real(content, path)
        monkeypatch.setattr(A._cfg, 'write_config_text', _refuse)
    r = _move(box)
    assert r.status_code >= 500 or r.status_code == 302, r.status_code
    assert 'web' in (get('a.yml').get('http') or {}).get('routers', {}), get('a.yml')
