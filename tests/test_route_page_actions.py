import json
import os
import shutil
import socket
import subprocess
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import pytest
from conftest import start_page_host
from ruamel.yaml import YAML

ROOT = Path(__file__).resolve().parent.parent
TYPES = ('http', 'tcp', 'udp')
AGENT_KEY = 'k' * 64
RULE = {'http': {'rule': 'Host(`x.example.com`) && PathPrefix(`/x`)'}, 'tcp': {'rule': 'HostSNI(`*`)'}, 'udp': {}}
REAL_OLD = [p for p in os.environ.get('TM_PAGE_AGENTS', '').split(',') if p]

pytestmark = pytest.mark.skipif(not (shutil.which('node') and shutil.which('go')), reason='needs Node and Go')


def server(proto):
    return {'url': 'http://10.0.0.1:80'} if proto == 'http' else {'address': '10.0.0.1:80'}


def file_with(*names):
    out = {}
    for one in names:
        proto, name = one.split(':')
        block = out.setdefault(proto, {'routers': {}, 'services': {}})
        block['routers'][name] = {**RULE[proto], 'service': f'{name}-{proto}', 'entryPoints': ['web']}
        block['services'][f'{name}-{proto}'] = {'loadBalancer': {'servers': [server(proto)]}}
    return out


def stored(proto, file):
    return {'protocol': proto, 'configFile': file, 'router': {**RULE[proto], 'service': 'kept', 'entryPoints': ['web']},
            'service': {'loadBalancer': {'servers': [server(proto)]}}}


ONE = {'a.yml': file_with('http:web', 'tcp:web', 'http:solo')}
TWO = {**ONE, 'b.yml': file_with('http:web', 'udp:web'), 'c.yml': {}}
OFF_ONE = {'off': stored('http', 'a.yml')}
OFF_OLD = {'old.yml::off': stored('http', 'old.yml')}
OFF_TWO = {'a.yml::off': stored('http', 'a.yml'), 'b.yml::off': stored('http', 'b.yml')}
HOSTS = {
    'one file': ('paths', ONE, OFF_ONE),
    'one file and a route of an older file': ('paths', ONE, OFF_OLD),
    'several files': ('paths', TWO, OFF_TWO),
    'folder with one file': ('folder', ONE, OFF_OLD),
    'folder': ('folder', TWO, OFF_TWO),
}
AGENTS = {
    'one file': ('file', ONE, OFF_ONE),
    'one file and a route of an older file': ('file', ONE, OFF_OLD),
    'folder with one file': ('folder', ONE, OFF_OLD),
    'folder': ('folder', TWO, OFF_TWO),
    'folder and bare stored routes': ('folder', TWO, {'off': stored('http', 'b.yml')}),
}
TOLD = ('originalId', 'originalProtocol', 'originalConfigFile', 'protocol', 'configFile', 'serviceName', 'enable', 'enabled')
LIVE = ['edit', 'rename', 'move', 'type', 'off', 'delete', 'raw', 'bulk off', 'bulk delete']
WAYS   = ['details', 'dashboard', 'card settings', 'map']
STORED = ['edit', 'rename', 'move', 'on', 'delete', 'bulk on', 'bulk delete']


def yaml_of(path):
    return YAML(typ='safe').load(path.read_text()) or {}


def free_port():
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]


def wait_for(url, proc):
    for _ in range(400):
        if proc is not None and proc.poll() is not None:
            raise AssertionError(f'{url} stopped with {proc.returncode}')
        try:
            urllib.request.urlopen(url, timeout=2)
            return
        except urllib.error.HTTPError:
            return
        except OSError:
            time.sleep(.05)
    raise AssertionError(f'{url} does not answer')


def old_agent(root, single):
    class Old(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def files(self):
            return [root / 'a.yml'] if single else sorted(root.glob('*.yml'))

        def reply(self, status, body):
            data = json.dumps(body).encode()
            self.send_response(status)
            self.send_header('Content-Type', 'application/json')
            self.send_header('Content-Length', str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def found(self, path):
            file, _, name = urllib.parse.unquote(path[len('/api/routes/'):-len('/raw')]).rpartition('::')
            for p in [root / file] if file else self.files():
                data = yaml_of(p) if p.exists() else {}
                for proto in TYPES:
                    if name in (data.get(proto) or {}).get('routers', {}):
                        return p, data, proto, name
            return None, None, None, name

        def do_GET(self):
            path = self.path.split('?')[0]
            if path == '/health':
                return self.reply(200, {'ok': True, 'version': '1.17.2'})
            if path == '/api/configs':
                return self.reply(200, {'files': [{'name': p.name, 'content': p.read_text()} for p in self.files()]})
            if path.startswith('/api/routes/'):
                p, data, proto, name = self.found(path)
                if p is None:
                    return self.reply(404, {'error': 'Route not found', 'code': 'route_not_found'})
                router = data[proto]['routers'][name]
                service = router['service']
                raw = json.dumps({proto: {'routers': {name: router}, 'services': {service: data[proto]['services'][service]}}})
                return self.reply(200, {'raw': raw, 'configFile': p.name, 'proto': proto, 'origins': {}, 'fingerprints': {}, 'warnings': []})
            return self.reply(404, {'error': 'not here'})

        def do_POST(self):
            path = self.path.split('?')[0]
            body = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
            if path == '/api/configs':
                (root / Path(body['name']).name).write_text(body['content'])
                return self.reply(200, {'ok': True})
            if path.startswith('/api/routes/'):
                p, data, _, name = self.found(path)
                if p is None:
                    return self.reply(404, {'error': 'Route not found', 'code': 'route_not_found'})
                for proto in TYPES:
                    (data.get(proto) or {}).get('routers', {}).pop(name, None)
                for proto, block in YAML(typ='safe').load(body['content']).items():
                    for part, rows in block.items():
                        data.setdefault(proto, {}).setdefault(part, {}).update(rows)
                p.write_text(json.dumps(data))
                return self.reply(200, {'ok': True})
            return self.reply(404, {'error': 'not here'})

    httpd = ThreadingHTTPServer(('127.0.0.1', 0), Old)
    threading.Thread(target=httpd.serve_forever, daemon=True).start()
    return httpd


@pytest.fixture(scope='module')
def agent_program(tmp_path_factory):
    where = tmp_path_factory.mktemp('agent') / 'agent'
    folder, package = (ROOT, './cmd/tma') if (ROOT / 'cmd' / 'tma').is_dir() else (ROOT / 'agent', '.')
    subprocess.run(['go', 'build', '-o', str(where), package], cwd=folder, check=True)
    return str(where)


class World:
    def __init__(self, tmp, kind, files, rows, agent=None, agent_kind=None, host_files=1):
        self.tmp, self.files, self.rows, self.agent = tmp, files, rows, agent
        self.conf, self.folder = tmp / 'conf', (agent_kind or kind) == 'folder'
        for name in ('conf', 'cfg', 'backups', 'agent-backups', 'own'):
            (tmp / name).mkdir()
        self.write_files()
        settings = {'setup_complete': True, 'auth_enabled': False, 'domains': ['example.com'], 'traefik_api_url': 'http://127.0.0.1:1',
                    'agent_api_rate_limit': 0, 'route_check_enabled': False, 'disabled_routes': {}, 'managed_middlewares': {}, 'agents': []}
        env = {'PATH': os.environ['PATH'], 'HOME': str(tmp), 'SETTINGS_PATH': str(tmp / 'cfg' / 'manager.yml'), 'BACKUP_DIR': str(tmp / 'backups'),
               'SECRET_KEY': 's' * 40, 'TRAEFIK_API_URL': 'http://127.0.0.1:1'}
        if agent:
            own = [tmp / 'own' / f'own{i}.yml' for i in range(host_files)]
            for p in own:
                p.write_text('')
            env['CONFIG_PATHS'] = ','.join(map(str, own))
            settings['agents'] = [{'id': 'a1', 'name': 'edge', 'url': self.start_agent(agent, agent_kind), 'api_key': AGENT_KEY}]
        elif kind == 'folder':
            env['CONFIG_DIR'] = str(self.conf)
        else:
            env['CONFIG_PATHS'] = ','.join(str(self.conf / n) for n in files)
        (tmp / 'cfg' / 'manager.yml').write_text(json.dumps(settings))
        port = free_port()
        self.base = f'http://127.0.0.1:{port}'
        host = start_page_host(tmp, port, env)
        self.stop.append(host)
        wait_for(self.base + '/', host)
        self.settings = next((p for p in (tmp / 'cfg').glob('manager.json')), tmp / 'cfg' / 'manager.yml')
        self.blank = yaml_of(self.settings)
        self.page = subprocess.Popen(['node', str(ROOT / 'scripts' / 'press_routes.mjs'), self.base], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
        self.stop.append(self.page)

    def start_agent(self, agent, kind):
        if agent == 'old':
            httpd = old_agent(self.conf, kind == 'file')
            return f'http://127.0.0.1:{httpd.server_address[1]}'
        port = free_port()
        proc = subprocess.Popen([agent], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, env={
            'PATH': os.environ['PATH'], 'HOME': str(self.tmp), 'TMA_API_KEY': AGENT_KEY, 'TMA_PORT': str(port), 'TMA_RATE_LIMIT': '100000',
            'CONFIG_PATH': str(self.conf / 'a.yml' if kind == 'file' else self.conf), 'BACKUP_DIR': str(self.tmp / 'agent-backups'), 'TRAEFIK_API_URL': 'http://127.0.0.1:1'})
        self.stop.append(proc)
        wait_for(f'http://127.0.0.1:{port}/health', proc)
        return f'http://127.0.0.1:{port}'

    def close(self):
        for proc in reversed(self.stop):
            proc.kill()
            proc.wait()

    def write_files(self):
        for p in self.conf.glob('*'):
            p.unlink()
        for name, data in self.files.items():
            (self.conf / name).write_text(json.dumps(data))

    @property
    def scope(self):
        return 'agent_a1::' if self.agent else ''

    def reset(self):
        self.write_files()
        for name in ('backups', 'agent-backups'):
            shutil.rmtree(self.tmp / name)
            (self.tmp / name).mkdir()
        rows = {self.scope + key: row for key, row in self.rows.items()}
        new = self.settings.with_suffix('.new')
        new.write_text(json.dumps({**self.blank, 'disabled_routes': rows, 'managed_middlewares': {}}))
        os.replace(new, self.settings)

    def ask(self, act, rows=(), to='', **more):
        self.page.stdin.write(json.dumps({'act': act, 'agent': 'a1' if self.agent else '', 'rows': list(rows), 'to': to, **more}) + '\n')
        self.page.stdin.flush()
        out = json.loads(self.page.stdout.readline())
        assert not out.get('error'), (act, rows, more, out)
        return out

    def shown(self):
        return self.ask('list')['apps']

    def now(self):
        out = {}
        for p in sorted(self.conf.glob('*.yml')):
            for proto, block in yaml_of(p).items():
                for name, router in ((block or {}).get('routers') or {}).items():
                    out[p.name, proto, name] = json.dumps([router, (block.get('services') or {}).get(router.get('service'))], sort_keys=True)
        for key, row in (yaml_of(self.settings).get('disabled_routes') or {}).items():
            out['off', row.get('protocol'), key[len(self.scope):]] = json.dumps(row, sort_keys=True, default=str)
        return out


def who(app):
    return {k: app.get(k) or '' for k in ('id', 'protocol', 'enabled', 'configFile')} | {'enabled': app['enabled']}


def place_of(app, world):
    if not app['enabled']:
        return 'off', app['protocol'], app['id']
    file = app['configFile'] or 'a.yml'
    return file, app['protocol'], app['name']


def expected(act, app, at, to):
    file, proto, name = at
    act = act.removeprefix('bulk ')
    if app['enabled']:
        return {
            'edit': ([], [at], []), 'raw': ([], [at], []), 'delete': ([at], [], []), 'off': ([at], [], [('off', proto, None)]),
            'rename': ([at], [], [(file, proto, 'fresh')]), 'move': ([at], [], [(to, proto, name)]), 'type': ([at], [], [(file, 'tcp', name)]),
        }[act]
    return {
        'delete': ([at], [], []), 'on': ([at], [], [(app['configFile'] or 'a.yml', proto, app['name'])]),
        'edit': ([], [at], []), 'rename': ([at], [], [('off', proto, None)]), 'move': ([], [], []),
    }[act]


def differences(was, now):
    return ([k for k in was if k not in now], [k for k in was if k in now and now[k] != was[k]], [k for k in now if k not in was])


def refused(world, act, at, was, to, old):
    file, _, name = at
    if act == 'type':
        return any(k[0] != 'off' and k[1:] == ('tcp', name) for k in was)
    return act == 'raw' and old and len({k[1] for k in was if k[0] != 'off' and k[2] == name}) > 1


def check(world, act, apps, was, answer, to, old):
    now = world.now()
    gone, changed, new = differences(was, now)
    statuses = [s.get('status') for s in answer['sent']]
    rows = [(app, place_of(app, world)) for app in apps]
    app, at = rows[0]
    if refused(world, act, at, was, to, old):
        assert not (gone or changed or new) and statuses[-1] >= 400, (act, at, answer)
        return
    if act == 'bulk off':
        ids = [a['id'] for a in apps]
        rows = [row for i, row in enumerate(rows) if ids.index(ids[i]) == i]
        assert statuses.count(409) == len(apps) - len(rows), (act, at, answer)
        statuses = [s for s in statuses if s != 409]
    if act == 'move' and old and to not in world.files and statuses == [409]:
        assert not (gone or changed or new), (act, at, answer)
        return
    assert all(s == 200 for s in statuses) and statuses, (act, at, answer)
    if act == 'move' and not app['enabled']:
        assert not [k for k in gone + changed + new if k[0] != 'off'] and len(gone + changed) == 1, (act, at, gone, changed, new)
        return
    want = [expected(act, *row, to) for row in rows]
    gone_, changed_, new_ = (sorted((k for w in want for k in w[i]), key=str) for i in range(3))
    assert sorted(gone, key=str) == gone_ and sorted(changed, key=str) == changed_, (act, at, answer, gone, changed, new)
    assert sorted(((k[0], k[1], None) if k[0] == 'off' else k for k in new), key=str) == new_, (act, at, answer, new)
    kept = {a['id'] for a in world.shown()}
    if act in ('edit', 'raw', 'off', 'bulk off') or act == 'move' and world.agent and '::' not in app['id']:
        assert {a['id'] for a in apps} <= kept, ('the saved dashboard settings no longer match', act, at, kept)


def every_action(world, old=False):
    to = 'c.yml' if 'c.yml' in world.files else 'new.yml'
    world.reset()
    apps = world.shown()
    assert len(apps) == sum(len(b['routers']) for f in world.files.values() for b in f.values()) + len(world.rows)
    wrong = []
    twins = [[a for a in apps if a['enabled'] and a['name'] == 'web']]
    jobs = [(act, [app]) for app in apps for act in (LIVE if app['enabled'] else STORED) if (act, app['protocol']) != ('type', 'tcp')] + [(act, t) for t in twins for act in ('bulk off', 'bulk delete')]
    for act, which in jobs:
        if act == 'move' and to not in world.files and not world.folder:
            continue
        world.reset()
        was = world.now()
        answer = world.ask(act, [who(a) for a in which], to)
        try:
            check(world, act, which, was, answer, to, old)
        except AssertionError as e:
            gone, changed, new = differences(was, world.now())
            calls = [(c['method'], c['path'], {k: v for k, v in (c.get('body') or {}).items() if k in TOLD}, c.get('status')) for c in answer['sent']]
            wrong.append(f'{act} {[tuple(who(a).values()) for a in which]}: {calls} {answer["said"]} gone {gone} changed {changed} new {new} {str(e)[:60]}')
    for app in apps:
        for act in ('on', 'bulk on', 'delete') if not app['enabled'] else ():
            world.reset()
            was = world.now()
            world.ask('edit', [who(app)])
            again = next(a for a in world.shown() if a['id'] == app['id'])
            answer = world.ask(act, [who(again)])
            gone, changed, new = differences(was, world.now())
            want = [] if act == 'delete' else [(app['configFile'] or 'a.yml', app['protocol'], app['name'])]
            if gone != [place_of(app, world)] or changed or new != want:
                wrong.append(f'edit then {act} {who(app)}: {answer["said"]} gone {gone} changed {changed} new {new}')
    assert not wrong, f'{len(wrong)} of {len(jobs)}\n' + '\n'.join(wrong)


def every_way(world):
    world.reset()
    apps = world.shown()
    live = sorted([a['id'], a['protocol'], a.get('configFile') or ''] for a in apps if a['enabled'])
    nodes = sorted(world.ask('map')['nodes'])
    wrong = [] if nodes == live else [f'on the map {nodes}, not {live}']
    for app in apps:
        for way in WAYS:
            if way == 'map' and not app['enabled']:
                continue
            world.reset()
            was = world.now()
            try:
                check(world, 'edit', [app], was, world.ask('edit', [who(app)], **{'from': way}), '', False)
            except AssertionError as e:
                wrong.append(f'{way} {tuple(who(app).values())}: {str(e)[:900]}')
    assert not wrong, f'{len(wrong)}\n' + '\n'.join(wrong)


def open_world(tmp_path, *args, **kwargs):
    world = World.__new__(World)
    world.stop = []
    try:
        world.__init__(tmp_path, *args, **kwargs)
    except BaseException:
        world.close()
        raise
    return world


@pytest.mark.parametrize('name', HOSTS)
def test_the_page_changes_only_the_route_it_shows(tmp_path, name):
    kind, files, rows = HOSTS[name]
    world = open_world(tmp_path, kind, files, rows)
    try:
        every_action(world)
    finally:
        world.close()


@pytest.mark.parametrize('host_files', [1, 2])
@pytest.mark.parametrize('name', AGENTS)
@pytest.mark.parametrize('agent', ['this version', 'old', *REAL_OLD])
def test_the_page_changes_only_the_agent_route_it_shows(tmp_path, agent_program, agent, name, host_files):
    kind, files, rows = AGENTS[name]
    world = open_world(tmp_path, kind, files, rows, agent=agent_program if agent == 'this version' else agent, agent_kind=kind, host_files=host_files)
    try:
        every_action(world, old=agent != 'this version')
    finally:
        world.close()


@pytest.mark.parametrize('name', HOSTS)
def test_every_way_to_a_route_opens_that_route(tmp_path, name):
    kind, files, rows = HOSTS[name]
    world = open_world(tmp_path, kind, files, rows)
    try:
        every_way(world)
    finally:
        world.close()


@pytest.mark.parametrize('name', AGENTS)
def test_every_way_to_an_agent_route_opens_that_route(tmp_path, agent_program, name):
    kind, files, rows = AGENTS[name]
    world = open_world(tmp_path, kind, files, rows, agent=agent_program, agent_kind=kind)
    try:
        every_way(world)
    finally:
        world.close()


@pytest.mark.parametrize('remote', [False, True], ids=['host', 'agent'])
def test_a_link_that_fits_several_routes_opens_the_list(tmp_path, agent_program, remote):
    files = {n: json.loads(json.dumps(d)) for n, d in TWO.items()}
    for data in files.values():
        for proto, block in data.items():
            if proto != 'udp':
                block['routers']['web']['middlewares'] = ['auth']
    world = open_world(tmp_path, 'folder', files, {}, **({'agent': agent_program, 'agent_kind': 'folder'} if remote else {}))
    try:
        world.reset()
        place = {(a['protocol'], a.get('configFile')): a for a in world.shown() if a['name'] == 'web'}

        def follow(kind, **item):
            return world.ask('chip', **{'from': kind, 'item': item})

        for proto, file in (('tcp', 'a.yml'), ('udp', 'b.yml')):
            out = follow('service', name=f'web-{proto}@file', _proto=proto.upper(), usedBy=['web@file'])
            assert out['opened'] and (out['opened']['protocol'], out['opened']['configFile']) == (proto, file) and out['opened']['id'] == place[proto, file]['id']
        out = follow('service', name='web-http@file', _proto='HTTP', usedBy=['web@file'])
        assert out['opened'] is None and out['search'] == 'web' and 'web' in out['said'][0]
        out = follow('service', name='x@file', _proto='HTTP', usedBy=['nowhere@file'])
        assert out['opened'] is None and out['search'] == '' and 'nowhere' in out['said'][0]
        out = follow('middleware', name='auth', type='TCP', yaml='x: 1')
        assert out['chips'] == 1 and out['opened']['protocol'] == 'tcp'
        out = follow('middleware', name='auth', type='HTTP', yaml='x: 1')
        assert out['chips'] == 2 and (out['opened']['protocol'], out['opened']['configFile']) == ('http', 'a.yml')
    finally:
        world.close()


SWITCHES = ['bulk on', 'bulk off', 'bulk delete', 'bulk delete, asked', 'route form', 'raw editor', 'raw editor that loads', 'route delete',
            'middleware form', 'middleware delete', 'service form', 'service delete', 'TLS profile form', 'TLS profile delete',
            'plugin form', 'plugin removal', 'static config', 'static section', 'ban', 'unban']


@pytest.fixture(scope='module')
def two_servers(tmp_path_factory, agent_program):
    world = open_world(tmp_path_factory.mktemp('two'), 'file', ONE, {}, agent=agent_program, agent_kind='file')
    own = world.tmp / 'own' / 'own0.yml'
    own.write_text(json.dumps(ONE['a.yml']))
    yield world, own
    world.close()


@pytest.mark.parametrize('how', ['page', 'action'])
@pytest.mark.parametrize('what', SWITCHES)
def test_what_was_opened_on_an_agent_changes_nothing_on_the_host(two_servers, what, how):
    world, own = two_servers
    world.reset()
    own.write_text(json.dumps(ONE['a.yml']))
    was, there = own.read_text(), world.now()
    out = world.ask('switch', [{'name': 'web', 'protocol': 'http'}], what=what, how=how)
    late = [c for c in out['sent'] if c['method'] != 'GET' and not (what in ('middleware delete', 'service delete', 'TLS profile delete') and c.get('status') == 409)
            and c['path'] != '/api/static/section']
    assert late == [] and out['now']['server'] == '', out
    assert own.read_text() == was and world.now() == there
    if how == 'action':
        assert 'The server changed, reload the list and select again' in out['said'] or what in ('raw editor', 'bulk delete, asked') and out['said'], out
    else:
        assert not any(out['now']['open'].values()) and out['now'].get('raw') != 'flex' and out['now']['text'] == '', out
    if what in ('bulk on', 'bulk off', 'bulk delete') and how == 'page':
        assert out['now']['left'] == {'size': 0, 'bar': 'none', 'server': ''}


def test_an_open_question_is_answered_with_no(two_servers):
    assert two_servers[0].ask('turn', what='question')['now']['answer'] == {'ok': False, 'checked': False}


@pytest.mark.parametrize('what', ['late list', 'late map'])
def test_a_list_that_arrives_late_is_not_shown_on_another_server(two_servers, what):
    world, own = two_servers
    was = own.read_text()
    own.write_text(json.dumps(file_with('http:mine')))
    try:
        assert 'solo' not in world.ask('turn', what=what)['now']['shown']
    finally:
        own.write_text(was)


@pytest.mark.parametrize('names, server, size', [([], '', 0), ([['a2', 'other']], '', 0), ([['a1', 'renamed']], 'a1', 1)], ids=['removed', 'replaced', 'renamed'])
def test_the_selection_goes_with_its_agent(two_servers, names, server, size):
    assert two_servers[0].ask('turn', what='agents', names=names)['now'] == {'server': server, 'size': size}


def test_the_map_tip_shows_plain_names(two_servers):
    names = two_servers[0].ask('turn', what='tooltip')['now']['names']
    assert names['svc:tcp:web-tcp'] == 'web-tcp' and names['svc:web-http'] == 'web-http' and names['ep:web'] == 'web'


@pytest.mark.parametrize('proto, checks, shown', [
    ('HTTP', {'b.yml::web': {'state': 'up'}}, True), ('HTTP', {'web': {'state': 'up'}}, True), ('TCP', {'b.yml::web': {'state': 'up'}}, False),
    ('HTTP', {'b.yml::web': {'state': 'up'}, 'c.yml::web': {'state': 'up'}}, False)])
def test_a_file_provider_route_shows_its_backend_check(two_servers, proto, checks, shown):
    routes = [{'name': 'web@file', '_proto': proto, 'service': 'web@file', 'rule': 'Host(`x`)'}]
    assert ('backend reachable' in two_servers[0].ask('turn', what='file provider', routes=routes, checks=checks)['now']['html']) is shown
