import re


AGENT_FIELDS = {'up', 'configured', 'path', 'restart_method', 'traefik_container', 'proxy_too_open', 'restart_error'}


def _agent_fields():
    src = open('internal/agentrole/restart.go', encoding='utf-8').read()
    body = src.split('func (s *restart) status(')[1].split('\n}\n')[0]
    return set(re.findall(r'"(\w+)":', body))


def test_host_and_agent_static_status_share_one_shape():
    assert _agent_fields() == AGENT_FIELDS
