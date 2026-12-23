import threading

import pytest

import core.crowdsec as crowd
from core import settings as settings_mod

BASE = {'crowdsec_lapi_url': 'http://one:8080', 'crowdsec_machine_id': 'm', 'crowdsec_machine_password': 'p',
        'crowdsec_client_cert': '/c/one.pem', 'crowdsec_client_key': '/c/one.key', 'crowdsec_ca_cert': ''}
CHANGES = [('crowdsec_lapi_url', 'http://two:8080'), ('crowdsec_machine_id', 'other'), ('crowdsec_machine_password', 'q'),
           ('crowdsec_client_cert', '/c/two.pem'), ('crowdsec_client_key', '/c/two.key'), ('crowdsec_ca_cert', '/c/ca.pem')]


class _Resp:
    status_code = 200
    content = b'{}'

    def __init__(self, payload):
        self.payload = payload

    def json(self):
        return self.payload

    def raise_for_status(self):
        pass


@pytest.fixture
def lapi(monkeypatch):
    for name in ('LAPI_URL', 'MACHINE_ID', 'MACHINE_PASSWORD', 'CLIENT_CERT', 'CLIENT_KEY', 'CA_CERT'):
        monkeypatch.delenv(f'CROWDSEC_{name}', raising=False)
    current = dict(BASE)
    monkeypatch.setattr(settings_mod, 'load_settings', lambda: dict(current))
    monkeypatch.setattr(crowd, 'cs_timeout', lambda: 3)
    logins, sent = [], []

    def login(url, **kw):
        logins.append(url)
        return _Resp({'token': f'token-{len(logins)}', 'expire': '2099-01-01T00:00:00Z'})

    def answer(method, url, headers=None, **kw):
        sent.append((url, headers['Authorization']))
        return _Resp([])
    monkeypatch.setattr(crowd.http_ua, 'post', login)
    monkeypatch.setattr(crowd.http_ua, 'request', answer)
    monkeypatch.setattr(crowd.http_ua, 'get', lambda url, **kw: answer('GET', url, **kw))
    crowd.cs_jwt_reset()
    yield current, logins, sent
    crowd.cs_jwt_reset()


@pytest.mark.parametrize('fetch', [lambda: crowd._cs_machine_request('GET', '/v1/alerts'),
                                   lambda: crowd._cs_alert_fetch('/v1/alerts')], ids=['machine request', 'alerts'])
@pytest.mark.parametrize('field,value', CHANGES)
def test_a_token_is_only_used_with_the_settings_it_was_made_for(lapi, field, value, fetch):
    current, logins, sent = lapi
    fetch()
    fetch()
    assert logins == ['http://one:8080/v1/watchers/login'] and [t for _, t in sent] == ['Bearer token-1'] * 2
    current[field] = value
    fetch()
    address = current['crowdsec_lapi_url']
    assert logins[1:] == [f'{address}/v1/watchers/login']
    assert sent[-1] == (f'{address}/v1/alerts', 'Bearer token-2')


def test_a_trailing_slash_or_another_setting_keeps_the_token(lapi):
    current, logins, sent = lapi
    crowd._cs_machine_request('GET', '/v1/alerts')
    current.update(crowdsec_lapi_url='http://one:8080/', cert_resolver='other')
    crowd._cs_machine_request('GET', '/v1/alerts')
    assert len(logins) == 1


def test_a_failed_login_at_the_new_address_sends_no_token(lapi, monkeypatch):
    current, logins, sent = lapi
    crowd._cs_machine_request('GET', '/v1/alerts')
    current['crowdsec_lapi_url'] = 'http://two:8080'
    monkeypatch.setattr(crowd.http_ua, 'post', lambda url, **kw: _Resp({}))
    assert crowd._cs_machine_request('GET', '/v1/alerts') is None
    assert [u for u, _ in sent] == ['http://one:8080/v1/alerts']


def test_two_addresses_at_once_never_share_a_token(lapi, monkeypatch):
    monkeypatch.setattr(crowd.http_ua, 'post', lambda url, **kw: _Resp(
        {'token': url.split('/')[2], 'expire': '2099-01-01T00:00:00Z'}))
    wrong = []

    def ask(host):
        for _ in range(1500):
            if crowd._cs_jwt(f'http://{host}') != host:
                wrong.append(host)
    threads = [threading.Thread(target=ask, args=(h,)) for h in ('one', 'two', 'three') * 3]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    assert not wrong
