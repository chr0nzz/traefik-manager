import json
import os
import shutil
import subprocess

import pytest

import core.agents_store as store

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DRIVER = os.path.join(ROOT, 'scripts', 'test_agent_compose_acme.mjs')
HDR = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}


@pytest.fixture(autouse=True)
def _keep_agents():
    before = store.load_agents(fresh=True)
    yield
    store.save_agents_file(before)


def test_the_driver_ships_with_the_repo():
    assert os.path.isfile(DRIVER)


def test_the_agent_compose_follows_the_cert_removal_choice():
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_agent_compose_acme.mjs where it is')
    proc = subprocess.run([node, DRIVER], cwd=ROOT, capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stdout + proc.stderr


def test_the_choice_defaults_to_read_only():
    parsed = store.parse_agent_dict({'id': 'x', 'name': 'N', 'url': 'http://a:1'})
    assert parsed['acme_writable'] is False


def test_the_choice_is_saved_on_update(client):
    store.save_agents_file([{'id': 'a1', 'name': 'alpha', 'url': 'http://a1:8090', 'api_key': 'k1'}])
    r = client.put('/api/agents/a1', data=json.dumps({'acme_writable': True}),
                   content_type='application/json', headers=HDR)
    assert r.status_code < 400, r.get_data(as_text=True)
    assert store.load_agents(fresh=True)[0]['acme_writable'] is True


def test_the_template_has_the_toggle():
    html = open(os.path.join(ROOT, 'templates', 'modals', 'settings_modal.html'), encoding='utf-8').read()
    assert 'id="agCfgAcmeWritable"' in html
