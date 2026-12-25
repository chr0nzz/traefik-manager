


def test_the_client_sends_the_agent_id_rather_than_proxying():
    import os
    import re
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    src = open(os.path.join(root, 'static', 'js', 'services.js'), encoding='utf-8').read()

    for call in re.findall(r"agentFetch\('/api/services[^']*'", src):
        raise AssertionError(
            'service authoring must go to the Host with an agent_id, not proxy to the '
            'agent, which has no such endpoint: %s' % call)

    save = src[src.index("fetch('/api/services'"):][:600]
    assert 'agent_id' in save, 'the save body must carry the selected agent'
    assert '_csrfHeaders()' in save, 'the save lost its CSRF header when it left agentFetch'

    for name in ('_setServiceOwnership', '_sendServiceDelete'):
        body = re.search(r'async function ' + name + r'\(.*?\n\}', src, re.S).group(0)
        assert '_svcApiPath(' in body, '%s must pass the agent id' % name
        assert '_csrfHeaders()' in body, '%s lost its CSRF header' % name


def test_the_client_lists_services_through_the_host():
    import os
    import re
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    src = open(os.path.join(root, 'static', 'js', 'services.js'), encoding='utf-8').read()
    assert "agentFetch('/api/traefik/services')" not in src, (
        'proxying the list to the agent loses ownership, since the ledger lives on the Host')
    assert re.search(r"fetch\(_svcApiPath\('/api/traefik/services'\)", src), \
        'the list must be fetched from the Host with the agent id'
