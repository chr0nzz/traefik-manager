import os
import re



ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def test_the_bans_card_says_when_its_numbers_are_old():
    with open(os.path.join(ROOT, 'static', 'js', 'crowdsec.js'), encoding='utf-8') as fh:
        js = fh.read()
    m = re.search(r"key: 'bans', accent: d\.stale(.*?)\n\s*sub:", js, re.S)
    assert m, 'the live bans card no longer reacts to a stale read'
    assert 'Bans in force (stale)' in m.group(1)
    assert 'note: d.stale' in m.group(1)


def test_the_client_reads_the_header():
    with open(os.path.join(ROOT, 'static', 'js', 'crowdsec.js'), encoding='utf-8') as fh:
        js = fh.read()
    assert '_csDecStale = _csLapiOk ? String(dec.stale' in js
    assert 'stale: _csDecStale' in js
