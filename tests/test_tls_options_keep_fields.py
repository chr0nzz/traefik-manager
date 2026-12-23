import pytest
from ruamel.yaml import YAML

from conftest import DYNAMIC_PATH, post_json, write_config
from core import config as cfg_mod
from core import env

FULL = '''http:
  routers:
    a:
      rule: Host(`a.example.com`)
      service: a
      tls:
        options: strict
tls:
  options:
    strict:
      minVersion: VersionTLS12   # kept note
      maxVersion: VersionTLS13
      sniStrict: true
      cipherSuites:
        - TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384
      curvePreferences:
        - X25519
      alpnProtocols:
        - h2
      disableSessionTickets: true
      futureField:
        nested: 1
      clientAuth:
        caFiles:
          - /certs/ca.pem
'''


@pytest.fixture(autouse=True)
def _restore():
    yield
    write_config('http:\n  routers: {}\n')


class _Side:
    def __init__(self, client, server, read, write):
        self.client, self.server, self.read, self.write = client, server, read, write

    def shown(self, name='strict'):
        rows = self.client.get('/api/tls-options' + (f'?server={self.server}' if self.server else '')).get_json()
        return next(r for r in rows if r['name'] == name)

    def save(self, form, **changes):
        body = {k: form[k] for k in ('name', 'configFile', 'minVersion', 'maxVersion', 'sniStrict', 'cipherSuites',
                                     'curvePreferences', 'alpnProtocols', 'clientAuthType', 'clientAuthCAs')}
        body.update(originalName=form['name'], server=self.server, **changes)
        return post_json(self.client, '/api/tls-options', body)

    def post(self, body):
        return post_json(self.client, '/api/tls-options', dict(body, server=self.server))

    def profile(self, name='strict'):
        return YAML(typ='safe').load(self.read())['tls']['options'][name]


@pytest.fixture(params=['host', 'agent'])
def side(request, client, monkeypatch, app_module):
    if request.param == 'host':
        return _Side(client, '', DYNAMIC_PATH.read_text, write_config)
    files = {}
    agent = {'id': 'agent-abc', 'name': 'edge', 'url': 'http://x'}
    monkeypatch.setattr(app_module, '_agent_by_id', lambda i: agent if i == 'agent-abc' else None)
    monkeypatch.setattr(app_module, '_agent_load_configs',
                        lambda a: {n: cfg_mod.load_config_text(t, n) for n, t in files.items()})
    monkeypatch.setattr(app_module, '_agent_write_config',
                        lambda a, n, c: files.__setitem__(n, cfg_mod.dump_config_text(c)))
    return _Side(client, 'agent-abc', lambda: files['dynamic.yml'], lambda text: files.__setitem__('dynamic.yml', text))


def _plain(text):
    return YAML(typ='safe').load(text)


def test_a_save_without_changes_keeps_the_profile(side):
    side.write(FULL)
    assert side.save(side.shown()).status_code == 200
    assert _plain(side.read()) == _plain(FULL)
    assert '# kept note' in side.read()


def test_only_the_changed_field_is_written(side):
    side.write(FULL)
    assert side.save(side.shown(), minVersion='VersionTLS13', sniStrict=False, alpnProtocols=[]).status_code == 200
    want = dict(_plain(FULL)['tls']['options']['strict'], minVersion='VersionTLS13')
    del want['sniStrict'], want['alpnProtocols']
    assert side.profile() == want


def test_a_rename_keeps_every_field(side):
    side.write(FULL)
    assert side.save(side.shown(), name='modern', maxVersion='').status_code == 200
    saved = _plain(side.read())
    want = dict(_plain(FULL)['tls']['options']['strict'])
    del want['maxVersion']
    assert saved['tls']['options'] == {'modern': want}
    assert saved['http']['routers']['a']['tls']['options'] == 'modern'


@pytest.mark.parametrize('changes,want', [
    ({'clientAuthType': 'NoClientCert'}, None),
    ({'clientAuthType': 'VerifyClientCertIfGiven'},
     {'clientAuthType': 'VerifyClientCertIfGiven', 'caFiles': ['/certs/ca.pem']}),
    ({'clientAuthCAs': ['/certs/new.pem']}, {'caFiles': ['/certs/new.pem']}),
    ({'clientAuthCAs': []}, None),
])
def test_ca_files_without_a_type_follow_the_form(side, changes, want):
    side.write(FULL)
    assert side.save(side.shown(), **changes).status_code == 200
    assert side.profile().get('clientAuth') == want


@pytest.mark.parametrize('changes,want', [
    ({}, {'clientAuthType': 'RequireAndVerifyClientCert', 'caFiles': ['/certs/ca.pem'], 'other': 1}),
    ({'clientAuthType': ''}, None),
    ({'clientAuthType': 'NoClientCert'}, None),
    ({'clientAuthType': 'RequestClientCert', 'clientAuthCAs': []}, {'clientAuthType': 'RequestClientCert', 'other': 1}),
])
def test_a_typed_client_auth_follows_the_form(side, changes, want):
    side.write(FULL.replace('      clientAuth:\n', '      clientAuth:\n        clientAuthType: RequireAndVerifyClientCert\n'
                                                   '        other: 1\n'))
    assert side.save(side.shown(), **changes).status_code == 200
    assert side.profile().get('clientAuth') == want


def test_a_written_no_client_cert_stays_as_it_is(side):
    text = FULL.replace('        caFiles:\n          - /certs/ca.pem\n', '        clientAuthType: NoClientCert\n')
    side.write(text)
    assert side.save(side.shown(), minVersion='VersionTLS13').status_code == 200
    assert side.profile()['clientAuth'] == {'clientAuthType': 'NoClientCert'}


def test_fields_that_are_not_sent_are_kept(side):
    side.write(FULL)
    assert side.post({'name': 'strict', 'minVersion': 'VersionTLS13'}).status_code == 200
    assert side.profile() == dict(_plain(FULL)['tls']['options']['strict'], minVersion='VersionTLS13')
    assert side.post({'name': 'strict', 'clientAuthType': 'RequestClientCert'}).status_code == 200
    assert side.profile()['clientAuth'] == {'clientAuthType': 'RequestClientCert', 'caFiles': ['/certs/ca.pem']}
    assert side.post({'name': 'strict', 'clientAuthCAs': ['/certs/b.pem']}).status_code == 200
    assert side.profile()['clientAuth'] == {'clientAuthType': 'RequestClientCert', 'caFiles': ['/certs/b.pem']}


def test_a_minimum_is_checked_against_the_stored_maximum(side):
    text = FULL.replace('maxVersion: VersionTLS13', 'maxVersion: VersionTLS12')
    side.write(text)
    assert side.post({'name': 'strict', 'minVersion': 'VersionTLS13'}).status_code == 400
    assert side.read() == text


def test_a_shared_block_is_not_changed_for_the_other_profile(side):
    side.write('tls:\n  options:\n    base: &base\n      minVersion: VersionTLS12\n      disableSessionTickets: true\n'
               '      clientAuth:\n        caFiles: [/certs/ca.pem]\n    strict: *base\n    merged:\n      <<: *base\n'
               '      sniStrict: true\n')
    before = _plain(side.read())['tls']['options']
    assert side.save(side.shown('strict'), minVersion='VersionTLS13').status_code == 200
    assert side.save(side.shown('merged'), clientAuthType='RequestClientCert').status_code == 200
    after = _plain(side.read())['tls']['options']
    assert after['base'] == before['base']
    assert after['strict'] == dict(before['base'], minVersion='VersionTLS13')
    assert after['merged'] == dict(before['base'], sniStrict=True, clientAuth={
        'clientAuthType': 'RequestClientCert', 'caFiles': ['/certs/ca.pem']})


def test_template_values_are_kept(side):
    text = FULL.replace('- /certs/ca.pem', '- \'{{ env "CA_FILE" }}\'')
    side.write(text)
    assert side.save(side.shown(), minVersion='VersionTLS13').status_code == 200
    assert '{{ env "CA_FILE" }}' in side.read()
    assert side.profile()['clientAuth'] == {'caFiles': ['{{ env "CA_FILE" }}']}


def test_a_profile_saved_into_another_file_keeps_its_fields(client, monkeypatch, tmp_path, app_module):
    one, two = tmp_path / 'one.yml', tmp_path / 'two.yml'
    one.write_text('tls:\n  options:\n    other:\n      minVersion: VersionTLS12\n')
    two.write_text(FULL.replace('/certs/ca.pem', '\'{{ env "CA_FILE" }}\''))
    monkeypatch.setattr(env, 'CONFIG_PATHS', [str(one), str(two)])
    monkeypatch.setattr(env, 'CONFIG_PATH', str(one))
    monkeypatch.setattr(env, 'MULTI_CONFIG', True)
    side = _Side(client, '', one.read_text, None)
    assert side.save(side.shown(), configFile='one.yml').status_code == 200
    assert side.profile() == dict(_plain(FULL)['tls']['options']['strict'],
                                  clientAuth={'caFiles': ['{{ env "CA_FILE" }}']})


def test_a_new_profile_is_written_like_before(side):
    side.write('http:\n  routers: {}\n')
    assert side.post({'name': 'fresh', 'originalName': '', 'minVersion': 'VersionTLS12', 'maxVersion': '',
                      'sniStrict': False, 'cipherSuites': [], 'curvePreferences': [], 'alpnProtocols': [' h2 ', ''],
                      'clientAuthType': '', 'clientAuthCAs': ['/certs/ca.pem']}).status_code == 200
    assert side.profile('fresh') == {'minVersion': 'VersionTLS12', 'alpnProtocols': ['h2']}
