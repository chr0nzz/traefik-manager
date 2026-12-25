import os

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def test_setup_page_sends_the_token():
    with open(os.path.join(ROOT, 'internal', 'pages', 'templates', 'login.html'), encoding='utf-8') as fh:
        src = fh.read()
    for address in ('api_setup_test_connection', 'setup_test_crowdsec', 'setup_test_git'):
        i = src.index('$.URLFor "%s"' % address)
        assert "'X-CSRF-Token': '{{$.CSRFToken}}'" in src[i:i + 300], address
