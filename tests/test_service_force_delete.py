import os
import re


ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _client_fn(name):
    with open(os.path.join(ROOT, 'static', 'js', 'services.js'), encoding='utf-8') as fh:
        src = fh.read()
    m = re.search(r'async function ' + name + r'\(.*?\n\}', src, re.S)
    assert m, 'the %s helper moved' % name
    return m.group(0)


def test_the_client_never_forces_on_the_first_attempt():
    body = _client_fn('deleteServiceFromModal')
    assert '_sendServiceDelete(name, false)' in body, 'the first attempt must not force'


def test_the_client_offers_the_dialog_on_a_refusal():
    body = _client_fn('_sendServiceDelete')
    assert 'res.status === 409' in body
    assert 'inUseBy' in body and 'parents' in body, 'the dialog must know both kinds of dependant'
    assert '_sendServiceDelete(name, true)' in body, 'confirming must retry with force'


def test_the_dialog_says_routes_will_be_deleted():
    body = _client_fn('_sendServiceDelete')
    assert re.search(r'[Dd]elete', body) and 'route' in body, \
        'a forced service delete removes routes, and the dialog must say so plainly'
