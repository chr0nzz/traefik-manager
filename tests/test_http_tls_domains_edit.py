import copy
import json

import pytest
from conftest import post_form, read_config, write_config

import core.agents_store as store

DOMAINS = [{'main': 'example.com', 'sans': ['*.example.com']},
           {'main': 'example.org', 'sans': ['*.example.org', 'deep.example.org']},
           {'main': 'example.net'}]
TLS = {'certResolver': 'letsencrypt', 'domains': DOMAINS}


def _config():
    return {'http': {
        'routers': {'web': {'rule': 'Host(`web.example.com`)', 'entryPoints': ['https'],
                            'service': 'web-service', 'tls': copy.deepcopy(TLS)}},
        'services': {'web-service': {'loadBalancer': {'servers': [{'url': 'http://10.0.0.5:80'}]}}}}}


@pytest.fixture(params=['host', 'agent'])
def box(request, client, monkeypatch):
    import app as A
    if request.param == 'host':
        write_config(json.dumps(_config()))
        yield client, '', lambda: read_config()['http']['routers']
        return
    files = {'dynamic.yml': _config()}
    store.save_agents_file([{'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}])
    monkeypatch.setattr(A, '_agent_load_configs', lambda agent: copy.deepcopy(files))
    monkeypatch.setattr(A, '_agent_write_config', lambda agent, name, cfg: files.__setitem__(name, copy.deepcopy(cfg)))
    yield client, 'a1', lambda: files['dynamic.yml']['http']['routers']
    store.save_agents_file([])


def _edit(box, **extra):
    client, agent_id, routers = box
    form = dict(isEdit='true', originalId='web', serviceName='web', protocol='http', agent_id=agent_id,
                httpRule='Host(`web.example.com`)', entryPoints=['https', ''], scheme='http',
                targetIp=['10.0.0.5', '', ''], targetPort=['80', '', ''], passHostHeader='true',
                certResolver=['letsencrypt', ''], tlsWildcardMain='example.com',
                tlsWildcardSans='*.example.com')
    form.update(extra)
    r = post_form(client, '/save', **form)
    assert r.status_code < 400, r.get_data(as_text=True)
    return routers()


def test_editing_a_route_keeps_every_domain(box):
    assert _edit(box, targetPort=['81', '', ''])['web']['tls'] == TLS


def test_changing_the_first_domain_keeps_the_others(box):
    tls = _edit(box, tlsWildcardMain='example.dev', tlsWildcardSans='')['web']['tls']
    assert tls['domains'] == [{'main': 'example.dev'}] + DOMAINS[1:]


def test_renaming_keeps_every_domain(box):
    routers = _edit(box, serviceName='web2')
    assert 'web' not in routers
    assert routers['web2']['tls'] == TLS


def test_changing_the_resolver_keeps_every_domain(box):
    assert _edit(box, certResolver=['other', ''])['web']['tls'] == {**TLS, 'certResolver': 'other'}


def test_the_first_domain_typed_as_one_of_the_others_is_not_doubled(box):
    tls = _edit(box, tlsWildcardMain='example.net', tlsWildcardSans='')['web']['tls']
    assert tls['domains'] == [{'main': 'example.net'}, DOMAINS[1]]


def test_turning_the_domains_off_removes_them(box):
    assert _edit(box, tlsWildcardMain='', tlsWildcardSans='')['web']['tls'] == {'certResolver': 'letsencrypt'}


def test_turning_tls_off_removes_the_block(box):
    assert 'tls' not in _edit(box, certResolver=['__disabled__', ''])['web']


def test_a_new_route_takes_no_domains_from_an_existing_one(box):
    tls = _edit(box, isEdit='false', originalId='', serviceName='other')['other']['tls']
    assert tls['domains'] == DOMAINS[:1]


def test_a_disabled_route_keeps_every_domain(client):
    from core.settings import load_settings
    write_config(json.dumps(_config()))
    row = next(a for a in client.get('/api/routes').get_json()['apps'] if a['name'] == 'web')
    client.post(f"/api/routes/{row['id']}/toggle", json={'enable': False},
                headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    form = dict(isEdit='true', originalId=row['id'], serviceName='web', protocol='http',
                configFile=row['configFile'], httpRule=row['rule'], entryPoints=['https', ''], scheme='http',
                targetIp=['10.0.0.5', '', ''], targetPort=['81', '', ''], passHostHeader='true',
                certResolver=['letsencrypt', ''], tlsWildcardMain='example.com', tlsWildcardSans='*.example.com')
    r = post_form(client, '/save', **form)
    assert r.status_code < 400, r.get_data(as_text=True)
    snaps = list(load_settings()['disabled_routes'].values())
    assert len(snaps) == 1
    assert snaps[0]['router']['tls'] == TLS


def _clone(box, **extra):
    form = dict(isEdit='false', originalId='', cloneOf='web', serviceName='web-copy')
    form.update(extra)
    return _edit(box, **form)


def test_cloning_a_route_copies_every_domain(box):
    routers = _clone(box)
    assert routers['web-copy']['tls'] == TLS
    assert routers['web']['tls'] == TLS


def test_a_clone_with_the_domains_turned_off_has_none(box):
    assert _clone(box, tlsWildcardMain='', tlsWildcardSans='')['web-copy']['tls'] == {'certResolver': 'letsencrypt'}


def test_a_clone_of_a_missing_route_still_saves(box):
    assert _clone(box, cloneOf='gone')['web-copy']['tls']['domains'] == DOMAINS[:1]


def test_clone_of_is_ignored_on_an_edit(box):
    tls = _edit(box, cloneOf='gone')['web']['tls']
    assert tls == TLS


@pytest.mark.parametrize('kind', ['host', 'agent'])
def test_cloning_a_tcp_route_copies_domains_and_options(kind, client, monkeypatch):
    import app as A
    tls = {**TLS, 'options': 'modern'}
    cfg = {'tcp': {'routers': {'mail': {'rule': 'HostSNI(`mail.example.com`)', 'service': 'mail-service',
                                        'tls': copy.deepcopy(tls)}},
                   'services': {'mail-service': {'loadBalancer': {'servers': [{'address': '10.0.0.5:465'}]}}}}}
    files = {'dynamic.yml': cfg}
    agent_id = ''
    if kind == 'host':
        write_config(json.dumps(cfg))
    else:
        agent_id = 'a1'
        store.save_agents_file([{'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}])
        monkeypatch.setattr(A, '_agent_load_configs', lambda agent: copy.deepcopy(files))
        monkeypatch.setattr(A, '_agent_write_config',
                            lambda agent, name, c: files.__setitem__(name, copy.deepcopy(c)))
    r = post_form(client, '/save', isEdit='false', cloneOf='mail', serviceName='mail-copy', protocol='tcp',
                  agent_id=agent_id, tcpRule='HostSNI(`m2.example.com`)', entryPoints=['', 'smtps'],
                  targetIp=['', '10.0.0.5', ''], targetPort=['', '465', ''],
                  certResolver=['', 'letsencrypt'], useTls='true', tlsPassthrough='')
    assert r.status_code < 400, r.get_data(as_text=True)
    routers = (read_config() if kind == 'host' else files['dynamic.yml'])['tcp']['routers']
    store.save_agents_file([])
    assert routers['mail-copy']['tls'] == tls
    assert routers['mail']['tls'] == tls


TCP_TLS = {**TLS, 'options': 'modern'}


def _source(proto):
    if proto == 'http':
        return _config()
    return {'tcp': {'routers': {'web': {'rule': 'HostSNI(`web.example.com`)', 'service': 'web-service',
                                        'tls': copy.deepcopy(TCP_TLS)}},
                    'services': {'web-service': {'loadBalancer': {'servers': [{'address': '10.0.0.5:465'}]}}}}}


def _decoy(proto):
    cfg = _source(proto)
    cfg[proto]['routers']['web']['tls'] = {'certResolver': 'decoy', 'options': 'decoy', 'domains': [
        {'main': 'decoy.com'}, {'main': 'decoy.org'}]}
    return cfg


@pytest.fixture(params=['host', 'agent'])
def two_files(request, client, monkeypatch, tmp_path):
    import app as A
    from core import env
    names = ('dynamic.yml', 'other.yml')
    if request.param == 'host':
        paths = [str(tmp_path / n) for n in names]
        monkeypatch.setattr(env, 'CONFIG_PATHS', paths)
        monkeypatch.setattr(env, 'CONFIG_PATH', paths[0])
        monkeypatch.setattr(env, 'refresh_config_paths', lambda force=False: None)

        def put(name, cfg):
            (tmp_path / name).write_text(json.dumps(cfg))

        def get(name):
            return A.load_config(str(tmp_path / name))
        agent_id = ''
    else:
        files = {}
        agent_id = 'a1'
        put = files.__setitem__
        get = files.__getitem__
        store.save_agents_file([{'id': 'a1', 'name': 'edge', 'url': 'http://a1:8090', 'api_key': 'k'}])
        monkeypatch.setattr(A, '_agent_load_configs', lambda agent: copy.deepcopy(files))
        monkeypatch.setattr(A, '_agent_write_config',
                            lambda agent, name, c: files.__setitem__(name, copy.deepcopy(c)))
    for name in names:
        put(name, {})

    def clone(proto, **extra):
        form = dict(isEdit='false', cloneOf='web', serviceName='web-copy', protocol=proto, agent_id=agent_id,
                    configFile='other.yml', httpRule='Host(`c.example.com`)', tcpRule='HostSNI(`c.example.com`)',
                    entryPoints=['https', 'smtps'], scheme='http', targetIp=['10.0.0.5', '10.0.0.5', ''],
                    targetPort=['80', '465', ''], passHostHeader='true', certResolver=['letsencrypt', 'letsencrypt'],
                    useTls='true', tlsPassthrough='', tlsWildcardMain='example.com', tlsWildcardSans='*.example.com')
        form.update(extra)
        r = post_form(client, '/save', **form)
        assert r.status_code < 400, r.get_data(as_text=True)
        return json.loads(json.dumps(get('other.yml')))[proto]['routers']['web-copy']['tls']
    yield put, clone
    store.save_agents_file([])


@pytest.mark.parametrize('proto,want', [('http', TLS), ('tcp', TCP_TLS)])
@pytest.mark.parametrize('source', [{'cloneOfFile': 'dynamic.yml'}, {}, {'cloneOf': 'dynamic.yml::web'}])
def test_a_clone_into_another_file_copies_the_tls_settings(two_files, proto, want, source):
    put, clone = two_files
    put('dynamic.yml', _source(proto))
    assert clone(proto, **source) == want


@pytest.mark.parametrize('proto,want', [('http', TLS), ('tcp', TCP_TLS)])
def test_a_router_of_the_same_name_in_the_target_file_is_not_the_source(two_files, proto, want):
    put, clone = two_files
    put('dynamic.yml', _source(proto))
    put('other.yml', _decoy(proto))
    assert clone(proto, cloneOfFile='dynamic.yml') == want


def test_the_file_in_the_route_id_wins_over_clone_of_file(two_files):
    put, clone = two_files
    put('dynamic.yml', _source('tcp'))
    put('other.yml', _decoy('tcp'))
    assert clone('tcp', cloneOf='dynamic.yml::web', cloneOfFile='other.yml') == TCP_TLS


def test_a_source_file_that_does_not_exist_still_saves(two_files):
    put, clone = two_files
    put('dynamic.yml', _source('http'))
    assert clone('http', cloneOfFile='gone.yml')['domains'] == DOMAINS[:1]


def test_cloning_a_disabled_route_copies_every_domain(client):
    write_config(json.dumps(_config()))
    row = next(a for a in client.get('/api/routes').get_json()['apps'] if a['name'] == 'web')
    client.post(f"/api/routes/{row['id']}/toggle", json={'enable': False},
                headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    r = post_form(client, '/save', isEdit='false', cloneOf=row['id'], serviceName='web-copy', protocol='http',
                  httpRule='Host(`c.example.com`)', entryPoints=['https', ''], scheme='http',
                  targetIp=['10.0.0.5', '', ''], targetPort=['81', '', ''], passHostHeader='true',
                  certResolver=['letsencrypt', ''], tlsWildcardMain='example.com', tlsWildcardSans='*.example.com')
    assert r.status_code < 400, r.get_data(as_text=True)
    assert read_config()['http']['routers']['web-copy']['tls'] == TLS


def test_the_form_sends_where_a_clone_came_from():
    import os
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    html = open(os.path.join(root, 'templates/modals/route_modal.html'), encoding='utf-8').read()
    js = open(os.path.join(root, 'static/js/routes.js'), encoding='utf-8').read()
    assert 'name="cloneOf" id="cloneOf"' in html
    clone = js[js.index('async function cloneRoute('):js.index('let _routeMenuCard')]
    assert 'name="cloneOfFile" id="cloneOfFile"' in html
    assert "getElementById('cloneOf').value = app.id" in clone
    assert "getElementById('cloneOfFile').value = app.configFile || ''" in clone
    assert clone.index('_resetRouteForm()') < clone.index("getElementById('cloneOfFile')")
    assert clone.index('_resetRouteForm()') < clone.index("getElementById('cloneOf')")
    for name in ('function _resetRouteForm(', 'async function handleEdit('):
        body = js[js.index(name):]
        body = body[:body.index('\n}\n')]
        assert "getElementById('cloneOf').value = ''" in body, name
        assert "getElementById('cloneOfFile').value = ''" in body, name
