import os
import re

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _js():
    with open(os.path.join(ROOT, 'static', 'js', 'crowdsec.js'), encoding='utf-8') as fh:
        return fh.read()


def test_manual_counts_as_added_by_hand():
    js = _js()
    assert 'ATK_BY_HAND' in js, 'CrowdSec labels UI-added decisions manual on newer versions'
    m = re.search(r'const ATK_BY_HAND\s*=\s*\{([^}]*)\}', js)
    assert m and 'cscli' in m.group(1) and 'manual' in m.group(1)


def test_neither_by_hand_origin_is_treated_as_a_subscription():
    js = _js()
    m = re.search(r'const ATK_SUBSCRIBED\s*=\s*\{([^}]*)\}', js)
    assert m, 'the subscribed set moved'
    assert 'manual' not in m.group(1) and 'cscli' not in m.group(1), \
        'a hand added decision is yours, not a subscription'


def test_the_by_hand_chip_matches_both_origins():
    js = _js()
    assert "origin: 'byhand'" in js
    with open(os.path.join(ROOT, 'internal', 'crowdsecapi', 'search.go'), encoding='utf-8') as fh:
        src = fh.read()
    m = re.search(r'func byHand\(\w+ string\) bool \{(.*?)\}', src)
    assert m and '"cscli"' in m.group(1) and '"manual"' in m.group(1), \
        'clicking the chip must show manual decisions as well as cscli ones'


def test_the_other_bucket_no_longer_swallows_manual():
    js = _js()
    m = re.search(r'const otherNames = Object\.keys\(origins\)\.filter\(([^;]*)\);', js)
    assert m, 'the other bucket moved'
    assert 'ATK_BY_HAND' in m.group(1)
