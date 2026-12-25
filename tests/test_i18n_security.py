



def test_the_shim_never_writes_html(tmp_path):
    import os
    src = open(os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), 'static', 'js', 'i18n.js')).read()
    assert 'innerHTML' not in src and 'insertAdjacentHTML' not in src and 'document.write' not in src
    assert 'eval(' not in src and 'new Function' not in src
