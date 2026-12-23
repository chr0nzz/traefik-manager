import json
import os

import pytest
from cryptography.fernet import Fernet
from ruamel.yaml import YAML

from conftest import CONFIRM_PASSWORD
from core import agents_store as store
from core import config, crypto, env, monitor

SECRETS = ('api_key', 'crowdsec_api_key', 'crowdsec_machine_password', 'git_backup_token')
PASSWORD = {'confirm_password': CONFIRM_PASSWORD}
HDR = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}


def _agent(n):
    return {'id': f'a{n}', 'name': f'agent{n}', 'url': f'http://a{n}:8090', 'git_backup_repo': 'https://git.example/r.git',
            'crowdsec_lapi_url': 'http://cs:8080', **{f: f'{f}-{n}' for f in SECRETS}}


@pytest.fixture(autouse=True)
def agents(tmp_path, monkeypatch, client, confirm_password):
    monkeypatch.setattr(env, 'AGENTS_PATH', str(tmp_path / 'agents.yml'))
    monkeypatch.setattr(env, 'OTP_KEY_PATH', str(tmp_path / '.otp_key'))
    monkeypatch.delenv('OTP_ENCRYPTION_KEY', raising=False)
    config.forget_parse('agents')
    store.save_agents_file([_agent(1), _agent(2)])
    yield
    config.forget_parse('agents')


def _text():
    with open(env.AGENTS_PATH, 'rb') as f:
        return f.read()


def _write(text):
    with open(env.AGENTS_PATH, 'wb') as f:
        f.write(text if isinstance(text, bytes) else text.encode())


def _raw():
    return {a['id']: a for a in YAML(typ='safe').load(_text())['agents']}


def _other_key():
    with open(env.OTP_KEY_PATH) as f:
        right = f.read()
    with open(env.OTP_KEY_PATH, 'w') as f:
        f.write(Fernet.generate_key().decode())
    config.forget_parse('agents')
    return right


def _right_key(value):
    with open(env.OTP_KEY_PATH, 'w') as f:
        f.write(value)
    config.forget_parse('agents')


UNREADABLE = {
    'broken': b'agents:\n  - id: a1\n   name: [\n',
    'tab': b'agents:\n\t- id: a1\n',
    'text': b'just text\n',
    'list': b'- id: a1\n  name: x\n  url: http://a1\n',
    'agents is a map': b'agents:\n  a1:\n    name: x\n',
    'bad bytes': b'agents:\n  - id: a1\n    name: \xff\n',
    'bad field': b'agents:\n  - {id: a1, name: x, url: "http://a1", provider_tabs_seen: 5}\n',
}

EDITS = {
    'create': lambda c: c.post('/api/agents', headers=HDR, json={'name': 'new', 'url': 'http://n:8090',
                                                                **PASSWORD}),
    'update': lambda c: c.put('/api/agents/a1', headers=HDR, json={'name': 'renamed'}),
    'delete': lambda c: c.delete('/api/agents/a1', headers=HDR, json=PASSWORD),
    'rotate': lambda c: c.post('/api/agents/a1/rotate-key', headers=HDR, json=PASSWORD),
}


@pytest.mark.parametrize('edit', EDITS)
@pytest.mark.parametrize('kind', UNREADABLE)
def test_an_unreadable_file_is_kept_and_the_edit_is_refused(client, kind, edit):
    _write(UNREADABLE[kind])
    res = EDITS[edit](client)
    assert res.status_code == 409, res.data
    assert 'agents.yml could not be parsed, so nothing was saved' in res.get_json()['error']
    assert _text() == UNREADABLE[kind]
    assert client.get('/api/agents').get_json() == {'agents': []}


@pytest.mark.parametrize('kind', UNREADABLE)
def test_the_store_never_replaces_a_file_it_cannot_read(kind):
    _write(UNREADABLE[kind])
    with pytest.raises(config.ConfigUnreadable):
        store.save_agents_file([_agent(3)])
    with pytest.raises(config.ConfigUnreadable):
        store.modify_agents(lambda agents: agents.append(_agent(3)))
    assert _text() == UNREADABLE[kind]
    assert os.listdir(os.path.dirname(env.AGENTS_PATH)).count('agents.yml') == 1
    assert not [n for n in os.listdir(os.path.dirname(env.AGENTS_PATH)) if '.tmp.' in n]


@pytest.mark.skipif(os.geteuid() == 0, reason='root reads every file')
def test_a_file_without_read_permission_is_kept(client):
    before = _text()
    os.chmod(env.AGENTS_PATH, 0)
    try:
        assert EDITS['create'](client).status_code == 409
    finally:
        os.chmod(env.AGENTS_PATH, 0o600)
    assert _text() == before


@pytest.mark.parametrize('text', ['', '{}\n', 'agents:\n', 'agents: []\n', None])
def test_an_empty_or_missing_file_takes_the_first_agent(client, text):
    if text is None:
        os.unlink(env.AGENTS_PATH)
    else:
        _write(text)
    assert EDITS['create'](client).status_code == 200
    assert [a['name'] for a in store.load_agents()] == ['new']


@pytest.mark.parametrize('key', ['other', 'missing'])
@pytest.mark.parametrize('edit', ['create', 'update', 'delete', 'rotate'])
def test_secrets_that_do_not_decrypt_survive_an_edit(client, edit, key):
    stored = _raw()
    right = _other_key()
    if key == 'missing':
        os.unlink(env.OTP_KEY_PATH)
    assert EDITS[edit](client).status_code == 200
    now = _raw()
    assert {f: now['a2'][f] for f in SECRETS} == {f: stored['a2'][f] for f in SECRETS}
    if edit in ('update', 'rotate'):
        kept = SECRETS if edit == 'update' else SECRETS[1:]
        assert {f: now['a1'][f] for f in kept} == {f: stored['a1'][f] for f in kept}
    _right_key(right)
    two = next(a for a in store.load_agents() if a['id'] == 'a2')
    assert {f: two[f] for f in SECRETS} == {f: _agent(2)[f] for f in SECRETS}


def test_a_new_secret_replaces_one_that_does_not_decrypt(client):
    _other_key()
    assert client.put('/api/agents/a1', headers=HDR, json={'crowdsec_api_key': 'fresh'}).status_code == 200
    one = next(a for a in store.load_agents() if a['id'] == 'a1')
    assert one['crowdsec_api_key'] == 'fresh'


def test_a_secret_that_does_not_decrypt_stays_with_its_address(client):
    right = _other_key()
    res = client.put('/api/agents/a1', headers=HDR, json={'crowdsec_lapi_url': 'http://other:8080',
                                                          'git_backup_repo': 'https://other.example/r.git'})
    assert res.status_code == 200
    _right_key(right)
    one, two = store.load_agents()
    assert [one[f] for f in SECRETS] == ['api_key-1', '', '', '']
    assert [two[f] for f in SECRETS] == [_agent(2)[f] for f in SECRETS]


def test_an_answer_never_holds_a_secret_that_does_not_decrypt(client):
    stored = _raw()
    _other_key()
    shown = client.get('/api/agents').get_data(as_text=True)
    assert not [a[f] for a in stored.values() for f in SECRETS if a[f] in shown]
    assert json.loads(shown)['agents'][0]['api_key'] == ''


def test_a_background_change_keeps_secrets_that_do_not_decrypt():
    stored = _raw()
    _other_key()
    assert monitor._enable_agent_provider_tabs('a1', ['docker']) == ['docker']
    now = _raw()
    assert now['a1']['visible_tabs'] == {'docker': True}
    assert [now[i][f] for i in now for f in SECRETS] == [stored[i][f] for i in stored for f in SECRETS]


def test_the_start_keeps_secrets_that_do_not_decrypt(app_module):
    stored = _raw()
    _other_key()
    _write(_text().replace(stored['a1']['git_backup_token'].encode(), b'written-by-hand'))
    crypto.clear_plaintext_seen()
    assert app_module._reencrypt_file('agents.yml', lambda: store.load_agents(fresh=True), store.save_agents_file)
    now = _raw()
    assert {f: now['a2'][f] for f in SECRETS} == {f: stored['a2'][f] for f in SECRETS}
    assert crypto.decrypt_secret(now['a1']['git_backup_token']) == 'written-by-hand'


def test_the_start_keeps_a_file_with_one_bad_agent(app_module):
    text = b'agents:\n  - {id: a1, name: x, url: "http://a1", api_key: plain}\n' \
           b'  - {id: a2, name: y, url: "http://a2", provider_tabs_seen: 5}\n'
    _write(text)
    assert not app_module._reencrypt_file('agents.yml', lambda: store.load_agents(fresh=True), store.save_agents_file)
    assert _text() == text


def test_a_key_that_cannot_be_used_refuses_the_edit(client, monkeypatch):
    before = _text()
    monkeypatch.setenv('OTP_ENCRYPTION_KEY', 'not-a-key')
    config.forget_parse('agents')
    res = EDITS['create'](client)
    assert res.status_code == 409, res.data
    assert 'so nothing was saved' in res.get_json()['error']
    assert 'not-a-key' not in res.get_data(as_text=True)
    assert _text() == before
