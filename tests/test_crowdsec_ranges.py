import json
import subprocess


from test_crowdsec_route_evidence import _fn, _read


def test_the_page_shows_old_range_bans_as_ranges():
    src = _read('static', 'js', 'crowdsec.js')
    body = 'const ATK_SUBSCRIBED = {};\n' + '\n'.join(_fn(n, src) for n in ('_atkMetaMap', '_atkCc', '_atkScope', '_atkParseAlert', '_atkParseDecision')) + """
const rows = [['Ip', '198.51.100.0/24'], ['Range', '198.51.100.0/24'], [undefined, '2001:db8::/32'], ['Ip', '2001:db8::5/128'],
    ['Ip', '203.0.113.5/32'], ['Ip', '203.0.113.5'], [undefined, ''], ['Country', 'DE'], ['Ip', 'x/8']];
console.log(JSON.stringify(rows.map(([scope, value]) => [_atkParseDecision({ scope, value }).scope, _atkParseAlert({ source: { scope, value } }, 0).scope])));
"""
    out = subprocess.run(['node', '-e', body], capture_output=True, text=True)
    assert out.returncode == 0, out.stderr
    assert json.loads(out.stdout) == [[s, s] for s in ('Range', 'Range', 'Range', 'Ip', 'Ip', 'Ip', 'Ip', 'Country', 'Ip')]
