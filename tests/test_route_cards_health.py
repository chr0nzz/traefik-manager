import json
import os
import subprocess

from js_i18n import finder_prelude, i18n_prelude

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def _block():
    src = _read('static', 'js', 'dashboard.js')
    start = src.index('let _sdApiStatusMap = null;')
    end = src.index('async function loadOverviewStats() {')
    return src[start:end]


HARNESS = r'''
const window = globalThis;
const _esc = s => String(s == null ? '' : s);
Date.now = () => 1000 * 1000;
const CARDS = [];
const APP_DATA = [];
function card(rid, routekey, protocol) {
    const app = { id: rid, name: routekey, protocol: protocol || 'http' };
    APP_DATA.push(app);
    const el = { className: '', title: '' };
    const c = { dataset: { rid, key: routeKey(app), routekey, protocol: protocol || 'http', domains: 'app.example.com' }, querySelector: () => el, appendChild() {}, dot: el };
    CARDS.push(c); return c;
}
const document = { querySelectorAll: () => CARDS, createElement: () => ({ style: {} }), getElementById: () => null };
'''


def _run(body):
    stub = i18n_prelude() + finder_prelude() + HARNESS + _block() + '\n' + body
    out = subprocess.run(['node', '-e', stub], capture_output=True, text=True)
    assert out.returncode == 0, out.stderr
    return json.loads(out.stdout.strip().splitlines()[-1])


def _apply(setup):
    return _run(setup + "\n_sdApplyRouteCards();\nconsole.log(JSON.stringify(CARDS.map(c => [c.dot.className, c.dot.title])));")


def test_a_loaded_router_with_no_check_result_is_not_green():
    res = _apply("_sdApiStatusMap = { 'http:photos': { status: 'enabled', error: [], eps: [] } }; card('photos', 'photos');")
    cls, title = res[0]
    assert 'status-online' not in cls, 'Traefik saying the router loaded is not proof the backend answers'
    assert cls == 'status-dot status-unknown' and 'not checked yet' in title, res


def test_a_wildcard_route_says_why_it_is_not_checked():
    res = _run("""
_sdApiStatusMap = { 'http:wild': { status: 'enabled', error: [], eps: [] } };
const c = card('wild', 'wild'); c.dataset.domains = '*.example.com|{sub}.example.org';
_sdApplyRouteCards();
console.log(JSON.stringify([c.dot.className, c.dot.title]));
""")
    assert res[0] == 'status-dot status-unknown'
    assert 'no host to check' in res[1] and 'Set a link' in res[1], res


def test_a_dead_backend_paints_the_card_red_from_the_background_check():
    res = _apply("""
_sdApiStatusMap = { 'http:photos': { status: 'enabled', error: [], eps: [] } }; card('photos', 'photos');
_rhIngest({ enabled: true, interval: 300, checked_at: 990, routes: { photos: { state: 'down', source: 'ping', status_code: 502, error: 'The proxy answered 502, the backend is not reachable', at: 990 } } });
""")
    cls, title = res[0]
    assert cls == 'status-dot status-offline' and '502' in title and 'checked just now' in title, res


def test_a_reachable_backend_is_green_with_the_reason():
    res = _apply("""
_sdApiStatusMap = { 'http:photos': { status: 'enabled', error: [], eps: [] } }; card('photos', 'photos');
_rhIngest({ enabled: true, routes: { photos: { state: 'up', source: 'traefik', servers: { up: 2, total: 2 }, at: 900 } } });
""")
    cls, title = res[0]
    assert cls == 'status-dot status-online' and '2 of 2 servers' in title and '1m ago' in title, res


def test_a_degraded_pool_is_amber_on_the_card_and_names_the_dead_server():
    res = _apply("""
_sdApiStatusMap = { 'http:photos': { status: 'enabled', error: [], eps: [] } }; card('photos', 'photos');
_rhIngest({ enabled: true, routes: { photos: { state: 'degraded', source: 'servers', servers: { up: 1, total: 2 }, down_servers: ['http://10.0.0.22:80'], at: 990 } } });
""")
    cls, title = res[0]
    assert cls == 'status-dot status-checking' and '1 of 2' in title and '10.0.0.22' in title, res


def test_a_manual_ping_survives_a_redraw():
    res = _run("""
_sdApiStatusMap = { 'http:photos': { status: 'enabled', error: [], eps: [] } }; card('photos', 'photos');
window._rhRemember('photos', { ok: false, error: 'Timeout', latency_ms: null });
_sdApplyRouteCards();
const first = CARDS[0].dot.className;
_sdApplyRouteCards();
console.log(JSON.stringify({ first, second: CARDS[0].dot.className, title: CARDS[0].dot.title }));
""")
    assert res['first'] == 'status-dot status-offline'
    assert res['second'] == 'status-dot status-offline', 'the redraw threw the ping result away, this is the reported bug'
    assert 'pinged' in res['title'] and 'Timeout' in res['title'], res


def test_the_newer_of_ping_and_background_result_wins():
    res = _run("""
window._rhRemember('photos', { ok: false, error: 'Timeout' });
_rhIngest({ enabled: true, routes: { photos: { state: 'up', source: 'ping', latency_ms: 5, status_code: 200, at: 500 } } });
const keptPing = window._rhGet('photos').state;
_rhIngest({ enabled: true, routes: { photos: { state: 'up', source: 'ping', latency_ms: 5, status_code: 200, at: 2000 } } });
console.log(JSON.stringify({ keptPing, later: window._rhGet('photos').state }));
""")
    assert res['keptPing'] == 'down', 'a ping made after the last background pass must not be overwritten by that older pass'
    assert res['later'] == 'up', 'a newer background pass replaces the ping'


def test_checks_switched_off_say_so_instead_of_guessing():
    res = _apply("""
_sdApiStatusMap = { 'http:photos': { status: 'enabled', error: [], eps: [] } }; card('photos', 'photos');
_rhIngest({ enabled: false, routes: {} });
""")
    cls, title = res[0]
    assert cls == 'status-dot status-unknown' and 'off in Settings' in title, res


def test_stream_routes_and_broken_routers_keep_their_traefik_colour():
    res = _apply("""
_sdApiStatusMap = { 'tcp:db': { status: 'enabled', error: [], eps: [] }, 'http:bad': { status: 'disabled', error: ['middleware "x@file" does not exist'], eps: [] } };
card('db', 'db', 'tcp'); card('bad', 'bad');
""")
    assert res[0][0] == 'status-dot status-online' and 'stream' in res[0][1], res
    assert res[1][0] == 'status-dot status-offline' and 'does not exist' in res[1][1], res


def test_routes_with_one_id_do_not_share_a_state():
    res = _apply("""
_sdApiStatusMap = { 'http:web': { status: 'enabled', error: [], eps: [] }, 'tcp:web': { status: 'disabled', error: ['no service'], eps: [] } };
card('web', 'web'); card('web', 'web', 'tcp');
_rhIngest({ enabled: true, interval: 300, checked_at: 990, routes: { web: { state: 'up', source: 'ping', status_code: 200, at: 990 } } });
""")
    assert res[0][0] == 'status-dot status-online' and res[1][0] == 'status-dot status-offline' and 'no service' in res[1][1], res


def test_a_check_that_fits_two_routes_is_shown_on_none():
    res = _apply("""
_sdApiStatusMap = { 'http:web': { status: 'enabled', error: [], eps: [] } };
card('web', 'web'); APP_DATA[0].configFile = 'a.yml'; CARDS[0].dataset.key = routeKey(APP_DATA[0]);
card('web', 'web'); APP_DATA[1].configFile = 'b.yml'; CARDS[1].dataset.key = routeKey(APP_DATA[1]);
_rhIngest({ enabled: true, interval: 300, checked_at: 990, routes: { web: { state: 'down', source: 'ping', status_code: 502, at: 990 } } });
_rhRemember(CARDS[1].dataset.key, { ok: true, status_code: 200 });
""")
    assert res[0][0] == 'status-dot status-unknown' and res[1][0] == 'status-dot status-online', res


def test_the_cards_carry_the_route_id_and_pings_are_remembered():
    routes = _read('static', 'js', 'routes.js')
    assert routes.count('data-rid="${_esc(app.id)}"') == 2, 'both card layouts must expose the route id'
    ping_all = routes[routes.index('async function pingAllRoutes'):routes.index('function _routeIconSlug')]
    assert 'window._rhRemember(' in ping_all and '_sdApplyRouteCards()' in ping_all
    assert '_sdApplyRouteCards(false)' not in routes and '_sdApplyRouteCards(true)' not in _read('static', 'js', 'dashboard.js')


def test_the_overview_refresh_loads_and_polls_the_background_result():
    dash = _read('static', 'js', 'dashboard.js')
    assert "fetch('/api/routes/health'" in dash[dash.index('async function loadOverviewStats'):]
    assert 'window._rhPoll' in _read('static', 'js', 'init.js')


def test_settings_expose_the_toggle_and_interval():
    tpl = _read('internal/pages/templates', 'modals', 'settings_modal.html')
    assert 'id="toggle-route-check"' in tpl and 'id="routeCheckInterval"' in tpl
    for v in ('60', '300', '900', '1800'):
        assert 'value="%s"' % v in tpl[tpl.index('id="routeCheckInterval"'):tpl.index('</select>', tpl.index('id="routeCheckInterval"'))]
    js = _read('static', 'js', 'settings-modal.js')
    assert "/api/settings/route-health" in js
    assert 'data.route_check_enabled' in js and 'data.route_check_interval' in js


def _stats_run(body):
    src = _read('static', 'js', 'dashboard.js')
    import re as _re
    tally = _re.search(r'(function _sdTally\(.*?\n\})', src, _re.S).group(1)
    aria = _re.search(r'(function _sdAria\(.*?\n\})', src, _re.S).group(1)
    meta = _re.search(r'(const SD_CARD_META = \{.*?\n\};)', src, _re.S).group(1)
    stub = i18n_prelude() + finder_prelude() + HARNESS + 'const _sdNum = n => String(n);\n' + meta + '\n' + _block() + '\n' + tally + '\n' + aria + '\n' + body
    out = subprocess.run(['node', '-e', stub], capture_output=True, text=True)
    assert out.returncode == 0, out.stderr
    return json.loads(out.stdout.strip().splitlines()[-1])


def test_the_stats_card_counts_a_dead_backend_as_unreachable():
    res = _stats_run("""
const objs = [{ name: 'play-app@file', short: 'play-app', status: 'enabled', cell: 'ok', reason: '', kind: 'http' },
              { name: 'ok@file', short: 'ok', status: 'enabled', cell: 'ok', reason: '', kind: 'http' }];
_rhIngest({ enabled: true, routes: { 'play.yml::play-app': { state: 'down', source: 'ping', error: 'The proxy answered 502, the backend is not reachable', at: 990 } } });
_sdApplyHealth(objs);
const tally = _sdTally(objs);
console.log(JSON.stringify({ cell: objs[0].cell, reason: objs[0].reason, down: tally.down, err: tally.err, ok: tally.ok, aria: _sdAria('http', 2, tally) }));
""")
    assert res['cell'] == 'err' and res['down'] == 1 and res['err'] == 1 and res['ok'] == 1, res
    assert '502' in res['reason'] and '1 unreachable' in res['aria'], res


def test_a_recovered_route_returns_the_card_to_healthy_on_the_next_render():
    res = _stats_run("""
const objs = [{ name: 'play-app@file', short: 'play-app', status: 'enabled', cell: 'ok', reason: '', kind: 'http' }];
_rhIngest({ enabled: true, routes: { 'play-app': { state: 'down', source: 'ping', at: 900 } } });
_sdApplyHealth(objs);
const before = objs[0].cell;
_rhIngest({ enabled: true, routes: { 'play-app': { state: 'up', source: 'ping', latency_ms: 4, status_code: 200, at: 1200 } } });
_sdApplyHealth(objs);
console.log(JSON.stringify({ before, after: objs[0].cell, down: _sdTally(objs).down }));
""")
    assert res == {'before': 'err', 'after': 'ok', 'down': 0}, res


def test_a_router_traefik_already_flags_is_left_alone():
    res = _stats_run("""
const objs = [{ name: 'bad@file', short: 'bad', status: 'disabled', cell: 'err', reason: 'disabled - middleware missing', kind: 'http' }];
_rhIngest({ enabled: true, routes: { bad: { state: 'down', source: 'ping', at: 900 } } });
_sdApplyHealth(objs);
console.log(JSON.stringify({ reason: objs[0].reason, down: _sdTally(objs).down }));
""")
    assert res['reason'] == 'disabled - middleware missing' and res['down'] == 0, res


def test_the_unreachable_flag_reaches_the_card_and_the_routes_filter():
    dash = _read('static', 'js', 'dashboard.js')
    assert "tc('label', 'unreachable'), tn('{n} route unreachable', '{n} routes unreachable', h.t.down, SD_MARK), hGo + ';apistatus=unreachable'" in dash
    assert "tn('{n} route unreachable', '{n} routes unreachable', rtDown.length, SD_MARK)" in dash, 'the verdict line counts routes, so it must say routes'
    assert "_sdApplyHealth(model.objs.http);" in dash[dash.index('function _sdRender(model) {'):]
    assert "if (_sdModel) _sdRender(_sdModel);" in dash, 'the minute poll must redraw the cards, not only the dots'
    routes = _read('static', 'js', 'routes.js')
    assert "card.dataset.health === _apiStatusFilter" in routes


def test_icon_urls_are_pinned_to_the_branch_the_cdn_keeps_fresh():
    import glob
    hits = []
    for path in glob.glob(os.path.join(ROOT, 'static', 'js', '*.js')) + glob.glob(os.path.join(ROOT, 'internal', 'dashboard', '*.go')):
        with open(path, encoding='utf-8') as fh:
            for i, line in enumerate(fh, 1):
                if 'selfhst/icons' in line and 'selfhst/icons@main' not in line:
                    hits.append('%s:%d' % (os.path.basename(path), i))
    assert not hits, 'the unversioned jsDelivr path serves icons months out of date, pin @main: %r' % hits


def test_a_degraded_route_is_counted_not_just_coloured():
    res = _stats_run("""
const objs = [{ name: 'pool@file', short: 'pool', status: 'enabled', cell: 'ok', reason: '', kind: 'http' },
              { name: 'ok@file', short: 'ok', status: 'enabled', cell: 'ok', reason: '', kind: 'http' }];
_rhIngest({ enabled: true, routes: { pool: { state: 'degraded', source: 'servers', servers: { up: 1, total: 2 }, down_servers: ['http://10.0.0.22:80'], at: 990 } } });
_sdApplyHealth(objs);
const tally = _sdTally(objs);
console.log(JSON.stringify({ cell: objs[0].cell, degraded: tally.degraded, down: tally.down, warn: tally.warn, ok: tally.ok, aria: _sdAria('http', 2, tally) }));
""")
    assert res['cell'] == 'warn' and res['degraded'] == 1 and res['down'] == 0, res
    assert res['ok'] == 1 and '1 degraded' in res['aria'], res


def test_a_recovered_pool_stops_being_counted_as_degraded():
    res = _stats_run("""
const objs = [{ name: 'pool@file', short: 'pool', status: 'enabled', cell: 'ok', reason: '', kind: 'http' }];
_rhIngest({ enabled: true, routes: { pool: { state: 'degraded', source: 'servers', servers: { up: 1, total: 2 }, at: 900 } } });
_sdApplyHealth(objs);
const before = _sdTally(objs).degraded;
_rhIngest({ enabled: true, routes: { pool: { state: 'up', source: 'servers', servers: { up: 2, total: 2 }, at: 1200 } } });
_sdApplyHealth(objs);
console.log(JSON.stringify({ before, after: _sdTally(objs).degraded, cell: objs[0].cell }));
""")
    assert res == {'before': 1, 'after': 0, 'cell': 'ok'}, \
        'a degraded flag that is never reset keeps counting after the pool recovers: %r' % res


def test_the_degraded_count_reaches_the_card_the_verdict_and_the_entry_points():
    dash = _read('static', 'js', 'dashboard.js')
    assert "tc('label', 'degraded'), tn('{n} route degraded', '{n} routes degraded', h.t.degraded, SD_MARK), hGo + ';apistatus=degraded'" in dash, 'the HTTP routers card needs a degraded flag'
    assert "tn('{n} route degraded', '{n} routes degraded', rtDeg.length, SD_MARK)" in dash, 'the verdict line needs a degraded item that counts routes'
    assert 'const rtDeg   = m.http.groups.degraded.filter(o => !svcDeg.has(o.service))' in dash, \
        'a route whose service is already counted as degraded must not be counted twice in the verdict line'
    assert 'const rtDown  = m.http.groups.down.filter(o => !svcDown.has(o.service))' in dash, \
        'a route whose service is already counted as down must not be counted twice in the verdict line'
    assert 'if (o.degraded) i.degraded++' in dash, 'entry point rows must count degraded routes'
    assert "degradedN, tc('label', 'degraded'), tn('{n} route degraded', '{n} routes degraded', degradedN, SD_MARK), base + ';apistatus=degraded'" in dash, \
        'an entry point degraded flag must filter to degraded, not to warning'


def test_a_group_pill_highlights_only_its_own_severity():
    tab = _read('static', 'js', 'dashboard-tab.js')
    assert "act: 'alarm', pod: meta.name, sev: 'down'" in tab and "act: 'alarm', pod: meta.name, sev: 'warn'" in tab
    assert '_dskTogglePod(p.pod, true, p.sev)' in tab, 'clicking "1 degraded" must not also highlight and focus the down routes'


def test_all_servers_up_without_a_health_check_proves_nothing():
    dash = _read('static', 'js', 'dashboard.js')
    body = dash[dash.index('function _sdBackends(s) {'):dash.index('function _sdComposite(s) {')]
    assert 'up === keys.length && !(s.loadBalancer && s.loadBalancer.healthCheck)' in body, \
        'Traefik marks every server UP without a health check, so an all-up report is not evidence'
    assert 'return { total: keys.length' in body, 'a report containing a DOWN is real health data either way'


def test_every_provider_tab_gets_its_count_before_it_is_opened():
    dash = _read('static', 'js', 'dashboard.js')
    assert 'const SD_PROVIDER_TABS' in dash, 'provider tabs need a count from the dashboard payload'
    assert 'Object.entries(SD_PROVIDER_TABS).forEach' in dash, \
        'a tab that sets its own count only fills in after you open it'
    for tab in ('docker', 'internal', 'kubernetes', 'nomad', 'ecs', 'consul', 'consulcatalog',
                'redis', 'etcd', 'zookeeper', 'swarm', 'http_provider'):
        assert f'    {tab}:' in dash.split('const SD_PROVIDER_TABS')[1][:800], \
            f'{tab} has a provider tab, so it needs a count like the rest'


def test_the_provider_tab_counts_use_normalised_provider_names():
    dash = _read('static', 'js', 'dashboard.js')
    block = dash.split('const SD_PROVIDER_TABS')[1][:800]
    assert "kubernetes:     new Set(['kubernetes'])" in block, \
        'the dashboard folds kubernetescrd and friends into kubernetes before counting'
