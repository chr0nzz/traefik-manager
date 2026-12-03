import re

from tests.conftest import tm

AGENT_FIELDS = {'up', 'configured', 'path', 'restart_method', 'traefik_container', 'proxy_too_open', 'restart_error'}


def _agent_fields():
    src = open('agent/handlers.go', encoding='utf-8').read()
    body = src.split('func (a *App) staticStatusHandler')[1].split('\n}\n')[0]
    return set(re.findall(r'"(\w+)":', body))


def test_host_and_agent_static_status_share_one_shape():
    assert _agent_fields() == AGENT_FIELDS


def test_host_static_status_returns_the_agent_fields(client, monkeypatch):
    monkeypatch.setattr(tm, 'traefik_api_get', lambda path: {'http': {}})
    monkeypatch.setenv('RESTART_METHOD', 'Poison-Pill')
    monkeypatch.setenv('TRAEFIK_CONTAINER', 'edge-traefik')
    r = client.get('/api/static/status')
    assert r.status_code == 200
    body = r.get_json()
    assert set(body) == AGENT_FIELDS
    assert body['up'] is True
    assert body['configured'] is True
    assert body['path'] == tm._get_static_config_path()
    assert body['path']
    assert body['restart_method'] == 'poison-pill'
    assert body['traefik_container'] == 'edge-traefik'
    assert body['proxy_too_open'] is False
    assert body['restart_error'] == ''


def test_host_static_status_reports_traefik_down(client, monkeypatch):
    monkeypatch.setattr(tm, 'traefik_api_get', lambda path: None)
    assert client.get('/api/static/status').get_json()['up'] is False


def test_static_status_needs_a_login(anon_client):
    r = anon_client.get('/api/static/status')
    assert r.status_code in (302, 401)
