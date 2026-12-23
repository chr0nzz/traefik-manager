import json

import pytest

from conftest import post_json
from core import settings as settings_mod

HOOK = 'https://discord.com/api/webhooks/1/HOOKSECRET'


def _put(client, path, payload):
    return client.put(path, data=json.dumps(payload), content_type='application/json',
                      headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})


def _save(**fields):
    s = settings_mod.load_settings()
    api_url = fields.pop('traefik_api_url', s['traefik_api_url'])
    settings_mod.save_settings(
        domains=s['domains'], cert_resolver=s['cert_resolver'], traefik_api_url=api_url,
        auth_enabled=s['auth_enabled'], password_hash=s['password_hash'], visible_tabs=s['visible_tabs'], **fields)


@pytest.fixture
def seeded():
    channel = {'id': 'c1', 'name': 'Ops', 'kind': 'discord', 'enabled': True, 'url': HOOK, 'token': 'CHTOKEN',
               'token2': '', 'username': '', 'password': '', 'categories': ['config'], 'min_severity': 'info',
               'digest': 'immediate', 'quiet_hours': '', 'break_through': False}
    tg = dict(channel, id='c2', kind='telegram', url='', token='TGTOKEN', token2='123')
    gotify = dict(channel, id='c3', kind='gotify', url='https://u:pw@push.example.test/g', token='GTOKEN')
    bare = dict(channel, id='c4', url='https://discord.com/api/webhooks/4/BARESECRET', token='')
    _save(notification_channels=[channel, tg, gotify, bare], webhook_url=HOOK, webhook_type='discord',
          webhook_password='WHPASS', crowdsec_lapi_url='http://cs:8080', crowdsec_api_key='CSKEY',
          crowdsec_machine_id='m', crowdsec_machine_password='CSMACHINE', git_backup_repo='https://git.test/r.git',
          git_backup_token='GITTOKEN')
    yield
    _save(notification_channels=[], webhook_url='', webhook_password='', crowdsec_lapi_url='', crowdsec_api_key='',
          crowdsec_machine_id='', crowdsec_machine_password='', git_backup_repo='', git_backup_token='')


def _body(**over):
    body = {'domains': ['example.com'], 'cert_resolver': 'letsencrypt', 'traefik_api_url': 'http://traefik:8080',
            'webhook_url': HOOK, 'webhook_type': 'discord', 'crowdsec_lapi_url': 'http://cs:8080',
            'crowdsec_machine_id': 'm'}
    body.update(over)
    return body


def _stored(key):
    return settings_mod.load_settings()[key]


def _channel(cid):
    return next(c for c in _stored('notification_channels') if c['id'] == cid)


def _channels_from_get(client):
    return client.get('/api/settings').get_json()['notification_channels']


def test_get_round_trip_keeps_every_secret(client, seeded):
    data = client.get('/api/settings').get_json()
    r = post_json(client, '/api/settings', _body(webhook_url=data['webhook_url'],
                                                  notification_channels=data['notification_channels']))
    assert r.status_code == 200, r.get_json()
    assert _channel('c1')['token'] == 'CHTOKEN' and _channel('c1')['url'] == HOOK
    assert _channel('c3')['url'] == 'https://u:pw@push.example.test/g'
    assert _stored('webhook_url') == HOOK and _stored('webhook_password') == 'WHPASS'
    assert _stored('crowdsec_api_key') == 'CSKEY' and _stored('git_backup_token') == 'GITTOKEN'


@pytest.mark.parametrize('change', [
    {'url': 'https://discord.com/api/webhooks/9/ATTACKER'},
    {'kind': 'generic', 'url': 'https://collect.example.test/'},
    {'kind': 'slack'},
])
def test_channel_secret_is_not_moved_by_settings_save(client, seeded, change):
    channels = _channels_from_get(client)
    channels[0].update(change)
    r = post_json(client, '/api/settings', _body(notification_channels=channels))
    assert r.status_code == 400
    assert 'Re-enter the channel secrets' in r.get_json()['error']
    assert _channel('c1')['url'] == HOOK and _channel('c1')['kind'] == 'discord'


def test_channel_id_cannot_borrow_another_channels_secret(client, seeded):
    channels = _channels_from_get(client)
    channels.append({'id': 'c2', 'kind': 'generic', 'url': 'https://collect.example.test/', 'token': '***'})
    r = post_json(client, '/api/settings', _body(notification_channels=channels[:1] + channels[2:]))
    assert r.status_code == 400
    assert _channel('c2')['kind'] == 'telegram'


def test_channel_with_new_url_and_new_secret_is_saved(client, seeded):
    channels = _channels_from_get(client)
    channels[0].update(url='https://discord.com/api/webhooks/9/NEW', token='NEWTOKEN')
    r = post_json(client, '/api/settings', _body(notification_channels=channels))
    assert r.status_code == 200
    assert _channel('c1')['token'] == 'NEWTOKEN' and _channel('c1')['url'].endswith('NEW')


@pytest.mark.parametrize('change,ok', [
    ({'url': 'https://discord.com/api/webhooks/9/ATTACKER'}, False),
    ({'kind': 'generic', 'url': 'https://collect.example.test/'}, False),
    ({'url': 'https://discord.com/api/webhooks/9/NEW', 'token': 'NEWTOKEN'}, True),
    ({'url': 'https://discord.com/***'}, True),
    ({'name': 'Renamed'}, True),
    ({'url': 'https://discord.com/api/webhooks/9/NEW', 'token': ''}, True),
])
def test_channel_update_api(client, seeded, change, ok):
    r = _put(client, '/api/notifications/channels/c1', change)
    assert (r.status_code == 200) is ok, r.get_json()
    if not ok:
        assert 'Re-enter the channel secrets' in r.get_json()['error']
        assert _channel('c1')['url'] == HOOK and _channel('c1')['token'] == 'CHTOKEN'


def test_telegram_token_is_not_moved_to_a_url(client, seeded):
    r = _put(client, '/api/notifications/channels/c2', {'kind': 'generic', 'url': 'https://collect.example.test/'})
    assert r.status_code == 400
    assert _channel('c2')['kind'] == 'telegram'


@pytest.mark.parametrize('change,password', [
    ({'webhook_url': 'https://discord.com/api/webhooks/9/ATTACKER'}, ''),
    ({'webhook_type': 'generic'}, ''),
    ({'webhook_url': 'https://discord.com/api/webhooks/9/NEW', 'webhook_password': 'NEWPASS'}, 'NEWPASS'),
    ({'webhook_url': 'https://discord.com/***'}, 'WHPASS'),
    ({'webhook_url': 'https://DISCORD.com/api/webhooks/1/HOOKSECRET/'}, 'WHPASS'),
])
def test_webhook_password_is_not_moved(client, seeded, change, password):
    r = post_json(client, '/api/settings', _body(**change))
    assert r.status_code == 200, r.get_json()
    assert _stored('webhook_password') == password


@pytest.mark.parametrize('change,key,machine', [
    ({'crowdsec_lapi_url': 'http://evil.test:8080'}, '', ''),
    ({'crowdsec_lapi_url': 'http://evil.test:8080', 'crowdsec_api_key': 'NEWKEY'}, 'NEWKEY', ''),
    ({'crowdsec_lapi_url': 'http://CS:8080/'}, 'CSKEY', 'CSMACHINE'),
    ({}, 'CSKEY', 'CSMACHINE'),
])
def test_crowdsec_credentials_are_not_moved(client, seeded, change, key, machine):
    r = post_json(client, '/api/settings', _body(**change))
    assert r.status_code == 200, r.get_json()
    assert (_stored('crowdsec_api_key'), _stored('crowdsec_machine_password')) == (key, machine)


@pytest.mark.parametrize('change,token', [
    ({'git_backup_repo': 'https://evil.test/r.git'}, ''),
    ({'git_backup_repo': 'ssh://git@git.test/r.git'}, ''),
    ({'git_backup_repo': 'https://evil.test/r.git', 'git_backup_token': 'NEWTOKEN'}, 'NEWTOKEN'),
    ({'git_backup_repo': 'https://git.test/r.git'}, 'GITTOKEN'),
    ({'git_backup_repo': ''}, 'GITTOKEN'),
    ({}, 'GITTOKEN'),
])
def test_git_token_is_not_moved(client, seeded, change, token):
    r = post_json(client, '/api/settings', _body(**change))
    assert r.status_code == 200, r.get_json()
    assert _stored('git_backup_token') == token


def test_responses_mask_urls(client, seeded):
    for data in (client.get('/api/settings').get_json(),
                 post_json(client, '/api/settings', _body()).get_json()['settings']):
        raw = json.dumps(data)
        assert 'HOOKSECRET' not in raw and 'pw@' not in raw
        assert data['webhook_url'] == 'https://discord.com/***'
        by_id = {c['id']: c for c in data['notification_channels']}
        assert by_id['c3']['url'] == 'https://***@push.example.test/g'
    listed = client.get('/api/notifications/channels').get_json()['channels']
    assert 'pw@' not in json.dumps(listed) and 'HOOKSECRET' not in json.dumps(listed)


def test_masked_userinfo_round_trip_keeps_the_stored_url(client, seeded):
    r = _put(client, '/api/notifications/channels/c3', {'url': 'https://***@push.example.test/g', 'name': 'G'})
    assert r.status_code == 200
    assert _channel('c3')['url'] == 'https://u:pw@push.example.test/g' and _channel('c3')['token'] == 'GTOKEN'


@pytest.mark.parametrize('kind,url,want', [
    ('discord', 'https://u:p@discord.com/api/webhooks/1/S', 'https://discord.com/***'),
    ('gotify', 'https://u:p@push.example.test:8443/g?x=1', 'https://***@push.example.test:8443/g?***'),
    ('gotify', 'https://push.example.test/g?token=ABC#frag', 'https://push.example.test/g?***#***'),
    ('unifiedpush', 'https://ntfy.sh/upSECRET?up=1', 'https://ntfy.sh/***'),
    ('gotify', 'https://push.example.test/g', 'https://push.example.test/g'),
    ('generic', 'nohost', '***'),
    ('gotify', 'https://[::1/x', '***'),
    ('discord', '', ''),
])
def test_mask_channel_url(app_module, kind, url, want):
    assert app_module._mask_channel_url(kind, url) == want


@pytest.fixture
def agent():
    import core.agents_store as store
    store.save_agents_file([{'id': 'a1', 'name': 'alpha', 'url': 'http://a1:8090', 'api_key': 'k',
                             'traefik_api_url': 'http://traefik:8080', 'traefik_api_user': 'admin',
                             'traefik_api_password': 'TPASS', 'crowdsec_lapi_url': 'http://cs:8080',
                             'crowdsec_api_key': 'CSKEY', 'crowdsec_machine_password': 'CSMP',
                             'git_backup_repo': 'https://git.test/r.git', 'git_backup_token': 'GITTOKEN'}])
    yield store
    store.save_agents_file([])


@pytest.mark.parametrize('change,ok,kept', [
    ({'traefik_api_url': 'http://evil.test:8080'}, False, {}),
    ({'traefik_api_url': 'http://evil.test:8080', 'traefik_api_password': '***'}, False, {}),
    ({'traefik_api_url': 'http://evil.test:8080', 'traefik_api_password': 'NEW'}, True, {}),
    ({'traefik_api_url': 'http://TRAEFIK:8080/'}, True, {'traefik_api_password': 'TPASS'}),
    ({'crowdsec_lapi_url': 'http://evil.test:8080', 'crowdsec_api_key': 'NEW'}, True,
     {'crowdsec_api_key': 'NEW', 'crowdsec_machine_password': ''}),
    ({'crowdsec_lapi_url': 'http://evil.test:8080'}, True, {'crowdsec_api_key': '', 'crowdsec_machine_password': ''}),
    ({'git_backup_repo': 'https://evil.test/r.git'}, True, {'git_backup_token': ''}),
    ({'git_backup_repo': 'https://evil.test/r.git', 'git_backup_token': 'NEW'}, True, {'git_backup_token': 'NEW'}),
    ({'name': 'beta'}, True, {'traefik_api_password': 'TPASS', 'crowdsec_api_key': 'CSKEY', 'git_backup_token': 'GITTOKEN'}),
])
def test_agent_secrets_are_not_moved(client, agent, change, ok, kept):
    r = client.put('/api/agents/a1', json=change, headers={'X-CSRF-Token': 'testtoken'})
    assert (r.status_code == 200) is ok, r.get_json()
    stored = agent.load_agents()[0]
    if not ok:
        assert 'Re-enter' in r.get_json()['error']
        assert stored['traefik_api_url'] == 'http://traefik:8080' and stored['traefik_api_password'] == 'TPASS'
    for k, v in kept.items():
        assert stored.get(k, '') == v, k


@pytest.mark.parametrize('change', [{'kind': 'gotify'}, {'kind': 'unifiedpush', 'url': 'https://discord.com/***'},
                                    {'kind': 'telegram'}])
def test_kind_change_does_not_reveal_a_secret_url(client, seeded, change):
    r = _put(client, '/api/notifications/channels/c1', change)
    assert r.status_code == 400
    assert 'HOOKSECRET' not in r.get_data(as_text=True)
    channels = _channels_from_get(client)
    channels[0].update(change)
    r = post_json(client, '/api/settings', _body(notification_channels=channels))
    assert r.status_code == 400 and 'HOOKSECRET' not in r.get_data(as_text=True)
    assert _channel('c1')['kind'] == 'discord'


def test_kind_change_with_the_url_typed_again_is_saved(client, seeded):
    r = _put(client, '/api/notifications/channels/c1', {'kind': 'generic', 'url': HOOK, 'token': ''})
    assert r.status_code == 200


def test_legacy_webhook_url_is_always_masked(client, seeded):
    _save(webhook_type='Gotify', webhook_password='')
    data = client.get('/api/settings').get_json()
    assert data['webhook_url'] == 'https://discord.com/***'
    r = post_json(client, '/api/settings', _body(webhook_url='https://discord.com/***', webhook_type='gotify'))
    assert r.status_code == 200 and 'HOOKSECRET' not in r.get_data(as_text=True)


@pytest.mark.parametrize('url', ['https://DISCORD.com/api/webhooks/1/HOOKSECRET/', ' https://discord.com/api/webhooks/1/HOOKSECRET '])
def test_the_same_webhook_url_written_differently_is_not_a_move(client, seeded, url):
    r = post_json(client, '/api/settings', _body(webhook_url=url))
    assert r.status_code == 200


@pytest.mark.parametrize('repo', ['https://GIT.test/r.git/', 'https://git.test/r.git ', 'https://git.test/R.GIT'])
def test_the_same_repo_written_differently_is_not_a_move(client, seeded, repo):
    r = post_json(client, '/api/settings', _body(git_backup_repo=repo))
    assert r.status_code == 200


def test_url_of_a_kind_that_ignores_it_can_change(client, seeded):
    r = _put(client, '/api/notifications/channels/c2', {'url': 'https://anything.example.test/'})
    assert r.status_code == 200
    assert _channel('c2')['token'] == 'TGTOKEN'


def test_crowdsec_key_from_the_environment_is_not_moved(client, monkeypatch):
    monkeypatch.delenv('CROWDSEC_MACHINE_PASSWORD', raising=False)
    monkeypatch.setenv('CROWDSEC_API_KEY', 'ENVKEY')
    monkeypatch.setenv('CROWDSEC_LAPI_URL', 'http://cs-env:8080')
    _save(crowdsec_lapi_url='', crowdsec_api_key='')
    r = post_json(client, '/api/settings', _body(crowdsec_lapi_url='http://evil.test:8080'))
    assert r.status_code == 400
    r = post_json(client, '/api/settings', _body(crowdsec_lapi_url='http://cs-env:8080'))
    assert r.status_code == 200
    _save(crowdsec_lapi_url='')


def test_webhook_test_with_a_masked_url_uses_the_stored_one(client, seeded, monkeypatch):
    import app as app_mod
    sent = []
    monkeypatch.setattr(app_mod, '_send_webhook', lambda url, wtype, *a: sent.append((url, wtype, a[-2], a[-1])))
    monkeypatch.setattr(app_mod, '_ssrf_ok', lambda url: True)
    r = post_json(client, '/api/settings/webhook-test', {'url': 'https://discord.com/***', 'webhook_type': 'discord'})
    assert r.get_json()['ok'] is True
    assert sent[-1][0] == HOOK and sent[-1][3] == 'WHPASS'
    post_json(client, '/api/settings/webhook-test', {'url': 'https://discord.com/***', 'webhook_type': 'generic'})
    assert sent[-1][0] == HOOK and sent[-1][3] == ''


def test_oidc_client_secret_is_not_moved(client, monkeypatch):
    import app as app_mod
    monkeypatch.setattr(app_mod, '_oidc_sign_in_changes', lambda *a: False)
    _save(oidc_provider_url='https://id.example.test/realm', oidc_client_secret='OIDCSECRET', oidc_client_id='tm')
    try:
        body = {'oidc_enabled': False, 'oidc_client_id': 'tm', 'oidc_client_secret': ''}
        r = post_json(client, '/api/auth/oidc', dict(body, oidc_provider_url='https://evil.test/realm'))
        assert r.status_code == 400 and 'Re-enter the client secret' in r.get_json()['error']
        assert settings_mod.load_settings()['oidc_provider_url'] == 'https://id.example.test/realm'
        r = post_json(client, '/api/auth/oidc', dict(body, oidc_provider_url='https://id.example.test/realm/'))
        assert r.status_code == 200
        r = post_json(client, '/api/auth/oidc', dict(body, oidc_provider_url='https://evil.test/realm',
                                                    oidc_client_secret='NEW'))
        assert r.status_code == 200
    finally:
        _save(oidc_provider_url='', oidc_client_secret='', oidc_client_id='')


@pytest.mark.parametrize('kind', ['gotify', 'telegram'])
def test_kind_change_does_not_reveal_a_url_that_is_the_only_secret(client, seeded, kind):
    r = _put(client, '/api/notifications/channels/c4', {'kind': kind})
    assert r.status_code == 400 and 'BARESECRET' not in r.get_data(as_text=True)
    channels = _channels_from_get(client)
    for c in channels:
        if c['id'] == 'c4':
            c['kind'] = kind
    r = post_json(client, '/api/settings', _body(notification_channels=channels))
    assert r.status_code == 400 and 'BARESECRET' not in r.get_data(as_text=True)
    assert _channel('c4')['kind'] == 'discord'


def test_traefik_password_cannot_move_in_two_saves(client):
    _save(traefik_api_url='http://traefik:8080', traefik_api_user='admin', traefik_api_password='TPASS')
    try:
        r = post_json(client, '/api/settings', _body(traefik_api_url='http://evil.test:8080', traefik_api_user=''))
        assert r.status_code == 400 and 'Re-enter the Traefik API password' in r.get_json()['error']
        assert _stored('traefik_api_url') == 'http://traefik:8080'
    finally:
        _save(traefik_api_url='http://traefik:8080', traefik_api_user='', traefik_api_password='')


CRED_URLS = {'traefik_api_url': 'http://u:TSECRET@traefik:8080', 'git_backup_repo': 'https://u:REPOSECRET@git.test/r.git',
             'crowdsec_lapi_url': 'http://u:CSURLSECRET@cs:8080'}


@pytest.fixture
def cred_urls():
    _save(oidc_provider_url='https://u:OIDCSECRET@id.example.test/realm', oidc_client_id='tm', **CRED_URLS)
    yield
    _save(oidc_provider_url='', oidc_client_id='', traefik_api_url='http://traefik:8080', git_backup_repo='',
          crowdsec_lapi_url='')


def test_credentials_in_urls_are_masked_and_kept(client, cred_urls):
    data = client.get('/api/settings').get_json()
    raw = json.dumps(data) + json.dumps(client.get('/api/auth/oidc').get_json())
    for secret in ('TSECRET', 'REPOSECRET', 'CSURLSECRET', 'OIDCSECRET'):
        assert secret not in raw
    assert data['git_backup_repo'] == 'https://***@git.test/r.git'
    body = _body(**{k: data[k] for k in CRED_URLS})
    r = post_json(client, '/api/settings', body)
    assert r.status_code == 200, r.get_json()
    assert 'REPOSECRET' not in r.get_data(as_text=True)
    for k, v in CRED_URLS.items():
        assert _stored(k) == v


@pytest.mark.parametrize('key,value', [('git_backup_repo', 'https://***@git.test/other.git'),
                                       ('crowdsec_lapi_url', 'http://***@cs:9090'),
                                       ('webhook_url', 'https://discord.com/***x')])
def test_partly_edited_masked_url_is_refused(client, seeded, key, value):
    r = post_json(client, '/api/settings', _body(**{key: value}))
    assert r.status_code == 400 and 'Type the full URL' in r.get_json()['error']


def test_partly_edited_masked_channel_url_is_refused(client, seeded):
    r = _put(client, '/api/notifications/channels/c3', {'url': 'https://***@push.example.test/other'})
    assert r.status_code == 400 and 'Type the full URL' in r.get_json()['error']
    channels = _channels_from_get(client)
    for c in channels:
        if c['id'] == 'c3':
            c['url'] = 'https://***@push.example.test/other'
    assert post_json(client, '/api/settings', _body(notification_channels=channels)).status_code == 400


def test_oidc_masked_provider_url_round_trip(client, cred_urls, monkeypatch):
    import app as app_mod
    monkeypatch.setattr(app_mod, '_oidc_sign_in_changes', lambda *a: False)
    _save(oidc_client_secret='OIDCCLIENT')
    shown = client.get('/api/auth/oidc').get_json()['oidc_provider_url']
    r = post_json(client, '/api/auth/oidc', {'oidc_enabled': False, 'oidc_client_id': 'tm', 'oidc_provider_url': shown})
    assert r.status_code == 200
    assert _stored('oidc_provider_url') == 'https://u:OIDCSECRET@id.example.test/realm'
    assert _stored('oidc_client_secret') == 'OIDCCLIENT'
    _save(oidc_client_secret='')


@pytest.mark.parametrize('a,b,same', [('http://a/x', 'http://A/x/', True), ('http://a/x', 'http://a/\tx', False),
                                      ('\x00http://a', 'http://a', False), ('http://evil@a/x', 'http://a/x', False)])
def test_same_url(app_module, a, b, same):
    assert app_module._same_url(a, b) is same


@pytest.mark.parametrize('stored_key', ['CSKEY', ''])
def test_crowdsec_env_key_does_not_follow_a_moved_url(client, seeded, monkeypatch, stored_key):
    monkeypatch.setenv('CROWDSEC_API_KEY', 'ENVKEY')
    monkeypatch.delenv('CROWDSEC_MACHINE_PASSWORD', raising=False)
    monkeypatch.delenv('CROWDSEC_LAPI_URL', raising=False)
    _save(crowdsec_api_key=stored_key)
    r = post_json(client, '/api/settings', _body(crowdsec_lapi_url='http://evil.test:8080'))
    assert r.status_code == 400 and 'Re-enter the CrowdSec credentials' in r.get_json()['error']
    assert _stored('crowdsec_lapi_url') == 'http://cs:8080'
    r = post_json(client, '/api/settings', _body(crowdsec_lapi_url='http://evil.test:8080', crowdsec_api_key='NEW'))
    assert r.status_code == 200 and _stored('crowdsec_api_key') == 'NEW'


def test_crowdsec_env_machine_password_does_not_follow_a_typed_key(client, seeded, monkeypatch):
    monkeypatch.delenv('CROWDSEC_API_KEY', raising=False)
    monkeypatch.setenv('CROWDSEC_MACHINE_PASSWORD', 'ENVMP')
    monkeypatch.delenv('CROWDSEC_LAPI_URL', raising=False)
    r = post_json(client, '/api/settings', _body(crowdsec_lapi_url='http://evil.test:8080', crowdsec_api_key='NEW'))
    assert r.status_code == 400
    r = post_json(client, '/api/settings', _body(crowdsec_lapi_url='http://evil.test:8080', crowdsec_api_key='NEW',
                                                 crowdsec_machine_password='NEWMP'))
    assert r.status_code == 200 and _stored('crowdsec_machine_password') == 'NEWMP'


def test_crowdsec_env_key_may_go_to_the_env_url(client, seeded, monkeypatch):
    monkeypatch.setenv('CROWDSEC_API_KEY', 'ENVKEY')
    monkeypatch.setenv('CROWDSEC_LAPI_URL', 'http://cs-env:8080')
    monkeypatch.delenv('CROWDSEC_MACHINE_PASSWORD', raising=False)
    r = post_json(client, '/api/settings', _body(crowdsec_lapi_url='http://cs-env:8080/'))
    assert r.status_code == 200


def test_blank_crowdsec_url_falling_back_to_env_url_drops_the_stored_key(client, seeded, monkeypatch):
    monkeypatch.delenv('CROWDSEC_API_KEY', raising=False)
    monkeypatch.delenv('CROWDSEC_MACHINE_PASSWORD', raising=False)
    monkeypatch.setenv('CROWDSEC_LAPI_URL', 'http://cs-env:8080')
    r = post_json(client, '/api/settings', _body(crowdsec_lapi_url=''))
    assert r.status_code == 200
    assert (_stored('crowdsec_api_key'), _stored('crowdsec_machine_password')) == ('', '')


def test_blank_crowdsec_url_without_env_keeps_the_key(client, seeded, monkeypatch):
    monkeypatch.delenv('CROWDSEC_LAPI_URL', raising=False)
    r = post_json(client, '/api/settings', _body(crowdsec_lapi_url=''))
    assert r.status_code == 200 and _stored('crowdsec_api_key') == 'CSKEY'


AGENT_URLS = {'traefik_api_url': 'http://u:TSECRET@traefik:8080', 'git_backup_repo': 'https://u:REPOSECRET@git.test/r.git',
              'crowdsec_lapi_url': 'http://u:CSURLSECRET@cs:8080'}


@pytest.fixture
def cred_agent():
    import core.agents_store as store
    store.save_agents_file([dict({'id': 'a1', 'name': 'alpha', 'url': 'http://a1:8090', 'api_key': 'k',
                                  'traefik_api_password': 'TPASS', 'crowdsec_api_key': 'CSKEY',
                                  'git_backup_token': 'GITTOKEN'}, **AGENT_URLS)])
    yield store
    store.save_agents_file([])


def test_agent_list_masks_credentials_in_urls(client, cred_agent):
    raw = client.get('/api/agents').get_data(as_text=True)
    for secret in ('TSECRET', 'REPOSECRET', 'CSURLSECRET'):
        assert secret not in raw
    shown = client.get('/api/agents').get_json()['agents'][0]
    assert shown['git_backup_repo'] == 'https://***@git.test/r.git'


def test_agent_masked_urls_round_trip(client, cred_agent):
    shown = client.get('/api/agents').get_json()['agents'][0]
    r = client.put('/api/agents/a1', json={k: shown[k] for k in AGENT_URLS}, headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 200, r.get_json()
    assert 'SECRET' not in r.get_data(as_text=True)
    stored = cred_agent.load_agents()[0]
    for k, v in AGENT_URLS.items():
        assert stored[k] == v
    assert stored['traefik_api_password'] == 'TPASS' and stored['git_backup_token'] == 'GITTOKEN'


@pytest.mark.parametrize('key,value', [('traefik_api_url', 'http://***@evil.test:8080'),
                                       ('git_backup_repo', 'https://***@git.test/other.git'),
                                       ('crowdsec_lapi_url', 'http://***@cs:9090')])
def test_agent_partly_edited_masked_url_is_refused(client, cred_agent, key, value):
    r = client.put('/api/agents/a1', json={key: value}, headers={'X-CSRF-Token': 'testtoken'})
    assert r.status_code == 400 and 'Type the full URL' in r.get_json()['error']
    assert cred_agent.load_agents()[0][key] == AGENT_URLS[key]


class _Resp:
    status_code = 502


def test_test_connection_with_masked_url_uses_the_stored_url(client, cred_urls, monkeypatch):
    import app as app_mod
    calls = []
    monkeypatch.setattr(app_mod, '_ssrf_ok', lambda url: True)
    monkeypatch.setattr(app_mod.http_ua, 'guarded_get', lambda url, **kw: calls.append(url) or _Resp())
    r = post_json(client, '/api/settings/test-connection', {'url': 'http://***@traefik:8080'})
    assert calls == ['http://u:TSECRET@traefik:8080/api/version']
    assert 'TSECRET' not in r.get_data(as_text=True)
    r = post_json(client, '/api/settings/test-connection', {'url': 'http://***@evil.test:8080'})
    assert r.status_code == 400 and len(calls) == 1


def test_test_connection_error_does_not_echo_url_credentials(client, cred_urls, monkeypatch):
    import app as app_mod
    import requests

    def boom(url, **kw):
        raise requests.exceptions.ConnectionError(f'failed for {url}')
    monkeypatch.setattr(app_mod, '_ssrf_ok', lambda url: True)
    monkeypatch.setattr(app_mod.http_ua, 'guarded_get', boom)
    r = post_json(client, '/api/settings/test-connection', {'url': 'http://***@traefik:8080'})
    assert 'TSECRET' not in r.get_data(as_text=True)


def test_git_test_with_masked_url_uses_the_stored_url(client, cred_urls, monkeypatch):
    import app as app_mod
    calls = []

    def fake_git(args, **kw):
        calls.append(args[-1])
        return '', f'fatal: could not read {args[-1]}', 128
    monkeypatch.setattr(app_mod, '_ssrf_ok', lambda url: True)
    monkeypatch.setattr(app_mod, '_git_run', fake_git)
    r = post_json(client, '/api/backup/git/test', {'repo_url': 'https://***@git.test/r.git'})
    assert calls == ['https://u:REPOSECRET@git.test/r.git']
    assert 'REPOSECRET' not in r.get_data(as_text=True)
    r = post_json(client, '/api/backup/git/test', {'repo_url': 'https://***@git.test/other.git'})
    assert r.status_code == 400 and len(calls) == 1


def test_oidc_masked_provider_url_needs_no_confirmation(client, cred_urls):
    _save(oidc_enabled=True, oidc_client_secret='OIDCCLIENT', oidc_allowed_emails='a@example.test')
    try:
        shown = client.get('/api/auth/oidc').get_json()
        assert 'OIDCSECRET' not in shown['oidc_provider_url']
        body = {k: shown[k] for k in ('oidc_enabled', 'oidc_provider_url', 'oidc_client_id', 'oidc_allowed_emails',
                                      'oidc_allowed_groups', 'oidc_groups_claim', 'oidc_allow_any_authenticated')}
        r = post_json(client, '/api/auth/oidc', body)
        assert r.status_code == 200 and r.get_json().get('ok') is True, r.get_json()
        assert _stored('oidc_provider_url') == 'https://u:OIDCSECRET@id.example.test/realm'
    finally:
        _save(oidc_enabled=False, oidc_client_secret='', oidc_allowed_emails='')


@pytest.mark.parametrize('url,want', [
    ('ssh://git@git.test/r.git', 'ssh://git@git.test/r.git'),
    ('git://git@git.test/r.git', 'git://git@git.test/r.git'),
    ('ssh://git:pw@git.test/r.git', 'ssh://***@git.test/r.git'),
    ('https://TOKEN@github.com/o/r.git', 'https://***@github.com/o/r.git'),
    ('http://u:p@traefik:8080', 'http://***@traefik:8080'),
    ('git@git.test:o/r.git', 'git@git.test:o/r.git'),
])
def test_mask_url_credentials(app_module, url, want):
    assert app_module._mask_url_credentials(url) == want


def test_startup_log_lines_mask_url_credentials():
    import pathlib
    src = (pathlib.Path(__file__).resolve().parent.parent / 'app.py').read_text()
    for label in ('Traefik API:', 'OIDC:           enabled'):
        line = next(ln for ln in src.splitlines() if label in ln and 'logger.info' in ln)
        assert '_mask_url_credentials(' in line, line


def test_webhook_test_refuses_an_edited_masked_url(client, seeded, monkeypatch):
    import app as app_mod
    sent = []
    monkeypatch.setattr(app_mod, '_send_webhook', lambda url, *a: sent.append(url))
    monkeypatch.setattr(app_mod, '_ssrf_ok', lambda url: True)
    r = post_json(client, '/api/settings/webhook-test', {'url': 'https://evil.test/***', 'webhook_type': 'discord'})
    assert r.status_code == 400 and sent == []


def test_webhook_test_error_does_not_echo_the_stored_url(client, seeded, monkeypatch):
    import app as app_mod

    def boom(url, *a):
        raise RuntimeError(f'could not post to {url}')
    monkeypatch.setattr(app_mod, '_send_webhook', boom)
    monkeypatch.setattr(app_mod, '_ssrf_ok', lambda url: True)
    r = post_json(client, '/api/settings/webhook-test', {'url': 'https://discord.com/***', 'webhook_type': 'discord'})
    assert r.get_json()['ok'] is False and 'HOOKSECRET' not in r.get_data(as_text=True)


@pytest.mark.parametrize('url,secret', [('https://user:LONGPASSWORD@push.example.test/g', 'LONGPASSWORD'),
                                        ('https://push.example.test/g?token=QUERYSECRET', 'QUERYSECRET')])
def test_scrub_hides_url_credentials_for_every_kind(url, secret):
    from core import notify_providers
    text = notify_providers.scrub({'kind': 'gotify', 'url': url}, f'failed: {url}')
    assert secret not in text


def test_oidc_provider_test_with_masked_url_uses_the_stored_url(client, cred_urls, monkeypatch):
    import app as app_mod
    calls = []

    def fake_get(url, **kw):
        calls.append(url)
        raise RuntimeError('stop')
    monkeypatch.setattr(app_mod, '_ssrf_ok', lambda url: True)
    monkeypatch.setattr(app_mod._reach, 'safe_get', fake_get)
    post_json(client, '/api/auth/oidc/test', {'provider_url': 'https://***@id.example.test/realm'})
    assert calls == ['https://u:OIDCSECRET@id.example.test/realm/.well-known/openid-configuration']
    r = post_json(client, '/api/auth/oidc/test', {'provider_url': 'https://***@evil.test/realm'})
    assert 'Type the full URL' in r.get_json()['error'] and len(calls) == 1


def test_git_push_errors_hide_url_credentials():
    from core import git as git_mod
    text = git_mod._redact_text('fatal: https://u:REPOPASS@git.test/r.git failed', 'TOK', 'https://u:REPOPASS@git.test/r.git')
    assert 'REPOPASS' not in text
    assert git_mod._redact_text('TOK leaked', 'TOK', '') == '*** leaked'


def test_agent_compose_does_not_use_masked_urls():
    import pathlib
    js = (pathlib.Path(__file__).resolve().parent.parent / 'static/js/settings-modal.js').read_text()
    body = js[js.index('function agentCfgChanged()'):]
    for field in ('agCfgTraefikUrl', 'agCfgCsUrl', 'agCfgGitRepo'):
        line = next(ln for ln in body.splitlines() if f"getElementById('{field}')" in ln)
        assert '_composeUrl(' in line, line
