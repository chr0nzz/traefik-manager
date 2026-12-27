import pytest

import core.config as cfg_mod
import core.env as env
import core.settings as settings_mod
from conftest import DYNAMIC_PATH, post_json, read_config, write_config

OTHER = DYNAMIC_PATH.parent / 'other.yml'
TWO = """http:
  routers:
    a: {rule: Host(`a.example.com`), service: s}
    b: {rule: Host(`b.example.com`), service: s, middlewares: [auth]}
  services:
    s: {loadBalancer: {servers: [{url: 'http://10.0.0.1:80'}]}}
    t: {loadBalancer: {servers: [{url: 'http://10.0.0.2:80'}]}}
  middlewares:
    auth: {basicAuth: {users: ['a:b']}}
"""
BOTH = """http:
  routers:
    db: {rule: Host(`db.example.com`), service: h}
  services:
    h: {loadBalancer: {servers: [{url: 'http://10.0.0.1:80'}]}}
tcp:
  routers:
    db: {rule: HostSNI(`*`), entryPoints: [db], service: t}
  services:
    t: {loadBalancer: {servers: [{address: '10.0.0.3:5432'}]}}
"""
ROUTE = "http:\n  routers:\n    a: {rule: Host(`c.example.com`), service: s}\n"


@pytest.fixture(autouse=True)
def _files(monkeypatch):
    monkeypatch.setattr(env, 'CONFIG_PATHS', [str(DYNAMIC_PATH), str(OTHER)])
    OTHER.write_text('http: {}\n')
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})
    write_config(TWO)
    yield
    OTHER.unlink(missing_ok=True)
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})


def _raw(client, content, route='a', **extra):
    return post_json(client, f'/api/routes/{route}/raw', {'content': content, **extra})


def _refused(r, status, code):
    body = r.get_json()
    assert r.status_code == status and body['ok'] is False and body['error'], body
    assert body['code'] == code, body
    return body


def test_a_raw_save_does_not_take_a_name_in_use(client):
    raw = client.get('/api/routes/a/raw').get_json()['raw']
    body = _refused(_raw(client, raw.replace(' a:', ' b:')), 409, 'raw_route_taken')
    assert body['params'] == {'name': 'b', 'file': 'dynamic.yml'}
    assert DYNAMIC_PATH.read_text() == TWO


def test_a_raw_save_does_not_add_a_second_route_with_a_name_in_use(client):
    content = ROUTE + '    b: {rule: Host(`c.example.com`), service: s}\n'
    _refused(_raw(client, content), 409, 'raw_route_taken')
    assert DYNAMIC_PATH.read_text() == TWO


def test_a_raw_save_does_not_take_a_name_from_another_file(client):
    OTHER.write_text(TWO.replace(' b:', ' far:'))
    body = _refused(_raw(client, ROUTE.replace(' a:', ' far:'), route='dynamic.yml::a'), 409, 'raw_route_taken')
    assert body['params'] == {'name': 'far', 'file': 'other.yml'}


def test_a_raw_save_does_not_take_the_name_of_a_switched_off_route(client):
    settings_mod.update_settings(disabled_routes={'other.yml::far': {
        'protocol': 'http', 'router': {'service': 's'}, 'service': {}, 'configFile': 'other.yml'}})
    body = _refused(_raw(client, ROUTE.replace(' a:', ' far:')), 409, 'raw_route_taken')
    assert body['params'] == {'name': 'far', 'file': 'other.yml'}


def test_a_raw_save_does_not_take_a_name_with_a_template(client):
    write_config(TWO.replace(' b:', " 'x-{{ env \"N\" }}':"))
    before = DYNAMIC_PATH.read_text()
    _refused(_raw(client, ROUTE.replace(' a:', " 'x-{{ env \"N\" }}':")), 409, 'raw_route_taken')
    assert DYNAMIC_PATH.read_text() == before


def test_a_raw_save_can_still_rename_a_route(client):
    assert _raw(client, ROUTE.replace(' a:', ' z:')).status_code == 200
    assert sorted(read_config()['http']['routers']) == ['b', 'z']


def test_a_raw_save_keeps_a_route_of_another_protocol(client):
    write_config(BOTH)
    raw = client.get('/api/routes/db/raw').get_json()['raw']
    assert _raw(client, raw.replace('db.example.com', 'new.example.com'), route='db').status_code == 200
    doc = read_config()
    assert doc['http']['routers']['db']['rule'] == 'Host(`new.example.com`)'
    assert doc['tcp']['routers']['db'] and doc['tcp']['services']['t']


def test_a_raw_save_does_not_move_onto_a_route_of_another_protocol(client):
    write_config(BOTH)
    content = "tcp:\n  routers:\n    db: {rule: HostSNI(`*`), service: t}\n"
    _refused(_raw(client, content, route='db'), 409, 'raw_route_taken')
    assert DYNAMIC_PATH.read_text() == BOTH


def test_a_raw_save_keeps_a_service_another_route_uses(client):
    assert _raw(client, ROUTE.replace('service: s', 'service: t')).status_code == 200
    assert sorted(read_config()['http']['services']) == ['s', 't']


def test_a_raw_save_keeps_a_service_another_file_uses(client):
    write_config(TWO.replace("    b: {rule: Host(`b.example.com`), service: s, middlewares: [auth]}\n", ''))
    OTHER.write_text("http:\n  routers:\n    x: {rule: Host(`x.example.com`), service: s}\n")
    assert _raw(client, ROUTE.replace('service: s', 'service: t')).status_code == 200
    assert 's' in read_config()['http']['services']


def test_a_raw_save_keeps_the_service_the_text_points_at(client):
    write_config(TWO.replace("    b: {rule: Host(`b.example.com`), service: s, middlewares: [auth]}\n", ''))
    assert _raw(client, ROUTE).status_code == 200
    assert 's' in read_config()['http']['services']


def test_a_raw_save_still_drops_a_service_nobody_uses(client):
    write_config(TWO.replace("    b: {rule: Host(`b.example.com`), service: s, middlewares: [auth]}\n", ''))
    assert _raw(client, ROUTE.replace('service: s', 'service: t')).status_code == 200
    assert list(read_config()['http']['services']) == ['t']


def test_a_raw_save_keeps_a_service_when_the_route_used_another_provider(client):
    write_config(TWO.replace('service: s}', 'service: t@docker}'))
    assert _raw(client, ROUTE.replace('service: s', 'service: s@docker')).status_code == 200
    assert 't' in read_config()['http']['services']


def test_a_raw_save_works_next_to_a_file_that_cannot_be_read(client):
    OTHER.write_text('http:\n  routers: [\n')
    assert _raw(client, ROUTE.replace('service: s', 'service: t'), route='dynamic.yml::a').status_code == 200
    assert sorted(read_config()['http']['services']) == ['s', 't']


@pytest.mark.parametrize('extra, name, line', [
    ('tls:\n  stores:\n    default: {defaultCertificate: {certFile: /a.pem, keyFile: /a.key}}\n', 'tls.stores', 5),
    ('log:\n  level: DEBUG\n', 'log', 4),
])
def test_a_raw_save_refuses_parts_that_are_not_of_a_route(client, extra, name, line):
    body = _refused(_raw(client, ROUTE + extra), 409, 'raw_extra_section')
    assert body['params'] == {'name': name, 'line': line}
    assert DYNAMIC_PATH.read_text() == TWO


@pytest.mark.parametrize('content, name, line', [
    ('http: x\n', 'http', 1), ('http:\n  routers: [a]\n', 'http.routers', 2),
])
def test_a_raw_save_refuses_sections_that_are_not_maps(client, content, name, line):
    body = _refused(_raw(client, content), 409, 'raw_text_section')
    assert body['params'] == {'name': name, 'line': line}


def test_empty_parts_are_no_reason_to_refuse(client):
    assert _raw(client, ROUTE + 'tls:\n  stores: {}\nlog:\n').status_code == 200


@pytest.mark.parametrize('content', ['{}\n', 'http: {}\n', 'http:\n  routers:\n',
                                     'http:\n  services:\n    s: {loadBalancer: {servers: []}}\n'])
def test_a_raw_save_without_a_route_is_refused(client, content):
    _refused(_raw(client, content), 400, 'router_name_required')
    assert DYNAMIC_PATH.read_text() == TWO


@pytest.mark.parametrize('content', ['# nothing\n', 'just text\n'])
def test_a_raw_save_without_a_map_is_refused(client, content):
    assert _raw(client, content).status_code == 400
    assert DYNAMIC_PATH.read_text() == TWO


def test_the_text_of_a_raw_save_is_checked_before_the_write(client):
    text = TWO.replace('    t: {', '    lb:\n      weighted:\n        services:\n          # first\n'
                       '          - {name: s, weight: 1} # one\n          - name: t\n            weight: 1\n    t: {')
    write_config(text)
    r = _raw(client, ROUTE)
    assert r.status_code == 409 and 'dynamic.yml' in r.get_json()['error']
    assert DYNAMIC_PATH.read_text() == text and cfg_mod.load_config(str(DYNAMIC_PATH))
