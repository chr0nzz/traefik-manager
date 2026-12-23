import http.server
import threading

import pytest

import core.agents_store as store
from tests.conftest import tm

HDR = {'X-CSRF-Token': 'testtoken'}
JSON = 'application/json'


class _Agent(http.server.BaseHTTPRequestHandler):
    answer = (200, {}, b'{}')

    def _send(self):
        self.rfile.read(int(self.headers.get('Content-Length') or 0))
        status, headers, body = type(self).answer
        self.send_response(status)
        for key, value in headers.items():
            self.send_header(key, value)
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    do_GET = do_POST = do_PUT = do_DELETE = do_PATCH = _send

    def log_message(self, *args):
        pass


@pytest.fixture(scope='module')
def server():
    srv = http.server.ThreadingHTTPServer(('127.0.0.1', 0), _Agent)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    yield srv
    srv.shutdown()
    srv.server_close()


@pytest.fixture
def ask(server, client):
    tm.limiter.reset()
    store.save_agents_file([{'id': 'a1', 'name': 'alpha', 'url': f'http://127.0.0.1:{server.server_port}', 'api_key': 'k'}])

    def send(status, headers, body, method='get', path='traefik/routers', **kw):
        _Agent.answer = (status, headers, body)
        return getattr(client, method)(f'/api/agents/proxy/a1/{path}', headers={**HDR, **kw})
    yield send
    store.save_agents_file([])


@pytest.mark.parametrize('method', ['get', 'post', 'put', 'delete', 'patch'])
@pytest.mark.parametrize('kind', ['text/html', 'text/html; charset=utf-8', 'image/svg+xml', 'application/xhtml+xml',
                                  'text/plain', 'application/javascript', 'application/json, text/html', None])
def test_an_answer_that_is_not_json_becomes_an_error(ask, method, kind):
    res = ask(200, {'Content-Type': kind} if kind else {}, b'<h1>page</h1>', method)
    assert res.status_code == 502
    assert res.mimetype == JSON
    assert b'<h1>' not in res.data
    assert res.get_json() == {'ok': False, 'error': 'the agent answered HTTP 200'}


@pytest.mark.parametrize('status', [400, 401, 404, 413, 502, 503])
def test_an_error_page_in_front_of_the_agent_keeps_its_status(ask, status):
    res = ask(status, {'Content-Type': 'text/html'}, b'<html>Bad Gateway</html>')
    assert res.status_code == status
    assert res.get_json() == {'ok': False, 'error': f'the agent answered HTTP {status}'}


@pytest.mark.parametrize('kind', [JSON, 'application/json; charset=utf-8', 'APPLICATION/JSON', 'application/problem+json',
                                  'text/plain; charset=utf-8', None])
@pytest.mark.parametrize('status', [200, 201, 409, 500])
def test_a_json_answer_comes_back_unchanged(ask, kind, status):
    body = b'{"error": "<b>x</b>",  "n": [1, null]}\n'
    res = ask(status, {'Content-Type': kind} if kind else {}, body)
    assert (res.status_code, res.headers['Content-Type'], res.data) == (status, JSON, body)


@pytest.mark.parametrize('kind', [JSON, 'Application/JSON; charset=utf-8'])
def test_a_text_the_agent_relays_as_json_is_not_changed(ask, kind):
    res = ask(404, {'Content-Type': kind}, b'404 page not found\n')
    assert (res.status_code, res.headers['Content-Type'], res.data) == (404, JSON, b'404 page not found\n')


def test_every_answer_asks_the_browser_not_to_guess_the_type(ask):
    for answer in ((200, {'Content-Type': JSON}, b'{}'), (200, {'Content-Type': 'text/html'}, b'x')):
        assert ask(*answer).headers.getlist('X-Content-Type-Options') == ['nosniff']


@pytest.mark.parametrize('answer', [(204, {}, b''), (200, {'Content-Type': JSON}, b''), (404, {'Content-Type': 'text/plain'}, b'')])
def test_an_answer_without_a_body_keeps_its_status(ask, answer):
    res = ask(*answer, method='delete')
    assert (res.status_code, res.data) == (answer[0], b'')


def test_only_the_headers_the_clients_read_are_passed(ask):
    wanted = {'X-CS-Stale': 'lapi down', 'X-CS-Alert-Limit': '50', 'X-CS-Alert-Capped': '1'}
    other = {'X-Accel-Redirect': '/x', 'X-Accel-Buffering': 'no', 'X-Sendfile': '/x', 'Location': '/x',
             'Refresh': '0;url=/x', 'Content-Security-Policy': 'default-src *', 'Access-Control-Allow-Origin': '*',
             'X-Frame-Options': 'ALLOWALL', 'X-Other': '1', 'Link': '</x>; rel=preload', 'Cache-Control': 'public',
             'Content-Disposition': 'inline', 'Clear-Site-Data': '"*"', 'Service-Worker-Allowed': '/'}
    plain = ask(200, {'Content-Type': JSON}, b'{}')
    res = ask(200, {'Content-Type': JSON, **wanted, **other, 'Set-Cookie': 'agent=1'}, b'{}')
    assert {k: res.headers.get(k) for k in wanted} == wanted
    assert {k: res.headers.getlist(k) for k in other} == {k: plain.headers.getlist(k) for k in other}
    assert 'agent=1' not in str(res.headers)
    assert set(res.headers.keys()) - set(plain.headers.keys()) == set(wanted)


def test_error_texts_of_the_agent_are_still_translated(ask):
    res = ask(404, {'Content-Type': 'application/json; charset=utf-8'},
              b'{"error": "not found", "code": "not_found", "ok": false}', **{'Accept-Language': 'de'})
    assert res.status_code == 404
    assert res.get_json()['code'] == 'not_found'
