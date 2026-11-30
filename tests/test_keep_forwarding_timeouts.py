import json

import pytest
from conftest import post_form, read_config, write_config

PRESET = {'dialTimeout': '30s', 'responseHeaderTimeout': '0s', 'idleConnTimeout': '90s'}


@pytest.fixture
def save(client, app_module):
    def _save(timeouts, on, owned=True):
        tp = {'insecureSkipVerify': True}
        if timeouts:
            tp['forwardingTimeouts'] = timeouts
        write_config(json.dumps({'http': {
            'routers': {'web': {'rule': 'Host(`web.example.com`)', 'service': 'web-service'}},
            'services': {'web-service': {'loadBalancer': {'servers': [{'url': 'http://10.0.0.5:80'}],
                                                          'serversTransport': 'web-transport'}}},
            'serversTransports': {'web-transport': tp}}}))
        app_module._save_edit_dicts(managed_middlewares={
            'tp::web-transport': {'kind': 'route-transport', 'route': 'web'}} if owned else {})
        r = post_form(client, '/save', isEdit='true', originalId='web', serviceName='web', protocol='http',
                      httpRule='Host(`web.example.com`)', scheme='http', targetIp='10.0.0.5', targetPort='80',
                      passHostHeader='true', certResolver='__disabled__', insecureSkipVerify='true',
                      streamingPresetPresent='true', streamingPresetEnabled='true' if on else 'false')
        assert r.status_code < 400, r.get_data(as_text=True)
        out = read_config()['http']['serversTransports']['web-transport']
        return json.loads(json.dumps(out)).get('forwardingTimeouts')
    return _save


def _streaming(client):
    return next(a for a in client.get('/api/routes').get_json()['apps'] if a['name'] == 'web')['streaming']


@pytest.mark.parametrize('timeouts', [{'readTimeout': '5s', 'writeTimeout': '6s'},
                                      {'dialTimeout': '30s', 'responseHeaderTimeout': '300s'}])
def test_custom_timeouts_survive_a_save_with_streaming_off(save, client, timeouts):
    assert save(timeouts, on=False) == timeouts
    assert _streaming(client) is False


def test_turning_streaming_off_removes_only_the_preset(save, client):
    assert save({**PRESET, 'readTimeout': '5s'}, on=False) == {'readTimeout': '5s'}
    assert save(dict(PRESET), on=False) is None
    assert _streaming(client) is False


def test_turning_streaming_on_keeps_the_other_timeouts(save, client):
    assert save({'readTimeout': '5s', 'dialTimeout': '1s'}, on=True) == {**PRESET, 'readTimeout': '5s'}
    assert _streaming(client) is True


def test_a_transport_that_is_not_ours_is_not_touched(save):
    assert save(dict(PRESET), on=False, owned=False) == PRESET
