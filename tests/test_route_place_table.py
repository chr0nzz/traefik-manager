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
    World('bare name to move', 'web', '', {'dynamic.yml': WEB, 'other.yml': IDLE}),
    World('bare name of no route', 'web', '', {'dynamic.yml': IDLE, 'other.yml': IDLE}),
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
    return rows(code, **{'delete': NO, 'on': SAME, **more})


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
    'bare name to move': bare('200'),
    'bare name of no route': bare('404', off='404 200=', on='404 200='),
    'bare name several': bare('409'),
    'bare name live and stored': bare('409', off='200', on='409', raw_read='200', raw_save='200'),
}
BARE = {'delete': NO, 'off': '404 200=', 'raw_save': '404'}
WANT_STORED = {
    'file there': off('200'),
    'file gone': off('200', raw_save='404', delete_elsewhere='404', edit='409 409 200 200', rename='409 409 200 200', type='409 409 200 200'),
    'file gone folder of one': off('200', raw_save='404', move=NO),
    'file listed but not there': off('200', delete_elsewhere='404'),
    'file unreadable': off('409', raw_read='409', raw_save='409', off='409', delete_elsewhere='404'),
    'one file renamed': off('200', move=NO),
    'two folders': off('200', raw_save='404'),
    'bare name one': off('200', **BARE),
    'bare name several': off('409', **BARE),
    'other server only': off('404', **{**BARE, 'on': '404 200='}),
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
    def __init__(self, client, app_module, monkeypatch, world, remote, file=''):
        self.file = file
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
        return texts, YAML(typ='safe').load(SETTINGS_PATH.read_text()), backups(), len(self.posts), sorted(n for n in os.listdir(ROOT) if n.endswith(('.yml', '.yaml')))

    def save(self, typed, proto='http', target=None, name='web'):
        form = {'isEdit': 'true', 'originalId': self.world.rid, 'serviceName': name, 'protocol': proto, 'configFile': self.world.target if target is None else target,
                'httpRule': 'Host(`new.example.com`)', 'tcpRule': 'HostSNI(`new.example.com`)', 'entryPoints': ['new', 'new'],
                'certResolver': ['__disabled__', '__disabled__'], 'scheme': 'http', 'passHostHeader': 'true', 'targetIp': ['10.0.0.9'] * 3,
                'targetPort': ['99'] * 3, **({'originalProtocol': 'http'} if typed else {}), **({'originalConfigFile': self.file} if self.file else {}), **({'agent_id': 'a1'} if self.remote else {})}
        return post_form(self.client, '/save', **form)

    def drop(self, typed, **form):
        return post_form(self.client, f'/delete/{self.world.rid}', **form, **({'protocol': 'http'} if typed else {}), **({'agent_id': 'a1'} if self.remote else {}))

    def toggle(self, typed, enable):
        return post_json(self.client, f'/api/routes/{self.world.rid}/toggle', {'enable': enable, **self.place, **({'protocol': 'http'} if typed else {}), **({'agent_id': 'a1'} if self.remote else {})})

    @property
    def place(self):
        return {'configFile': self.file} if self.file else {}

    def run(self, act, typed):
        file, raw = self.file or self.world.rid.split('::')[0], f'/api/routes/{self.world.rid}/raw'
        return {
            'edit': lambda: self.save(typed),
            'rename': lambda: self.save(typed, name='fresh'),
            'move': lambda: self.save(typed, target='third.yml' if self.file else 'other.yml'),
            'type': lambda: self.save(typed, proto='tcp'),
            'delete': lambda: self.drop(typed, configFile=file),
            'delete elsewhere': lambda: self.drop(typed, configFile='dynamic.yml'),
            'delete by id': lambda: self.drop(typed),
            'off': lambda: self.toggle(typed, False),
            'on': lambda: self.toggle(typed, True),
            'raw read': lambda: self.client.get(raw, query_string={**self.place, **({'protocol': 'http'} if typed else {})}),
            'raw save': lambda: post_json(self.client, raw, {'content': RAW, **self.place, **({'protocol': 'http'} if typed else {})}),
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


THREE = {'dynamic.yml': WEB, 'other.yml': WEB, 'third.yml': IDLE}
NONE  = dict.fromkeys(THREE, IDLE)
KEPT  = ['dynamic.yml::web', 'other.yml::web']
SENT  = [
    (World('bare name', 'web', 'other.yml', THREE), 'other.yml', '200', {}),
    (World('named file', 'other.yml::web', 'other.yml', THREE), 'other.yml', '200', {}),
    (World('another file in the id', 'dynamic.yml::web', 'other.yml', THREE), 'other.yml', '404', {}),
    (World('no route there', 'web', 'other.yml', THREE), 'third.yml', '404', {'raw save': '404 409'}),
    (World('no such file', 'web', 'other.yml', THREE), 'gone.yml', '404', {}),
    (World('stored bare name', 'web', 'other.yml', NONE, KEPT), 'other.yml', '200', {'off': '404', 'raw read': '404', 'raw save': '404 409'}),
    (World('stored named file', 'other.yml::web', 'other.yml', NONE, KEPT), 'other.yml', '200', {'raw read': '404', 'raw save': '404 409'}),
    (World('stored and another file in the id', 'dynamic.yml::web', 'other.yml', NONE, KEPT), 'other.yml', '404', {}),
    (World('stored bare key of another file', 'web', 'other.yml', NONE, ['web']), 'other.yml', '404', {'raw save': '404 409'}),
]


@pytest.mark.parametrize('typed', [True, False], ids=['typed', 'untyped'])
@pytest.mark.parametrize('remote', [False, True], ids=['host', 'agent'])
@pytest.mark.parametrize('act', [a for a in ACTS if not a.startswith('delete ')])
@pytest.mark.parametrize('world, file, code, but', SENT, ids=[w[0].name for w in SENT])
def test_the_sent_file_is_the_file_of_the_route(client, app_module, monkeypatch, world, file, code, but, act, remote, typed):
    if remote and act.startswith('raw'):
        pytest.skip('the raw editor of an agent goes through the proxy')
    side  = Side(client, app_module, monkeypatch, world, remote, file)
    if world.saved == ['web']:
        settings_mod.update_settings(disabled_routes={side.prefix + 'web': {**stored(), 'configFile': 'dynamic.yml'}})
    was   = side.state()
    reply = side.run(act, typed)
    now   = side.state()
    codes = but.get(act, code).split()
    assert str(reply.status_code) == codes[0 if typed else -1], reply.get_json()
    assert now[0]['dynamic.yml'] == was[0]['dynamic.yml']
    if reply.status_code != 200:
        assert now == was


@pytest.mark.parametrize('call', ['toggle', 'raw'])
def test_a_file_that_is_no_text_is_refused(client, app_module, monkeypatch, call):
    side = Side(client, app_module, monkeypatch, World('bare', 'web', '', {'dynamic.yml': WEB}), False)
    was  = side.state()
    assert post_json(client, f'/api/routes/web/{call}', {'enable': False, 'content': RAW, 'configFile': ['dynamic.yml']}).status_code == 400
    assert side.state() == was


@pytest.mark.parametrize('remote', [False, True], ids=['host', 'agent'])
@pytest.mark.parametrize('typed', [True, False], ids=['typed', 'untyped'])
def test_an_edit_names_the_file_that_cannot_be_read(client, app_module, monkeypatch, remote, typed):
    side  = Side(client, app_module, monkeypatch, World('broken', 'web', 'dynamic.yml', {'dynamic.yml': IDLE}, unread=True), remote)
    was   = side.state()
    reply = side.save(typed)
    assert reply.status_code == 409 and 'locked.yml' in reply.get_json()['message'], reply.get_json()
    assert side.state() == was


@pytest.mark.parametrize('kept, code', [('dynamic.yml', 200), ('old.yml', 409)])
def test_switching_on_never_writes_over_the_only_file_of_an_older_agent(client, app_module, monkeypatch, kept, code):
    side = Side(client, app_module, monkeypatch, World('older', f'{kept}::off', '', {'main.yml': WEB}, single=None), True)
    settings_mod.update_settings(disabled_routes={side.prefix + f'{kept}::off': {**stored(), 'configFile': kept}})
    reply = side.toggle(True, True)
    assert reply.status_code == code, reply.get_json()
    assert set(side.files) == {'main.yml'} and 'web' in YAML(typ='safe').load(side.text('main.yml'))['http']['routers']
    side.file = 'main.yml'
    if code == 409:
        assert side.toggle(True, True).status_code == 200
    assert set(side.files) == {'main.yml'}
    assert sorted(YAML(typ='safe').load(side.text('main.yml'))['http']['routers']) == ['off', 'web']


@pytest.mark.parametrize('target, code', [('new.yml', 409), ('dynamic.yml', 200), ('', 200), ('main.yml', 200)])
@pytest.mark.parametrize('act', ['create', 'edit', 'rename', 'type', 'stored'])
def test_a_save_never_writes_over_the_only_file_of_an_older_agent(client, app_module, monkeypatch, act, target, code):
    keep  = {'routers': {'keep': {'rule': 'Host(`keep.example.com`)', 'service': 'keep'}}, 'services': {'keep': {'loadBalancer': {'servers': [{'url': 'http://keep'}]}}}}
    files = {'main.yml': {'http': {part: {**WEB['http'][part], **keep[part]} for part in keep}}}
    side  = Side(client, app_module, monkeypatch, World('older', 'web', target, files, single=None), True)
    if act == 'stored':
        side.world.rid = 'main.yml::off'
        settings_mod.update_settings(disabled_routes={side.prefix + 'main.yml::off': {**stored(), 'configFile': 'main.yml'}})
    was   = side.state()
    form  = {'proto': 'tcp'} if act == 'type' else {'name': 'fresh'} if act in ('create', 'rename') else {'name': 'off'} if act == 'stored' else {}
    side.world.rid = '' if act == 'create' else side.world.rid
    reply = side.save(act != 'create', **form)
    assert reply.status_code == code, reply.get_json()
    if code == 409:
        assert side.state() == was and 'main.yml' in reply.get_json()['message']
    assert set(side.files) == {'main.yml'}
    data  = YAML(typ='safe').load(side.text('main.yml'))
    names = {(proto, name) for proto, block in data.items() for name in block.get('routers') or {}}
    moved = {'create': {('http', 'web'), ('http', 'fresh')}, 'rename': {('http', 'fresh')}, 'type': {('tcp', 'web')}}.get(act, {('http', 'web')})
    assert names == {('http', 'keep')} | (moved if code == 200 else {('http', 'web')})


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
