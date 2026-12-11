import json

import pytest
from babel.support import NullTranslations

from core import route_health as rh

HDR = {'X-CSRF-Token': 'testtoken', 'X-Requested-With': 'fetch'}
ON  = {'route_check_enabled': True, 'route_check_interval': 300, 'self_route': {}}


@pytest.fixture
def mon(monkeypatch, tmp_path):
    from core import monitor
    monkeypatch.setattr(monitor, '_state_path', lambda: str(tmp_path / 'monitor.json'))
    monkeypatch.setattr(monitor, '_lock_path', lambda: str(tmp_path / 'monitor.lock'))
    monkeypatch.setattr(monitor, '_agent_servers', lambda: [])
    monkeypatch.setattr(rh.reachability, 'ssrf_ok', lambda url: True)
    monitor._state.clear()
    yield monitor
    monitor._state.clear()


def _app(name, host='app.example.com', tls=True, target='http://10.0.0.5:80', service='svc',
         enabled=True, proto='http'):
    return {'id': name, 'name': name, 'rule': 'Host(`%s`)' % host, 'tls': tls, 'target': target,
            'service_name': service, 'enabled': enabled, 'protocol': proto}


def _host(apps, services=None):
    return lambda: [('host', '', apps, services or {'http': []})]


class _Probe:
    def __init__(self, ok=True):
        self.ok = ok
        self.calls = []

    def __call__(self, url, fallback=''):
        self.calls.append((url, fallback))
        if self.ok:
            return {'ok': True, 'latency_ms': 12, 'status_code': 200}
        return {'ok': False, 'latency_ms': 8, 'status_code': 502,
                'error': 'The proxy answered 502, the backend is not reachable'}


def _state(mon, rid, server='host'):
    return mon._section(rh.SECTION).get(mon._server_key(server, rid))


def test_a_route_needs_two_failed_checks_before_it_is_down(mon):
    probe = _Probe(ok=False)
    first = rh.check(_host([_app('photos')]), now=0, probe=probe, settings=ON)
    assert first == [], 'one failed check is not yet an outage: %r' % first
    assert _state(mon, 'photos')['state'] == 'pending'

    second = rh.check(_host([_app('photos')]), now=300, probe=probe, settings=ON)
    assert len(second) == 1
    type_, msg, cat = second[0]
    assert (type_, cat) == ('error', 'traefik')
    assert msg == 'Route photos is unreachable (The proxy answered 502, the backend is not reachable)'
    assert _state(mon, 'photos')['state'] == 'down'


def test_a_route_that_was_up_shows_pending_after_one_failure(mon):
    rh.check(_host([_app('photos')]), now=0, probe=_Probe(ok=True), settings=ON)
    rh.check(_host([_app('photos')]), now=300, probe=_Probe(ok=False), settings=ON)
    entry = _state(mon, 'photos')
    assert entry['state'] == 'pending', 'a failed check must not keep reading as up while it is confirmed'
    assert entry['last']['status_code'] == 502
    mon._write_state()
    assert rh.snapshot('host', settings=ON)['routes']['photos']['pending'] is True


def test_recovery_is_reported_once(mon):
    rh.check(_host([_app('photos')]), now=0, probe=_Probe(ok=False), settings=ON)
    rh.check(_host([_app('photos')]), now=300, probe=_Probe(ok=False), settings=ON)

    back = rh.check(_host([_app('photos')]), now=600, probe=_Probe(ok=True), settings=ON)
    assert [(t, m) for t, m, _c in back] == [('success', 'Route photos is reachable again')]

    again = rh.check(_host([_app('photos')]), now=900, probe=_Probe(ok=True), settings=ON)
    assert again == [], 'a route that stays up must not keep reporting'


def test_a_route_first_seen_healthy_says_nothing(mon):
    raised = rh.check(_host([_app('photos')]), now=0, probe=_Probe(ok=True), settings=ON)
    assert raised == []
    assert _state(mon, 'photos')['state'] == 'up'


def test_traefik_health_data_wins_over_pinging(mon):
    probe    = _Probe(ok=True)
    services = {'http': [{'name': 'svc@file', 'loadBalancer': {'healthCheck': {'path': '/'}}, 'serverStatus': {'http://10.0.0.5:80': 'DOWN'}}]}
    raised   = rh.check(_host([_app('photos')], services), now=0, probe=probe, settings=ON)
    assert probe.calls == [], 'Traefik already knows the backend state, do not ping it'
    assert [(t, m) for t, m, _c in raised] == [('error', 'Route photos backend is down, 0 of 1 server up')]
    assert _state(mon, 'photos')['state'] == 'down', 'a Traefik health check is authoritative, no hysteresis'


def test_server_status_without_a_health_check_is_not_believed(mon):
    probe    = _Probe(ok=False)
    services = {'http': [{'name': 'svc@file', 'loadBalancer': {'servers': [{'url': 'http://10.0.0.5:80'}]},
                          'serverStatus': {'http://10.0.0.5:80': 'UP'}}]}
    rh.check(_host([_app('photos')], services), now=0, probe=probe, settings=ON)
    assert probe.calls, 'Traefik marks every server UP when there is no health check, so the route must be pinged'
    assert _state(mon, 'photos')['last']['source'] == 'ping'


def test_a_degraded_backend_is_a_warning_then_a_recovery(mon):
    two = {'http': [{'name': 'svc@file', 'loadBalancer': {'healthCheck': {'path': '/'}}, 'serverStatus': {'a': 'UP', 'b': 'DOWN'}}]}
    raised = rh.check(_host([_app('photos')], two), now=0, probe=_Probe(), settings=ON)
    assert [(t, m) for t, m, _c in raised] == [('warning', 'Route photos backend is degraded, 1 of 2 servers up')]

    healed = {'http': [{'name': 'svc@file', 'loadBalancer': {'healthCheck': {'path': '/'}}, 'serverStatus': {'a': 'UP', 'b': 'UP'}}]}
    raised = rh.check(_host([_app('photos')], healed), now=300, probe=_Probe(), settings=ON)
    assert [(t, m) for t, m, _c in raised] == [('success', 'Route photos is reachable again')]


def test_the_check_waits_for_its_own_interval(mon):
    probe = _Probe()
    rh.check(_host([_app('photos')]), now=0, probe=probe, settings=ON)
    rh.check(_host([_app('photos')]), now=100, probe=probe, settings=ON)
    assert len(probe.calls) == 1, 'a second run inside the interval must not ping again'
    rh.check(_host([_app('photos')]), now=300, probe=probe, settings=ON)
    assert len(probe.calls) == 2


def test_turning_the_check_off_stops_pinging_and_says_so(mon):
    probe = _Probe()
    off   = dict(ON, route_check_enabled=False)
    assert rh.check(_host([_app('photos')]), now=0, probe=probe, settings=off) == []
    assert probe.calls == []
    mon._write_state()
    snap = rh.snapshot('host', settings=off)
    assert snap['enabled'] is False and snap['routes'] == {}


def test_agent_messages_carry_the_agent_name(mon, monkeypatch):
    agent = {'id': 'a1', 'name': 'VPS One', 'url': 'http://agent'}
    monkeypatch.setattr(mon, '_agent_servers', lambda: [('a1', 'VPS One', agent)])
    src = lambda: [('a1', 'VPS One', [_app('photos')], {'http': []})]
    rh.check(src, now=0, probe=_Probe(ok=False), settings=ON)
    raised = rh.check(src, now=300, probe=_Probe(ok=False), settings=ON)
    assert raised[0][1].startswith('VPS One: Route photos is unreachable')
    mon._write_state()
    assert 'photos' in rh.snapshot('a1', settings=ON)['routes']
    assert rh.snapshot('host', settings=ON)['routes'] == {}, 'agent results must not leak into the host view'


def test_a_route_that_disappears_is_forgotten(mon):
    rh.check(_host([_app('photos')]), now=0, probe=_Probe(), settings=ON)
    assert _state(mon, 'photos')
    rh.check(_host([]), now=300, probe=_Probe(), settings=ON)
    assert _state(mon, 'photos') is None


def test_only_enabled_http_routes_with_a_real_host_are_checked(mon):
    probe = _Probe()
    apps  = [_app('photos'),
             _app('paused', enabled=False),
             _app('wild', host='*.example.com'),
             _app('tmpl', host='{sub}.example.com'),
             _app('db', proto='tcp'),
             _app('me', host='tm.example.com')]
    settings = dict(ON, self_route={'domain': 'tm.example.com'})
    rh.check(_host(apps), now=0, probe=probe, settings=settings)
    assert [u for u, _f in probe.calls] == ['https://app.example.com']
    me = _state(mon, 'me')
    assert me['state'] == 'up' and me['last']['self'] is True, 'our own route is not pinged but must not read as unchecked'
    assert _state(mon, 'paused') is None and _state(mon, 'wild') is None
    mon._write_state()
    assert rh.snapshot('host', settings=settings)['routes']['me']['self'] is True


def test_a_dashboard_link_makes_a_wildcard_route_checkable(mon):
    probe = _Probe()
    apps  = [_app('wild', host='*.example.com'), _app('plain'), _app('off')]
    links = {'wild': {'url': 'https://photos.example.com/'}, 'plain': {'url': 'https://elsewhere.example.com'},
             'off': {'url': 'https://nope.example.com', 'link_disabled': True}}
    rh.check(_host(apps), now=0, probe=probe, settings=ON, overrides_for=lambda server: links)
    assert sorted(u for u, _f in probe.calls) == ['https://app.example.com', 'https://elsewhere.example.com', 'https://photos.example.com/'], probe.calls
    assert _state(mon, 'wild')['state'] == 'up', 'a wildcard route with a link set on the dashboard must be checked at that link'


def test_a_dashboard_link_to_ourselves_reads_as_self(mon):
    probe = _Probe()
    settings = dict(ON, self_route={'domain': 'tm.example.com'})
    rh.check(_host([_app('wild', host='*.example.com')]), now=0, probe=probe, settings=settings,
             overrides_for=lambda server: {'wild': {'url': 'https://tm.example.com/dashboard'}})
    assert probe.calls == [] and _state(mon, 'wild')['last']['self'] is True


def _multi(name='photos', servers=('http://10.0.0.5:80', 'http://10.0.0.22:80')):
    app = _app(name)
    app['servers'] = list(servers)
    return app


def test_a_dead_server_in_a_pool_reads_as_degraded_without_a_health_check(mon):
    from core import reachability
    states = {'http://10.0.0.5:80': 'up', 'http://10.0.0.22:80': 'down'}
    saved  = reachability.backend_state
    reachability.backend_state = lambda u: states[u]
    probe  = _Probe()
    try:
        raised = rh.check(_host([_multi()]), now=0, probe=probe, settings=ON)
    finally:
        reachability.backend_state = saved
    assert probe.calls == [], 'when every server can be reached directly, the proxy is not asked'
    assert [(t, m) for t, m, _c in raised] == [('warning', 'Route photos backend is degraded, 1 of 2 servers up (http://10.0.0.22:80)')]
    st = _state(mon, 'photos')
    assert st['state'] == 'degraded' and st['last']['source'] == 'servers' and st['last']['down_servers'] == ['http://10.0.0.22:80']


def test_a_pool_traefik_manager_cannot_reach_falls_back_to_the_proxy(mon):
    from core import reachability
    saved = reachability.backend_state
    reachability.backend_state = lambda u: 'unknown' if u.endswith(':80') else 'up'
    probe = _Probe()
    try:
        rh.check(_host([_multi()]), now=0, probe=probe, settings=ON)
    finally:
        reachability.backend_state = saved
    assert len(probe.calls) == 1, 'a pool with an unreachable member is judged through the proxy, not guessed'
    assert _state(mon, 'photos')['last']['source'] == 'ping'


def test_a_single_server_is_never_probed_directly(mon):
    from core import reachability
    saved = reachability.backend_state
    calls = []
    reachability.backend_state = lambda u: calls.append(u) or 'up'
    try:
        rh.check(_host([_app('photos')]), now=0, probe=_Probe(), settings=ON)
    finally:
        reachability.backend_state = saved
    assert calls == []


def test_the_ping_uses_the_scheme_the_route_serves_and_the_backend_as_fallback(mon):
    probe = _Probe()
    rh.check(_host([_app('plain', tls=False, target='http://10.0.0.9:8080')]), now=0, probe=probe, settings=ON)
    assert probe.calls == [('http://app.example.com', 'http://10.0.0.9:8080')]


def test_the_snapshot_exposes_what_the_card_needs(mon):
    rh.check(_host([_app('photos')]), now=0, probe=_Probe(ok=False), settings=ON)
    mon._write_state()
    snap = rh.snapshot('host', settings=ON)
    entry = snap['routes']['photos']
    assert entry['state'] == 'pending' and entry['pending'] is True
    assert entry['source'] == 'ping' and entry['status_code'] == 502 and entry['at'] == 0
    assert snap['interval'] == 300 and snap['checked_at'] == 0


def test_health_endpoint_reads_the_last_pass(client, mon):
    rh.check(_host([_app('photos')]), now=50, probe=_Probe(), settings=ON)
    mon._write_state()
    data = client.get('/api/routes/health', headers=HDR).get_json()
    assert data['enabled'] is True
    assert data['routes']['photos']['state'] == 'up'
    assert client.get('/api/routes/health?agent_id=nope', headers=HDR).status_code == 404


def test_settings_endpoint_saves_toggle_and_interval(client, app_module):
    r = client.post('/api/settings/route-health', json={'enabled': False, 'interval': 900}, headers=HDR)
    assert r.status_code == 200, r.get_json()
    s = app_module.load_settings()
    assert s['route_check_enabled'] is False and s['route_check_interval'] == 900

    bad = client.post('/api/settings/route-health', json={'interval': 42}, headers=HDR)
    assert bad.status_code == 400
    assert app_module.load_settings()['route_check_interval'] == 900, 'a rejected interval must not be saved'

    shown = client.get('/api/settings', headers=HDR).get_json()
    assert shown['route_check_enabled'] is False and shown['route_check_interval'] == 900


@pytest.mark.parametrize('body', [[1], ['enabled'], 'x', 5, True])
def test_settings_endpoint_refuses_a_body_that_is_not_an_object(client, app_module, body):
    before = app_module.load_settings()
    r = client.post('/api/settings/route-health', json=body, headers=HDR)
    assert r.status_code == 400
    assert r.get_json() == {'error': 'Invalid request body'}
    after = app_module.load_settings()
    assert after['route_check_enabled'] == before['route_check_enabled']
    assert after['route_check_interval'] == before['route_check_interval']


def test_the_check_is_registered_with_the_monitor(app_module):
    from core import monitor
    names = [name for name, _i, _fn in monitor._checks]
    assert 'routes' in names


def test_a_negated_host_is_not_the_host_we_check(mon):
    from core import config as cfg
    assert cfg.rule_hosts('Host(`a.example.com`) && !Host(`b.example.com`)') == ['a.example.com']
    assert cfg.rule_hosts('!Host(`b.example.com`) && Host(`a.example.com`)') == ['a.example.com']
    assert cfg.rule_hosts('! Host(`b.example.com`)') == []
    assert cfg.rule_hosts('Host(`a.example.com`) || Host(`c.example.com`)') == ['a.example.com', 'c.example.com']
    probe = _Probe()
    app = dict(_app('x'), rule='!Host(`nope.example.com`) && Host(`real.example.com`)')
    rh.check(_host([app]), now=0, probe=probe, settings=ON)
    assert [u for u, _f in probe.calls] == ['https://real.example.com'], probe.calls


def _many(count, prefix='r'):
    return [_app(f'{prefix}{i:02d}', host=f'{prefix}{i:02d}.example.com') for i in range(count)]


def test_many_routes_going_down_together_raise_one_summary(mon):
    apps = _many(20)
    rh.check(_host(apps), now=0, probe=_Probe(ok=False), settings=ON)
    raised = rh.check(_host(apps), now=300, probe=_Probe(ok=False), settings=ON)
    assert [(t, c) for t, _m, c in raised] == [('error', 'traefik')], raised
    assert raised[0][1] == ('20 routes are unreachable: r00, r01, r02 and 17 more, '
                            'check that Traefik Manager can reach them')
    assert all(_state(mon, a['id'])['state'] == 'down' for a in apps)


def test_a_few_routes_going_down_are_still_reported_one_by_one(mon):
    apps = _many(rh.ROUTE_EVENT_MAX)
    rh.check(_host(apps), now=0, probe=_Probe(ok=False), settings=ON)
    raised = rh.check(_host(apps), now=300, probe=_Probe(ok=False), settings=ON)
    assert len(raised) == rh.ROUTE_EVENT_MAX
    assert raised[0][1] == 'Route r00 is unreachable (The proxy answered 502, the backend is not reachable)'


def test_mass_recovery_is_one_summary_and_only_once(mon):
    apps = _many(8)
    rh.check(_host(apps), now=0, probe=_Probe(ok=False), settings=ON)
    rh.check(_host(apps), now=300, probe=_Probe(ok=False), settings=ON)
    back = rh.check(_host(apps), now=600, probe=_Probe(ok=True), settings=ON)
    assert [(t, m) for t, m, _c in back] == [('success', '8 routes are reachable again: r00, r01, r02 and 5 more')]
    assert rh.check(_host(apps), now=900, probe=_Probe(ok=True), settings=ON) == []


def test_summaries_are_per_server(mon, monkeypatch):
    monkeypatch.setattr(mon, '_agent_servers', lambda: [('a1', 'VPS One', {'id': 'a1', 'name': 'VPS One'})])
    host_apps, agent_apps = _many(7, 'h'), _many(6, 'a')
    sources = lambda: [('host', '', host_apps, {'http': []}), ('a1', 'VPS One', agent_apps, {'http': []})]
    rh.check(sources, now=0, probe=_Probe(ok=False), settings=ON)
    raised = rh.check(sources, now=300, probe=_Probe(ok=False), settings=ON)
    assert [m.split(':')[0] for _t, m, _c in raised] == ['7 routes are unreachable', 'VPS One'], raised
    assert raised[1][1].startswith('VPS One: 6 routes are unreachable: a00, a01, a02 and 3 more')


def test_the_reachability_hint_needs_every_checked_route_down(mon):
    down, up = _many(6, 'd'), _many(2, 'u')

    class _Mixed(_Probe):
        def __call__(self, url, fallback=''):
            self.ok = not url.startswith('https://d')
            return super().__call__(url, fallback)

    rh.check(_host(down + up), now=0, probe=_Mixed(), settings=ON)
    raised = rh.check(_host(down + up), now=300, probe=_Mixed(), settings=ON)
    assert [m for _t, m, _c in raised] == ['6 routes are unreachable: d00, d01, d02 and 3 more']


def test_route_messages_keep_their_spec_and_render_in_german(mon):
    from core import i18n
    from core import reachability as reach

    note = reach.redirect_reason('auth.example.com', ('error', i18n.lazy_gettext('Timeout')))

    def probe(url, fallback=''):
        return {'ok': False, 'latency_ms': 8, 'status_code': 502,
                'error': i18n.lazy_gettext('The proxy answered %(code)s, the backend is not reachable', code=502),
                'note': note}

    rh.check(_host([_app('photos')]), now=0, probe=probe, settings=ON)
    raised = rh.check(_host([_app('photos')]), now=300, probe=probe, settings=ON)
    msg = raised[0][1]
    assert isinstance(msg, i18n.Message)
    de = NullTranslations()
    assert i18n.render(msg.spec, de) == 'Route photos is unreachable (The proxy answered 502, the backend is not reachable)'
    assert i18n.render(note.spec, de) == ('The proxy redirected to auth.example.com before reaching the backend, and the '
                                          'backend could not be reached from Traefik Manager (Timeout)')
    mon._write_state()
    with open(mon._state_path()) as fh:
        stored = json.load(fh)
    last = next(iter(stored[rh.SECTION].values()))['last']
    assert last['error'] == json.loads(json.dumps(last['error'])) and i18n.is_spec(last['error'])
    shown = rh.snapshot('host', settings=ON)['routes']['photos']
    assert isinstance(shown['error'], i18n.Message) and shown['error'].spec == last['error']
    assert shown['note'] == note and shown['note'].spec == note.spec


def test_monitor_messages_render_in_german_with_the_server_prefix(mon):
    from core import i18n
    _t, msg, _c = mon._cert_alert('VPS One', 'a.example.com', 'le', 1)
    assert msg == 'VPS One: Certificate for a.example.com (le) expires in 1 day'
    de = NullTranslations()
    assert i18n.render(msg.spec, de) == 'VPS One: Certificate for a.example.com (le) expires in 1 day'
    assert json.loads(json.dumps(msg.spec)) == msg.spec


def test_the_monitor_hands_the_message_with_its_spec_to_the_bell(mon, monkeypatch):
    from core import i18n
    sent = []
    monkeypatch.setattr(mon.notifications, 'add_notification',
                        lambda type_, msg, category='config', webhook=True: sent.append(msg))
    monkeypatch.setattr(mon, '_checks', [('t', 1, lambda: [('error', mon._server_msg('VPS One', i18n.lazy_gettext(
        'Traefik API is unreachable')), 'traefik')])])
    mon.run_checks_once(force=True)
    assert sent == ['VPS One: Traefik API is unreachable']
    assert sent[0].spec == {'id': '%(server)s: %(message)s',
                            'params': {'server': 'VPS One', 'message': {'id': 'Traefik API is unreachable'}}}


def test_traefiks_own_routers_are_handed_to_the_check(app_module, monkeypatch):
    from core import traefik as traefik_mod
    ping = {'name': 'ping@internal', 'provider': 'internal', 'rule': 'PathPrefix(`/ping`)',
            'service': 'ping@internal', 'entryPoints': ['traefik'], 'status': 'enabled'}
    monkeypatch.setattr(traefik_mod, '_fetch_traefik_routers_and_services',
                        lambda complete=None: ({'http': [ping]}, {}))
    monkeypatch.setattr(app_module, 'traefik_api_get_all', lambda path: [])
    ids = [a['id'] for _server, _name, apps, _svcs in app_module._route_health_sources() for a in apps]
    assert 'ping@internal' in ids, 'an internal router with a dashboard link must be checked, not left grey: %r' % ids
