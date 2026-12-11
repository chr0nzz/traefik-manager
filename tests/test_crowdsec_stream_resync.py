import json
import os
from datetime import datetime, timezone

import pytest

from core import crowdsec as cs

T0 = 1_800_000_000.0


class _Clock(datetime):
    ts = T0

    @classmethod
    def now(cls, tz=None):
        return cls.fromtimestamp(cls.ts, timezone.utc)


@pytest.fixture(autouse=True)
def _env(monkeypatch):
    for var in ('CROWDSEC_MACHINE_ID', 'CROWDSEC_MACHINE_PASSWORD', 'CROWDSEC_CLIENT_CERT',
                'CROWDSEC_CLIENT_KEY', 'CROWDSEC_CA_CERT'):
        monkeypatch.delenv(var, raising=False)
    monkeypatch.setenv('CROWDSEC_LAPI_URL', 'http://lapi:8080')
    monkeypatch.setenv('CROWDSEC_API_KEY', 'bouncer-key')
    monkeypatch.setenv('CROWDSEC_STREAM_FRESH_SECONDS', '0')
    _Clock.ts = T0
    monkeypatch.setattr(cs, 'datetime', _Clock)
    cs.cs_stream_reset()
    cs.cs_alerts_reset()
    yield
    cs.cs_stream_reset()
    cs.cs_alerts_reset()


def _dec(did, value, origin='CAPI', duration='167h59m59.5s', dtype='ban'):
    return {'duration': duration, 'id': did, 'origin': origin, 'scenario': 'http:scan',
            'scope': 'Ip', 'type': dtype, 'uuid': f'u{did}', 'value': value}


class _Lapi:
    def __init__(self):
        self.live = {}
        self.pending_new = []
        self.pending_deleted = []
        self.polls = []

    def add(self, d):
        key = d['id'] if isinstance(d, dict) and 'id' in d else f'raw{len(self.live)}'
        self.live[key] = d
        self.pending_new.append(d)

    def delete(self, did):
        d = self.live.pop(did)
        self.pending_deleted.append(d)

    def hard_delete(self, did):
        self.live.pop(did)

    def __call__(self, method, path, **kw):
        self.polls.append(path)
        if 'startup=true' in path:
            body = {'new': list(self.live.values()), 'deleted': []}
        else:
            body = {'new': list(self.pending_new), 'deleted': list(self.pending_deleted)}
        self.pending_new, self.pending_deleted = [], []
        return body


def _values(rows):
    return sorted(r['value'] for r in rows)


def test_capi_rotation_without_deleted_entries_is_dropped_after_the_resync_interval(monkeypatch):
    lapi = _Lapi()
    monkeypatch.setattr(cs, '_cs_request_strict', lapi)
    for i in range(1, 51):
        lapi.add(_dec(i, f'10.0.0.{i}'))
    lapi.add(_dec(1000, '192.168.1.1', origin='crowdsec', duration='400h'))

    rows, mode = cs.cs_decisions_stream()
    assert mode == 'full' and len(rows) == 51

    for i in range(1, 51):
        lapi.hard_delete(i)
    for i in range(101, 151):
        lapi.add(_dec(i, f'10.1.0.{i}'))

    next_local = 2000
    for _step in range(int(cs.CS_STREAM_RESYNC_SECONDS / 600) + 2):
        _Clock.ts += 600
        lapi.add(_dec(next_local, f'172.16.0.{next_local % 250}', origin='crowdsec', duration='400h'))
        next_local += 1
        rows, _mode = cs.cs_decisions_stream()

    assert any('startup=true' in p for p in lapi.polls[1:]), 'the hourly full resync never ran'
    assert _values(rows) == _values(lapi.live.values()), 'the cache kept decisions LAPI no longer has'
    assert len(cs._cs_stream_cache['items']) == len(lapi.live)
    with open(cs._cs_stream_path()) as f:
        doc = json.load(f)
    assert len(doc['items']) == len(lapi.live)
    assert set(doc['expires']) <= set(doc['items'])


def test_the_full_sync_time_survives_deltas_in_the_shared_file(monkeypatch):
    lapi = _Lapi()
    monkeypatch.setattr(cs, '_cs_request_strict', lapi)
    lapi.add(_dec(1, '1.1.1.1'))
    cs.cs_decisions_stream()
    _Clock.ts += 120
    lapi.add(_dec(2, '2.2.2.2'))
    assert cs.cs_decisions_stream()[1] == 'delta'
    with open(cs._cs_stream_path()) as f:
        doc = json.load(f)
    assert doc['synced'] == T0 + 120
    assert doc['full_synced'] == T0


def test_expired_decisions_are_dropped_on_delta_and_on_serve(monkeypatch):
    lapi = _Lapi()
    monkeypatch.setattr(cs, '_cs_request_strict', lapi)
    lapi.add(_dec(1, '1.1.1.1', duration='30s'))
    lapi.add(_dec(2, '2.2.2.2', duration='4h'))
    lapi.add(_dec(3, '3.3.3.3', duration='1m30.5s'))
    assert _values(cs.cs_decisions_stream()[0]) == ['1.1.1.1', '2.2.2.2', '3.3.3.3']

    _Clock.ts += 60
    rows, mode = cs.cs_decisions_stream()
    assert mode == 'delta'
    assert _values(rows) == ['2.2.2.2', '3.3.3.3']
    with open(cs._cs_stream_path()) as f:
        assert '1' not in json.load(f)['items']

    _Clock.ts += 60

    def down(method, path, **kw):
        raise cs.CrowdSecUnavailable('read timed out')

    monkeypatch.setattr(cs, '_cs_request_strict', down)
    rows, mode = cs.cs_decisions_stream()
    assert mode == 'cache'
    assert _values(rows) == ['2.2.2.2']


def test_an_old_format_cache_file_triggers_a_full_sync(monkeypatch):
    lapi = _Lapi()
    monkeypatch.setattr(cs, '_cs_request_strict', lapi)
    lapi.add(_dec(5, '5.5.5.5'))
    stale = {str(i): _dec(i, f'9.9.{i // 250}.{i % 250}') for i in range(100, 400)}
    with open(cs._cs_stream_path(), 'w') as f:
        json.dump({'fp': cs._cs_fingerprint(), 'synced': T0 - 10, 'owner': -1, 'items': stale}, f)

    rows, mode = cs.cs_decisions_stream()
    assert mode == 'full'
    assert 'startup=true' in lapi.polls[0]
    assert _values(rows) == ['5.5.5.5']


def test_malformed_durations_do_not_crash_and_are_kept_until_the_next_full_sync(monkeypatch):
    lapi = _Lapi()
    monkeypatch.setattr(cs, '_cs_request_strict', lapi)
    odd = [None, '', 'abc', '1h2x', '9' * 200 + 'h', '1e5h', 12345, ['1h'], {'h': 1}, '--1h', '-', 'h',
           '1.2.3s', 'éh', '1' * 60 + 'h']
    for n, dur in enumerate(odd, start=1):
        lapi.add(_dec(n, f'10.9.0.{n}', duration=dur))
    lapi.add(_dec(99, '10.9.9.99', duration='-5m'))
    lapi.add({'id': 98, 'value': '10.9.9.98'})
    lapi.add({'value': 'no-id'})
    lapi.add('not-a-dict')

    rows, mode = cs.cs_decisions_stream()
    assert mode == 'full'
    values = _values(rows)
    assert '10.9.9.99' not in values, 'an already negative duration is expired'
    assert len(values) == len(odd) + 1

    _Clock.ts += 7 * 24 * 3600
    lapi.hard_delete(98)
    for n in range(1, len(odd) + 1):
        lapi.hard_delete(n)
    rows, mode = cs.cs_decisions_stream()
    assert mode == 'full'
    assert rows == []


def test_a_corrupt_expiry_map_in_the_shared_file_does_not_crash(monkeypatch):
    lapi = _Lapi()
    monkeypatch.setattr(cs, '_cs_request_strict', lapi)
    lapi.add(_dec(1, '1.1.1.1'))
    cs.cs_decisions_stream()
    with open(cs._cs_stream_path()) as f:
        doc = json.load(f)
    doc['owner'] = -1
    doc['expires'] = {'1': 'soon', '2': True, '3': None}
    with open(cs._cs_stream_path(), 'w') as f:
        json.dump(doc, f)
    _Clock.ts += 10
    rows, _mode = cs.cs_decisions_stream()
    assert _values(rows) == ['1.1.1.1']
    doc['expires'] = ['x']
    doc['full_synced'] = 'yesterday'
    with open(cs._cs_stream_path(), 'w') as f:
        json.dump(doc, f)
    _Clock.ts += 10
    rows, mode = cs.cs_decisions_stream()
    assert mode == 'full'
    assert _values(rows) == ['1.1.1.1']


@pytest.mark.parametrize('raw,want', [
    ('71h43m40s', 71 * 3600 + 43 * 60 + 40),
    ('71h43m40.5s', 71 * 3600 + 43 * 60 + 40.5),
    ('-1h2m3s', -(3600 + 120 + 3)),
    ('500ms', 0.5),
    ('1.5h', 5400),
    ('0', 0),
    ('0s', 0),
    ('2us', 2e-6),
    ('2µs', 2e-6),
    ('3ns', 3e-9),
    ('.5m', 30),
    ('1h', 3600),
])
def test_go_durations_parse(raw, want):
    assert cs._cs_duration_seconds(raw) == pytest.approx(want)


@pytest.mark.parametrize('raw', [None, '', ' ', 'abc', '1', '1x', '1h 2m', 'h1', '1hh', '--1s', '9' * 65 + 's',
                                 1, 1.5, True, '1e3s', 'NaNs', 'infh', '\u0661h', '\uff11s'])
def test_bad_go_durations_return_none(raw):
    assert cs._cs_duration_seconds(raw) is None


def test_value_deletes_match_value_and_type_only(monkeypatch):
    lapi = _Lapi()
    monkeypatch.setattr(cs, '_cs_request_strict', lapi)
    lapi.add(_dec(1, '1.1.1.1', dtype='ban'))
    lapi.add(_dec(2, '1.1.1.1', dtype='captcha'))
    lapi.add(_dec(3, '2.2.2.2', dtype='ban'))
    lapi.add(_dec(4, '2.2.2.2', dtype='ban', origin='cscli'))
    lapi.add(_dec(5, '3.3.3.3'))
    cs.cs_decisions_stream()
    _Clock.ts += 10
    lapi.pending_deleted = [{'value': '1.1.1.1', 'type': 'ban'}, {'value': '2.2.2.2', 'type': 'ban'},
                            {'value': '2.2.2.2', 'type': 'ban'}, {'value': ['x'], 'type': 'ban'}, {'value': ''}]
    rows, _mode = cs.cs_decisions_stream()
    assert sorted(r['id'] for r in rows) == [2, 5]


def test_many_value_deletes_against_a_large_cache_are_correct():
    items = {str(i): _dec(i, f'10.{i // 65536}.{(i // 256) % 256}.{i % 256}') for i in range(20000)}
    expires = {}
    payload = {'new': [], 'deleted': [{'value': items[str(i)]['value'], 'type': 'ban'} for i in range(0, 20000, 4)]}
    assert cs._cs_apply_stream(payload, items, expires, T0) is True
    assert len(items) == 15000
    assert '0' not in items and '1' in items


def test_an_empty_delta_reports_no_change():
    items = {'1': _dec(1, '1.1.1.1')}
    expires = {'1': T0 + 100}
    assert cs._cs_apply_stream({'new': [], 'deleted': []}, items, expires, T0) is False
    assert items == {'1': _dec(1, '1.1.1.1')}


def _alert(aid):
    return {'id': aid, 'scenario': 's', 'source': {'ip': f'1.1.1.{aid % 250}', 'scope': 'Ip'}}


def test_alerts_cache_resyncs_hourly_even_while_deltas_change_it(monkeypatch):
    live = {1: _alert(1), 2: _alert(2)}
    calls = []
    state = {'next': 3}

    def fetch(path):
        calls.append(path)
        if 'since=' not in path:
            return list(live.values())
        aid = state['next']
        state['next'] += 1
        live[aid] = _alert(aid)
        return [live[aid]]

    monkeypatch.setattr(cs, '_cs_alert_fetch', fetch)
    rows, mode = cs.cs_alerts(100)
    assert mode == 'full'
    live.pop(1)
    for _step in range(int(cs.CS_STREAM_RESYNC_SECONDS / 600) + 2):
        _Clock.ts += 600
        rows, _mode = cs.cs_alerts(100)
    assert any('since=' not in c for c in calls[1:]), 'the alerts cache never resynced'
    assert sorted(r['id'] for r in rows) == sorted(live)


def test_an_old_format_alerts_file_triggers_a_full_fetch(monkeypatch):
    calls = []

    def fetch(path):
        calls.append(path)
        return [_alert(7)]

    monkeypatch.setattr(cs, '_cs_alert_fetch', fetch)
    with open(cs._cs_alerts_path(), 'w') as f:
        json.dump({'fp': cs._cs_alert_fp(), 'limit': 100, 'synced': T0 - 10, 'owner': -1,
                   'items': {'1': _alert(1)}}, f)
    rows, mode = cs.cs_alerts(100)
    assert mode == 'full'
    assert 'since=' not in calls[0]
    assert [r['id'] for r in rows] == [7]
    assert os.path.exists(cs._cs_alerts_path())


def test_a_value_delete_does_not_remove_a_decision_added_in_the_same_payload():
    items = {'1': _dec(1, '1.1.1.1')}
    expires = {}
    payload = {'new': [_dec(2, '1.1.1.1')], 'deleted': [{'value': '1.1.1.1', 'type': 'ban'}]}
    assert cs._cs_apply_stream(payload, items, expires, T0) is True
    assert sorted(items) == ['2']


def test_an_unreadable_delete_id_does_not_fall_back_to_a_value_delete():
    items = {'1': _dec(1, '1.1.1.1'), '2': _dec(2, '1.1.1.1')}
    expires = {}
    payload = {'new': [], 'deleted': [{'id': 'x', 'value': '1.1.1.1', 'type': 'ban'},
                                      {'id': 0, 'value': '1.1.1.1', 'type': 'ban'}]}
    cs._cs_apply_stream(payload, items, expires, T0)
    assert sorted(items) == ['1', '2']


def test_non_finite_expiries_keep_the_item():
    items = {'1': _dec(1, '1.1.1.1'), '2': _dec(2, '2.2.2.2'), '3': _dec(3, '3.3.3.3')}
    expires = {'1': float('nan'), '2': float('-inf'), '3': T0 - 1}
    assert cs._cs_prune(items, expires, T0) is True
    assert sorted(items) == ['1', '2']
    assert expires == {}


def test_expiry_counts_from_when_the_lapi_answered(monkeypatch):
    lapi = _Lapi()

    def slow(method, path, **kw):
        _Clock.ts += 20
        return lapi(method, path, **kw)

    monkeypatch.setattr(cs, '_cs_request_strict', slow)
    lapi.add(_dec(1, '1.1.1.1', duration='30s'))
    assert _values(cs.cs_decisions_stream()[0]) == ['1.1.1.1']
    monkeypatch.setattr(cs, '_cs_request_strict', lapi)
    _Clock.ts += 15
    assert _values(cs.cs_decisions_stream()[0]) == ['1.1.1.1']
    _Clock.ts += 20
    assert cs.cs_decisions_stream()[0] == []
