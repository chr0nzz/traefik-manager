import glob
import os
import re


ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

RUNTIME_SUPPLIED = {'HOSTNAME', 'PATH', 'HOME', 'TM_APP_DIR', 'TM_ROLE', 'NOTIFY_SOCKET'}
READ_BY_A_LIBRARY = {'GIT_SSH', 'GIT_SSH_COMMAND', 'GIT_CONFIG_COUNT', 'NO_PROXY', 'CURL_CA_BUNDLE', 'SSL_CERT_FILE'}
AGENT_NAMES_NOT_TO_SET = {'TM_ROLE'}
AGENT_DOCKER_TLS = {'DOCKER_TLS_VERIFY', 'DOCKER_CERT_PATH'}
HOST_READS = r'(?:[Gg]etenv|[Ll]ookup|[Ee]nv\w*|failureLimit)\((?:[\w.]+\()?"([A-Z][A-Z0-9_]+)"'


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def _documented(path):
    return set(re.findall(r'^#?\s*([A-Z][A-Z0-9_]*)=', _read(path), re.M))


def _host_sources():
    for path in glob.glob(os.path.join(ROOT, 'internal', '**', '*.go'), recursive=True):
        parts = os.path.relpath(path, ROOT).split(os.sep)
        if not path.endswith('_test.go') and 'testdata' not in parts and parts[1] not in ('agentrole', 'agentcfg', 'viewtest', 'pagecorpus', 'localetest'):
            yield _read(path)


def _host_env_vars():
    found = {name for src in _host_sources() for name in re.findall(HOST_READS, src) if not name.endswith('_')}
    assert len(found) > 45
    return found - RUNTIME_SUPPLIED


def _agent_env_vars():
    src = _read('internal', 'agentrole', 'config.go')
    found = set(re.findall(r'\be(?:\.\w+\(|\[)"([A-Z][A-Z0-9_]*)"', src)) - AGENT_NAMES_NOT_TO_SET
    assert len(found) > 35
    return found | AGENT_DOCKER_TLS


def test_every_host_variable_is_in_the_env_example():
    missing = sorted(_host_env_vars() - _documented('.env.example') - READ_BY_A_LIBRARY)
    assert not missing, f'.env.example does not mention {missing}'


def test_every_agent_variable_is_in_the_agent_env_example():
    missing = sorted(_agent_env_vars() - _documented('.env.agent.example'))
    assert not missing, f'.env.agent.example does not mention {missing}'


def test_the_env_examples_invent_nothing():
    written = {name for src in _host_sources() for name in re.findall(r'"([A-Z][A-Z0-9_]+)"', src)}
    for path, actual in (('.env.example', written - {'WEB_CONCURRENCY'}),
                         ('.env.agent.example', _agent_env_vars())):
        extra = sorted(_documented(path) - actual)
        assert not extra, f'{path} documents {extra}, which nothing reads'


def test_the_reference_does_not_promise_an_empty_allowlist_admits_everyone():
    page = _read('docs', 'manager-yml.md')
    block = page[page.index('### `oidc_allowed_emails`'):page.index('### `oidc_allowed_groups`')]
    assert 'denies all OIDC logins' in block, (
        'leaving both allow-lists empty denies every login; '
        'the reference must not say the opposite')
