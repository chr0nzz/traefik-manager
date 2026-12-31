import json
import os
import shutil
import subprocess

import pytest
from conftest import DYNAMIC_PATH, SETTINGS_PATH, post_form, post_json
from ruamel.yaml import YAML

import core.env as env_mod
import core.settings as settings_mod

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
TYPES = ('http', 'tcp', 'udp')
RULE = {'http': {'rule': 'Host(`web.example.com`)'}, 'tcp': {'rule': 'HostSNI(`*`)'}, 'udp': {}}
TWINS = [(proto, types, separate) for types in (('http', 'tcp'), ('http', 'udp'), ('tcp', 'udp'), TYPES)
         for separate in (False, True) for proto in types]


def section(proto, service='web', address='10.0.0.1'):
    server = {'url': f'http://{address}:80'} if proto == 'http' else {'address': f'{address}:53'}
    return {'routers': {'web': {**RULE[proto], 'entryPoints': [proto], 'service': service}},
            'services': {service: {'loadBalancer': {'servers': [server]}}}}


def twins(types, separate):
    return {t: section(t, f'web-{t}' if separate else 'web') for t in types}


def saved(proto):
    made = section(proto, f'kept-{proto}')
    return {'protocol': proto, 'router': made['routers']['web'], 'service': made['services'][f'kept-{proto}'], 'configFile': 'dynamic.yml'}


class Reply:
    status_code, ok, text, more = 200, True, '', {}

    def __init__(self, files):
        self.files = files

    def json(self):
        return {'files': [{'name': n, 'content': c} for n, c in self.files.items()], 'ok': True, 'single': False, **self.more}

    def raise_for_status(self):
        return None


@pytest.fixture(params=['host', 'agent'])
def place(request, client, app_module, monkeypatch):
    agent = request.param == 'agent'
    other = DYNAMIC_PATH.parent / 'other.yml'
    paths = {'dynamic.yml': DYNAMIC_PATH, 'other.yml': other}
    files = {'dynamic.yml': '', 'other.yml': ''}

    def ask(agent, method, path, **kwargs):
        if method == 'POST' and path == '/api/configs':
            files[kwargs['json']['name']] = kwargs['json']['content']
        return Reply(files)

    monkeypatch.setattr(app_module, '_agent_by_id', lambda i: {'id': i, 'name': i, 'url': 'http://agent.invalid', 'api_key': 'k'} if i else None)
    monkeypatch.setattr(app_module, '_agent_request', ask)
    monkeypatch.setattr(app_module._agen, '_agent_request', ask)
    for path in paths.values():
        path.write_text('')
    monkeypatch.setattr(env_mod, 'CONFIG_PATHS', [str(p) for p in paths.values()])
    monkeypatch.setattr(env_mod, 'MULTI_CONFIG', True)

    class Place:
        prefix = 'agent_a1::' if agent else ''
        remote = agent

        def only(self, name, sections):
            files.clear()
            paths.clear()
            files[name], paths[name] = '', DYNAMIC_PATH.parent / name
            monkeypatch.setattr(env_mod, 'CONFIG_PATHS', [str(paths[name])])
            monkeypatch.setattr(env_mod, 'CONFIG_PATH', str(paths[name]))
            return self.write(sections, name)

        def write(self, sections, name='dynamic.yml'):
            text = json.dumps(sections)
            if agent:
                files[name] = text
            else:
                paths[name].write_text(text)
            return sections

        def config(self, name='dynamic.yml'):
            return YAML(typ='safe').load(files[name] if agent else paths[name].read_text()) or {}

        def names(self, proto, kind='routers', name='dynamic.yml'):
            return sorted((self.config(name).get(proto) or {}).get(kind) or {})

        def pause(self, **more):
            settings_mod.update_settings(disabled_routes={self.prefix + k.replace('__', '.yml::'): saved(p) for k, p in more.items()})

        def paused(self):
            return {k[len(self.prefix):]: v['protocol'] for k, v in settings_mod.load_settings()['disabled_routes'].items()}

        def own(self, **ledger):
            settings_mod.update_settings(managed_middlewares={self.prefix + k: v for k, v in ledger.items()})

        def ledger(self):
            return sorted(k[len(self.prefix):] for k in settings_mod.load_settings()['managed_middlewares'])

        def state(self):
            return [files[n] if agent else paths[n].read_text() for n in paths] + [SETTINGS_PATH.read_text()]

        def save(self, proto, origin='', **more):
            form = {'isEdit': 'true', 'originalId': 'dynamic.yml::web', 'serviceName': 'web', 'protocol': proto, 'configFile': 'dynamic.yml',
                    'httpRule': 'Host(`new.example.com`)', 'tcpRule': 'HostSNI(`new.example.com`)', 'entryPoints': ['new', 'new'],
                    'certResolver': ['__disabled__', '__disabled__'], 'udpEntryPoint': 'new', 'scheme': 'http', 'passHostHeader': 'true',
                    'targetIp': ['10.0.0.9'] * 3, 'targetPort': ['99'] * 3, **({'originalProtocol': origin} if origin else {}),
                    **({'agent_id': 'a1'} if agent else {}), **more}
            return post_form(client, '/save', **form)

        def toggle(self, enable, proto=''):
            return post_json(client, '/api/routes/dynamic.yml::web/toggle',
                             {'enable': enable, **({'protocol': proto} if proto else {}), **({'agent_id': 'a1'} if agent else {})})

        def refuses(self, status, texts, send):
            before = self.state()
            reply = send()
            assert reply.status_code == status, reply.get_data(as_text=True)
            for text in texts:
                assert text in reply.get_data(as_text=True)
            assert self.state() == before

    yield Place()
    other.unlink(missing_ok=True)
    settings_mod.update_settings(disabled_routes={}, managed_middlewares={})


def ok(reply):
    assert reply.status_code == 200, reply.get_data(as_text=True)


def others_stay(place, was, proto, name='dynamic.yml'):
    assert {t: s for t, s in place.config(name).items() if t != proto} == {t: s for t, s in was.items() if t != proto}


@pytest.mark.parametrize('sent', [True, False])
@pytest.mark.parametrize('proto, types, separate', TWINS)
def test_an_edit_in_place(place, proto, types, separate, sent):
    was = place.write(twins(types, separate))
    ok(place.save(proto, proto if sent else ''))
    others_stay(place, was, proto)
    assert place.names(proto) == ['web'] and place.names(proto, 'services') == sorted(was[proto]['services'])
    assert '10.0.0.9:99' in str(place.config()[proto])


@pytest.mark.parametrize('sent', [True, False])
@pytest.mark.parametrize('proto, types, separate', TWINS)
def test_a_rename(place, proto, types, separate, sent):
    was = place.write(twins(types, separate))
    ok(place.save(proto, proto if sent else '', serviceName='fresh'))
    others_stay(place, was, proto)
    assert place.names(proto) == ['fresh'] and len(place.names(proto, 'services')) == 1


@pytest.mark.parametrize('sent', [True, False])
@pytest.mark.parametrize('proto, types, separate', TWINS)
def test_a_move(place, proto, types, separate, sent):
    was = place.write(twins(types, separate))
    ok(place.save(proto, proto if sent else '', configFile='other.yml'))
    others_stay(place, was, proto)
    assert proto not in place.config() or not place.names(proto) and not place.names(proto, 'services')
    assert [place.names(t, name='other.yml') for t in TYPES] == [['web'] if t == proto else [] for t in TYPES]


@pytest.mark.parametrize('place', ['host'], indirect=True)
def test_an_edit_with_an_old_file_name(place):
    was = place.only('dynamic.yml', twins(['http', 'tcp'], True))
    ok(place.save('http', originalId='gone::web'))
    others_stay(place, was, 'http')
    ok(place.save('http', originalId='gone::web', serviceName='fresh'))
    others_stay(place, was, 'http')
    assert place.names('http') == ['fresh']


def test_a_move_leaves_the_routes_of_the_new_file(place):
    place.write(twins(['http'], True))
    was = place.write(twins(['tcp', 'udp'], True), 'other.yml')
    ok(place.save('http', 'http', configFile='other.yml', serviceName='fresh'))
    others_stay(place, was, 'http', 'other.yml')
    place.write(twins(['http'], True))
    place.write(twins(['http'], False), 'other.yml')
    ok(place.save('http', 'http', configFile='other.yml', serviceName='fresh'))
    assert place.names('http', name='other.yml') == ['fresh', 'web']


@pytest.mark.parametrize('name', ['web', 'fresh'])
@pytest.mark.parametrize('file', ['dynamic.yml', 'other.yml'])
def test_a_change_of_type_moves_the_route(place, file, name):
    was = place.write(twins(['http', 'udp'], False))
    ok(place.save('tcp', 'http', configFile=file, serviceName=name))
    assert not place.config().get('http')
    assert place.names('tcp', name=file) == [name]
    assert place.config()['udp'] == was['udp']


def test_a_change_of_type_takes_what_the_route_owns(place):
    http = section('http')
    http['routers']['web']['middlewares'] = ['web-headers']
    http['services']['web']['loadBalancer']['serversTransport'] = 'web-transport'
    http.update(middlewares={'web-headers': {'headers': {'frameDeny': True}}}, serversTransports={'web-transport': {'insecureSkipVerify': True}})
    db = {'loadBalancer': {'servers': [{'address': 'db:1'}]}}
    place.write({'http': http, 'tcp': {'routers': {'db': {'rule': 'HostSNI(`*`)', 'service': 'web'}}, 'services': {'web': db}}})
    place.own(**{'web-headers': {'kind': 'route-headers', 'route': 'web'}, 'tp::web-transport': {'kind': 'route-transport', 'route': 'web'}})
    ok(place.save('tcp', 'http'))
    assert not place.config().get('http') and place.ledger() == []
    assert place.config()['tcp']['services']['web'] == db and place.names('tcp') == ['db', 'web']


def test_a_change_of_type_is_refused_when_the_name_is_taken(place):
    place.write(twins(['http', 'tcp'], False))
    place.refuses(409, ['already exists'], lambda: place.save('tcp', 'http'))
    place.refuses(409, ['already exists'], lambda: place.save('tcp', 'http', configFile='other.yml'))
    place.write(twins(['tcp'], False))
    place.pause(dynamic__web='http')
    place.refuses(409, ['already exists'], lambda: place.save('http', 'tcp'))


def test_an_edit_that_names_no_route(place):
    place.write(twins(['http', 'tcp'], False))
    place.refuses(409, ['route_type_needed', 'HTTP, TCP', 'originalProtocol'], lambda: place.save('udp'))
    place.refuses(409, ['route_type_needed'], lambda: place.save('udp', 'sctp'))
    place.refuses(404, ['not found'], lambda: place.save('udp', 'udp'))


@pytest.mark.parametrize('proto', TYPES)
def test_one_route_needs_no_type(place, proto):
    place.write(twins([proto], False))
    ok(place.save(proto, serviceName='fresh'))
    assert place.names(proto) == ['fresh']


@pytest.mark.parametrize('sent', [True, False])
@pytest.mark.parametrize('more', [{}, {'serviceName': 'fresh'}, {'configFile': 'other.yml'}])
@pytest.mark.parametrize('live, off', [('http', 'tcp'), ('tcp', 'http'), ('udp', 'tcp')])
def test_an_edit_beside_a_disabled_route(place, live, off, more, sent):
    was = place.write(twins([live], True))
    place.pause(dynamic__web=off)
    kept = settings_mod.load_settings()['disabled_routes']
    ok(place.save(live, live if sent else '', **more))
    assert settings_mod.load_settings()['disabled_routes'] == kept
    assert '10.0.0.9:99' in str([place.config(), place.config('other.yml')])

    place.write(was)
    place.write({}, 'other.yml')
    ok(place.save(off, off if sent else '', **more))
    assert place.config() == was and not place.config('other.yml')
    assert list(place.paused().values()) == [off]
    assert 'new' in str(settings_mod.load_settings()['disabled_routes'])


def test_a_disabled_route_can_change_its_type(place):
    was = place.write(twins(['udp'], False))
    place.pause(dynamic__web='http')
    ok(place.save('tcp', 'http'))
    assert place.config() == was and place.paused() == {'dynamic.yml::web': 'tcp'}
    kept = str(settings_mod.load_settings()['disabled_routes'])
    assert '10.0.0.9:99' in kept and '10.0.0.1' not in kept
    place.refuses(409, ['already exists'], lambda: place.save('udp', 'tcp'))


def test_a_disabled_route_does_not_replace_another(place):
    place.pause(dynamic__web='tcp', dynamic__fresh='http')
    place.refuses(409, ['already exists'], lambda: place.save('tcp', 'tcp', serviceName='fresh'))
    place.write(twins(['http'], True))
    place.pause(dynamic__web='http')
    place.refuses(409, ['already exists'], lambda: place.save('http', 'http'))


def owned():
    http = section('http')
    http['routers']['web']['middlewares'] = ['web-headers']
    http['services']['web']['loadBalancer']['serversTransport'] = 'web-transport'
    http.update(middlewares={'web-headers': {'headers': {'frameDeny': True}}}, serversTransports={'web-transport': {'insecureSkipVerify': True}})
    return http


LEDGER = {'web-headers': {'kind': 'route-headers', 'route': 'web'}, 'tp::web-transport': {'kind': 'route-transport', 'route': 'web'}}


def test_a_move_keeps_what_another_route_owns(place):
    was = place.write({'http': owned(), 'tcp': section('tcp')})
    place.own(**LEDGER)
    ok(place.save('tcp', 'tcp', configFile='other.yml'))
    others_stay(place, was, 'tcp')
    assert place.ledger() == sorted(LEDGER)


@pytest.mark.parametrize('more', [{'configFile': 'other.yml'}, {'configFile': 'other.yml', 'serviceName': 'fresh'}, {'serviceName': 'fresh'}])
def test_what_another_route_uses_stays(place, more):
    http = owned()
    http['routers']['api'] = {'rule': 'Host(`a`)', 'service': 'api', 'middlewares': ['web-headers']}
    http['services']['api'] = {'loadBalancer': {'serversTransport': 'web-transport', 'servers': [{'url': 'http://a'}]}}
    place.write({'http': http})
    place.own(**LEDGER)
    ok(place.save('http', 'http', headersPresetPresent='true', **more))
    assert place.names('http', 'middlewares') == ['web-headers'] and place.names('http', 'serversTransports') == ['web-transport']


@pytest.mark.parametrize('proto, types, separate', TWINS)
def test_a_toggle(place, proto, types, separate):
    was = place.write(twins(types, separate))
    ok(place.toggle(False, proto))
    others_stay(place, was, proto)
    assert not place.config().get(proto) and place.paused() == {'dynamic.yml::web': proto}
    place.refuses(200, [], lambda: place.toggle(False, proto))
    for other in types:
        if other != proto:
            place.refuses(409, ['already exists'], lambda other=other: place.toggle(False, other))
            place.refuses(200, [], lambda other=other: place.toggle(True, other))
    ok(place.toggle(True, proto))
    assert place.config() == was and place.paused() == {}


def test_a_toggle_without_the_type(place):
    place.write(twins(['tcp', 'udp'], False))
    place.refuses(409, ['route_type_needed', 'TCP, UDP'], lambda: place.toggle(False))
    place.refuses(409, ['route_type_needed'], lambda: place.toggle(False, 'sctp'))
    place.refuses(404, ['not found'], lambda: place.toggle(False, 'http'))
    place.refuses(404, ['not found'], lambda: place.toggle(True, 'http'))
    place.write(twins(['udp'], False))
    ok(place.toggle(False))
    ok(place.toggle(True))
    assert place.names('udp') == ['web']


RAW = '/api/routes/dynamic.yml::web/raw'


@pytest.mark.parametrize('proto, types, separate', TWINS)
@pytest.mark.parametrize('place', ['host'], indirect=True)
def test_the_raw_editor(place, client, proto, types, separate):
    was = place.write(twins(types, separate))
    shown = client.get(f'{RAW}?protocol={proto}').get_json()
    assert shown['proto'] == proto
    edited = shown['raw'].replace('10.0.0.1', '10.0.0.9')
    ok(post_json(client, RAW, {'content': edited, 'protocol': proto}))
    others_stay(place, was, proto)
    assert '10.0.0.9' in str(place.config()[proto])
    if proto == types[0]:
        ok(post_json(client, RAW, {'content': edited}))
        others_stay(place, was, proto)
    else:
        place.refuses(409, ['raw_route_taken'], lambda: post_json(client, RAW, {'content': edited}))
    renamed = edited.replace('web:', 'fresh:', 1)
    place.refuses(409, ['route_type_needed'], lambda: post_json(client, RAW, {'content': renamed}))
    ok(post_json(client, RAW, {'content': renamed, 'protocol': proto}))
    others_stay(place, was, proto)
    assert place.names(proto) == ['fresh']


@pytest.mark.parametrize('place', ['host'], indirect=True)
def test_the_raw_editor_without_the_type(place, client):
    place.write(twins(['http', 'udp'], False))
    assert client.get(RAW).get_json()['proto'] == 'http'
    place.refuses(404, ['not found'], lambda: client.get(f'{RAW}?protocol=tcp'))
    place.refuses(404, ['not found'], lambda: post_json(client, RAW, {'content': json.dumps(twins(['tcp'], False)), 'protocol': 'tcp'}))
    place.refuses(409, ['raw_route_taken'], lambda: post_json(client, RAW, {'content': json.dumps(twins(['udp'], False)), 'protocol': 'http'}))
    place.write(twins(['udp'], False))
    ok(client.get(RAW))


def test_the_page_names_the_type():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed')
    r = subprocess.run([node, os.path.join(ROOT, 'scripts', 'test_same_name_routes.mjs')], capture_output=True, text=True)
    assert r.returncode == 0, r.stdout + r.stderr
