import glob
import json
import os
import re



ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _v1_agent_codes():
    codes = set()
    for path in glob.glob(os.path.join(ROOT, 'contract', 'agent-v1', '*.go')):
        src = open(path, encoding='utf-8').read()
        codes |= set(re.findall(r'jsonErrorCode\(w, "(\w+)"', src))
        codes |= set(re.findall(r'"code": "(\w+)"', src))
        codes |= set(re.findall(r'reasonCode = "[^"]*", "(\w+)"', src))
    return codes


def _agent_codes():
    codes = set()
    for path in glob.glob(os.path.join(ROOT, 'internal', 'agentrole', '*.go')):
        if not path.endswith('_test.go'):
            src = open(path, encoding='utf-8').read()
            codes |= set(re.findall(r'fail\(w, [\w.]+, "(\w+)"', src))
            codes |= set(re.findall(r'\bcode = (?:"[^"]*", )?"(\w+)"', src))
    return codes


def _messages():
    with open(os.path.join(ROOT, 'internal', 'agenterrors', 'messages.json'), encoding='utf-8') as fh:
        return set(json.load(fh))


def test_every_agent_code_has_a_message_and_none_are_stale():
    old, new = _v1_agent_codes(), _agent_codes()
    assert len(old) > 50 and len(new) > 50
    assert old | (new - {'not_available'}) == _messages()
