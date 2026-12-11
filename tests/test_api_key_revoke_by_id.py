import hashlib

import pytest

import core.settings as settings_mod
from conftest import post_json


def _hash(key):
    return 'sha256:' + hashlib.sha256(key.encode()).hexdigest()


def _store(keys):
    s = settings_mod.load_settings(fresh=True)
    settings_mod.update_settings(otp_secret=s['otp_secret'], otp_enabled=s['otp_enabled'], api_keys=keys)


def _keys():
    return settings_mod.load_settings(fresh=True)['api_keys']


@pytest.fixture(autouse=True)
def _no_keys_after():
    yield
    _store([])


def test_stored_keys_without_an_id_get_a_stable_one():
    _store([{'name': 'phone', 'hash': _hash('a'), 'preview': 'aaaaaaaa...aaaa'},
            {'name': 'tablet', 'hash': _hash('b'), 'preview': 'bbbbbbbb...bbbb'}])
    first = [k['id'] for k in _keys()]
    assert all(first) and len(set(first)) == 2
    assert [k['id'] for k in _keys()] == first


def test_duplicate_ids_are_made_unique():
    _store([{'id': 'same-id-1', 'name': 'a', 'hash': _hash('a'), 'preview': 'p1'},
            {'id': 'same-id-1', 'name': 'b', 'hash': _hash('b'), 'preview': 'p2'}])
    ids = [k['id'] for k in _keys()]
    assert ids[0] == 'same-id-1' and ids[1] != ids[0]


def test_status_lists_the_id(client):
    _store([{'name': 'phone', 'hash': _hash('a'), 'preview': 'aaaaaaaa...aaaa'}])
    keys = client.get('/api/auth/apikey/status').get_json()['keys']
    assert keys[0]['id'] == _keys()[0]['id']
    assert 'hash' not in keys[0]


def test_revoking_by_id_leaves_a_key_with_the_same_preview(client):
    _store([{'name': 'phone', 'hash': _hash('a'), 'preview': 'same...prev'},
            {'name': 'tablet', 'hash': _hash('b'), 'preview': 'same...prev'}])
    target = _keys()[0]['id']
    r = post_json(client, '/api/auth/apikey/revoke', {'id': target})
    assert r.status_code == 200, r.get_data(as_text=True)
    left = _keys()
    assert [k['name'] for k in left] == ['tablet']


def test_a_shared_preview_is_not_revoked_blindly(client):
    _store([{'name': 'phone', 'hash': _hash('a'), 'preview': 'same...prev'},
            {'name': 'tablet', 'hash': _hash('b'), 'preview': 'same...prev'}])
    r = post_json(client, '/api/auth/apikey/revoke', {'preview': 'same...prev'})
    assert r.status_code == 409
    assert len(_keys()) == 2


def test_older_clients_can_still_revoke_by_preview(client):
    _store([{'name': 'phone', 'hash': _hash('a'), 'preview': 'aaaaaaaa...aaaa'},
            {'name': 'tablet', 'hash': _hash('b'), 'preview': 'bbbbbbbb...bbbb'}])
    r = post_json(client, '/api/auth/apikey/revoke', {'preview': 'aaaaaaaa...aaaa'})
    assert r.status_code == 200
    assert [k['name'] for k in _keys()] == ['tablet']


def test_an_unknown_id_is_refused(client):
    _store([{'name': 'phone', 'hash': _hash('a'), 'preview': 'aaaaaaaa...aaaa'}])
    r = post_json(client, '/api/auth/apikey/revoke', {'id': 'knotthere000'})
    assert r.status_code == 404
    assert len(_keys()) == 1


def test_a_request_without_id_or_preview_is_refused(client):
    assert post_json(client, '/api/auth/apikey/revoke', {}).status_code == 400


@pytest.mark.parametrize('body', ['[1]', '["id"]', '"id"', '5', 'null'])
def test_a_body_that_is_not_an_object_is_refused(client, body):
    r = client.post('/api/auth/apikey/revoke', data=body, content_type='application/json',
                    headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert r.status_code == 400, r.status_code


def test_new_keys_get_a_unique_id(client, confirm_password):
    for name in ('one', 'two'):
        r = post_json(client, '/api/auth/apikey/generate', {'device_name': name, **confirm_password})
        assert r.status_code == 200, r.get_data(as_text=True)
    ids = [k['id'] for k in _keys()]
    assert len(ids) == 2 and len(set(ids)) == 2


def test_revoke_needs_csrf_for_a_session(client):
    _store([{'name': 'phone', 'hash': _hash('a'), 'preview': 'aaaaaaaa...aaaa'}])
    key_id = _keys()[0]['id']
    r = client.post('/api/auth/apikey/revoke', json={'id': key_id})
    assert r.status_code in (400, 403)
    assert len(_keys()) == 1


def test_revoke_needs_a_login(anon_client):
    _store([{'name': 'phone', 'hash': _hash('a'), 'preview': 'aaaaaaaa...aaaa'}])
    key_id = _keys()[0]['id']
    r = anon_client.post('/api/auth/apikey/revoke', json={'id': key_id},
                         headers={'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'})
    assert r.status_code in (302, 401, 403)
    assert len(_keys()) == 1


def test_the_settings_page_revokes_by_id():
    import os
    import shutil
    import subprocess
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed, run scripts/test_api_key_revoke.mjs where it is')
    proc = subprocess.run([node, os.path.join(root, 'scripts', 'test_api_key_revoke.mjs')], cwd=root,
                          capture_output=True, text=True, timeout=120)
    assert proc.returncode == 0, proc.stdout + proc.stderr
