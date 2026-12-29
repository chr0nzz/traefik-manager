import pytest
from conftest import DYNAMIC_PATH, post_form
from test_same_name_refusals import backups, refuses_all
from test_same_name_routes import TYPES, Reply, ok, place, twins

import core.env as env_mod
import core.settings as settings_mod

__all__ = ['place']
TAKEN = 'A route named web already exists'


def stored(proto='http'):
    return {'protocol': proto, 'router': {'rule': 'x', 'service': 'k'}, 'service': {'loadBalancer': {'servers': [{'url': 'http://k'}]}},
            'configFile': 'dynamic.yml'}


def keep(**rows):
    settings_mod.update_settings(disabled_routes=rows)


def keys():
    return sorted(settings_mod.load_settings()['disabled_routes'])


def drop(client, place, rid, **form):
    return post_form(client, f'/delete/{rid}', **({'agent_id': 'a1'} if place.remote else {}), **form)


@pytest.mark.parametrize('rid', ['gone.yml::web', 'gone::web'])
@pytest.mark.parametrize('sent', [True, False])
@pytest.mark.parametrize('proto', TYPES)
def test_a_save_from_a_file_that_is_gone_replaces_nothing(place, proto, sent, rid):
    place.write(twins([proto], False), 'other.yml')
    refuses_all(place, 404 if sent else 409, ['not found' if sent else TAKEN],
                lambda: place.save(proto, proto if sent else '', originalId=rid, configFile='other.yml'))


def test_a_save_from_a_file_that_is_gone_still_works_for_a_free_name(place):
    was = place.write(twins(['tcp'], False), 'other.yml')
    ok(place.save('http', originalId='gone.yml::web', configFile='other.yml'))
    assert place.names('http', name='other.yml') == ['web'] and place.config('other.yml')['tcp'] == was['tcp']


@pytest.mark.parametrize('sent', ['http', ''])
def test_the_one_file_may_have_a_new_name(place, sent):
    was = place.only('main.yml', twins(['http', 'tcp'], True))
    ok(place.save('http', sent, configFile='main.yml'))
    now = place.config('main.yml')
    assert '10.0.0.9:99' in str(now['http']) and now['tcp'] == was['tcp'] and list(now['http']['routers']) == ['web']


@pytest.mark.parametrize('place', ['agent'], indirect=True)
@pytest.mark.parametrize('sent', [True, False])
@pytest.mark.parametrize('proto', ['http', 'tcp'])
def test_a_file_the_agent_cannot_read_is_not_an_old_name(place, monkeypatch, proto, sent):
    place.only('other.yml', twins([proto], False))
    monkeypatch.setattr(Reply, 'more', {'unreadable': [{'name': 'locked.yml', 'code': 'file_unreadable', 'error': 'could not read locked.yml'}]})
    origin = proto if sent else ''
    refuses_all(place, 409, ['locked.yml'], lambda: place.save(proto, origin, originalId='locked.yml::web', configFile='other.yml'))
    refuses_all(place, 409, ['locked.yml'], lambda: place.save(proto, origin, originalId='other.yml::web', configFile='locked.yml'))
    refuses_all(place, 404 if sent else 409, [], lambda: place.save(proto, origin, originalId='gone.yml::web', configFile='other.yml'))


@pytest.mark.parametrize('sent', [
    {'serviceName': 'api'}, {'headersPresetPresent': 'true', 'headersPresetEnabled': 'true'}, {'serviceRef': 'nobody'},
    {'targetIp': ''}, {'serviceName': ''},
])
def test_no_refused_save_makes_a_backup(place, sent):
    two = twins(['http', 'tcp'], True)
    two['http']['routers']['api'] = {'rule': 'x', 'service': 'web-http'}
    two['http']['middlewares'] = {'web-headers': {'headers': {'frameDeny': True}}}
    place.write(two)
    before, kept = place.state(), backups()
    assert place.save('http', 'http', **sent).status_code in (400, 409)
    assert place.state() == before and backups() == kept
    refuses_all(place, 409, [TAKEN], lambda: place.save('tcp', 'http'))


@pytest.mark.parametrize('place', ['host'], indirect=True)
def test_a_config_file_named_like_an_agent_is_a_file(place, client, monkeypatch):
    place.only('agent_x.yml', twins(['http'], True))
    monkeypatch.setattr(env_mod, 'CONFIG_PATHS', [str(DYNAMIC_PATH), str(DYNAMIC_PATH.parent / 'agent_x.yml')])
    monkeypatch.setattr(env_mod, 'CONFIG_PATH', str(DYNAMIC_PATH))
    keep(**{'agent_x.yml::web': stored('tcp')})
    for form in ({'configFile': 'agent_x.yml'}, {}):
        for rid in ('agent_x.yml::web', 'web'):
            refuses_all(place, 409, ['route_type_needed', 'HTTP, TCP'], lambda form=form, rid=rid: drop(client, place, rid, **form))
    ok(drop(client, place, 'web', configFile='agent_x.yml', enabled='false'))
    assert keys() == [] and place.names('http', name='agent_x.yml') == ['web']


@pytest.mark.parametrize('odd', ['sctp', 'HTTP', 5, None, ['tcp']])
def test_a_stored_route_with_an_unknown_type_counts(place, client, odd):
    key = place.prefix + 'dynamic.yml::web'
    place.write(twins(['tcp'], True))
    keep(**{key: stored(odd)})
    for form in ({'configFile': 'dynamic.yml'}, {}):
        refuses_all(place, 409, ['route_type_needed'], lambda form=form: drop(client, place, 'dynamic.yml::web', **form))
    ok(drop(client, place, 'dynamic.yml::web', configFile='dynamic.yml', protocol='tcp'))
    assert keys() == [key] and not place.names('tcp')
    ok(drop(client, place, 'dynamic.yml::web', configFile='dynamic.yml'))
    assert keys() == []
    place.write(twins(['tcp'], True))
    keep(**{key: stored(odd)})
    ok(drop(client, place, 'dynamic.yml::web', configFile='dynamic.yml', enabled='false'))
    assert keys() == [] and place.names('tcp') == ['web']


@pytest.mark.parametrize('form', [
    {}, {'configFile': 'other.yml'}, {'protocol': 'http'}, {'enabled': 'false'}, {'enabled': 'true'},
    {'configFile': 'other.yml', 'protocol': 'http'}, {'configFile': 'other.yml', 'enabled': 'false', 'protocol': 'http'}])
def test_a_delete_stays_in_the_chosen_file(place, client, form):
    keep(**{place.prefix + 'dynamic.yml::web': stored()})
    refuses_all(place, 404, [], lambda: drop(client, place, 'other.yml::web', **form))
    if 'configFile' in form:
        refuses_all(place, 404, [], lambda: drop(client, place, 'web', **form))
    place.write(twins(['http'], True))
    refuses_all(place, 404, [], lambda: drop(client, place, 'other.yml::web', **form))
    refuses_all(place, 404, [], lambda: drop(client, place, 'gone.yml::web'))
    refuses_all(place, 404, [], lambda: drop(client, place, 'gone.yml::web', configFile='gone.yml'))


@pytest.mark.parametrize('rid', ['web', 'dynamic.yml::web'])
@pytest.mark.parametrize('form', [{}, {'protocol': 'http'}, {'enabled': 'false'}, {'configFile': 'dynamic.yml'}])
def test_a_delete_stays_on_the_chosen_server(place, client, form, rid):
    own = ['web', 'dynamic.yml::web'] if place.remote else ['agent_a1::web', 'agent_a1::dynamic.yml::web']
    keep(**{k: stored() for k in ['agent_a2::web', 'agent_a2::dynamic.yml::web', *own]})
    refuses_all(place, 404, [], lambda: drop(client, place, rid, **form))


@pytest.mark.parametrize('place', ['host'], indirect=True)
@pytest.mark.parametrize('form', [{}, {'enabled': 'false'}, {'protocol': 'http'}, {'configFile': 'dynamic.yml'}])
def test_the_key_of_another_server_only_works_when_that_server_is_gone(place, client, app_module, monkeypatch, form):
    monkeypatch.setattr(app_module, '_agent_by_id', lambda i: {'id': i} if i == 'a1' else None)
    keep(**{'agent_a1::web': stored(), 'agent_left::web': stored()})
    refuses_all(place, 404, [], lambda: drop(client, place, 'agent_a1::web', **form))
    ok(drop(client, place, 'agent_left::web', **form))
    assert keys() == ['agent_a1::web']
    place.only('dynamic.yml', twins(['http'], True))
    refuses_all(place, 404, [], lambda: drop(client, place, 'agent_a1::web', **form))


@pytest.mark.parametrize('rid', ['web', 'dynamic.yml::web', 'gone.yml::web', 'agent_x.yml::web', 'agent_web'])
@pytest.mark.parametrize('form', [{}, {'configFile': 'dynamic.yml'}, {'enabled': 'false'}, {'protocol': 'http'}])
def test_every_stored_route_can_be_removed(place, client, form, rid):
    keep(**{place.prefix + rid: stored()})
    ok(drop(client, place, rid, **form))
    assert keys() == []
