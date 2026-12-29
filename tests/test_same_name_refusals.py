import os

import pytest
from conftest import BACKUP_DIR, post_form
from test_same_name_routes import TYPES, ok, place, twins

import core.settings as settings_mod

__all__ = ['place']


def backups():
    return sorted(os.listdir(BACKUP_DIR)) if BACKUP_DIR.is_dir() else []


def remove(client, place, rid='dynamic.yml::web', **form):
    return post_form(client, f'/delete/{rid}', **({'agent_id': 'a1'} if place.remote else {}), **form)


def refuses_all(place, status, texts, send):
    before = backups()
    place.refuses(status, texts, send)
    assert backups() == before


@pytest.mark.parametrize('sent', [{}, {'protocol': 'sctp'}, {'enabled': 'true'}])
@pytest.mark.parametrize('types', [('http', 'tcp'), ('tcp', 'udp'), TYPES])
def test_a_delete_without_the_type_is_not_guessed(place, client, types, sent):
    was = place.write(twins(types, True))
    for more in ({'configFile': 'dynamic.yml'}, {}):
        refuses_all(place, 409, ['route_type_needed', ', '.join(types).upper(), 'protocol'], lambda more=more: remove(client, place, **sent, **more))
    for t in types:
        ok(remove(client, place, protocol=t, configFile='dynamic.yml'))
    assert not any(place.names(t) for t in was)


@pytest.mark.parametrize('live, off', [('http', 'tcp'), ('tcp', 'http'), ('udp', 'tcp')])
def test_a_disabled_route_of_another_type_counts_too(place, client, live, off):
    was = place.write(twins([live], True))
    place.pause(dynamic__web=off)
    refuses_all(place, 409, ['route_type_needed'], lambda: remove(client, place, configFile='dynamic.yml'))
    ok(remove(client, place, configFile='dynamic.yml', enabled='false'))
    assert place.config() == was and place.paused() == {}
    place.pause(dynamic__web=off)
    ok(remove(client, place, configFile='dynamic.yml', enabled='true'))
    assert not place.names(live) and place.paused() == {'dynamic.yml::web': off}
    ok(remove(client, place, configFile='dynamic.yml'))
    assert place.paused() == {}


@pytest.mark.parametrize('proto', TYPES)
def test_a_delete_without_the_type_still_works_for_one_type(place, client, proto):
    place.write(twins([proto], True))
    ok(remove(client, place, configFile='dynamic.yml'))
    assert not place.names(proto)
    place.write(twins([proto], True))
    place.pause(dynamic__web=proto)
    ok(remove(client, place, configFile='dynamic.yml'))
    assert not place.names(proto) and place.paused() == {'dynamic.yml::web': proto}


@pytest.mark.parametrize('sent', [True, False])
@pytest.mark.parametrize('proto', TYPES)
def test_a_move_onto_another_route_is_refused(place, proto, sent):
    place.write(twins([proto], True))
    place.write(twins([proto], False), 'other.yml')
    refuses_all(place, 409, ['A route named web already exists'], lambda: place.save(proto, proto if sent else '', configFile='other.yml'))
    ok(place.save(proto, proto if sent else ''))
    ok(place.save(proto, proto if sent else '', configFile='other.yml', serviceName='fresh'))
    assert place.names(proto, name='other.yml') == ['fresh', 'web']


def test_a_move_onto_a_disabled_route_is_refused(place):
    place.write(twins(['http'], True))
    place.pause(other__web='http')
    refuses_all(place, 409, ['A route named web already exists'], lambda: place.save('http', 'http', configFile='other.yml'))
    place.pause(other__web='tcp')
    ok(place.save('http', 'http', configFile='other.yml'))


def test_a_save_under_the_id_of_a_route_that_is_gone_does_not_replace_another(place):
    place.write(twins(['http'], True))
    refuses_all(place, 409, ['A route named web already exists'], lambda: place.save('http', originalId='other.yml::web'))


@pytest.mark.parametrize('proto', TYPES)
def test_switching_off_does_not_replace_a_saved_route(place, proto):
    place.write(twins([proto], True))
    place.pause(dynamic__web=proto)
    for sent in (proto, ''):
        refuses_all(place, 409, ['web'], lambda sent=sent: place.toggle(False, sent))
    settings_mod.update_settings(disabled_routes={})
    ok(place.toggle(False, proto))
