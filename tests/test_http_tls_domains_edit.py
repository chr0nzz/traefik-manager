



def test_the_form_sends_where_a_clone_came_from():
    import os
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    html = open(os.path.join(root, 'internal/pages/templates/modals/route_modal.html'), encoding='utf-8').read()
    js = open(os.path.join(root, 'static/js/routes.js'), encoding='utf-8').read()
    assert 'name="cloneOf" id="cloneOf"' in html
    clone = js[js.index('async function cloneRoute('):js.index('let _routeMenuCard')]
    assert 'name="cloneOfFile" id="cloneOfFile"' in html
    assert "getElementById('cloneOf').value = app.id" in clone
    assert "getElementById('cloneOfFile').value = app.configFile || ''" in clone
    assert clone.index('_resetRouteForm()') < clone.index("getElementById('cloneOfFile')")
    assert clone.index('_resetRouteForm()') < clone.index("getElementById('cloneOf')")
    for name in ('function _resetRouteForm(', 'async function handleEdit('):
        body = js[js.index(name):]
        body = body[:body.index('\n}\n')]
        assert "getElementById('cloneOf').value = ''" in body, name
        assert "getElementById('cloneOfFile').value = ''" in body, name
