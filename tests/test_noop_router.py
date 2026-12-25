

def test_the_route_form_offers_noop_for_http_only():
    import os
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    js = open(os.path.join(root, 'static', 'js', 'routes.js'), encoding='utf-8').read()
    body = js[js.index('async function _populateServiceRefSelect'):js.index('function _updateRefTarget')]
    assert "proto === 'http'" in body and 'noop@internal' in body, \
        'noop is HTTP only in Traefik, so the option must be gated on protocol'


def _js(name):
    import os
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    return open(os.path.join(root, 'static', 'js', name), encoding='utf-8').read()


def test_the_picker_offers_every_providers_services():
    js = _js('routes.js')
    body = js[js.index('async function _populateServiceRefSelect'):js.index('function _updateRefTarget')]
    assert 'This config' in body, 'your own services must stay grouped and first'
    assert '(read only)' in body, 'a service from a provider is not editable here and should say so'
    assert 'noop@internal' in body and "proto === 'http'" in body, \
        'noop is HTTP only and must be offered even when the Traefik API is down'
    ensure = js[js.index('async function _ensureServicesList'):js.index('async function _populateServiceRefSelect')]
    assert "agentFetch('/api/traefik/services')" in ensure, \
        'the live list is what carries services from other providers, same as middlewares'
    assert "sv.provider !== 'file'" in ensure, 'file services already come from the config, do not list them twice'


def test_a_route_refresh_does_not_wipe_the_provider_services():
    js = _js('routes.js')
    at = js.index('if (data.services)')
    block = js[at:at + 400]
    assert '.live' in block, \
        'refreshRoutes overwriting the cache with the file only shape drops every provider service from the picker'


def test_the_service_list_follows_the_selected_agent():
    js = _js('routes.js')
    ensure = js[js.index('async function _ensureServicesList'):js.index('async function _populateServiceRefSelect')]
    assert "agentFetch(" in ensure, 'the live list must come from the agent that is selected'
    assert "_activeAgent ? '/api/agents/'" in ensure, 'the config list must come from that agent too'
    assert 'window._tmServices = null' in js, 'switching context has to drop the cache'


def test_the_internal_provider_uses_one_icon_and_opens_its_own_tab():
    dash = _js('dashboard.js')
    line = [ln for ln in dash.splitlines() if ln.strip().startswith('internal:')][0]
    assert "tab: 'internal'" in line, 'the provider chip should open the Internal tab, not the live view'
    assert 'ph-gear-six' not in line, 'a gear reads as settings, and settings already own that icon'
    icon = 'ph-traffic-signal'
    assert icon in line
    for name in ('core.js', 'tab-internal.js'):
        assert icon in _js(name), '%s uses a different icon for the same thing' % name
