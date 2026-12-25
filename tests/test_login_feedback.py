import os

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def test_the_login_page_shows_flashed_errors():
    assert 'range $flash := $.Flashes' in _read('internal/pages/templates', 'login.html'), (
        'every OIDC failure leaves a message; without this the page reloads with no reason shown')
