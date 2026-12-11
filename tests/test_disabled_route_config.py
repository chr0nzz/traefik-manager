import copy
import json
import os
import shutil
import subprocess

import pytest
from conftest import DYNAMIC_PATH, post_form, read_config, write_config

import core.agents_store as store
import core.settings as settings_mod

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
HDR = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}

CONFIG = """
http:
  routers:
    web:
      rule: Host(`web.example.com`)
      entryPoints: [websecure]
      service: web-service
      priority: 42
      observability:
        accessLogs: false
      tls:
        certResolver: letsencrypt
        options: modern
        domains:
          - main: example.com
            sans: ['*.example.com']
  services:
    web-service:
      loadBalancer:
        servers:
          - url: http://10.0.0.1:80
          - url: http://10.0.0.2:80
        responseForwarding:
          flushInterval: 100ms
        sticky:
          cookie:
            name: lb
        healthCheck:
          path: /health
        serversTransport: web-transport
  serversTransports:
    web-transport:
      insecureSkipVerify: true
      serverName: backend.example.com
tcp:
  routers:
    db:
      rule: HostSNI(`db.example.com`)
      entryPoints: [postgres]
      service: db-service
      tls:
        passthrough: true
    mail:
      rule: HostSNI(`mail.example.com`)
      entryPoints: [smtps]
      service: mail-service
      tls:
        certResolver: letsencrypt
  services:
    db-service:
      loadBalancer:
        servers:
          - address: 10.0.0.3:5432
          - address: 10.0.0.4:5432
    mail-service:
      loadBalancer:
        servers:
          - address: 10.0.0.5:465
udp:
  routers:
    dns:
      entryPoints: [dns]
      service: dns-service
  services:
    dns-service:
      loadBalancer:
        servers:
          - address: 10.0.0.6:53
          - address: 10.0.0.7:53
"""


class _Host:
    agent_id = ''

    def __init__(self, client):
        self.client = client
        write_config(CONFIG)

    def config(self):
        return json.loads(json.dumps(read_config(), default=str))

    def rows(self):
        return self.client.get('/api/routes').get_json()['apps']


class _Agent(_Host):
    agent_id = 'a1'

    def __init__(self, client, monkeypatch):
        import app as A
        self.client = client
        write_config(CONFIG)
        self.files = {'dynamic.yml': json.loads(json.dumps(read_config(), default=str))}
        write_config('http:\n  routers: {}\n')
        store.save_agents_file([{'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}])
        monkeypatch.setattr(A, '_agent_load_configs', lambda agent: copy.deepcopy(self.files))
        monkeypatch.setattr(A, '_agent_parsed_configs', self._parsed)
        monkeypatch.setattr(A, '_agent_write_config', self._write)
        monkeypatch.setattr(A, '_agent_request', self._down)

    def _parsed(self, agent):
        from io import StringIO
        from core import config as cfg_mod
        out = []
        for name, cfg in copy.deepcopy(self.files).items():
            stream = StringIO()
            cfg_mod.yaml.dump(cfg, stream)
            out.append(cfg_mod.parse_config_text(name, stream.getvalue()))
        return out

    def _write(self, agent, name, cfg):
        self.files[name] = json.loads(json.dumps(cfg, default=str))

    def _down(self, *args, **kwargs):
        raise OSError('no agent')

    def config(self):
        return copy.deepcopy(self.files['dynamic.yml'])

    def rows(self):
        return self.client.get('/api/agents/a1/routes').get_json()['apps']


@pytest.fixture(params=['host', 'agent'])
def box(request, client, monkeypatch):
    yield _Host(client) if request.param == 'host' else _Agent(client, monkeypatch)
    store.save_agents_file([])


def _row(box, name):
    return next(a for a in box.rows() if a['name'] == name)


def _toggle(box, rid, enable):
    body = {'enable': enable, 'csrf_token': 'testtoken'}
    if box.agent_id:
        body['agent_id'] = box.agent_id
    r = box.client.post(f'/api/routes/{rid}/toggle', json=body, headers=HDR)
    assert r.status_code < 400, r.get_data(as_text=True)


def _resolver(row):
    if not row['tls']:
        return '__disabled__'
    return row.get('certResolver') or '__none__'


def _backends(row):
    servers = []
    for s in row['servers']:
        scheme, _, rest = s.rpartition('://')
        host, _, port = rest.rpartition(':')
        servers.append({'scheme': scheme or 'http', 'host': host, 'port': port})
    sticky = row.get('sticky') or {}
    hc = row.get('healthCheck') or {}
    return json.dumps({
        'servers': servers,
        'sticky': {'enabled': row.get('stickyEnabled', False), 'cookieName': sticky.get('name', '')},
        'healthCheck': {'enabled': bool(hc), 'path': hc.get('path', '')},
        'priority': row.get('priority') or ''})


def _edit(box, row, **extra):
    proto = row['protocol']
    idx = {'http': 0, 'tcp': 1, 'udp': 2}[proto]
    ips, ports = ['', '', ''], ['', '', '']
    first = json.loads(_backends(row))['servers'][0]
    ips[idx], ports[idx] = first['host'], first['port']
    form = dict(isEdit='true', originalId=row['id'], originalName=row['name'], serviceName=row['name'],
                protocol=proto, configFile=row['configFile'], targetIp=ips, targetPort=ports,
                scheme=first['scheme'], agent_id=box.agent_id)
    if proto == 'http':
        domains = row['tlsDomains']
        form.update(httpRule=row['rule'], entryPoints=[','.join(row['entryPoints']), ''],
                    certResolver=[_resolver(row), ''], middlewares=','.join(row['middlewares']),
                    passHostHeader='true' if row['passHostHeader'] else 'false',
                    insecureSkipVerify='true' if row['insecureSkipVerify'] else 'false',
                    backendServerName=row['serverName'], tlsOptionsProfile=row['tlsOptionsProfile'],
                    tlsWildcardMain=domains[0]['main'] if domains else '',
                    tlsWildcardSans='\n'.join(domains[0].get('sans', [])) if domains else '',
                    backendsJsonHttp=_backends(row))
    elif proto == 'tcp':
        tls = row['tls'] if isinstance(row['tls'], dict) else None
        form.update(tcpRule=row['rule'], entryPoints=['', ','.join(row['entryPoints'])],
                    certResolver=['', _resolver(row)], useTls='true' if tls is not None else 'false',
                    tlsPassthrough='true' if tls and tls.get('passthrough') else 'false',
                    backendsJsonTcp=_backends(row))
    else:
        form.update(udpEntryPoint=row['entryPoints'][0], backendsJsonUdp=_backends(row))
    form.update(extra)
    r = post_form(box.client, '/save', **form)
    assert r.status_code < 400, r.get_data(as_text=True)


LIVE_ONLY = {'id', 'enabled', 'entrypointMiddlewares'}


@pytest.mark.parametrize('name', ['web', 'db', 'mail', 'dns'])
def test_a_disabled_row_matches_the_enabled_row(box, name):
    before = _row(box, name)
    _toggle(box, before['id'], False)
    after = _row(box, name)
    assert after['enabled'] is False
    assert {k: v for k, v in after.items() if k not in LIVE_ONLY} \
        == {k: v for k, v in before.items() if k not in LIVE_ONLY}


def test_a_disabled_route_reports_its_resolver(box):
    _toggle(box, _row(box, 'web')['id'], False)
    row = _row(box, 'web')
    assert row['tls'] is True
    assert row['certResolver'] == 'letsencrypt'
    assert row['tlsOptionsProfile'] == 'modern'


def test_empty_tls_still_reads_as_on(box):
    _toggle(box, _row(box, 'web')['id'], False)
    saved = settings_mod.load_settings()['disabled_routes']
    for snap in saved.values():
        snap['router']['tls'] = {}
    settings_mod.update_settings(disabled_routes=saved)
    row = _row(box, 'web')
    assert row['tls'] is True
    assert row['certResolver'] == ''


@pytest.mark.parametrize('name,proto', [('web', 'http'), ('db', 'tcp'), ('mail', 'tcp'), ('dns', 'udp')])
def test_editing_a_disabled_route_then_enabling_it_changes_nothing_else(box, name, proto):
    before = box.config()
    _toggle(box, _row(box, name)['id'], False)
    _edit(box, _row(box, name))
    assert name not in ((box.config().get(proto) or {}).get('routers') or {})
    _toggle(box, _row(box, name)['id'], True)
    got = box.config()
    for section in ('http', 'tcp', 'udp'):
        for part in ('routers', 'services'):
            assert (got.get(section) or {}).get(part) == (before.get(section) or {}).get(part)


def test_an_edit_changes_only_what_was_edited(box):
    before = box.config()
    _toggle(box, _row(box, 'web')['id'], False)
    _edit(box, _row(box, 'web'), httpRule='Host(`new.example.com`)')
    _toggle(box, _row(box, 'web')['id'], True)
    want = before['http']['routers']['web']
    want['rule'] = 'Host(`new.example.com`)'
    assert box.config()['http']['routers']['web'] == want
    assert box.config()['http']['services'] == before['http']['services']


def test_renaming_a_disabled_route_leaves_nothing_behind(box):
    _toggle(box, _row(box, 'web')['id'], False)
    _edit(box, _row(box, 'web'), serviceName='site')
    assert not [k for k in settings_mod.load_settings()['disabled_routes'] if k.endswith('web')]
    http = box.config().get('http') or {}
    assert not http.get('routers') and not http.get('services')
    row = _row(box, 'site')
    assert row['enabled'] is False
    assert row['certResolver'] == 'letsencrypt'
    assert len(row['servers']) == 2


def test_changing_the_protocol_does_not_enable_the_old_router(box):
    _toggle(box, _row(box, 'web')['id'], False)
    row = _row(box, 'web')
    _edit(box, row, protocol='tcp', tcpRule='HostSNI(`web.example.com`)',
          targetIp=['', '10.0.0.8', ''], targetPort=['', '443', ''], useTls='false')
    cfg = box.config()
    assert 'web' not in ((cfg.get('http') or {}).get('routers') or {})
    assert 'web-service' not in ((cfg.get('http') or {}).get('services') or {})
    assert 'web' not in cfg['tcp']['routers']


def test_a_service_in_use_by_another_route_stays_in_the_file(box):
    cfg = box.config()
    cfg['http']['routers']['alias'] = {'rule': 'Host(`alias.example.com`)', 'service': 'web-service'}
    if box.agent_id:
        box.files['dynamic.yml'] = cfg
    else:
        DYNAMIC_PATH.write_text(json.dumps(cfg))
    _toggle(box, _row(box, 'web')['id'], False)
    _edit(box, _row(box, 'web'))
    assert box.config()['http']['services']['web-service'] == cfg['http']['services']['web-service']


def test_a_service_not_named_after_its_route_survives_an_edit(box):
    cfg = box.config()
    cfg['http']['services']['pool'] = cfg['http']['services'].pop('web-service')
    cfg['http']['routers']['web']['service'] = 'pool'
    if box.agent_id:
        box.files['dynamic.yml'] = copy.deepcopy(cfg)
    else:
        DYNAMIC_PATH.write_text(json.dumps(cfg))
    for extra in ({}, {'serviceRef': 'pool'}):
        _toggle(box, _row(box, 'web')['id'], False)
        _edit(box, _row(box, 'web'), **extra)
        _toggle(box, _row(box, 'web')['id'], True)
        got = box.config()['http']
        assert got['routers']['web']['service'] == 'pool'
        assert got['services']['pool']['loadBalancer']['servers'] \
            == cfg['http']['services']['pool']['loadBalancer']['servers']


def test_the_owned_headers_preset_is_reported_while_disabled(box):
    key = 'agent_a1::web-headers' if box.agent_id else 'web-headers'
    settings_mod.update_settings(managed_middlewares={key: {'kind': 'route-headers', 'route': 'web'}})
    cfg = box.config()
    cfg['http']['middlewares'] = {'web-headers': {'headers': {'frameDeny': True}}}
    if box.agent_id:
        box.files['dynamic.yml'] = cfg
    else:
        DYNAMIC_PATH.write_text(json.dumps(cfg))
    want = _row(box, 'web')['headersPreset']
    _toggle(box, _row(box, 'web')['id'], False)
    assert want['owned'] is True
    assert _row(box, 'web')['headersPreset'] == want


@pytest.mark.skipif(not shutil.which('node'), reason='node is not installed')
def test_the_web_route_detail_uses_the_saved_tls():
    r = subprocess.run(['node', os.path.join(ROOT, 'scripts', 'test_disabled_route_detail.mjs')],
                       capture_output=True, text=True, timeout=60)
    assert r.returncode == 0, r.stdout + r.stderr
