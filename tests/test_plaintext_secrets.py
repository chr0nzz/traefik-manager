import os

OIDC_ENV_VARS = (
    'OIDC_ENABLED', 'OIDC_PROVIDER_URL', 'OIDC_CLIENT_ID', 'OIDC_CLIENT_SECRET',
    'OIDC_DISPLAY_NAME', 'OIDC_ALLOWED_EMAILS', 'OIDC_ALLOWED_GROUPS',
    'OIDC_GROUPS_CLAIM', 'OIDC_ALLOW_ANY_AUTHENTICATED', 'OIDC_AUTO_LOGIN',
)


ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def test_the_docs_list_every_oidc_variable():
    docs = _read('docs', 'env-vars.md')
    for name in OIDC_ENV_VARS:
        assert '`%s`' % name in docs, f'{name} is undocumented'


def test_the_docs_explain_hand_written_secrets():
    assert 'Hand-written secrets' in _read('docs', 'manager-yml.md')
