import os
import shutil
import subprocess

import pytest

import core.settings as settings_mod
from conftest import DYNAMIC_PATH, post_form, read_config

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
LIVE = """http:
  routers:
    web:
      rule: Host(`web.example.com`)
      service: web
  services:
    web:
      loadBalancer:
        servers:
          - url: http://10.0.0.1:80
"""
PAUSED = {'protocol': 'http', 'router': {'rule': 'Host(`old.example.com`)', 'service': 'web'}, 'service': {}, 'configFile': 'dynamic.yml'}


class Reply:
    status_code, ok, text = 200, True, ''

    def __init__(self, files):
        self.files = files

    def json(self):
        return {'files': [{'name': n, 'content': c} for n, c in self.files.items()], 'ok': True}

    def raise_for_status(self):
        return None


@pytest.fixture(params=['host', 'agent'])
def place(request, client, app_module, monkeypatch):
    files = {'dynamic.yml': LIVE}
    DYNAMIC_PATH.write_text(LIVE)

    def ask(agent, method, path, **kwargs):
        if method == 'POST' and path == '/api/configs':
            files[kwargs['json']['name']] = kwargs['json']['content']
        return Reply(files)

    monkeypatch.setattr(app_module, '_agent_by_id', lambda i: {'id': i, 'name': i, 'url': 'http://agent.invalid', 'api_key': 'k'} if i else None)
    monkeypatch.setattr(app_module, '_agent_request', ask)
    monkeypatch.setattr(app_module._agen, '_agent_request', ask)
    agent = request.param == 'agent'

    class Place:
        prefix = 'agent_a1::' if agent else ''

        def pause(self, *names, **more):
            settings_mod.update_settings(disabled_routes={**{self.prefix + n: PAUSED for n in names}, **more})

        def live(self):
            return 'web.example.com' in (files['dynamic.yml'] if agent else DYNAMIC_PATH.read_text())

        def paused(self):
            return sorted(settings_mod.load_settings()['disabled_routes'])

        def delete(self, name='web', **form):
            return post_form(client, f'/delete/{name}', **({'agent_id': 'a1'} if agent else {}), **form).status_code

    yield Place()
    settings_mod.update_settings(disabled_routes={})


def test_the_disabled_route_is_deleted_and_the_live_one_stays(place):
    place.pause('web')
    assert place.delete(enabled='false', configFile='dynamic.yml') == 200
    assert place.live() and place.paused() == []
    assert place.delete(enabled='false') == 404
    assert place.live()


def test_the_live_route_is_deleted_and_the_disabled_one_stays(place):
    place.pause('web')
    assert place.delete(enabled='true') == 200
    assert not place.live() and place.paused() == [place.prefix + 'web']
    assert place.delete(enabled='true') == 404
    assert place.paused() == [place.prefix + 'web']


def test_without_the_field_the_live_route_comes_first(place):
    place.pause('web')
    assert place.delete() == 200
    assert not place.live() and place.paused() == [place.prefix + 'web']
    assert place.delete() == 200
    assert place.paused() == []


def test_only_the_named_disabled_route_is_deleted(place):
    place.pause('other.yml::web', **{'agent_b2::web': PAUSED})
    kept = sorted([place.prefix + 'other.yml::web', 'agent_b2::web'])
    assert place.delete('third.yml::web', enabled='false') == 404
    assert place.paused() == kept
    assert place.delete('web', enabled='false') == 200
    assert place.paused() == ['agent_b2::web'] and place.live()
    assert place.delete('web', enabled='false') == 404
    assert place.paused() == ['agent_b2::web']


def test_a_host_route_with_a_name_like_an_agent_key(client):
    settings_mod.update_settings(disabled_routes={'agent_web': PAUSED})
    assert post_form(client, '/delete/agent_web', enabled='false').status_code == 200
    assert settings_mod.load_settings()['disabled_routes'] == {}
    assert read_config()['http']['routers'] in (None, {})


def test_the_pages_name_the_state_of_the_card():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed')
    r = subprocess.run([node, os.path.join(ROOT, 'scripts', 'test_route_delete_state.mjs')], capture_output=True, text=True)
    assert r.returncode == 0, r.stdout + r.stderr
