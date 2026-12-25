import os



ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def test_the_ui_shows_the_server_reason_for_a_502():
    src = open(os.path.join(ROOT, 'static', 'js', 'core.js'), encoding='utf-8').read()
    reads = src.split('async function _serverText', 1)[1].split('\n}', 1)[0]
    assert 'data.error' in reads, 'the reason of Traefik Manager is in its JSON body'
    body = src.split('async function _errText', 1)[1].split('\n}', 1)[0]
    branch = body.split('res.status === 502', 1)[1].split('res.status === 401', 1)[0]
    assert '_serverText(res)' in body
    assert branch.index('said') < branch.index('Cannot reach the agent'), branch
