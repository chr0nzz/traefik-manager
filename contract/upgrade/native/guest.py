import http.server
import json
import ssl
import sys
import time

import urllib3

sys.path.insert(0, '/lab')
import generate


def hub():
    class Files(http.server.SimpleHTTPRequestHandler):
        def __init__(self, *args):
            super().__init__(*args, directory='/lab/www')

    server = http.server.ThreadingHTTPServer(('127.0.0.1', 443), Files)
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain('/lab/hub.pem', '/lab/hub.key')
    server.socket = context.wrap_socket(server.socket, server_side=True)
    server.serve_forever()


def setup(base, password):
    driver = generate.Driver(base)
    secret = generate.drive(driver, [password])
    bad = [s for s in driver.steps if not s['status'] or s['status'] >= 400]
    print(json.dumps({'secret': secret, 'failed': bad}))


def look(base, password, secret):
    urllib3.disable_warnings()
    driver = generate.Driver(base)
    driver.s.verify = False
    for _ in range(15):
        driver.token('/login')
        answer = driver.form('login', '/login', {'password': password})
        if secret and answer is not None and answer.headers.get('Location', '').endswith('/login/otp'):
            driver.token('/login/otp')
            answer = driver.form('code', '/login/otp', {'code': generate.totp(secret)})
        if answer is None or answer.status_code != 429:
            break
        time.sleep(5)
    signed_in = answer is not None and answer.status_code == 302 and '/login' not in answer.headers.get('Location', '/login')
    seen = {'signed_in': signed_in, 'steps': driver.steps}
    if signed_in:
        for name, path in (('routes', '/api/routes'), ('settings', '/api/settings')):
            seen[name] = driver.s.get(driver.base + path, timeout=20).json()
    print(json.dumps(seen))


if __name__ == '__main__':
    {'hub': hub, 'setup': setup, 'look': look}[sys.argv[1]](*sys.argv[2:])
