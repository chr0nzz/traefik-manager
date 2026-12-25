import json
import os
import sys
from urllib.parse import urlparse

OUT = os.path.join(os.path.dirname(os.path.abspath(__file__)), 'vectors.json')

URLS = [
    '', 'x', 'http://a', 'HTTPS://Example.COM:8443/p?q=1#f', 'https://discord.com/api/webhooks/1/abc',
    ' \x01https://h/p', 'https://h\t/p', 'ht\ntp://h', 'mailto:me@x', 'a:b', '1http://h', 'h+t-t.p://H',
    'http//h', '//h/p', '/p?x#y', 'http:///p', 'http://u:p@h:1/x', 'http://u@[::1]:80/x', 'http://[::1',
    'http://::1]', 'http://[1.2.3.4]/', 'http://[fe80::1%25eth0]/', 'http://[fe80::1%eth0]:5/', 'http://[v1.x]/',
    'http://[vz.x]/', 'http://a[::1]/', 'http://[::1]x/', 'http://[::1]:x/', 'http://h:', 'http://h:65535',
    'http://h:65536', 'http://h:-1', 'http://h:٣', 'http://h:08', 'http://ＥＸＡＭＰＬＥ.com/', 'http://a℀b/',
    'http://exa\u2100mple/', 'http://İSTANBUL/', 'http://h?x', 'http://h#x', 'http://h;p/a;b', 'ntfy://topic',
    'https://user:pa%40ss@host/x', 'http://[::ffff:1.2.3.4]/', 'http://[01::]/', 'http://[::1%]/',
]


def one(url):
    try:
        p = urlparse(url)
    except ValueError:
        return {'url': url, 'error': True}
    out = {'url': url, 'error': False, 'scheme': p.scheme, 'netloc': p.netloc}
    out['hostname'] = p.hostname
    try:
        out['port'] = p.port
        out['port_error'] = False
    except ValueError:
        out['port'] = None
        out['port_error'] = True
    return out


def build():
    return json.dumps([one(u) for u in URLS], ensure_ascii=False, indent=1) + '\n'


if __name__ == '__main__':
    text = build()
    if '--check' in sys.argv:
        with open(OUT, encoding='utf-8') as fh:
            sys.exit(0 if fh.read() == text else 1)
    with open(OUT, 'w', encoding='utf-8') as fh:
        fh.write(text)
