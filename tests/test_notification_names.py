import io
import os
import random

import pytest
from ruamel.yaml import YAML

import core.env as env
from core import config as cfg_mod
from core import notifications as N

NAMES = ['? x', ': x', '- x', '# x', '[x', '{x', '&x', '*x', '!x', '|x', '>x', '%x', '@x',
         'a\u0085b', '\u2028', 'a\u2029b', 'x' * 5000, 'w ' * 3000 + 'end', 'w ' * 3000 + '\u0085' + 'v ' * 3000, 'a\u0085' * 2500, 'ünï 字 🎉',
         'x: y', 'x #y', '"x', "'x", '`x', 'null', 'true', '1', '~', 'a\tb', 'a\nb',
         '\ufeffx', '\x7fx', '\u200bx', '\\x']


@pytest.fixture
def notif_file(app_module, tmp_path, monkeypatch):
    path = tmp_path / 'notifications.yml'
    monkeypatch.setattr(env, 'NOTIFICATIONS_PATH', str(path))
    N._notifications.clear()
    yield path


def _msgs():
    return [r['msg'] for r in N._read_state()[0]]


@pytest.mark.parametrize('name', NAMES, ids=range(len(NAMES)))
def test_route_name_round_trips_through_the_notifications_file(notif_file, name):
    msg = name if name.strip() == name else f'route {name} is down'
    assert N.add_notification('info', 'kept before', webhook=False)
    assert N.add_notification('info', msg, webhook=False)
    assert _msgs() == ['kept before', msg]
    assert N.add_notification('info', 'kept after', webhook=False)
    assert _msgs() == ['kept before', msg, 'kept after']
    assert YAML(typ='safe').load(notif_file.read_text())[1]['msg'] == msg


def test_every_value_round_trips_through_the_notifications_file(notif_file):
    rng = random.Random(85)
    pool = [chr(c) for c in list(range(0, 0x250)) + [0x85, 0x2028, 0x2029, 0xfeff, 0x1f389]] + [' '] * 40
    entries = []
    for i in range(1, 400):
        text = ''.join(rng.choice(pool) for _ in range(rng.randint(0, 120)))
        entries.append({'id': i, 'at': i, 'ts': '2026-12-22 10:00:00', 'type': 'info', 'msg': text,
                        'category': 'config', 'i18n': {'id': 'x', 'params': {'name': text}}})
    N._write_file(entries)
    assert N._read_state()[0] == entries


def test_an_unreadable_notifications_file_is_kept(notif_file):
    broken = '[{msg: m, name: ? x}]\n'
    notif_file.write_text(broken)
    assert N.add_notification('info', 'after', webhook=False)
    assert _msgs() == ['after']
    kept = [p for p in os.listdir(notif_file.parent) if p.startswith('notifications.yml.corrupt-')]
    assert len(kept) == 1, os.listdir(notif_file.parent)
    assert (notif_file.parent / kept[0]).read_text() == broken


def test_a_notifications_file_that_is_not_a_list_is_kept(notif_file):
    notif_file.write_text('just text\n')
    assert N.add_notification('info', 'after', webhook=False)
    kept = [p for p in os.listdir(notif_file.parent) if p.startswith('notifications.yml.corrupt-')]
    assert len(kept) == 1 and (notif_file.parent / kept[0]).read_text() == 'just text\n'


def test_existing_files_still_read(notif_file):
    notif_file.write_text('- id: 1\n  at: 5\n  ts: "2026-08-01 10:00:00"\n  type: info\n  msg: plain old\n'
                          '- {id: 2, at: 6, ts: "2026-08-01 10:00:01", type: info, msg: flow old}\n')
    assert _msgs() == ['plain old', 'flow old']
    assert not [p for p in os.listdir(notif_file.parent) if '.corrupt-' in p]


@pytest.mark.parametrize('name', NAMES, ids=range(len(NAMES)))
def test_shared_dumper_round_trips_names(name):
    doc = {'disabled_routes': {name: {'router': {'rule': name}}}, 'agents': [{'name': name}]}
    stream = io.StringIO()
    cfg_mod.yaml.dump(doc, stream)
    assert cfg_mod.yaml.load(stream.getvalue()) == doc


def test_shared_dumper_leaves_other_strings_alone():
    stream = io.StringIO()
    cfg_mod.yaml.dump({'http': {'routers': {'r': {'rule': 'Host(`a`)', 'service': 's'}}}}, stream)
    assert stream.getvalue() == 'http:\n  routers:\n    r:\n      rule: Host(`a`)\n      service: s\n'


def test_safe_dumps_elsewhere_are_unchanged():
    stream = io.StringIO()
    YAML(typ='safe').dump({'a': 'b'}, stream)
    cfg_mod.state_yaml()
    after = io.StringIO()
    YAML(typ='safe').dump({'a': 'b'}, after)
    assert stream.getvalue() == after.getvalue() == '{a: b}\n'


@pytest.mark.parametrize('name', NAMES, ids=range(len(NAMES)))
def test_dashboard_groups_round_trip_names(app_module, tmp_path, monkeypatch, name):
    monkeypatch.setattr(app_module, 'GROUPS_CONFIG_FILE', str(tmp_path / 'dashboard.yml'))
    app_module._write_groups_config({'custom_groups': [{'name': name, 'routes': [name]}],
                                     'route_overrides': {}})
    assert app_module._read_groups_file()['custom_groups'] == [{'name': name, 'routes': [name]}]


def test_shared_dumper_round_trips_long_values_with_breaks():
    rng = random.Random(7)
    pool = ['a', 'b', ' ', '  ', '\x85', '\u2028', '\t', '\n', 'é']
    for _ in range(60):
        value = ''.join(rng.choice(pool) for _ in range(rng.randint(4000, 9000)))
        stream = io.StringIO()
        cfg_mod.yaml.dump({'k': value}, stream)
        assert cfg_mod.yaml.load(stream.getvalue()) == {'k': value}


def test_two_corrupt_files_in_the_same_second_are_both_kept(notif_file, monkeypatch):
    monkeypatch.setattr(N.time, 'strftime', lambda *a, **k: '20261222-120000')
    for n in range(3):
        notif_file.write_text(f'[{{msg: m, name: ? x{n}}}]\n')
        N._read_state()
    kept = sorted(p for p in os.listdir(notif_file.parent) if '.corrupt-' in p)
    assert len(kept) == 3, kept
    assert sorted((notif_file.parent / p).read_text() for p in kept) == [
        f'[{{msg: m, name: ? x{n}}}]\n' for n in range(3)]


@pytest.mark.skipif(hasattr(os, 'geteuid') and os.geteuid() == 0, reason='root reads any file')
def test_a_notifications_file_without_read_permission_is_left_alone(notif_file):
    assert N.add_notification('info', 'kept before', webhook=False)
    before = notif_file.read_text()
    notif_file.chmod(0o200)
    try:
        assert N._read_state()[0] == []
        assert not N.add_notification('info', 'not written', webhook=False)
        assert N.clear_notifications() is False
        assert N.delete_notification('x') is False
    finally:
        notif_file.chmod(0o600)
    assert notif_file.read_text() == before
    assert not [p for p in os.listdir(notif_file.parent) if '.corrupt-' in p]
    assert _msgs() == ['kept before']
