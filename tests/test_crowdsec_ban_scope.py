import pytest

from conftest import post_json


@pytest.fixture
def sent(monkeypatch, app_module):
    out = []
    monkeypatch.setattr(app_module, '_cs_lapi_url', lambda: 'http://lapi.invalid')
    monkeypatch.setattr(app_module, '_cs_api_key', lambda: 'k')
    monkeypatch.setattr(app_module, '_cs_has_machine', lambda: True)
    monkeypatch.setattr(app_module, '_cs_machine_request', lambda method, path, json=None: out.append(json) or ['1'])
    return out


def _ban(client, value):
    return post_json(client, '/api/crowdsec/decisions', {'value': value, 'type': 'ban', 'duration': '1h'})


@pytest.mark.parametrize('value, scope, target', [
    ('10.9.0.1', 'Ip', '10.9.0.1'), ('10.9.0.0/16', 'Range', '10.9.0.0/16'), ('10.9.1.1/16', 'Range', '10.9.1.1/16'),
    ('2001:db8::1', 'Ip', '2001:db8::1'), ('2001:db8::/32', 'Range', '2001:db8::/32'),
    ('10.9.0.1/32', 'Ip', '10.9.0.1'), ('2001:db8::1/128', 'Ip', '2001:db8::1'), (' 10.9.0.1 ', 'Ip', '10.9.0.1'),
])
def test_a_ban_has_the_scope_of_its_value(client, sent, value, scope, target):
    assert _ban(client, value).status_code == 200
    alert = sent[0][0]
    assert (alert['decisions'][0]['scope'], alert['decisions'][0]['value']) == (scope, target)
    assert (alert['source']['scope'], alert['source']['value']) == (scope, target)


@pytest.mark.parametrize('value', ['not-an-address', 'example.com', '10.9.0', '10.9.0.0/33', '10.9.0.0/', '10.9.0.0/255.255.0.0',
                                   '10.9.0.0/016', '010.9.0.1', 'fe80::1%eth0', '10.9.0.1,10.9.0.2', '1'])
def test_a_ban_of_something_that_is_no_address_is_refused(client, sent, value):
    r = _ban(client, value)
    assert r.status_code == 400 and 'Not an IP address or a range' in r.get_json()['error']
    assert sent == []
