import json

import pytest
from conftest import post_form
from test_same_name_routes import TYPES, ok, others_stay, place, twins

import core.settings as settings_mod

__all__ = ['place']
SERVER = {'http': 'url', 'tcp': 'address', 'udp': 'address'}
KEY = {'http': 'tp::web-transport', 'tcp': 'tcptp::web-transport'}
SHARED = {'http': {'insecureSkipVerify': True}, 'tcp': {'dialTimeout': '3s'}}


def route(name, service, **more):
    return {name: {'rule': f'Host(`{name}`)', 'service': service, **more}}


def service(name, host, proto='http', transport=''):
    address = f'http://{host}:1' if proto == 'http' else f'{host}:1'
    return {name: {'loadBalancer': {'servers': [{SERVER[proto]: address}], **({'serversTransport': transport} if transport else {})}}}


def remove(client, place, proto):
    return post_form(client, '/delete/dynamic.yml::web', protocol=proto, configFile='dynamic.yml', enabled='true',
                     **({'agent_id': 'a1'} if place.remote else {}))


@pytest.mark.parametrize('name', ['web', 'fresh'])
@pytest.mark.parametrize('rid', ['other.yml::web', 'gone.yml::web'])
@pytest.mark.parametrize('types', [('http', 'tcp'), ('tcp', 'udp'), TYPES])
def test_an_edit_of_a_route_that_is_gone_cleans_nothing(place, types, rid, name):
    was = place.write(twins(types, True))
    if rid == 'gone.yml::web' or name == 'web':
        status, text = (404, 'not found') if rid == 'gone.yml::web' else (409, 'already exists')
        place.refuses(status, [text], lambda: place.save(types[0], originalId=rid, serviceName=name))
        return
    ok(place.save(types[0], originalId=rid, serviceName=name))
    others_stay(place, was, types[0])
    assert name in place.names(types[0])


CHANGES = {
    'delete': lambda client, place, proto: remove(client, place, proto),
    'type change': lambda client, place, proto: place.save({'http': 'tcp', 'tcp': 'http'}[proto], proto),
    'type change and move': lambda client, place, proto: place.save({'http': 'tcp', 'tcp': 'http'}[proto], proto, configFile='other.yml'),
    'move': lambda client, place, proto: place.save(proto, proto, configFile='other.yml', serviceName='fresh'),
    'no transport settings': lambda client, place, proto: place.save(proto, proto, tcpDialTimeout=''),
    'another service': lambda client, place, proto: place.save(proto, proto, serviceRef='api'),
}


@pytest.mark.parametrize('used', [True, False])
@pytest.mark.parametrize('change', CHANGES)
@pytest.mark.parametrize('proto', ['http', 'tcp'])
def test_a_transport_used_in_another_file_stays(place, client, proto, change, used):
    place.write({proto: {'routers': route('web', 'web'), 'services': service('web', 'mine', proto, 'web-transport'),
                         'serversTransports': {'web-transport': SHARED[proto]}}})
    place.write({proto: {'routers': route('api', 'api'), 'services': service('api', 'theirs', proto, 'web-transport' if used else '')}}, 'other.yml')
    place.own(**{KEY[proto]: {'kind': 'route-transport', 'route': 'web'}})
    ok(CHANGES[change](client, place, proto))
    assert place.names(proto, 'serversTransports') == (['web-transport'] if used else [])
    assert (KEY[proto] in place.ledger()) == used


def test_a_transport_another_service_uses_stays_on_a_save(place):
    place.write({'http': {'routers': {**route('web', 'web'), **route('api', 'api')},
                          'services': {**service('web', 'mine', transport='web-transport'), **service('api', 'theirs', transport='web-transport')},
                          'serversTransports': {'web-transport': SHARED['http']}}})
    place.own(**{KEY['http']: {'kind': 'route-transport', 'route': 'web'}})
    ok(place.save('http', 'http'))
    assert place.names('http', 'serversTransports') == ['web-transport'] and place.ledger() == [KEY['http']]


@pytest.mark.parametrize('used', [False, True])
def test_the_backends_of_a_weighted_route_are_its_own(place, used):
    children = {**service('web-backend-1', 'one', transport='web-transport'), **service('web-backend-2', 'two', transport='web-transport')}
    place.write({'http': {'routers': {**route('web', 'web-service'), **route('api', 'api')}, 'services': {
        'web-service': {'weighted': {'services': [{'name': n, 'weight': 1} for n in children]}}, **children,
        **service('api', 'theirs', transport='web-transport' if used else '')}, 'serversTransports': {'web-transport': SHARED['http']}}})
    child = {'kind': 'composite-service', 'type': 'loadBalancer', 'child': True, 'parent': 'web-service', 'file': 'dynamic.yml'}
    place.own(**{KEY['http']: {'kind': 'route-transport', 'route': 'web'}, **{f'svc::{n}': child for n in children},
                 'svc::web-service': {'kind': 'composite-service', 'type': 'weighted', 'children': list(children), 'file': 'dynamic.yml'}})
    ok(place.save('http', 'http', backendsJsonHttp=json.dumps({'compositeType': 'weighted', 'children': [
        {'kind': 'manual', 'address': 'one:1', 'weight': 1}, {'kind': 'manual', 'address': 'two:1', 'weight': 1}]})))
    assert place.names('http', 'serversTransports') == (['web-transport'] if used else [])


@pytest.mark.parametrize('sent', ['http', ''])
@pytest.mark.parametrize('name', ['web', 'fresh'])
def test_a_move_does_not_overwrite_a_service(place, name, sent):
    place.write({'http': {'routers': route('web', 'web-service'), 'services': service('web-service', 'mine')}})
    place.write({'http': {'routers': route('api', 'web-service'), 'services': service('web-service', 'theirs')}}, 'other.yml')
    place.refuses(409, ['web-service', 'already exists'], lambda: place.save('http', sent, configFile='other.yml', serviceName=name))
    place.write({})
    place.write({'http': {'routers': route('api', 'kept-http'), 'services': service('kept-http', 'theirs')}}, 'other.yml')
    place.pause(dynamic__web='http')
    place.refuses(409, ['kept-http', 'already exists'], lambda: place.save('http', sent, configFile='other.yml', serviceName=name))


def test_a_move_beside_a_service_of_another_type(place):
    place.write(twins(['http'], False))
    place.write({'tcp': {'routers': route('api', 'web'), 'services': service('web', 'theirs', 'tcp')}}, 'other.yml')
    ok(place.save('http', 'http', configFile='other.yml'))


def test_an_old_client_that_changes_the_type_keeps_a_service_in_use(place):
    place.write({'http': {'routers': route('web', 'shared'), 'services': service('shared', 'mine')}})
    place.write({'http': {'routers': route('api', 'shared')}}, 'other.yml')
    ok(place.save('tcp', configFile='other.yml'))
    assert place.names('http', 'services') == ['shared']


def test_an_old_client_that_moves_and_changes_the_type_keeps_the_routes_there(place):
    place.write(twins(['http'], False))
    was = place.write(twins(['http'], True), 'other.yml')
    ok(place.save('udp', configFile='other.yml'))
    others_stay(place, was, 'udp', 'other.yml')


def test_an_old_client_that_changes_the_type_does_not_take_a_service(place):
    place.write({'http': {'routers': route('api', 'web'), 'services': service('web', 'theirs')}, **twins(['tcp'], False)})
    place.refuses(409, ['already exists'], lambda: place.save('http'))


@pytest.mark.parametrize('used', [True, False])
@pytest.mark.parametrize('file', ['dynamic.yml', 'other.yml'])
def test_a_headers_middleware_another_route_uses_stays_on_a_save(place, file, used):
    api = {'routers': route('api', 'api', **({'middlewares': ['web-headers']} if used else {})), 'services': service('api', 'a')}
    web = {'routers': route('web', 'web', middlewares=['web-headers']), 'services': service('web', 'w'),
           'middlewares': {'web-headers': {'headers': {'frameDeny': True}}}}
    if file == 'dynamic.yml':
        web = {**web, 'routers': {**web['routers'], **api['routers']}, 'services': {**web['services'], **api['services']}}
    else:
        place.write({'http': api}, file)
    place.write({'http': web})
    place.own(**{'web-headers': {'kind': 'route-headers', 'route': 'web'}})
    ok(place.save('http', 'http', headersPresetPresent='true'))
    assert place.names('http', 'middlewares') == (['web-headers'] if used else [])
    assert 'middlewares' not in place.config()['http']['routers']['web']


@pytest.mark.parametrize('off, on', [(a, b) for a in TYPES for b in TYPES if a != b])
def test_a_backend_edit_beside_a_disabled_route_is_saved(place, off, on):
    place.write(twins([off, on], False))
    ok(place.toggle(False, off))
    ok(place.save(on, on))
    assert '10.0.0.9:99' in str(place.config()[on])


@pytest.mark.parametrize('sent', [True, False])
@pytest.mark.parametrize('proto', TYPES)
def test_a_backend_edit_of_a_disabled_route_is_saved(place, proto, sent):
    place.write(twins([proto], False))
    ok(place.toggle(False, proto))
    ok(place.save(proto, proto if sent else ''))
    kept = json.dumps(settings_mod.load_settings()['disabled_routes'])
    assert '10.0.0.9:99' in kept and '10.0.0.1' not in kept
    ok(place.toggle(True, proto))
    assert '10.0.0.9:99' in str(place.config()[proto])


def test_the_service_of_a_disabled_route_stays(place, client):
    place.write({'http': {'routers': {**route('web', 'both'), **route('api', 'both')}, 'services': service('both', 'theirs')}})
    settings_mod.update_settings(disabled_routes={place.prefix + 'dynamic.yml::api': {
        'protocol': 'http', 'router': {'rule': 'x', 'service': 'both'}, 'service': {}, 'configFile': 'dynamic.yml'}})
    place.write({'http': {'routers': route('web', 'both'), 'services': service('both', 'theirs')}})
    ok(place.save('http', 'http'))
    assert 'theirs' in str(place.config()['http']['services'])


@pytest.mark.parametrize('place', ['agent'], indirect=True)
def test_a_delete_keeps_the_service_of_its_disabled_twin(place, client):
    place.write(twins(['http'], False))
    settings_mod.update_settings(disabled_routes={'agent_a1::dynamic.yml::web': {
        'protocol': 'http', 'router': {'rule': 'x', 'service': 'web'}, 'service': {}, 'configFile': 'dynamic.yml'}})
    ok(remove(client, place, 'http'))
    assert place.names('http', 'services') == ['web']


def test_the_disabled_routes_of_another_server_do_not_count(place):
    place.write(twins(['http'], False))
    settings_mod.update_settings(disabled_routes={('' if place.remote else 'agent_b2::') + 'dynamic.yml::api': {
        'protocol': 'http', 'router': {'rule': 'x', 'service': 'web'}, 'service': {}, 'configFile': 'dynamic.yml'}})
    ok(place.save('http', 'http'))
    assert '10.0.0.9:99' in str(place.config()['http'])


@pytest.mark.parametrize('place', ['host'], indirect=True)
def test_a_refused_name_makes_no_backup(place, app_module, monkeypatch):
    made = []
    monkeypatch.setattr(app_module, 'create_backup', lambda path, *a, **k: made.append(path))
    place.write(twins(['http', 'tcp'], False))
    assert place.save('tcp', 'http').status_code == 409
    assert place.save('udp').status_code == 409
    assert place.save('udp', 'udp').status_code == 404
    assert made == []


@pytest.mark.parametrize('field', ['originalProtocol', 'originalConfigFile'])
def test_the_served_api_description_names_the_field(client, field):
    served = client.get('/openapi.yaml')
    assert served.status_code == 200
    assert any(line.lstrip().startswith(f'{field}:') and line[0] == ' ' for line in served.get_data(as_text=True).splitlines())
