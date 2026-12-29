import json
import os

import pytest
from conftest import DYNAMIC_PATH, SETTINGS_PATH, post_form, post_json
from ruamel.yaml import YAML
from test_same_name_chosen import stored
from test_same_name_refusals import backups
from test_same_name_routes import twins

import core.env as env_mod
import core.settings as settings_mod

RAW = 'http:\n  routers:\n    web:\n      rule: Host(`raw.example.com`)\n      service: web-http\n  services:\n    web-http:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.1:80\n'
WEB, OFF, IDLE = twins(['http'], True), twins(['udp'], True), {}
SAME, NO = '200=', '-'
ROOT = DYNAMIC_PATH.parent


class World:
    def __init__(self, name, rid, target='', files=None, saved=(), single=False, folder=False, unread=False, sides=('host', 'agent'), listed=()):
        self.name, self.rid, self.target, self.saved = name, rid, target, list(saved)
        self.files, self.single, self.folder, self.unread, self.sides, self.listed = files or {}, single, folder, unread, sides, listed


TWO = {'a/dynamic.yml': IDLE, 'b/dynamic.yml': WEB, 'other.yml': IDLE}
LIVE = [
    World('file there', 'dynamic.yml::web', 'dynamic.yml', {'dynamic.yml': WEB, 'other.yml': IDLE}),
    World('file gone', 'gone.yml::web', 'dynamic.yml', {'dynamic.yml': WEB, 'other.yml': IDLE}),
    World('file gone folder of one', 'gone.yml::web', 'dynamic.yml', {'dynamic.yml': WEB}, folder=True),
    World('file listed but not there', 'gone.yml::web', 'dynamic.yml', {'dynamic.yml': WEB, 'other.yml': IDLE}, listed=['gone.yml'], sides=['host']),
    World('file unreadable', 'locked.yml::web', 'dynamic.yml', {'dynamic.yml': WEB, 'other.yml': IDLE}, unread=True),
    World('one file renamed', 'dynamic.yml::web', 'main.yml', {'main.yml': WEB}, single=True),
    World('one file agent does not say', 'dynamic.yml::web', 'main.yml', {'main.yml': WEB}, single=None, sides=['agent']),
    World('two folders one route', 'dynamic.yml::web', 'dynamic.yml', TWO, sides=['host']),
    World('two folders two routes', 'dynamic.yml::web', 'dynamic.yml', {**TWO, 'a/dynamic.yml': WEB}, sides=['host']),
    World('bare name one', 'web', '', {'dynamic.yml': IDLE, 'other.yml': WEB}),
    World('bare name several', 'web', '', {'dynamic.yml': WEB, 'other.yml': WEB}),
    World('bare name live and stored', 'web', '', {'dynamic.yml': WEB, 'other.yml': IDLE}, ['other.yml::web']),
]
STORED = [
    World('file there', 'dynamic.yml::web', 'dynamic.yml', {'dynamic.yml': IDLE, 'other.yml': IDLE}, ['dynamic.yml::web']),
    World('file gone', 'gone.yml::web', 'gone.yml', {'dynamic.yml': OFF, 'other.yml': IDLE}, ['gone.yml::web']),
    World('file gone folder of one', 'gone.yml::web', 'gone.yml', {'dynamic.yml': OFF}, ['gone.yml::web'], folder=True),
    World('file listed but not there', 'gone.yml::web', 'gone.yml', {'dynamic.yml': OFF, 'other.yml': IDLE}, ['gone.yml::web'], listed=['gone.yml'], sides=['host']),
    World('file unreadable', 'locked.yml::web', 'locked.yml', {'dynamic.yml': IDLE, 'other.yml': IDLE}, ['locked.yml::web'], unread=True),
    World('one file renamed', 'dynamic.yml::web', 'main.yml', {'main.yml': IDLE}, ['dynamic.yml::web'], single=True),
    World('two folders', 'dynamic.yml::web', 'dynamic.yml', {**TWO, 'b/dynamic.yml': IDLE}, ['dynamic.yml::web'], sides=['host']),
    World('bare name one', 'web', '', {'dynamic.yml': IDLE, 'other.yml': IDLE}, ['other.yml::web']),
    World('bare name several', 'web', '', {'dynamic.yml': IDLE, 'other.yml': IDLE}, ['dynamic.yml::web', 'other.yml::web']),
    World('other server only', 'web', '', {'dynamic.yml': IDLE, 'other.yml': IDLE}),
]
ACTS = ('edit', 'rename', 'move', 'type', 'delete', 'delete elsewhere', 'delete by id', 'off', 'on', 'raw read', 'raw save')


def rows(code, **more):
    return {**dict.fromkeys(ACTS, code), 'delete elsewhere': NO, **{k.replace('_', ' '): v for k, v in more.items()}}


def bare(code, **more):
    return rows(code, **{'move': NO, 'delete': NO, 'on': SAME, **more})


def off(code, **more):
    return rows(code, **{'raw_read': '404', 'raw_save': '404 409', 'off': SAME, **more})


GONE = rows('404', delete_elsewhere='404')
WANT = {
    'file there': rows('200', on=SAME),
    'file gone': GONE,
    'file gone folder of one': GONE,
    'file listed but not there': {**GONE, 'raw save': '404 409'},
    'file unreadable': rows('409', delete_elsewhere='404'),
    'one file renamed': rows('200', move=NO, on=SAME),
    'one file agent does not say': rows('404', move=NO),
    'two folders one route': rows('200', on=SAME),
    'two folders two routes': rows('409', on=SAME),
    'bare name one': bare('200'),
    'bare name several': bare('409'),
    'bare name live and stored': bare('409', off='200', on='409', raw_read='200', raw_save='200'),
}
BARE = {'move': NO, 'delete': NO, 'off': '404 200=', 'raw_save': '404'}
WANT_STORED = {
    'file there': off('200'),
    'file gone': off('200', raw_save='404', delete_elsewhere='404', edit='409 409 200 200', rename='409 409 200 200', type='409 409 200 200'),
    'file gone folder of one': off('200', raw_save='404', delete_elsewhere='404', move=NO),
    'file listed but not there': off('200', delete_elsewhere='404'),
    'file unreadable': off('409', raw_read='409', raw_save='409', off='409', delete_elsewhere='404'),
    'one file renamed': off('200', move=NO),
    'two folders': off('200', raw_save='404'),
    'bare name one': off('200', **BARE),
    'bare name several': off('409', **BARE),
    'other server only': off('404', **{**BARE, 'edit': '404 200', 'rename': '404 200', 'type': '404 200', 'on': '404 200='}),
}


def cases(worlds, want):
    for world in worlds:
        assert set(want[world.name]) == set(ACTS)
        for act in ACTS:
            codes = want[world.name][act].split()
            for h, side in enumerate(('host', 'agent')):
                for u, typed in enumerate((True, False)):
                    if codes == [NO] or side not in world.sides or side == 'agent' and act.startswith('raw'):
                        continue
                    code = codes[0] if len(codes) == 1 else codes[u] if len(codes) == 2 else codes[u + 2 * h]
                    yield pytest.param(world, act, side, typed, code, id=f'{world.name}-{act}-{side}-{"typed" if typed else "untyped"}')


class Reply:
    status_code, ok, text = 200, True, ''

    def __init__(self, body):
        self.body = body

    def json(self):
        return self.body

    def raise_for_status(self):
        return None


class Side:
    def __init__(self, client, app_module, monkeypatch, world, remote):
        self.client, self.world, self.remote, self.posts = client, world, remote, []
        self.prefix = 'agent_a1::' if remote else ''
        self.files  = {n: json.dumps(c) for n, c in world.files.items()}
        base = ROOT / 'conf' if world.folder else ROOT
        self.paths = {}
        if remote:
            monkeypatch.setattr(app_module, '_agent_by_id', lambda i: {'id': i, 'name': i, 'url': 'http://agent.invalid', 'api_key': 'k'} if i == 'a1' else None)
            monkeypatch.setattr(app_module, '_agent_request', self.ask)
            monkeypatch.setattr(app_module._agen, '_agent_request', self.ask)
        else:
            listed = [*world.files, *(['locked.yml'] if world.unread else []), *world.listed]
            self.paths = {n: base / n for n in listed}
            for name, path in self.paths.items():
                path.parent.mkdir(parents=True, exist_ok=True)
                path.unlink(missing_ok=True)
                if name not in world.listed:
                    path.write_text(self.files.get(name, 'http: ['))
            paths = [str(p) for p in self.paths.values()]
            for name, value in (('CONFIG_PATHS', paths), ('CONFIG_PATH', paths[0]), ('MULTI_CONFIG', len(paths) > 1)):
                monkeypatch.setattr(env_mod, name, value)
            if world.folder:
                monkeypatch.setattr(env_mod, 'ACTIVE_CONFIG_DIR', str(base))
                monkeypatch.setattr(app_module, 'ACTIVE_CONFIG_DIR', str(base))
                monkeypatch.setattr(env_mod, 'refresh_config_paths', lambda force=False: paths)
                monkeypatch.setattr(app_module._cfg, 'is_safe_path', lambda path: True)
        kept = {self.prefix + k: {**stored(), 'configFile': k.split('::')[0]} for k in world.saved}
        settings_mod.update_settings(disabled_routes=kept, managed_middlewares={
            self.prefix + 'tp::web-transport': {'kind': 'route-transport', 'route': 'web'}, self.prefix + 'web-headers': {'kind': 'route-headers', 'route': 'web'}})

    def ask(self, agent, method, path, **kwargs):
        if method == 'POST' and path == '/api/configs':
            self.posts.append(kwargs['json']['name'])
            self.files[kwargs['json']['name']] = kwargs['json']['content']
        body = {'files': [{'name': n, 'content': c} for n, c in self.files.items()], 'ok': True}
        if self.world.single is not None:
            body['single'] = self.world.single
        if self.world.unread:
            body['unreadable'] = [{'name': 'locked.yml', 'code': 'file_unreadable', 'error': 'could not read locked.yml'}]
        return Reply(body)

    def text(self, name):
        if self.remote:
            return self.files.get(name)
        return self.paths[name].read_text() if self.paths[name].exists() else None

    def state(self):
        texts = {n: self.text(n) for n in (self.files if self.remote else self.paths)}
        return texts, YAML(typ='safe').load(SETTINGS_PATH.read_text()), backups(), len(self.posts), sorted(os.listdir(ROOT))

    def save(self, typed, proto='http', target=None, name='web'):
        form = {'isEdit': 'true', 'originalId': self.world.rid, 'serviceName': name, 'protocol': proto, 'configFile': self.world.target if target is None else target,
                'httpRule': 'Host(`new.example.com`)', 'tcpRule': 'HostSNI(`new.example.com`)', 'entryPoints': ['new', 'new'],
                'certResolver': ['__disabled__', '__disabled__'], 'scheme': 'http', 'passHostHeader': 'true', 'targetIp': ['10.0.0.9'] * 3,
                'targetPort': ['99'] * 3, **({'originalProtocol': 'http'} if typed else {}), **({'agent_id': 'a1'} if self.remote else {})}
        return post_form(self.client, '/save', **form)

    def drop(self, typed, **form):
        return post_form(self.client, f'/delete/{self.world.rid}', **form, **({'protocol': 'http'} if typed else {}), **({'agent_id': 'a1'} if self.remote else {}))

    def toggle(self, typed, enable):
        return post_json(self.client, f'/api/routes/{self.world.rid}/toggle', {'enable': enable, **({'protocol': 'http'} if typed else {}), **({'agent_id': 'a1'} if self.remote else {})})

    def run(self, act, typed):
        file, raw = self.world.rid.split('::')[0], f'/api/routes/{self.world.rid}/raw'
        return {
            'edit': lambda: self.save(typed),
            'rename': lambda: self.save(typed, name='fresh'),
            'move': lambda: self.save(typed, target='other.yml'),
            'type': lambda: self.save(typed, proto='tcp'),
            'delete': lambda: self.drop(typed, configFile=file),
            'delete elsewhere': lambda: self.drop(typed, configFile='dynamic.yml'),
            'delete by id': lambda: self.drop(typed),
            'off': lambda: self.toggle(typed, False),
            'on': lambda: self.toggle(typed, True),
            'raw read': lambda: self.client.get(raw, query_string={'protocol': 'http'} if typed else {}),
            'raw save': lambda: post_json(self.client, raw, {'content': RAW, **({'protocol': 'http'} if typed else {})}),
        }[act]()


def check(side, act, typed, code):
    was   = side.state()
    reply = side.run(act, typed)
    now   = side.state()
    body  = reply.get_json()
    assert str(reply.status_code) == code.rstrip('='), body
    if reply.status_code != 200:
        assert body.get('message') or body.get('error')
    if reply.status_code != 200 or code.endswith('=') or act == 'raw read':
        assert now == was
    else:
        assert now != was
        for name, text in was[0].items():
            if text and '"udp"' in text:
                assert YAML(typ='safe').load(now[0][name])['udp'] == OFF['udp']


@pytest.mark.parametrize('world, act, side, typed, code', cases(LIVE, WANT))
def test_every_action_picks_one_live_route(client, app_module, monkeypatch, world, act, side, typed, code):
    check(Side(client, app_module, monkeypatch, world, side == 'agent'), act, typed, code)


@pytest.mark.parametrize('world, act, side, typed, code', cases(STORED, WANT_STORED))
def test_every_action_picks_one_stored_route(client, app_module, monkeypatch, world, act, side, typed, code):
    check(Side(client, app_module, monkeypatch, world, side == 'agent'), act, typed, code)


def test_a_route_of_two_folders_goes_back_to_its_file(client, app_module, monkeypatch):
    side = Side(client, app_module, monkeypatch, World('two folders', 'dynamic.yml::web', 'dynamic.yml', TWO), False)
    empty = side.text('a/dynamic.yml')

    def web():
        assert side.text('a/dynamic.yml') == empty
        return ((YAML(typ='safe').load(side.text('b/dynamic.yml')) or {}).get('http') or {}).get('routers') or {}

    assert side.toggle(True, False).status_code == 200 and not web()
    assert side.toggle(True, True).status_code == 200 and list(web()) == ['web']
    assert side.toggle(True, False).status_code == 200 and side.save(True).status_code == 200 and not web()
    assert side.toggle(True, True).status_code == 200 and web()['web']['entryPoints'] == ['new']


@pytest.mark.parametrize('act', ['delete', 'edit', 'rename'])
def test_a_full_path_chooses_between_two_folders(client, app_module, monkeypatch, act):
    side = Side(client, app_module, monkeypatch, World('two folders', 'dynamic.yml::web', '', {**TWO, 'a/dynamic.yml': WEB}), False)
    full, was = str(side.paths['b/dynamic.yml']), side.text('a/dynamic.yml')
    reply = side.drop(False, configFile=full) if act == 'delete' else side.save(False, target=full, name='fresh' if act == 'rename' else 'web')
    assert reply.status_code == 200, reply.get_json()
    assert side.text('a/dynamic.yml') == was != side.text('b/dynamic.yml')


def test_a_raw_save_creates_a_listed_file(client, app_module, monkeypatch):
    side = Side(client, app_module, monkeypatch, World('listed', 'new.yml::web', '', {'dynamic.yml': OFF}, listed=['new.yml']), False)
    was = side.text('dynamic.yml')
    assert side.run('raw save', False).status_code == 200
    assert side.text('dynamic.yml') == was and 'raw.example.com' in side.text('new.yml')
