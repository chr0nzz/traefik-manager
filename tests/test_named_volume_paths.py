import os

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def test_the_docker_docs_show_the_named_volume_shape():
    docs = _read('docs', 'docker.md')
    assert 'Named volumes' in docs, \
        'people read the bind-mount example and assume the paths are fixed'
    assert 'ACME_JSON_PATH: /traefik-certs/acme.json' in docs
    assert 'ACCESS_LOG_PATH: /traefik-logs/access.log' in docs


def test_both_path_variables_document_the_named_volume_case():
    env = _read('docs', 'env-vars.md')
    for marker in ('traefik_certs:/traefik-certs:ro', 'traefik_logs:/traefik-logs:ro'):
        assert marker in env, f'missing {marker}'
