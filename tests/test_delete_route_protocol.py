import json

import pytest
from conftest import DYNAMIC_PATH, post_form
from ruamel.yaml import YAML

import core.env as env_mod
import core.settings as settings_mod

PROTOCOLS = ('http', 'tcp', 'udp')
KEY = {'http': 'url', 'tcp': 'address', 'udp': 'address'}
RULE = {'http': {'rule': 'Host(`web.example.com`)'}, 'tcp': {'rule': 'HostSNI(`*`)'}, 'udp': {}}


def section(proto, service='web'):
    server = {KEY[proto]: 'http://10.0.0.1:80' if proto == 'http' else '10.0.0.1:53'}
    return {'routers': {'web': {**RULE[proto], 'entryPoints': [proto], 'service': service}},
            'services': {service: {'loadBalancer': {'servers': [server]}}}}


def paused(proto, file='dynamic.yml'):
    made = section(proto)
    return {'protocol': proto, 'router': made['routers']['web'], 'service': made['services']['web'], 'configFile': file}


class Reply:
    status_code, ok, text = 200, True, ''

    def __init__(self, files):
        self.files = files

    def json(self):
        return {'files': [{'name': n, 'content': c} for n, c in self.files.items()], 'ok': True}

    def raise_for_status(self):
        return None


@pytest.fixture(params=['host', 'agent'])
def place(request, client, app_module, monkeypatch, tmp_path):
    agent = request.param == 'agent'
    other = DYNAMIC_PATH.parent / 'second.yml'
    paths = {'dynamic.yml': DYNAMIC_PATH, 'second.yml': other}
    files = {}

    def ask(agent, method, path, **kwargs):
        if method == 'POST' and path == '/api/configs':
            files[kwargs['json']['name']] = kwargs['json']['content']
        return Reply(files)

    monkeypatch.setattr(app_module, '_agent_by_id', lambda i: {'id': i, 'name': i, 'url': 'http://agent.invalid', 'api_key': 'k'} if i else None)
    monkeypatch.setattr(app_module, '_agent_request', ask)
    monkeypatch.setattr(app_module._agen, '_agent_request', ask)

    class Place:
        prefix = 'agent_a1::' if agent else ''

        def write(self, name='dynamic.yml', **sections):
            text = json.dumps(sections)
            if agent:
                files[name] = text
                return
            paths[name].write_text(text)
            monkeypatch.setattr(env_mod, 'CONFIG_PATHS', [str(p) for p in paths.values() if p.exists()])

        def text(self, name='dynamic.yml'):
            return files[name] if agent else paths[name].read_text()

        def config(self, name='dynamic.yml'):
            return YAML(typ='safe').load(self.text(name)) or {}

        def live(self, name='dynamic.yml'):
            config = self.config(name)
            return [p for p in PROTOCOLS if 'web' in ((config.get(p) or {}).get('routers') or {})]

        def services(self, name='dynamic.yml'):
            config = self.config(name)
            return [p for p in PROTOCOLS if (config.get(p) or {}).get('services')]

        def pause(self, proto):
            settings_mod.update_settings(disabled_routes={self.prefix + 'web': paused(proto)})

        def paused(self):
            return [s['protocol'] for s in settings_mod.load_settings()['disabled_routes'].values()]

        def own(self, name):
            settings_mod.update_settings(managed_middlewares={f'{self.prefix}tp::{name}': {'kind': 'route-transport', 'route': 'web'}})

        def delete(self, name='web', **form):
            return post_form(client, f'/delete/{name}', **({'agent_id': 'a1'} if agent else {}), **form).status_code

    yield Place()
    other.unlink(missing_ok=True)
    settings_mod.update_settings(disabled_routes={}, managed_middlewares={})


@pytest.mark.parametrize('state', [{}, {'enabled': 'true'}])
@pytest.mark.parametrize('proto', PROTOCOLS)
def test_only_the_named_type_is_deleted(place, proto, state):
    place.write(**{p: section(p) for p in PROTOCOLS})
    assert place.delete(protocol=proto, **state) == 200
    kept = [p for p in PROTOCOLS if p != proto]
    assert place.live() == kept and place.services() == kept
    before = place.text()
    assert place.delete(protocol=proto, **state) == 404
    assert place.text() == before


def test_each_type_can_be_deleted_in_turn(place):
    place.write(**{p: section(p) for p in PROTOCOLS})
    assert place.delete(protocol='udp') == 200
    assert place.live() == ['http', 'tcp']
    assert place.delete(protocol='tcp') == 200
    assert place.live() == ['http']
    assert place.delete(protocol='http') == 200
    assert place.live() == []


@pytest.mark.parametrize('live, off', [('tcp', 'http'), ('http', 'tcp'), ('udp', 'http')])
def test_a_live_route_beside_a_disabled_one_of_another_type(place, live, off):
    def fresh():
        place.write(**{live: section(live)})
        place.pause(off)

    fresh()
    assert place.delete(protocol=live) == 200
    assert place.live() == [] and place.paused() == [off]
    assert place.delete(protocol=live) == 404
    assert place.paused() == [off]

    fresh()
    assert place.delete(protocol=off) == 200
    assert place.live() == [live] and place.paused() == []
    before = place.text()
    assert place.delete(protocol=off) == 404
    assert place.text() == before


@pytest.mark.parametrize('live, off', [('tcp', 'http'), ('http', 'tcp')])
def test_type_and_state_have_to_match_together(place, live, off):
    place.write(**{live: section(live)})
    place.pause(off)
    before = place.text()
    assert place.delete(protocol=live, enabled='false') == 404
    assert place.delete(protocol=off, enabled='true') == 404
    assert place.text() == before and place.paused() == [off]
    assert place.delete(protocol=off, enabled='false') == 200
    assert place.text() == before and place.paused() == []


def test_a_type_that_is_not_there_changes_nothing(place):
    place.write(http=section('http'))
    before = place.text()
    for proto in ('tcp', 'udp'):
        for more in ({}, {'enabled': 'true'}, {'enabled': 'false'}, {'configFile': 'dynamic.yml'}):
            assert place.delete(protocol=proto, **more) == 404
    assert place.text() == before


def test_the_named_file_is_used(place):
    place.write(**{p: section(p) for p in PROTOCOLS})
    place.write('second.yml', **{p: section(p) for p in PROTOCOLS})
    before = place.text()
    assert place.delete(protocol='tcp', configFile='second.yml') == 200
    assert place.live('second.yml') == ['http', 'udp'] and place.text() == before
    left = place.text('second.yml')
    assert place.delete(protocol='tcp', configFile='second.yml') == 404
    assert place.text() == before and place.text('second.yml') == left


def test_the_type_is_found_in_a_later_file(place):
    place.write(http=section('http'))
    place.write('second.yml', http=section('http'), udp=section('udp'))
    before = place.text()
    assert place.delete(protocol='udp') == 200
    assert place.text() == before and place.live('second.yml') == ['http']


@pytest.mark.parametrize('sent', [{}, {'protocol': ''}, {'protocol': 'quic'}])
def test_without_a_known_type_several_are_refused(place, sent):
    place.write(**{p: section(p) for p in PROTOCOLS})
    place.pause('udp')
    before = place.text()
    assert place.delete(**sent) == 409
    assert place.text() == before and place.paused() == ['udp']
    place.write(udp=section('udp'))
    assert place.delete(**sent) == 200
    assert place.live() == [] and place.paused() == ['udp']
    assert place.delete(**sent) == 200
    assert place.paused() == []
    assert place.delete(**sent) == 404


def test_the_type_is_read_without_case_and_spaces(place):
    place.write(http=section('http'), tcp=section('tcp'))
    assert place.delete(protocol=' TCP ') == 200
    assert place.live() == ['http']


@pytest.mark.parametrize('proto', ['tcp', 'udp'])
def test_the_transport_of_the_http_route_stays(place, proto):
    http = section('http')
    http['services']['web']['loadBalancer']['serversTransport'] = 'web-transport'
    http['serversTransports'] = {'web-transport': {'insecureSkipVerify': True}}
    place.write(http=http, **{proto: section(proto)})
    place.own('web-transport')
    assert place.delete(protocol=proto) == 200
    assert place.config()['http'] == http
    assert f'{place.prefix}tp::web-transport' in settings_mod.load_settings()['managed_middlewares']
    assert place.delete(protocol='http') == 200
    assert not (place.config().get('http') or {}).get('serversTransports')
    assert f'{place.prefix}tp::web-transport' not in settings_mod.load_settings()['managed_middlewares']
