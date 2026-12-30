import copy
import json

import pytest
import requests
from conftest import DYNAMIC_PATH, post_form

import core.config as cfg_mod
import core.env as env
import core.settings as settings_mod

ROOT  = DYNAMIC_PATH.parent
STRIP = {'stripPrefix': {'prefixes': ['/x']}}
ALLOW = {'ipAllowList': {'sourceRange': ['10.0.0.0/8']}}
NAMES = ('a.yml', 'b.yml')


def route(*middlewares):
    return {'rule': 'Host(`x`)', 'service': 's', 'middlewares': list(middlewares)}


def kept(protocol, *middlewares):
    return {'protocol': protocol, 'router': route(*middlewares), 'service': {}, 'configFile': 'b.yml'}


HOME = {'http': {'routers': {'home': route('auth')}, 'middlewares': {'auth': STRIP, 'other': STRIP}}}
AWAY = {
    'http': {'routers': {'web': route('auth', 'other'), 'only': route('auth@file'), 'docker': route('auth@docker')},
             'middlewares': {'stack': {'chain': {'middlewares': ['auth', 'other']}}}},
    'tcp': {'routers': {'db': route('auth')}, 'middlewares': {'auth': ALLOW}},
}
USERS = ['home', 'off', 'only', 'stack', 'web']


class Reply:
    def __init__(self, body=None, status=200):
        self.status_code, self.ok, self.body = status, status < 400, body or {'ok': True}

    def json(self):
        return self.body

    def raise_for_status(self):
        if self.status_code >= 400:
            raise requests.HTTPError(str(self.status_code), response=self)


class Files:
    def __init__(self, client, app, monkeypatch, remote):
        self.client, self.app, self.remote, self.writes, self.refuse, self.docs = client, app, remote, [], None, {}
        self.scope = 'agent_a1::' if remote else ''
        if remote:
            monkeypatch.setattr(app, '_agent_by_id', lambda i: {'id': 'a1', 'name': 'edge', 'url': 'http://agent.invalid', 'api_key': 'k'} if i == 'a1' else None)
            monkeypatch.setattr(app, '_agent_request', self.ask)
            monkeypatch.setattr(app._agen, '_agent_request', self.ask)
            monkeypatch.setattr(app, '_git_push_agent_if_enabled', lambda *a: None)
        else:
            paths = [str(ROOT / n) for n in NAMES]
            for name, value in (('CONFIG_PATHS', paths), ('CONFIG_PATH', paths[0]), ('MULTI_CONFIG', True)):
                monkeypatch.setattr(env, name, value)
            write = cfg_mod.write_config_text

            def watched(text, path):
                if str(path) in paths:
                    self.gate(str(path).rsplit('/', 1)[-1])
                write(text, path)

            monkeypatch.setattr(cfg_mod, 'write_config_text', watched)

    def gate(self, name):
        self.writes.append(name)
        if self.refuse and self.refuse(name, self.writes):
            raise OSError(28, 'No space left on device')

    def ask(self, agent, method, path, **kwargs):
        if method == 'POST':
            try:
                self.gate(kwargs['json']['name'])
            except OSError:
                return Reply({'error': 'disk full'}, 500)
            self.docs[kwargs['json']['name']] = kwargs['json']['content']
            return Reply()
        if path == '/api/configs':
            return Reply({'files': [{'name': n, 'content': c} for n, c in self.docs.items()], 'single': False})
        return Reply({'http': [], 'tcp': []})

    def put(self, a=HOME, b=AWAY, stored=None):
        self.writes, self.refuse = [], None
        self.docs = {'a.yml': json.dumps(a), 'b.yml': b if isinstance(b, str) else json.dumps(b)}
        if not self.remote:
            for name, text in self.docs.items():
                (ROOT / name).write_text(text)
        mine = stored if stored is not None else {'b.yml::off': kept('http', 'auth'), 'b.yml::offtcp': kept('tcp', 'auth')}
        others = 'agent_zz::b.yml::else'
        settings_mod.update_settings(managed_middlewares={}, disabled_routes={**{self.scope + k: v for k, v in mine.items()}, others: kept('http', 'auth')})

    def text(self, name):
        return self.docs[name] if self.remote else (ROOT / name).read_text()

    def stored(self):
        return copy.deepcopy(settings_mod.load_settings()['disabled_routes'])

    def refs(self):
        out = {}
        for name in NAMES:
            doc = cfg_mod.load_config_text(self.text(name), name)
            for proto in ('http', 'tcp'):
                block = doc.get(proto) or {}
                for rname, r in (block.get('routers') or {}).items():
                    out[name, proto, rname] = list(r.get('middlewares') or [])
                for mname, m in (block.get('middlewares') or {}).items():
                    if 'chain' in m:
                        out[name, proto, mname] = list(m['chain'].get('middlewares') or [])
        for key, snap in self.stored().items():
            out['off', snap['protocol'], key] = list(snap['router'].get('middlewares') or [])
        return out

    def state(self):
        return {n: cfg_mod.load_config_text(self.text(n), n) for n in NAMES}, self.stored()

    def defined(self, name, proto='http'):
        return [n for n in NAMES if name in ((cfg_mod.load_config_text(self.text(n), n).get(proto) or {}).get('middlewares') or {})]

    def dangling(self):
        return [k for k, refs in self.refs().items() if k[0] != 'off' for ref in refs
                if '@' not in ref.replace('@file', '') and not self.defined(ref.split('@')[0], k[1])]

    def delete(self, force=True, name='auth', **form):
        return post_form(self.client, f'/delete-middleware/{name}', **{'configFile': 'a.yml', 'mwProtocol': 'http', **form},
                         **({'force': 'true'} if force else {}), **({'agent_id': 'a1'} if self.remote else {}))

    def rename(self, to='fresh', proto='http', content='stripPrefix:\n  prefixes: [/y]', **form):
        return post_form(self.client, '/save-middleware', **{'configFile': 'a.yml', 'middlewareName': to, 'mwProtocol': proto, 'middlewareContent': content,
                         'isMwEdit': 'true', 'originalMwId': 'auth', 'originalMwProtocol': 'http', **form}, **({'agent_id': 'a1'} if self.remote else {}))


@pytest.fixture(params=['host', 'agent'])
def files(request, client, app_module, monkeypatch):
    yield Files(client, app_module, monkeypatch, request.param == 'agent')
    for name in NAMES:
        (ROOT / name).unlink(missing_ok=True)
    settings_mod.update_settings(managed_middlewares={}, disabled_routes={})


def changed(was, now):
    return {k for k in was if was[k] != now.get(k)}


@pytest.mark.parametrize('form', [{}, {'configFile': ''}])
def test_a_confirmed_delete_reaches_every_file_and_stored_route(files, form):
    files.put()
    was   = files.refs()
    asked = files.delete(force=False, **form)
    assert asked.status_code == 409 and sorted(asked.get_json()['inUseBy']) == USERS
    assert files.refs() == was and files.writes == []
    assert files.delete(**form).status_code == 200
    now = files.refs()
    assert changed(was, now) == {('a.yml', 'http', 'home'), ('b.yml', 'http', 'web'), ('b.yml', 'http', 'only'), ('b.yml', 'http', 'stack'), ('off', 'http', files.scope + 'b.yml::off')}
    assert len(changed(was, now)) == len(asked.get_json()['inUseBy'])
    assert now['b.yml', 'http', 'web'] == ['other'] == now['b.yml', 'http', 'stack']
    assert files.defined('auth') == [] and files.defined('auth', 'tcp') == ['b.yml'] and files.dangling() == []


def test_routes_with_one_name_are_counted_one_by_one(files):
    files.put(a={'http': {'routers': {'web': route('auth')}, 'middlewares': {'auth': STRIP}}}, b={'http': {'routers': {'web': route('auth')}}}, stored={})
    was   = files.refs()
    asked = files.delete(force=False)
    assert asked.get_json()['inUseBy'] == ['web (a.yml)', 'web (b.yml)']
    assert files.delete().status_code == 200
    assert len(changed(was, files.refs())) == 2


@pytest.mark.parametrize('force', [False, True])
def test_a_second_file_with_the_name_keeps_the_routes_and_is_no_question(files, force):
    twin = copy.deepcopy(AWAY)
    twin['http']['middlewares']['auth'] = ALLOW
    files.put(b=twin)
    was = files.refs()
    assert files.delete(force=force).status_code == 200
    assert files.refs() == was and files.defined('auth') == ['b.yml'] and files.writes == ['a.yml']


@pytest.mark.parametrize('call', ['delete', 'rename'])
def test_a_file_that_cannot_be_read_stops_it(files, call):
    files.put(b='http: [\n')
    was = files.text('a.yml')
    r = getattr(files, call)()
    assert r.status_code == 409 and 'b.yml' in r.get_json()['message']
    assert files.text('a.yml') == was and files.writes == []


def test_the_definition_goes_last(files):
    files.put()
    assert files.delete().status_code == 200
    assert files.writes == ['b.yml', 'a.yml']


@pytest.mark.parametrize('call', ['delete', 'rename'])
@pytest.mark.parametrize('name', NAMES)
def test_a_write_that_fails_changes_nothing(files, call, name):
    files.put()
    was = files.state()
    files.refuse = lambda n, writes: n == name and writes.count(n) == (2 if call == 'rename' and n == 'a.yml' else 1)
    r = getattr(files, call)()
    assert r.status_code == 500 and name in r.get_json()['message'], r.get_json()
    assert files.state() == was and files.dangling() == []


@pytest.mark.parametrize('call', ['delete', 'rename'])
def test_a_failure_that_cannot_be_undone_breaks_no_route(files, call):
    files.put()
    for broken in range(1, 5):
        files.put()
        files.refuse = lambda n, writes, at=broken: len(writes) >= at
        r = getattr(files, call)()
        assert files.dangling() == [], (broken, files.refs())
        if r.status_code == 500 and broken > 1:
            assert 'a.yml' in r.get_json()['message'] or 'b.yml' in r.get_json()['message']


def test_a_rename_reaches_every_file_and_stored_route(files):
    files.put()
    was = files.refs()
    assert files.rename().status_code == 200
    now = files.refs()
    assert {k for k in changed(was, now)} == {('a.yml', 'http', 'home'), ('b.yml', 'http', 'web'), ('b.yml', 'http', 'only'), ('b.yml', 'http', 'stack'), ('off', 'http', files.scope + 'b.yml::off')}
    assert now['b.yml', 'http', 'web'] == ['fresh', 'other'] and now['off', 'http', files.scope + 'b.yml::off'] == ['fresh']
    assert files.defined('auth') == [] and files.defined('fresh') == ['a.yml'] and files.dangling() == []


@pytest.mark.parametrize('to', ['auth', 'fresh'])
def test_a_used_middleware_does_not_change_its_type(files, to):
    home = copy.deepcopy(HOME)
    home['http']['middlewares']['auth'] = ALLOW
    away = copy.deepcopy(AWAY)
    del away['tcp']
    files.put(a=home, b=away)
    was = files.state()
    r = files.rename(to=to, proto='tcp', content='ipAllowList:\n  sourceRange: [10.0.0.0/8]')
    assert r.status_code == 409 and sorted(r.get_json()['inUseBy']) == USERS
    assert files.state() == was
    files.put(a={'http': {'middlewares': {'auth': ALLOW}}}, b={}, stored={})
    assert files.rename(to=to, proto='tcp', content='ipAllowList:\n  sourceRange: [10.0.0.0/8]').status_code == 200
    assert files.defined('auth') == [] and files.defined(to, 'tcp') == ['a.yml']


def test_a_read_only_folder_is_named_before_anything_changes(client, app_module, monkeypatch, tmp_path):
    files = Files(client, app_module, monkeypatch, False)
    (tmp_path / 'ro').mkdir()
    away = tmp_path / 'ro' / 'b.yml'
    away.write_text(json.dumps(AWAY))
    (ROOT / 'a.yml').write_text(json.dumps(HOME))
    monkeypatch.setattr(env, 'CONFIG_PATHS', [str(ROOT / 'a.yml'), str(away)])
    monkeypatch.setattr(app_module, '_file_blocked', lambda path: path == str(away))
    made = []
    monkeypatch.setattr(app_module, 'create_backup', lambda p: made.append(p))
    r = files.delete()
    assert r.status_code == 409 and 'b.yml' in r.get_json()['message']
    assert (ROOT / 'a.yml').read_text() == json.dumps(HOME) and made == [] and files.writes == []
    (ROOT / 'a.yml').unlink()


def test_a_folder_without_write_access_is_blocked(app_module, tmp_path):
    import os
    file = tmp_path / 'x.yml'
    file.write_text('')
    assert not app_module._file_blocked(str(file))
    tmp_path.chmod(0o555)
    try:
        if os.access(tmp_path, os.W_OK):
            pytest.skip('root writes everywhere')
        assert app_module._file_blocked(str(file)) and app_module._file_blocked(str(tmp_path / 'new.yml'))
    finally:
        tmp_path.chmod(0o755)
