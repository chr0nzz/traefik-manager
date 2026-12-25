import os



ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def test_the_frontend_reads_the_cap_headers():
    js = _read('static', 'js', 'crowdsec.js')
    assert '_csAltCapped = alt.capped === true' in js
    assert '_csAltLimit  = parseInt(alt.limit, 10)' in js


def test_the_hub_passes_its_limit_to_agents_only():
    js = _read('static', 'js', 'crowdsec.js')
    body = js.split('function _csLimitParam', 1)[1].split('\n}', 1)[0]
    assert '_activeAgent' in body, 'the Host applies its own limit server-side already'
