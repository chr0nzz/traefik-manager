import logging

import core.env as env


def _formatted(message, **more):
    record = logging.LogRecord('traefik-manager', logging.INFO, 'x', 1, message, more.pop('args', None), more.pop('exc_info', None))
    formatter = next(h.formatter for h in logging.getLogger().handlers if isinstance(h.formatter, env.OneLineFormatter))
    return formatter.format(record)


def test_one_message_is_one_line():
    for given, shown in (('plain', 'plain'), ('a\nb\r\tc', r'a\nb\r\tc'), ('x\x85y\u2028z\u2029', r'x\x85y\u2028z\u2029'),
                         ('\x1b[31m', r'\x1b[31m'), ('M\u00fcnchen \u2192 \U0001f7e2 \\n', 'M\u00fcnchen \u2192 \U0001f7e2 \\n')):
        assert _formatted('%s', args=(given,)).endswith('[traefik-manager] ' + shown)


def test_a_traceback_keeps_its_lines():
    try:
        raise ValueError('x')
    except ValueError as e:
        text = _formatted('failed', exc_info=(type(e), e, e.__traceback__))
    assert text.count('\n') >= 2


def test_the_address_of_a_request_stays_in_its_line(anon_client, monkeypatch):
    lines = []
    handler = next(h for h in logging.getLogger().handlers if isinstance(h.formatter, env.OneLineFormatter))
    monkeypatch.setattr(handler, 'emit', lambda record: lines.append(handler.format(record)))
    anon_client.get('/first%0asecond%20part', environ_overrides={'REMOTE_ADDR': '10.0.0.7'})
    mine = [line for line in lines if 'second part' in line]
    assert len(mine) == 1 and '\n' not in mine[0] and r'/first\nsecond part' in mine[0]
