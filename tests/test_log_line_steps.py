import hashlib
import json

import pytest

from core import log_tail
from core import settings as settings_mod
from tests.conftest import tm

HDR = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}
KEY = 'tm-log-lines-key'
DEFAULT = [100, 200, 500, 1000]


def _old_tail(log_path, lines_req):
    lines = []
    buf_size = 8192
    with open(log_path, 'rb') as f:
        f.seek(0, 2)
        remaining = f.tell()
        partial = b''
        while remaining > 0 and sum(1 for ln in lines if ln.strip()) < lines_req:
            chunk = min(buf_size, remaining)
            remaining -= chunk
            f.seek(remaining)
            data = f.read(chunk) + partial
            split = data.split(b'\n')
            partial = split[0]
            lines = split[1:] + lines
        if partial:
            lines = [partial] + lines
    kept = [ln for ln in lines if ln.strip()]
    return [ln.decode('utf-8', errors='replace').rstrip() for ln in kept[-lines_req:]]


def _write_lines(tmp_path, n, width=0):
    p = tmp_path / 'access.log'
    pad = 'x' * width
    p.write_text(''.join('line %d %s\n' % (i, pad) for i in range(n)), encoding='utf-8')
    return str(p)


@pytest.mark.parametrize('value,want', [
    ([100, 200, 500, 1000], [100, 200, 500, 1000]),
    ([50000, 5000, 25000, 10000], [5000, 10000, 25000, 50000]),
    (['1', '2', '3', '4'], [1, 2, 3, 4]),
    ('5000, 10000,25000 ,50000', [5000, 10000, 25000, 50000]),
    ((1, 2, 3, 50000), [1, 2, 3, 50000]),
])
def test_valid_steps_are_accepted_and_sorted(value, want):
    assert settings_mod.parse_log_line_steps(value) == (want, '')


@pytest.mark.parametrize('value,err', [
    ([0, 200, 500, 1000], 'range'),
    ([-1, 200, 500, 1000], 'range'),
    ([100, 200, 500, 50001], 'range'),
    ([100, 200, 500, 1.5], 'range'),
    ([100, 200, 500, True], 'range'),
    (['1e3', 200, 500, 100], 'range'),
    (['1 000', 200, 500, 100], 'range'),
    (['', 200, 500, 100], 'range'),
    (['١٠', 200, 500, 100], 'range'),
    ([None, 200, 500, 100], 'range'),
    ([100, 200, 500], 'count'),
    ([100, 200, 500, 1000, 2000], 'count'),
    ([], 'count'),
    (None, 'count'),
    ({'a': 1}, 'count'),
    (1000, 'count'),
    ('', 'count'),
    ([100, 100, 500, 1000], 'duplicate'),
])
def test_bad_steps_are_refused(value, err):
    assert settings_mod.parse_log_line_steps(value) == (None, err)


def test_defaults_are_unchanged():
    assert settings_mod._parse_settings(b'domains: [example.com]\n')[0]['log_line_steps'] == DEFAULT
    assert settings_mod.load_settings()['log_line_steps'] == DEFAULT
    assert settings_mod.log_line_cap() == 1000


def test_env_seeds_the_steps(monkeypatch):
    monkeypatch.setenv('LOG_LINE_STEPS', '50000,5000,10000,25000')
    assert settings_mod._parse_settings(b'domains: [example.com]\n')[0]['log_line_steps'] == [5000, 10000, 25000, 50000]


@pytest.mark.parametrize('raw', ['1,2,3', '0,1,2,3', '1,2,3,99999', 'a,b,c,d', '1,1,2,3'])
def test_a_bad_env_value_falls_back_to_defaults(monkeypatch, raw):
    monkeypatch.setenv('LOG_LINE_STEPS', raw)
    assert settings_mod._parse_settings(b'domains: [example.com]\n')[0]['log_line_steps'] == DEFAULT


def test_the_saved_value_wins_over_env(monkeypatch):
    monkeypatch.setenv('LOG_LINE_STEPS', '5000,10000,25000,50000')
    blob = b'domains: [example.com]\nlog_line_steps: [10, 20, 30, 40]\n'
    assert settings_mod._parse_settings(blob)[0]['log_line_steps'] == [10, 20, 30, 40]


@pytest.mark.parametrize('stored', ['[1, 2, 3]', '[0, 1, 2, 3]', '[1, 2, 3, 70000]', 'nope', '[1, 1, 2, 3]'])
def test_a_bad_stored_value_falls_back_to_defaults(stored):
    blob = ('domains: [example.com]\nlog_line_steps: %s\n' % stored).encode()
    assert settings_mod._parse_settings(blob)[0]['log_line_steps'] == DEFAULT


def test_save_endpoint_stores_sorted_steps(client):
    r = client.post('/api/settings/log-lines', json={'steps': [50000, 5000, 25000, 10000]}, headers=HDR)
    assert r.status_code == 200, r.get_data(as_text=True)
    assert r.get_json() == {'ok': True, 'steps': [5000, 10000, 25000, 50000]}
    assert settings_mod.load_settings()['log_line_steps'] == [5000, 10000, 25000, 50000]
    assert settings_mod.log_line_cap() == 50000


@pytest.mark.parametrize('steps,msg', [
    ([100, 200, 500, 50001], 'Each line count must be a whole number from 1 to 50000'),
    ([0, 200, 500, 1000], 'Each line count must be a whole number from 1 to 50000'),
    (['x', 200, 500, 1000], 'Each line count must be a whole number from 1 to 50000'),
    ([100, 100, 500, 1000], 'Each line count must be different'),
    ([100, 200], 'Give 4 line counts'),
    (None, 'Give 4 line counts'),
    ('100,200,500,abc', 'Each line count must be a whole number from 1 to 50000'),
])
def test_save_endpoint_refuses_bad_values(client, steps, msg):
    r = client.post('/api/settings/log-lines', json={'steps': steps}, headers=HDR)
    assert r.status_code == 400
    assert r.get_json() == {'ok': False, 'error': msg}
    assert settings_mod.load_settings()['log_line_steps'] == DEFAULT


@pytest.mark.parametrize('body', [[1], [100, 200, 500, 1000], 'x', 5, True])
def test_save_endpoint_refuses_a_body_that_is_not_an_object(client, body):
    r = client.post('/api/settings/log-lines', json=body, headers=HDR)
    assert r.status_code == 400
    assert r.get_json() == {'ok': False, 'error': 'Give 4 line counts'}
    assert settings_mod.load_settings()['log_line_steps'] == DEFAULT


def test_save_endpoint_needs_a_session(anon_client):
    r = anon_client.post('/api/settings/log-lines', json={'steps': [1, 2, 3, 4]}, headers=HDR)
    assert r.status_code in (401, 403)
    assert settings_mod.load_settings()['log_line_steps'] == DEFAULT


def test_save_endpoint_needs_csrf(client):
    r = client.post('/api/settings/log-lines', json={'steps': [1, 2, 3, 4]},
                    headers={'X-Requested-With': 'fetch'})
    assert r.status_code in (400, 403)
    assert settings_mod.load_settings()['log_line_steps'] == DEFAULT


@pytest.fixture
def keyed():
    settings_mod.update_settings(
        api_keys=[{'name': 't', 'preview': 't', 'hash': 'sha256:' + hashlib.sha256(KEY.encode()).hexdigest()}])
    yield tm.app.test_client()
    settings_mod.update_settings(api_keys=[])


def test_an_api_key_follows_the_other_settings_routes(keyed):
    route = keyed.post('/api/settings/route-health', json={'enabled': True, 'interval': 300},
                       headers={'X-Api-Key': KEY})
    lines = keyed.post('/api/settings/log-lines', json={'steps': [1, 2, 3, 4]},
                       headers={'X-Api-Key': KEY})
    assert (route.status_code == 200) == (lines.status_code == 200)


def test_a_wrong_api_key_is_refused(keyed):
    r = keyed.post('/api/settings/log-lines', json={'steps': [1, 2, 3, 4]}, headers={'X-Api-Key': 'nope'})
    assert r.status_code in (401, 403)
    assert settings_mod.load_settings()['log_line_steps'] == DEFAULT


def test_the_settings_payload_carries_the_steps(client):
    assert client.get('/api/settings').get_json()['log_line_steps'] == DEFAULT


def test_host_caps_at_1000_by_default(client, tmp_path, monkeypatch):
    monkeypatch.setenv('ACCESS_LOG_PATH', _write_lines(tmp_path, 1200))
    r = client.get('/api/traefik/logs?lines=5000')
    assert r.status_code == 200
    assert len(r.get_json()['lines']) == 1000


def test_host_cap_follows_the_largest_step(client, tmp_path, monkeypatch):
    monkeypatch.setenv('ACCESS_LOG_PATH', _write_lines(tmp_path, 7000))
    settings_mod.update_settings(log_line_steps=[500, 1000, 2000, 5000])
    r = client.get('/api/traefik/logs?lines=6000')
    assert r.status_code == 200
    lines = r.get_json()['lines']
    assert len(lines) == 5000
    assert lines[-1].startswith('line 6999') and lines[0].startswith('line 2000')


def test_host_never_goes_above_50000(client, tmp_path, monkeypatch):
    monkeypatch.setenv('ACCESS_LOG_PATH', _write_lines(tmp_path, 50200))
    settings_mod.update_settings(log_line_steps=[5000, 10000, 25000, 50000])
    assert len(client.get('/api/traefik/logs?lines=99999').get_json()['lines']) == 50000


def test_small_steps_do_not_lower_the_old_cap(client, tmp_path, monkeypatch):
    monkeypatch.setenv('ACCESS_LOG_PATH', _write_lines(tmp_path, 1200))
    settings_mod.update_settings(log_line_steps=[10, 20, 30, 40])
    assert len(client.get('/api/traefik/logs?lines=1000').get_json()['lines']) == 1000


@pytest.mark.parametrize('value', ['-1', '0', 'abc', '', '1.5', '9' * 5000])
def test_bad_lines_still_refused_with_high_steps(client, value):
    settings_mod.update_settings(log_line_steps=[5000, 10000, 25000, 50000])
    r = client.get('/api/traefik/logs?lines=' + value)
    assert r.status_code == 400
    assert r.get_json()['error'] == 'Invalid lines parameter'


def test_host_stops_at_the_byte_cap(client, tmp_path, monkeypatch):
    p = tmp_path / 'access.log'
    line = 'x' * (1 << 20)
    p.write_text((line + '\n') * 25, encoding='utf-8')
    monkeypatch.setenv('ACCESS_LOG_PATH', str(p))
    r = client.get('/api/traefik/logs?lines=100')
    assert len(r.get_json()['lines']) == log_tail.MAX_BYTES // (1 << 20)
    assert len(r.get_data()) < log_tail.MAX_BYTES + (1 << 16)


def test_byte_cap_counts_every_line(tmp_path, monkeypatch):
    monkeypatch.setattr(log_tail, 'MAX_BYTES', 1000)
    p = tmp_path / 'access.log'
    p.write_text(''.join('%03d%s\n' % (i, 'y' * 296) for i in range(10)), encoding='utf-8')
    got = log_tail.tail_lines(str(p), 100)
    assert [g[:3] for g in got] == ['007', '008', '009']


def test_host_encoded_size_stays_within_the_cap(client, tmp_path, monkeypatch):
    p = tmp_path / 'access.log'
    p.write_bytes((b'\xff' * 1000 + b'\n') * 25000)
    monkeypatch.setenv('ACCESS_LOG_PATH', str(p))
    settings_mod.update_settings(log_line_steps=[5000, 10000, 25000, 50000])
    r = client.get('/api/traefik/logs?lines=50000')
    assert len(r.get_json()['lines']) == log_tail.MAX_BYTES // 6000
    assert len(r.get_data()) < log_tail.MAX_BYTES + 3 * 50000 + (1 << 16)


@pytest.mark.parametrize('text', ['\u00e9' * 500, '"\\' * 500, '\x01\x1f\x7f' * 300, '\U0001F600' * 300, '<>&' * 300], ids=['latin', 'quotes', 'control', 'emoji', 'html'])
def test_line_cost_is_the_encoded_size(tmp_path, text):
    p = tmp_path / 'access.log'
    p.write_text((text + '\n') * 50, encoding='utf-8')
    got = log_tail.tail_lines(str(p), 100, max_bytes=20000)
    encoded = len(json.dumps(text)) - 2
    assert len(got) == min(50, 20000 // encoded)


def test_host_ascii_lines_keep_their_count(client, tmp_path, monkeypatch):
    monkeypatch.setenv('ACCESS_LOG_PATH', _write_lines(tmp_path, 60000, width=300))
    settings_mod.update_settings(log_line_steps=[5000, 10000, 25000, 50000])
    lines = client.get('/api/traefik/logs?lines=50000').get_json()['lines']
    assert len(lines) == 50000
    assert lines[0].startswith('line 10000 ') and lines[-1].startswith('line 59999 ')


def test_one_huge_line_is_not_buffered(tmp_path):
    p = tmp_path / 'access.log'
    p.write_bytes(b'small\n' + b'z' * 3000)
    assert log_tail.tail_lines(str(p), 10, max_bytes=1000) == []


EDGE_CASES = {
    'empty': b'',
    'only newlines': b'\n\n\n',
    'one line': b'one',
    'no trailing newline': b'a\nb\nc',
    'trailing newline': b'a\nb\nc\n',
    'blank lines': b'a\n\n  \nb\n\n\nc\n\n',
    'crlf': b'a\r\nb\r\n\r\nc\r\n',
    'leading space kept': b'  a  \n\tb\t\n',
    'mixed widths': b'z' * 50 + b'\nq\n' + b'w' * 23 + b'\n',
    'many short lines': b'ab\n' * 200,
    'invalid utf8': b'ok\n\xff\xfe bad\n\xc3\xa9\n',
    'json lines': b''.join(json.dumps({'RequestPath': '/%d' % i}).encode() + b'\n' for i in range(300)),
    'bigger than old chunk': b''.join(b'%05d ' % i + b'k' * 90 + b'\n' for i in range(400)),
}


@pytest.mark.parametrize('name', sorted(EDGE_CASES))
@pytest.mark.parametrize('chunk', [1, 2, 3, 7, 64, 65536])
def test_new_reader_matches_the_old_one(tmp_path, monkeypatch, name, chunk):
    monkeypatch.setattr(log_tail, 'READ_CHUNK', chunk)
    p = tmp_path / 'access.log'
    p.write_bytes(EDGE_CASES[name])
    for limit in (1, 2, 3, 5, 100, 1000, 50000):
        assert log_tail.tail_lines(str(p), limit) == _old_tail(str(p), limit), (name, chunk, limit)
