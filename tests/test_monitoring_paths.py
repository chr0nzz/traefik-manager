import gzip
import json
import os
import struct

import pytest

import core.settings as settings_mod
from conftest import post_json, write_config
from core import env, geoip, monitor

HDR = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}
LOG = '10.0.0.1 - - [22/Dec/2026:10:00:00 +0000] "GET / HTTP/1.1" 200 5 "-" "-" 1 "a@file" "http://b" 1ms\n'
PEM = '-----BEGIN PRIVATE KEY-----\nc2VjcmV0\n-----END PRIVATE KEY-----\n'
STORE = {'le': {'Account': {'Email': 'a@example.com', 'PrivateKey': 'c2VjcmV0'}, 'Certificates': None}}


def _mmdb(kind='Test-Country'):
    def text(value):
        raw = value.encode()
        return bytes([0x40 | len(raw)]) + raw

    def number(value, size, field):
        return bytes([field << 5 | size]) + value.to_bytes(size, 'big') if field < 8 else \
            bytes([size, field - 7]) + value.to_bytes(size, 'big')
    pairs = [('binary_format_major_version', number(2, 2, 5)), ('binary_format_minor_version', number(0, 2, 5)),
             ('build_epoch', number(1, 8, 9)), ('database_type', text(kind)), ('description', bytes([0xe0])),
             ('ip_version', number(4, 2, 5)), ('languages', bytes([0, 4])), ('node_count', number(1, 4, 6)),
             ('record_size', number(24, 2, 5))]
    tree = struct.pack('>I', 1)[1:] * 2
    return tree + bytes(16) + b'\xab\xcd\xefMaxMind.com' + bytes([0xe0 | len(pairs)]) + b''.join(
        text(k) + v for k, v in pairs)


@pytest.fixture(autouse=True)
def _state(monkeypatch, tmp_path):
    for name in ('ACCESS_LOG_PATH', 'ACME_JSON_PATH', 'GEOIP_DB_PATH'):
        monkeypatch.delenv(name, raising=False)
    monkeypatch.setattr(env, 'GEOIP_DIR', str(tmp_path / 'own' / 'geoip'))
    yield
    settings_mod.update_settings(access_log_path='', acme_json_path='', geoip_db_path='', geoip_enabled=False,
                                 crowdsec_client_cert='', crowdsec_client_key='', crowdsec_ca_cert='')
    settings_mod._get_access_log_path()
    settings_mod._get_acme_json_path()
    write_config('http:\n  routers: {}\n')


@pytest.fixture
def make(tmp_path):
    def write(name, content=LOG):
        path = tmp_path / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(content if isinstance(content, bytes) else content.encode())
        return str(path)
    return write


def _body(**over):
    s = settings_mod.load_settings()
    return {'domains': ','.join(s['domains']), 'cert_resolver': s['cert_resolver'],
            'traefik_api_url': s['traefik_api_url'], **over}


def _shown(client):
    return client.get('/api/traefik/logs').get_json()


def _named(path, where):
    write_config({
        'certFile': f'tls:\n  certificates:\n    - certFile: {path}\n      keyFile: /x\n',
        'keyFile': f'tls:\n  certificates:\n    - certFile: /x\n      keyFile: "{path}"\n',
        'store': f'tls:\n  stores:\n    default:\n      defaultCertificate: {{certFile: /x, keyFile: {path}}}\n',
        'caFiles': f'tls:\n  options:\n    a:\n      clientAuth:\n        caFiles: [{path}]\n',
        'transport': f'http:\n  serversTransports:\n    t:\n      certificates:\n        - {{certFile: /x, keyFile: {path}}}\n',
        'middleware': f'http:\n  middlewares:\n    m:\n      forwardAuth:\n        address: http://a\n        tls:\n'
                      f'          key: {path}\n',
        'usersFile': f'http:\n  middlewares:\n    m:\n      basicAuth:\n        usersFile: {path}\n',
        'usersfile': f'http:\n  middlewares:\n    m:\n      digestauth:\n        usersfile: {path}\n',
    }[where])


@pytest.mark.parametrize('name,content', [
    ('acme.json', json.dumps(STORE, indent=2)), ('acme.json', json.dumps(STORE)), ('copy.txt', json.dumps(STORE, indent=2)),
    ('old.json', json.dumps(STORE['le'])), ('key.pem', PEM), ('bundle.txt', 'Bag Attributes\n    localKeyID: 01\n' + PEM),
])
def test_a_file_with_certificates_or_keys_is_not_a_log(client, make, name, content):
    path = make('data/' + name, content)
    res = post_json(client, '/api/settings', _body(access_log_path=path))
    assert res.status_code == 400
    assert res.get_json()['error'].startswith('Access log path: ')
    settings_mod.update_settings(access_log_path=path)
    shown = _shown(client)
    assert shown['lines'] == [] and shown['error'].startswith('Access log path refused: ')
    assert settings_mod.load_settings()['access_log_path'] == path
    assert os.path.exists(path)


def test_a_link_is_followed_before_the_check(client, make, tmp_path):
    link = tmp_path / 'access.log'
    os.symlink(make('le/acme.json', json.dumps(STORE)), link)
    assert post_json(client, '/api/settings', _body(access_log_path=str(link))).status_code == 400


@pytest.mark.parametrize('where', ['certFile', 'keyFile', 'store', 'caFiles', 'transport', 'middleware', 'usersFile', 'usersfile'])
def test_a_secret_file_named_in_the_config_is_not_a_log(client, make, where):
    path = make('certs/a.bin', b'\x30\x82')
    assert settings_mod.saved_path_problem('log', path) == ''
    _named(path, where)
    assert post_json(client, '/api/settings', _body(access_log_path=path)).status_code == 400


@pytest.mark.parametrize('source', ['settings', 'env'])
def test_the_acme_paths_are_not_a_log(client, make, monkeypatch, tmp_path, source):
    one, folder = make('one/acme.json', '{}'), str(tmp_path / 'two')
    inside, log = make('two/ovh.json', '{}'), make('two/access.log')
    if source == 'env':
        monkeypatch.setenv('ACME_JSON_PATH', f'{one}, {folder}')
    else:
        settings_mod.update_settings(acme_json_path=f'{one},{folder}')
    for path in (one, inside):
        assert settings_mod.saved_path_problem('log', path), path
    for path in (log, make('two/access.json'), make('one/access.json'), make('two/logs/access.json')):
        assert settings_mod.saved_path_problem('log', path) == '', path


def test_etc_only_holds_log_files_by_name():
    for path in ('/etc/passwd', '/etc/shadow', '/etc/traefik/users', '/etc', '/etc/traefik/certs/site.json'):
        assert settings_mod.saved_path_problem('log', path), path
    for path in ('/etc/traefik/access.log', '/etc/traefik/logs/access.log.1', '/etc/traefik/logs/access.json',
                 '/etc/traefik/logs/access', '/etc/traefik/access_log', '/etc/traefik/access.LOG',
                 '/etc/traefik/Logs/traefik.json'):
        assert settings_mod.saved_path_problem('log', path) == '', path


@pytest.mark.parametrize('content', [
    'admin:$apr1$abc$def\n', 'admin:$2y$05$abcdefghijklmnopqrstuv\n', 'admin:$2b$12$abc', 'admin:{SHA}2jmj7l5rSw0yVb/vlWAYkK/YBwk=\r\n',
    '# users\n\nfirst last:$apr1$abc$def\n', '\ufeffadmin:$apr1$abc$def\n', 'admin:$5$salt$hash\n', 'admin:$6$salt$hash\n',
    'admin:realm:0123456789abcdef0123456789abcdef\n', 'users:\n  - "admin:$apr1$abc$def"\n',
])
def test_a_list_of_users_is_not_a_log(client, make, content):
    path = make('data/users', content)
    assert post_json(client, '/api/settings', _body(access_log_path=path)).status_code == 400
    settings_mod.update_settings(access_log_path=path)
    shown = _shown(client)
    assert shown['lines'] == [] and shown['error'].startswith('Access log path refused: ')


def test_the_backup_folder_is_not_a_log():
    for path in (env.BACKUP_DIR, os.path.join(env.BACKUP_DIR, 'acme.json.bak'), os.path.join(env.BACKUP_DIR, 'a.log')):
        assert settings_mod.saved_path_problem('log', path), path


@pytest.mark.parametrize('content', [
    LOG * 3, '', '{"ClientAddr":"10.0.0.1:1","RequestPath":"/"}\n' * 3, '{"ClientAddr":"10.0.0.1:1"}',
    LOG.replace('GET /', 'GET /a:$apr1$x$y') * 2, LOG.replace('"-"', '"u:{SHA}x="') * 2, '{"RequestPath":"/a:$2y$05$x"}\n' * 2,
    '2001:db8::1 - admin [10/Oct/2026:13:55:36 +0000] "GET /a:$apr1$ HTTP/2.0" 200 5 "-" "-" 1 "web@file" "http://10.0.0.1" 12ms\n' * 2,
    'time="2026-10-10T13:55:36Z" level=info msg="a:$apr1$x"\n' * 2, 'a:b:0123456789abcdef0123456789abcdef end\n' * 2,
    LOG.replace('"-"', '"-----BEGIN PRIVATE KEY-----"') * 2, '{"RequestPath":"/{\\"Account\\":1}","Certificates":"x"}\n' * 2,
])
@pytest.mark.parametrize('name', ['logs/access.log', 'logs/access.json', 'data/traefik'])
def test_a_normal_log_is_still_shown(client, make, name, content):
    path = make(name, content)
    assert post_json(client, '/api/settings', _body(access_log_path=path)).status_code == 200
    shown = _shown(client)
    assert 'error' not in shown and len(shown['lines']) == len(content.splitlines())


def test_a_log_path_from_the_environment_stays(client, make, monkeypatch):
    path = make('data/acme.json', json.dumps(STORE))
    monkeypatch.setenv('ACCESS_LOG_PATH', path)
    settings_mod.update_settings(access_log_path=path)
    assert settings_mod._get_access_log_path() == path
    settings_mod.update_settings(access_log_path='')
    assert settings_mod._get_access_log_path() == path


def test_other_settings_save_while_the_stored_log_path_is_ignored(client, make):
    path = make('data/acme.json', json.dumps(STORE))
    settings_mod.update_settings(access_log_path=path)
    assert post_json(client, '/api/settings', _body(access_log_path=path)).status_code == 200
    assert _shown(client)['lines'] == []


@pytest.mark.parametrize('make_path', [
    lambda m, t: env.SETTINGS_PATH, lambda m, t: env.OTP_KEY_PATH, lambda m, t: env.CONFIG_PATH,
    lambda m, t: os.path.join(env.CONFIG_DIR, '.new.mmdb'), lambda m, t: os.path.join(env.CONFIG_DIR, 'cache', 'x.mmdb'),
    lambda m, t: os.path.join(env.BACKUP_DIR, 'x.mmdb'), lambda m, t: '/etc/x.mmdb', lambda m, t: '/proc/x.mmdb',
    lambda m, t: str(t), lambda m, t: m('data/notes.txt', 'x'), lambda m, t: m('data/notes.mmdb', 'x'),
    lambda m, t: m('data/key.pem', PEM), lambda m, t: str(t / 'new.yml'), lambda m, t: m('data/empty.txt', ''),
], ids=['settings', 'key', 'config', 'dotfile', 'cache', 'backups', 'etc', 'proc', 'folder', 'text', 'text named mmdb',
        'pem', 'new yml', 'empty text'])
def test_only_a_geoip_database_is_replaced(client, make, monkeypatch, tmp_path, make_path):
    path = make_path(make, tmp_path)
    res = post_json(client, '/api/settings/geoip', {'geoip_enabled': True, 'geoip_db_path': path})
    assert res.status_code == 400, path
    assert res.get_json()['error'].startswith('GeoIP database path: ')
    assert settings_mod.load_settings()['geoip_db_path'] == ''
    settings_mod.update_settings(geoip_db_path=path, geoip_enabled=True)
    before = open(path, 'rb').read() if os.path.isfile(path) else None
    default = os.path.join(env.GEOIP_DIR, 'dbip-country-lite.mmdb')
    assert geoip._geoip_db_path() == default
    _download(monkeypatch)
    assert geoip._geoip_download()[0] and os.path.exists(default)
    assert (open(path, 'rb').read() if os.path.isfile(path) else None) == before
    assert settings_mod.load_settings()['geoip_db_path'] == path


def _download(monkeypatch):
    class Reply:
        status_code = 200

        @staticmethod
        def iter_content(chunk_size=0):
            yield gzip.compress(_mmdb('Fresh'))
    monkeypatch.setattr(geoip.http_ua, 'get', lambda *a, **k: Reply())


@pytest.mark.parametrize('source', ['named', 'acme file', 'acme folder'])
def test_a_missing_file_the_config_names_is_not_a_database(make, tmp_path, source):
    path = str(tmp_path / 'later' / 'a.mmdb')
    assert settings_mod.saved_path_problem('geoip', path) == ''
    if source == 'named':
        _named(path, 'keyFile')
    else:
        os.makedirs(os.path.dirname(path))
        settings_mod.update_settings(acme_json_path=path if source == 'acme file' else os.path.dirname(path))
    assert settings_mod.saved_path_problem('geoip', path)


@pytest.mark.parametrize('name', ['data/GeoLite2-Country.mmdb', 'data/countries.db', 'own/geoip/dbip-city-lite.mmdb'])
def test_an_existing_database_is_used_and_updated(client, make, monkeypatch, name):
    path = make(name, _mmdb())
    res = post_json(client, '/api/settings/geoip', {'geoip_enabled': True, 'geoip_db_path': path})
    assert res.status_code == 200 and res.get_json()['status']['db_path'] == path
    assert geoip._geoip_reader().metadata().database_type == 'Test-Country'
    _download(monkeypatch)
    assert geoip._geoip_download()[0]
    assert geoip._geoip_reader().metadata().database_type == 'Fresh'


@pytest.mark.parametrize('content', [None, ''])
def test_a_new_database_file_can_be_named(client, make, monkeypatch, tmp_path, content):
    path = str(tmp_path / 'fresh' / 'x.mmdb') if content is None else make('fresh/x.mmdb', content)
    assert post_json(client, '/api/settings/geoip', {'geoip_enabled': True, 'geoip_db_path': path}).status_code == 200
    _download(monkeypatch)
    assert geoip._geoip_download()[0]
    assert open(path, 'rb').read() == _mmdb('Fresh')


@pytest.mark.parametrize('saved', ['', 'same'])
def test_a_database_path_from_the_environment_stays(make, monkeypatch, saved):
    path = make('data/custom.txt', 'not checked')
    monkeypatch.setenv('GEOIP_DB_PATH', path)
    settings_mod.update_settings(geoip_db_path=path if saved else '')
    assert geoip._geoip_db_path() == path


def test_an_ignored_path_falls_back_to_the_environment(make, monkeypatch):
    path = make('data/GeoLite2.mmdb', _mmdb())
    monkeypatch.setenv('GEOIP_DB_PATH', path)
    settings_mod.update_settings(geoip_db_path=make('data/notes.txt', 'x'))
    assert geoip._geoip_db_path() == path


def test_the_switch_works_while_the_stored_database_path_is_ignored(client, make, caplog):
    settings_mod.update_settings(geoip_db_path=make('data/other.txt', 'x'))
    for body in ({'geoip_enabled': True}, {'geoip_enabled': True, 'geoip_db_path': settings_mod.load_settings()['geoip_db_path']}):
        res = post_json(client, '/api/settings/geoip', body)
        assert res.status_code == 200 and res.get_json()['status']['enabled'] is True
    assert 'Ignoring geoip_db_path from manager.yml' in caplog.text


def test_the_daily_check_leaves_other_files_alone(make, monkeypatch):
    path = make('data/old.txt', 'x')
    os.utime(path, (1, 1))
    settings_mod.update_settings(geoip_db_path=path, geoip_enabled=True)
    _download(monkeypatch)
    monitor._check_geoip()
    assert open(path).read() == 'x'


def test_a_database_path_does_not_become_readable_as_a_config_file(make):
    from core import config
    path = make('data/x.mmdb', _mmdb())
    settings_mod.update_settings(geoip_db_path=path)
    assert geoip._geoip_db_path() == path
    assert not config.readable_config_path(path)


@pytest.mark.parametrize('name', ['client_cert', 'client_key', 'ca_cert'])
@pytest.mark.parametrize('source', ['settings', 'env'])
def test_the_crowdsec_certificate_files_are_not_a_log(make, monkeypatch, name, source):
    path = make('certs/cs.bin', b'\x30\x82')
    if source == 'env':
        monkeypatch.setenv(f'CROWDSEC_{name.upper()}', path)
    else:
        settings_mod.update_settings(**{f'crowdsec_{name}': path})
    assert settings_mod.saved_path_problem('log', path)


def test_a_key_named_in_the_static_config_is_not_a_log(make, monkeypatch):
    path = make('certs/docker.bin', b'\x30\x82')
    monkeypatch.setenv('STATIC_CONFIG_PATH', make('traefik.yml', f'providers:\n  docker:\n    tls:\n      key: {path}\n'))
    assert settings_mod.saved_path_problem('log', path)


def test_a_new_file_in_etc_is_refused_whatever_its_name():
    assert settings_mod.saved_path_problem('geoip', '/etc/geo.log.mmdb')


def test_a_new_database_in_the_own_geoip_folder_is_allowed(monkeypatch):
    monkeypatch.setattr(env, 'GEOIP_DIR', os.path.join(env.CONFIG_DIR, 'geoip'))
    assert settings_mod.saved_path_problem('geoip', os.path.join(env.GEOIP_DIR, 'dbip-city-lite.mmdb')) == ''


def test_a_database_that_was_replaced_is_checked_again(make):
    path = make('data/x.db', _mmdb())
    assert settings_mod.saved_path_problem('geoip', path) == ''
    make('data/x.db', 'something else')
    assert settings_mod.saved_path_problem('geoip', path)


def test_a_named_pipe_is_never_opened_as_a_database(tmp_path, monkeypatch):
    import maxminddb
    opened = []
    monkeypatch.setattr(maxminddb, 'open_database', lambda path, *a: opened.append(path))
    path = str(tmp_path / 'pipe.mmdb')
    os.mkfifo(path)
    assert settings_mod.saved_path_problem('geoip', path)
    assert opened == []


def test_an_acme_folder_with_log_in_its_name_still_needs_a_log_file_name(make, tmp_path):
    settings_mod.update_settings(acme_json_path=str(tmp_path / 'acme-logs'))
    assert settings_mod.saved_path_problem('log', make('acme-logs/ovh.json', '{}'))
    assert settings_mod.saved_path_problem('log', make('acme-logs/access.json', '{}')) == ''
