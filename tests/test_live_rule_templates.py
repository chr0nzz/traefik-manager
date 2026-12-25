import os


ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def test_the_browser_prefers_the_resolved_rule_for_the_launch_link():
    with open(os.path.join(ROOT, 'static', 'js', 'dashboard-tab.js')) as f:
        tab = f.read()
    assert "const rule = r.liveRule || r.rule || ''" in tab, 'the launch link must use the rule Traefik resolved'
    assert "while ((m = re.exec(r.liveRule || r.rule || '')) !== null)" in tab, \
        'search must match the host a templated route actually serves'
    assert "host.indexOf('{') >= 0" in tab, 'an unresolved template must not become a launch URL'


def test_the_routes_tab_uses_the_resolved_rule_everywhere_it_shows_a_host():
    with open(os.path.join(ROOT, 'static', 'js', 'routes.js')) as f:
        routes = f.read()
    assert 'function _rmServedRule(app)' in routes, 'one helper decides which rule the cards read'
    assert routes.count('_rmServedRule(app)') >= 2, 'both card layouts need it, not just the first'
    assert "matchAll(/Host\\(`([^`]+)`\\)/g)].map(m => m[1])" in routes
    assert "(a.liveRule || a.rule)" in routes, 'the domain filter must list the host actually served'


def test_the_route_map_and_certs_read_the_resolved_rule_too():
    for name in ('routemap.js', 'certs.js'):
        with open(os.path.join(ROOT, 'static', 'js', name)) as f:
            src = f.read()
        assert 'liveRule' in src, f'{name} shows hosts from the rule, so it needs the resolved one'
