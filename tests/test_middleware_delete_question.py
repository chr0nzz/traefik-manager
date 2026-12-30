import pytest
from conftest import post_form
from test_middleware_used_in_other_files import ALLOW, NAMES, ROOT, STRIP, Files, kept, route

import core.settings as settings_mod

BASIC  = {'basicAuth': {'users': ['a:b']}}
DIGEST = {'digestAuth': {'users': ['a:b:c']}}
PLUGIN = {'plugin': {'bouncer': {'enabled': True}}}
LOSE   = 'Without it, these routes lose their sign-in or allow list: '
CHAIN  = 'These routes use it through a chain: '
MAYBE  = 'If it is a sign-in, they are open to everyone'


def chain(*members):
    return {'chain': {'middlewares': list(members)}}


@pytest.fixture(params=['host', 'agent'])
def files(request, client, app_module, monkeypatch):
    made = Files(client, app_module, monkeypatch, request.param == 'agent')
    yield made
    for name in NAMES:
        (ROOT / name).unlink(missing_ok=True)
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})


def setup(files, auth, stored=None, **more):
    files.put(a={'http': {'middlewares': {'auth': auth, **more}}},
              b={'http': {'routers': {'web': route('auth'), 'far': route('outer@file'), 'free': route('other', 'auth@docker')},
                          'middlewares': {'stack': chain('auth', 'other'), 'outer': chain('stack@file'), 'other': STRIP}}},
              stored=stored or {})


@pytest.mark.parametrize('auth', [BASIC, DIGEST, ALLOW, {'forwardAuth': {'address': 'http://x'}}, {'BasicAuth': {}}])
def test_routes_that_lose_their_sign_in_are_named(files, auth):
    setup(files, auth, {'b.yml::off': kept('http', 'stack')})
    body = files.delete(force=False)
    assert body.status_code == 409
    body = body.get_json()
    assert body['inUseBy'] == ['stack', 'web'] and body['externalUsers'] == []
    assert body['viaChain'] == ['far', 'off'] and body['opens'] == ['far', 'off', 'web']
    assert body['warning'] == f'{CHAIN}far, off. {LOSE}far, off, web'
    assert body['message'] == f"auth is still used by stack, web. {body['warning']}" and 'mayOpen' not in body
    assert files.writes == []


def test_routes_behind_a_chain_are_listed_without_a_sign_in(files):
    setup(files, STRIP)
    body = files.delete(force=False).get_json()
    assert body['viaChain'] == ['far'] and body['warning'] == f'{CHAIN}far'
    assert 'opens' not in body and 'mayOpen' not in body


def test_a_middleware_without_chains_or_sign_in_asks_as_before(files):
    files.put(a={'http': {'routers': {'web': route('auth')}, 'middlewares': {'auth': STRIP}}}, b={}, stored={})
    assert files.delete(force=False).get_json() == {'ok': False, 'inUseBy': ['web'], 'externalUsers': [], 'message': 'auth is still used by web'}


def test_a_plugin_may_be_the_sign_in(files):
    setup(files, PLUGIN)
    body = files.delete(force=False).get_json()
    assert body['mayOpen'] == ['far', 'web'] and 'opens' not in body
    assert 'If that plugin does the sign-in, these routes lose it: far, web' in body['warning']


@pytest.mark.parametrize('member, field', [('login', 'opens'), ('login@file', 'opens'), ('authelia@docker', 'mayOpen'), ('other', None)])
def test_a_chain_is_judged_by_what_is_in_it(files, member, field):
    setup(files, chain(member), login=BASIC)
    body = files.delete(force=False).get_json()
    assert [key for key in ('opens', 'mayOpen') if key in body] == ([field] if field else [])
    if field:
        assert body[field] == ['far', 'web']
    assert (MAYBE in body.get('warning', '')) == (member == 'authelia@docker')


def test_chains_that_name_each_other_end(files):
    setup(files, chain('stack'))
    assert files.delete(force=False).get_json()['viaChain'] == ['far']


def test_same_named_routes_are_told_apart(files):
    files.put(a={'http': {'routers': {'web': route('auth')}, 'middlewares': {'auth': BASIC}}},
              b={'http': {'routers': {'web': route('stack')}, 'middlewares': {'stack': chain('auth')}}}, stored={})
    body = files.delete(force=False).get_json()
    assert body['inUseBy'] == ['stack', 'web (a.yml)'] and body['viaChain'] == ['web (b.yml)']


def test_routers_of_other_providers_behind_a_chain_are_named(files, monkeypatch):
    setup(files, BASIC)
    live = [{'name': 'auth@file', 'usedBy': ['api@docker', 'web@file']}, {'name': 'stack@file', 'usedBy': ['shop@docker', 'api@docker']}]
    monkeypatch.setattr(files.app, 'traefik_api_get_all', lambda path: live)
    asked = files.ask
    if files.remote:
        reply = type(asked(None, 'GET', '/x'))
        monkeypatch.setattr(files.app, '_agent_request',
                            lambda a, m, path, **kw: reply({'http': live, 'tcp': []}) if path == '/api/traefik/middlewares' else asked(a, m, path, **kw))
    body = files.delete(force=False).get_json()
    assert body['externalUsers'] == ['api@docker'] and body['inUseBy'] == ['stack', 'web', 'api@docker']
    assert body['viaChain'] == ['far', 'shop@docker'] and body['opens'] == ['far', 'web', 'shop@docker']


def twins(files, **b):
    files.put(a={'http': {'routers': {'web': route('auth')}, 'middlewares': {'auth': BASIC}}},
              b={'http': {'routers': {'far': route('stack')}, 'middlewares': {'auth': STRIP, 'stack': chain('auth')}}, **b}, stored={})


def test_a_second_definition_is_a_question_of_its_own(files):
    twins(files)
    was  = files.refs()
    body = files.delete(force=False)
    assert body.status_code == 409 and files.writes == []
    body = body.get_json()
    assert body['inUseBy'] == [] == body['externalUsers'] and body['needsConfirm'] is True
    assert body['definedIn'] == ['b.yml'] and body['keptBy'] == ['far', 'stack', 'web']
    assert body['message'] == ('auth is also defined in b.yml. These keep the name and then use the settings from there: far, stack, web. '
                               'If this one is a sign-in and the other is not, their routes are open to everyone')
    assert files.delete().status_code == 200
    assert files.refs() == was and files.defined('auth') == ['b.yml'] and files.writes == ['a.yml']


def test_a_second_definition_nobody_uses_is_no_question(files):
    files.put(a={'http': {'middlewares': {'auth': BASIC}}}, b={'http': {'middlewares': {'auth': STRIP}}}, stored={})
    assert files.delete(force=False).status_code == 200


def test_deleting_all_definitions_is_the_usual_question(files):
    twins(files)
    body = post_form(files.client, '/delete-middleware/auth', mwProtocol='http', **({'agent_id': 'a1'} if files.remote else {})).get_json()
    assert body['inUseBy'] == ['stack', 'web'] and body['opens'] == ['far', 'web']
