import os




def test_the_banner_element_sits_outside_any_tab():
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    with open(os.path.join(root, 'internal/pages/templates', 'index.html'), encoding='utf-8') as fh:
        html = fh.read()
    assert html.count('id="storageBanner"') == 1
    before = html.split('id="storageBanner"')[0]
    assert '<main' in before, 'the banner must be inside main so it shows on every tab'
    assert "include 'tabs/" not in before, 'the banner must not live inside one tab'


def test_the_banner_is_refreshed_on_load():
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    with open(os.path.join(root, 'static', 'js', 'init.js'), encoding='utf-8') as fh:
        js = fh.read()
    assert 'refreshStorageBanner()' in js
    assert 'setInterval(refreshStorageBanner' in js


def test_the_static_config_banner_is_beside_the_sidebar():
    here = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    with open(os.path.join(here, 'internal', 'pages', 'templates', 'index.html'), encoding='utf-8') as fh:
        page = fh.read()
    assert page.count('id="staticSetupBanner"') == 1
    assert page.index('<main') < page.index('id="staticSetupBanner"') < page.index('</main>')
