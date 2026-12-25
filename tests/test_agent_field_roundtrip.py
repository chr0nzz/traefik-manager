import os
import re

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def test_the_parser_covers_every_field_the_update_endpoint_accepts():
    block = _read('internal', 'agentsapi', 'changes.go').split('var updatable = ', 1)[1].split('\n}', 1)[0]
    updatable = set(re.findall(r'"([a-z_0-9]+)"', block))
    parsed = set(re.findall(r'^\t(?:\{|add\()"([a-z_0-9]+)", ', _read('internal', 'agentstore', 'record.go'), re.M))
    assert len(updatable) > 25
    missing = sorted(updatable - parsed)
    assert not missing, 'these can be saved but are thrown away on the next load: %s' % missing
