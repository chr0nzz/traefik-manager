import copy
import random

H = "http:\n  routers:\n"

CONFIGS = {
    "basic": H + "    web:\n      rule: Host(`a.example.com`)\n      service: web\n      entryPoints: [websecure]\n"
             "      tls:\n        certResolver: le\n  services:\n    web:\n      loadBalancer:\n        servers:\n"
             "          - url: http://10.0.0.1:80\n",
    "multi-backend": H + "    app:\n      rule: Host(`app`)\n      service: app\n  services:\n    app:\n      loadBalancer:\n"
                     "        servers:\n          - url: http://a:1\n          - url: http://b:2\n          - {}\n          - url: ''\n"
                     "        sticky:\n          cookie:\n            name: s\n            secure: true\n"
                     "        healthCheck:\n          path: /h\n          interval: 10s\n        passHostHeader: false\n",
    "sticky-null": H + "    a: {rule: Host(`a`), service: a}\n  services:\n    a:\n      loadBalancer:\n        servers: [{url: 'http://x'}]\n"
                   "        sticky: {}\n        healthCheck: hc\n",
    "sticky-str": H + "    a: {rule: Host(`a`), service: a}\n  services:\n    a:\n      loadBalancer:\n        servers: [{url: 'http://x'}]\n"
                  "        sticky: yes\n",
    "tls-forms": H + "    t1: {rule: Host(`1`), service: s, tls: {}}\n    t2: {rule: Host(`2`), service: s, tls: true}\n"
                 "    t3: {rule: Host(`3`), service: s, tls: false}\n    t4: {rule: Host(`4`), service: s, tls: null}\n"
                 "    t5: {rule: Host(`5`), service: s}\n    t6: {rule: Host(`6`), service: s, tls: {options: modern@file, domains: [{main: a.b, sans: [c.b]}]}}\n"
                 "    t7: {rule: Host(`7`), service: s, tls: ''}\n    t8: {rule: Host(`8`), service: s, tls: 0}\n"
                 "  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n",
    "lists": H + "    a: {rule: Host(`a`), service: a, middlewares: auth, entryPoints: web}\n"
             "    b: {rule: Host(`b`), service: a, middlewares: [x, y], entryPoints: [web, websecure]}\n"
             "    c: {rule: Host(`c`), service: a, middlewares: null, entryPoints: []}\n"
             "    d: {rule: Host(`d`), service: a, middlewares: {k: v}, entryPoints: 5}\n"
             "  services:\n    a: {loadBalancer: {servers: [{url: 'http://a'}]}}\n",
    "service-refs": H + "    p: {rule: Host(`p`), service: api@internal}\n    q: {rule: Host(`q`), service: web@file}\n"
                    "    r: {rule: Host(`r`), service: missing}\n    s: {rule: Host(`s`)}\n    t: {rule: Host(`t`), service: dash@docker}\n"
                    "    u: {rule: Host(`u`), service: noop@internal}\n    v: {rule: Host(`v`), service: [x]}\n    w: {rule: Host(`w`), service: 5}\n"
                    "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n",
    "composites": H + "    w: {rule: Host(`w`), service: wsvc}\n    m: {rule: Host(`m`), service: msvc}\n"
                  "    f: {rule: Host(`f`), service: fsvc}\n    h: {rule: Host(`h`), service: hsvc}\n    e: {rule: Host(`e`), service: esvc}\n"
                  "  services:\n    wsvc:\n      weighted:\n        services:\n          - {name: a, weight: 3}\n          - {name: b@file}\n"
                  "          - {name: missing, weight: 0}\n          - plain\n          - {weight: 2}\n"
                  "    msvc:\n      mirroring:\n        service: a\n        mirrors:\n          - {name: b, percent: 10}\n          - {name: c}\n"
                  "    fsvc:\n      failover:\n        service: a\n        fallback: b\n"
                  "    hsvc:\n      highestRandomWeight:\n        services: [{name: b, weight: 1}]\n"
                  "    esvc:\n      weighted: {}\n"
                  "    a: {loadBalancer: {servers: [{url: 'http://a'}]}}\n    b: {loadBalancer: {servers: [{address: x}, {url: 'http://b'}]}}\n"
                  "    c: {loadBalancer: {}}\n",
    "composite-no-lb": H + "    w: {rule: Host(`w`), service: wsvc}\n  services:\n    wsvc:\n      weighted:\n        services: [{name: c}, {name: a}]\n"
                       "    c: {loadBalancer: {}}\n    a: {loadBalancer: {servers: [{url: 'http://a'}], serversTransport: tp}}\n"
                       "  serversTransports:\n    tp: {insecureSkipVerify: true, serverName: sn}\n",
    "transports": H + "    a: {rule: Host(`a`), service: a, respondingTimeouts: {readTimeout: 5s, writeTimeout: 0}}\n"
                  "    b: {rule: Host(`b`), service: b}\n    c: {rule: Host(`c`), service: c}\n"
                  "  services:\n    a: {loadBalancer: {servers: [{url: 'https://a'}], serversTransport: tp}}\n"
                  "    b: {loadBalancer: {servers: [{url: 'https://b'}], serversTransport: stream}}\n"
                  "    c: {loadBalancer: {servers: [{url: 'https://c'}], serversTransport: nope}}\n"
                  "  serversTransports:\n    tp:\n      insecureSkipVerify: true\n      serverName: inner.example\n"
                  "      forwardingTimeouts: {readTimeout: 1m, writeTimeout: 2m, dialTimeout: 30s}\n"
                  "      peerCertSANs: [{value: a.example}, {value: ''}, {other: 1}, plain, {value: 5}]\n"
                  "      minVersion: VersionTLS12\n      maxVersion: VersionTLS13\n"
                  "      cipherSuites: [TLS_AES_128_GCM_SHA256, null, 5]\n      curvePreferences: CurveP256\n"
                  "    stream:\n      forwardingTimeouts: {dialTimeout: 30s, responseHeaderTimeout: 0s, idleConnTimeout: 90s}\n",
    "stream-partial": H + "    a: {rule: Host(`a`), service: a}\n  services:\n    a: {loadBalancer: {servers: [{url: 'http://a'}], serversTransport: s}}\n"
                      "  serversTransports:\n    s: {forwardingTimeouts: {dialTimeout: 30s, responseHeaderTimeout: 0, idleConnTimeout: 90s}, insecureSkipVerify: 'no'}\n",
    "bare-servers": H + "    a: {rule: Host(`a`), service: a}\n    b: {rule: Host(`b`), service: b}\n    c: {rule: Host(`c`), service: c}\n"
                    "    d: {rule: Host(`d`), service: d}\n"
                    "  services:\n    a: {loadBalancer: {servers: ['http://bare:1', 'http://bare:2']}}\n"
                    "    b: {loadBalancer: {servers: '  http://str  '}}\n    c: {loadBalancer: {servers: ['  ']}}\n"
                    "    d: {loadBalancer: {servers: []}}\n",
    "priority": H + "    a: {rule: Host(`a`), service: a, priority: 10}\n    b: {rule: Host(`b`), service: a, priority: '5'}\n"
                "    c: {rule: Host(`c`), service: a, priority: 1.5}\n  services:\n    a: {loadBalancer: {servers: [{url: 'http://a'}]}}\n",
    "templates": H + "    tpl:\n      rule: Host(`{{ env \"DOMAIN\" }}`)\n      service: tpl\n    plain: {rule: Host(`p`), service: tpl}\n"
                 "    tpl2: {rule: \"Host(`{{ .T }}`)\", service: tpl}\n"
                 "  services:\n    tpl:\n      loadBalancer:\n        servers:\n          - url: \"http://{{ .Host }}:80\"\n",
    "template-literal": H + "    lit:\n      rule: Host(`__TM_TEMPLATE_0__`) || Host(`{{ .A }}`)\n      service: s\n    two:\n"
                        "      rule: '{{ __TM_TEMPLATE_1__ }}'\n      service: __TM_TEMPLATE_9__\n    plain: {rule: Host(`p`), service: s}\n"
                        "  services:\n    s: {loadBalancer: {servers: [{url: 'http://{{ .B }}/__TM_TEMPLATE_2__'}]}}\n",
    "template-key": H + "    \"{{ env `N` }}-web\": {rule: Host(`x`), service: s}\n    app-{{ .Name }}: {rule: \"{{ .R }}\"}\n"
                    "  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n",
    "template-mw": H + "    a: {rule: Host(`a`), service: s, middlewares: [m]}\n  middlewares:\n    m:\n      headers:\n"
                   "        customRequestHeaders:\n          X-A: \"{{ env `A` }}\"\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n",
    "tcp": "tcp:\n  routers:\n    db:\n      rule: HostSNI(`*`)\n      service: db\n      entryPoints: [pg]\n"
           "    tlsdb:\n      rule: HostSNI(`db.example`)\n      service: db@file\n      tls:\n        passthrough: true\n        certResolver: le\n"
           "        domains: [{main: db.example}]\n    off: {rule: HostSNI(`x`), service: db, tls: false}\n    nul: {rule: HostSNI(`y`), service: db, tls: null}\n"
           "    strtls: {rule: HostSNI(`z`), service: db, tls: yes}\n    bare: {rule: HostSNI(`b`), service: bare}\n    none: {rule: HostSNI(`n`), service: nope}\n"
           "  services:\n    db:\n      loadBalancer:\n        servers:\n          - address: 10.0.0.5:5432\n          - {}\n        serversTransport: tp\n"
           "    bare: {loadBalancer: {servers: ['1.2.3.4:1']}}\n"
           "  serversTransports:\n    tp:\n      dialTimeout: 5s\n      dialKeepAlive: 15s\n      terminationDelay: 100ms\n"
           "      proxyProtocol: {version: 1}\n      tls:\n        serverName: db.internal\n        insecureSkipVerify: true\n"
           "        peerCertSANs: [{value: a}, {value: 3}]\n        minVersion: VersionTLS12\n        cipherSuites: [A, 5, B]\n"
           "        curvePreferences: X25519\n        rootCAs: [/ca.pem]\n",
    "tcp-proxy": "tcp:\n  routers:\n    a: {rule: HostSNI(`a`), service: a}\n    b: {rule: HostSNI(`b`), service: b}\n"
                 "  services:\n    a: {loadBalancer: {servers: [{address: 'a:1'}], serversTransport: p}}\n"
                 "    b: {loadBalancer: {servers: [{address: 'b:1'}], serversTransport: q}}\n"
                 "  serversTransports:\n    p: {proxyProtocol: {}}\n    q: {proxyProtocol: {version: 0}, tls: {}}\n",
    "udp": "udp:\n  routers:\n    dns:\n      entryPoints: [dns]\n      service: dns\n    other: {service: missing}\n    bad: x\n"
           "  services:\n    dns:\n      loadBalancer:\n        servers:\n          - address: 10.0.0.53:53\n",
    "mixed": H + "    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
             "  middlewares:\n    auth:\n      basicAuth:\n        users:\n          - user:hash\n"
             "    web-headers:\n      headers:\n        customResponseHeaders:\n          Permissions-Policy: geolocation=(self), camera=(self), "
             "microphone=(self), fullscreen=(self), autoplay=(self), payment=(), usb=(), display-capture=(), accelerometer=(), gyroscope=(), "
             "magnetometer=()\n        stsSeconds: 31536000\n        stsIncludeSubdomains: true\n        contentTypeNosniff: true\n"
             "        frameDeny: true\n        referrerPolicy: strict-origin-when-cross-origin\n"
             "tcp:\n  routers:\n    db: {rule: HostSNI(`*`), service: db}\n  services:\n    db: {loadBalancer: {servers: [{address: 'd:1'}]}}\n"
             "  middlewares:\n    ipw:\n      ipAllowList:\n        sourceRange: [10.0.0.0/8]\n"
             "udp:\n  routers:\n    u: {service: u}\n",
    "headers-variants": H + "    a: {rule: Host(`a`), service: s}\n    b: {rule: Host(`b`), service: s}\n    c: {rule: Host(`c`), service: s}\n"
                        "    d: {rule: Host(`d`), service: s}\n    e: {rule: Host(`e`), service: s}\n    f: {rule: Host(`f`), service: s}\n"
                        "  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n"
                        "  middlewares:\n    a-headers:\n      headers:\n        customResponseHeaders:\n"
                        "          Permissions-Policy: geolocation=*, camera=(), microphone=(), fullscreen=(), autoplay=(), payment=(), usb=(), "
                        "display-capture=(), accelerometer=(), gyroscope=(), magnetometer=()\n"
                        "    b-headers:\n      headers:\n        frameDeny: true\n"
                        "    c-headers:\n      headers:\n        customResponseHeaders:\n          Permissions-Policy: 'camera=(self)'\n"
                        "        stsSeconds: 31536000.0\n        stsIncludeSubdomains: 1\n        referrerPolicy: no-referrer\n"
                        "    d-headers:\n      headers:\n        customResponseHeaders:\n          Permissions-Policy: 'bogus=(self)'\n"
                        "    e-headers:\n      headers:\n        customResponseHeaders:\n          Permissions-Policy: 'camera=(self)'\n"
                        "        referrerPolicy: [x]\n"
                        "    f-headers:\n      redirectScheme: {scheme: https}\n",
    "mw-shapes": "http:\n  middlewares:\n    flowmw: {headers: {frameDeny: true}}\n    quoted:\n      headers:\n        customRequestHeaders:\n"
                 "          X-Q: 'single'\n          X-D: \"double\"\n          X-E: ''\n"
                 "    lit:\n      plugin:\n        x:\n          script: |\n            line one\n            line two\n"
                 "    fold:\n      plugin:\n        y:\n          text: >-\n            folded text\n            here\n"
                 "    nested:\n      chain:\n        middlewares:\n          - a\n          - b\n"
                 "    deep:\n      plugin:\n        z:\n          list:\n            - k: v\n              n: [1, 2]\n            - - inner\n"
                 "    empty: {}\n    nul:\n    scalar: text\n    lst:\n      - a\n      - b\n"
                 "    longline:\n      headers:\n        customResponseHeaders:\n          X-Long: " + "x" * 300 + "\n"
                 "    special:\n      headers:\n        customResponseHeaders:\n          X-Colon: 'a: b'\n          X-Hash: 'a #b'\n"
                 "          X-Num: '123'\n          X-Bool: 'true'\n          X-Uni: caf\u00e9\n          X-Star: '*'\n",
    "mw-comments": "http:\n  middlewares:\n    # leading\n    a:\n      headers:\n        frameDeny: true  # eol\n"
                   "    b:\n      headers:\n        frameDeny: true\n\n    c:\n      headers:\n        # inner\n        frameDeny: true\n"
                   "    d:\n      headers:\n        frameDeny: true\n# tail\n",
    "mw-blank-end": "http:\n  middlewares:\n    a:\n      headers:\n        frameDeny: true\n\ntcp:\n  routers: {}\n",
    "mw-top-comment": "# file comment\nhttp:\n  middlewares:\n    a:\n      headers:\n        frameDeny: true\n",
    "mw-anchor": "http:\n  middlewares:\n    a: &h\n      headers:\n        frameDeny: true\n    b: *h\n"
                 "    c:\n      <<: *h\n      x: 1\n",
    "tcp-mw": "tcp:\n  middlewares:\n    ipw:\n      ipAllowList:\n        sourceRange:\n          - 10.0.0.0/8\n          - 192.168.0.0/16\n",
    "routers-odd": H + "    str: text\n    lst: [1]\n    nul:\n    num: 5\n    ok: {rule: Host(`ok`)}\n"
                   "    rule-int: {rule: 5, service: s}\n    rule-list: {rule: [a], service: s}\n"
                   "  services:\n    s: {loadBalancer: [x]}\n",
    "lb-odd": H + "    a: {rule: Host(`a`), service: a}\n    b: {rule: Host(`b`), service: b}\n    c: {rule: Host(`c`), service: c}\n"
              "    d: {rule: Host(`d`), service: d}\n    e: {rule: Host(`e`), service: e}\n    f: {rule: Host(`f`), service: f}\n"
              "  services:\n    a: {loadBalancer: null}\n    b: {loadBalancer: {servers: {url: 'http://x'}}}\n"
              "    c: {loadBalancer: {servers: 5}}\n    d: null\n    e: text\n    f: {loadBalancer: {servers: [5, null, {url: 7}]}}\n",
    "empty": "", "comment-only": "# nothing\n", "null-sections": "http:\ntcp:\n  routers:\nudp:\n  services:\ntls:\n",
    "list-root": "- a\n- b\n", "scalar-root": "text\n", "http-str": "http: x\ntcp: [1]\n",
    "routers-str": "http:\n  routers: text\n  services: [1]\n  middlewares: 5\n  serversTransports: x\nudp:\n  routers: []\n",
    "dup-router": H + "    a: {rule: Host(`first`)}\n    a: {rule: Host(`second`)}\n",
    "dup-top": "http:\n  routers:\n    a: {rule: Host(`a`)}\nhttp:\n  routers:\n    b: {rule: Host(`b`)}\n",
    "dup-mw": "http:\n  middlewares:\n    m: {headers: {frameDeny: true}}\n    m: {headers: {frameDeny: false}}\n",
    "broken": "http:\n  routers:\n    a: [\n", "broken-indent": "http:\n  routers:\n   a: 1\n  b: 2\n c: 3\n",
    "tabs": "http:\n\trouters: {}\n", "bom": "\ufeff" + H + "    a: {rule: Host(`a`)}\n",
    "crlf": "http:\r\n  routers:\r\n    a:\r\n      rule: Host(`a`)\r\n", "cr": "http:\r  routers:\r    a: {rule: Host(`a`)}\r",
    "merge": "base: &b {rule: Host(`m`), service: s}\nhttp:\n  routers:\n    m:\n      <<: *b\n      priority: 3\n"
             "  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n",
    "alias-router": "r: &r {rule: Host(`r`)}\nhttp:\n  routers:\n    a: *r\n    b: *r\n",
    "tags": H + "    a: !!map {rule: !!str Host(`a`)}\n",
    "numbers": H + "    a: {rule: Host(`a`), service: s, priority: 0x1F}\n    b: {rule: Host(`b`), service: s, priority: 1_000}\n"
               "    c: {rule: Host(`c`), service: s, priority: .inf}\n    d: {rule: Host(`d`), service: s, priority: 1e3}\n"
               "    e: {rule: Host(`e`), service: s, priority: 99999999999999999999}\n    f: {rule: Host(`f`), service: s, priority: 0o17}\n"
               "    g: {rule: Host(`g`), service: s, priority: -0.0}\n    h: {rule: Host(`h`), service: s, priority: 2025-01-02}\n"
               "  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n",
    "keys": H + "    123: {rule: Host(`n`)}\n    true: {rule: Host(`t`)}\n    'yes': {rule: Host(`y`)}\n    caf\u00e9: {rule: Host(`c`)}\n",
    "unicode": H + "    caf\u00e9: {rule: \"Host(`caf\u00e9.example`)\", service: s}\n    \"emoji-\U0001f600\": {rule: Host(`e`), service: s}\n"
               "  services:\n    s: {loadBalancer: {servers: [{url: 'http://\u00e9'}]}}\n",
    "self-route": H + "    traefik-manager: {rule: Host(`tm`), service: traefik-manager}\n  services:\n"
                  "    traefik-manager: {loadBalancer: {servers: [{url: 'http://tm:5000'}]}}\n    '': {}\n    other: {}\n",
    "multi-doc": H + "    a: {}\n---\nhttp: {}\n",
    "deep": "x: " + "[" * 150 + "]" * 150 + "\n",
}

M = "http:\n  middlewares:\n"
COMMENTED = {
    "c-list-items": M + "    a:\n      ipAllowList:\n        sourceRange:\n          - 10.0.0.0/8  # lan\n          # between\n          - 192.168.0.0/16\n\n    b:\n      headers: {frameDeny: true}\n",
    "c-after-last-item": M + "    a:\n      chain:\n        middlewares:\n          - x\n          - y\n    # before b\n    b:\n      chain:\n        middlewares: [z]\n",
    "c-eof": M + "    a:\n      headers:\n        frameDeny: true\n\n\n# end of file\n# second line\n",
    "c-next-section": M + "    a:\n      headers:\n        frameDeny: true\n  # before routers\n  routers:\n    r: {rule: Host(`r`), middlewares: [a]}\n",
    "c-next-top": M + "    a:\n      headers:\n        frameDeny: true\n# before tcp\n\ntcp:\n  routers: {}\n",
    "c-block-scalar": M + "    a:\n      plugin:\n        p:\n          s: |\n            one\n            two\n          # after scalar\n          k: v\n",
    "c-key-eol": M + "    a:  # on key\n      headers:  # on headers\n        frameDeny: true\n",
    "c-blank-inside": M + "    a:\n      headers:\n        frameDeny: true\n\n        contentTypeNosniff: true\n\n    b:\n      headers:\n\n        frameDeny: true\n",
    "c-indented-odd": M + "    a:\n      headers:\n          # deep indent comment\n        frameDeny: true\n   # shallow\n    b:\n      headers: {frameDeny: true}\n",
    "c-nested-map-end": M + "    a:\n      plugin:\n        p:\n          x: 1\n          # end of p\n        q:\n          y: 2\n",
    "c-list-of-maps": M + "    a:\n      plugin:\n        p:\n          - k: 1  # one\n            v: 2\n          # gap\n          - k: 3\n",
    "c-first-line": M + "    a:\n      # first\n      headers:\n        frameDeny: true\n",
    "c-sequence-root": M + "    a:\n      - x  # eol\n      # mid\n      - y\n",
    "c-trailing-spaces": M + "    a:\n      headers:\n        frameDeny: true   \n    \n    b:\n      headers:\n        frameDeny: true\n",
    "c-crlf": (M + "    a:\n      headers:\n        frameDeny: true # x\n\n    b:\n      headers: {frameDeny: true}\n").replace("\n", "\r\n"),
    "c-tcp": "tcp:\n  middlewares:\n    ipw:\n      ipAllowList:\n        # ranges\n        sourceRange:\n          - 10.0.0.0/8\n\nhttp:\n  middlewares:\n    a:\n      headers: {frameDeny: true}\n",
    "c-quoted": M + "    a:\n      headers:\n        customRequestHeaders:\n          X-A: 'v # not a comment'  # real\n          X-B: \"x\"\n",
    "c-only-mw": "# header\n\n" + M + "\n    # lead\n    a:\n      headers:\n        frameDeny: true\n",
}
CONFIGS.update(COMMENTED)
CONFIGS.update({
    "mw-alias": M + "    a:\n      headers: &h\n        frameDeny: true\n    b:\n      headers: *h\n",
    "big-ints": H + "    a: {rule: Host(`a`), priority: 18446744073709551615}\n    b: {rule: Host(`b`), priority: 9223372036854775808}\n"
                "    c: {rule: Host(`c`), priority: -9223372036854775808}\n    d: {rule: Host(`d`), priority: 9223372036854775807}\n",
})
STATIC = {
    "eps": "entryPoints:\n  web:\n    address: ':80'\n    http:\n      middlewares:\n        - redirect@file\n        - geo\n"
           "  websecure:\n    address: ':443'\n    http:\n      middlewares: [sec@file]\n  pg:\n    http:\n      middlewares: abc\n"
           "  dns: {}\n  none:\n",
    "eps-gap": "entryPoints:\n  dns: {}\n  web:\n    http:\n      middlewares: [a]\n",
    "eps-nomws": "entryPoints:\n  a:\n    address: ':1'\n  b:\n    http:\n      middlewares: []\n  web:\n    http:\n      middlewares: [m]\n",
    "bad-ep": "entryPoints:\n  web: text\n",
    "bad-ep2": "entryPoints:\n  web: text\n  websecure:\n    http:\n      middlewares: [a]\n",
    "bad-ep-late": "entryPoints:\n  websecure:\n    http:\n      middlewares: [a]\n  web: text\n",
    "broken": "entryPoints: [\n",
    "toml": "[entryPoints]\n  [entryPoints.web]\n    address = \":80\"\n",
    "dup": "entryPoints:\n  web: {}\n  web: {}\n",
    "dup-other": "entryPoints:\n  web:\n    http:\n      middlewares: [a]\nfoo: 1\nfoo: 2\n",
    "list": "- a\n",
    "mws-int": "entryPoints:\n  web:\n    http:\n      middlewares: 5\n",
    "mws-map": "entryPoints:\n  web:\n    http:\n      middlewares: {a: 1, b: 2}\n",
    "http-str": "entryPoints:\n  web:\n    http: x\n",
    "empty": "", "comment": "# x\n", "eps-null": "entryPoints:\n",
    "mws-items": "entryPoints:\n  web:\n    http:\n      middlewares: [1, true, null, a]\n",
}
CONFIGS.update({
    "flow-mws": M + "    r: {redirectScheme: {scheme: https, permanent: true}}\n    e: {}\n    l: [a, b]\n    el: []\n"
                "    q: {headers: {customRequestHeaders: {X-A: 'q', X-B: \"d\", X-C: ''}}}\n"
                "    mixed:\n      headers: {frameDeny: true}\n      chain: {middlewares: [a, 'b']}\n"
                "    nested: {a: {b: {c: [1, {d: e}]}}}\n    long: {headers: {customResponseHeaders: {X: " + "y" * 200 + "}}}\n"
                "    eolflow: {a: 1}  # c\n    after: {b: 2}\n",
    "flow-multiline": M + "    r: {\n      redirectScheme: {scheme: https}\n    }\n    s: [\n      a,\n      b\n    ]\n",
})

OTHER = {
    "b.yml": "http:\n  routers:\n    b: {rule: Host(`b`), service: shared}\n    web: {rule: Host(`dup`), service: web}\n"
             "  services:\n    shared: {loadBalancer: {servers: [{url: 'http://shared'}]}}\n    web: {loadBalancer: {servers: [{url: 'http://second'}]}}\n"
             "  middlewares:\n    b-headers:\n      headers:\n        frameDeny: true\n"
             "tcp:\n  services:\n    db: {loadBalancer: {servers: [{address: 'other:1'}]}}\n",
}

LEDGERS = {
    "none": None,
    "owned": {"web-headers": {"kind": "headers"}, "a-headers": {}, "b-headers": {}, "c-headers": {}, "d-headers": {}, "e-headers": {},
              "f-headers": {},
              "svc::wsvc": {"kind": "composite-service", "type": "weighted", "children": ["a", "b@file", "missing"]},
              "svc::msvc": {"kind": "composite-service", "type": "mirroring", "children": ["a", "b", "c"]},
              "svc::fsvc": {"kind": "composite-service", "type": "failover", "children": ["b", "a"]},
              "svc::hsvc": {"kind": "composite", "type": "highestRandomWeight", "children": ["b"]},
              "svc::esvc": {"kind": "composite-service", "type": "weighted", "children": []}},
}

DISABLED = {
    "none": {},
    "mix": {
        "off-http": {"protocol": "http", "router": {"rule": "Host(`off`)", "service": "web", "entryPoints": ["websecure"], "tls": {}},
                     "service": {"loadBalancer": {"servers": [{"url": "http://snap"}]}}, "configFile": "dynamic.yml"},
        "dynamic.yml::off-multi": {"protocol": "http", "router": {"rule": "Host(`m`)", "service": "gone"},
                                   "service": {"loadBalancer": {"servers": [{"url": "http://m"}]}}, "configFile": "dynamic.yml",
                                   "serviceConfigFile": "b.yml"},
        "off-tcp": {"protocol": "tcp", "router": {"rule": "HostSNI(`*`)", "service": "db"}, "configFile": "nope.yml"},
        "off-udp": {"protocol": "udp", "router": {"service": "dns", "entryPoints": ["dns"]}},
        "off-odd": {"protocol": "x", "router": "notadict"},
        "off-snap-str": "text",
        "off-null": None,
        "agent_a1::r": {"protocol": "http", "router": {"rule": "Host(`agent`)"}},
        "off-cf-int": {"protocol": "http", "router": {"rule": "Host(`i`)"}, "configFile": 5},
        "off-nosvc": {"protocol": "http", "router": {"rule": "Host(`n`)"}, "service": {}},
        "off-headers": {"protocol": "http", "router": {"rule": "Host(`h`)", "service": "s"}},
    },
}

LIVE = {
    "none": None,
    "file-mirror": {
        "http": [{"name": "web@file", "rule": "Host(`a.example.com`)", "entryPoints": ["websecure"], "tls": {"options": "default"},
                  "provider": "file", "status": "enabled", "service": "web"},
                 {"name": "tpl@file", "rule": "Host(`live.example`)", "tls": {}, "provider": "file", "entryPoints": ["web"]},
                 {"name": "a@file", "rule": "Host(`a`)", "tls": {"options": "modern@file"}, "provider": "file"},
                 {"name": "a@docker", "rule": "Host(`a2`)", "tls": {"options": "second"}, "provider": "docker"},
                 {"name": "tpl2@file", "rule": "Host(`{{ still }}`)", "provider": "file"},
                 {"name": "na@docker", "rule": "Host(`na`)", "service": "noaddr", "provider": "docker"},
                 {"name": "websecure-b@file", "using": ["websecure"], "tls": {"options": "x"}, "provider": "file"},
                 {"name": "t5@file", "rule": "{{ still }}", "tls": None, "provider": "file"},
                 {"name": "s@file", "rule": "Host(`s`)", "entryPoints": ["web", "websecure"], "provider": "file"},
                 {"name": "dash@docker", "rule": "Host(`d`)", "service": "dash", "tls": {"certResolver": "le",
                  "domains": [{"main": "d"}], "options": "o@file"}, "middlewares": ["m@docker"], "entryPoints": ["websecure"],
                  "provider": "docker", "status": "disabled"},
                 {"name": "api@internal", "rule": "PathPrefix(`/api`)", "service": "api@internal", "provider": "internal"},
                 {"name": "noprov", "rule": "Host(`np`)"}],
        "tcp": [{"name": "db@file", "rule": "HostSNI(`*`)", "tls": {"passthrough": True}, "provider": "file", "entryPoints": ["pg"]},
                {"name": "redis@docker", "rule": "HostSNI(`*`)", "service": "redis", "provider": "docker"}],
        "udp": [{"name": "dns@file", "entryPoints": ["dns"], "provider": "file"},
                {"name": "u@docker", "service": "u", "provider": "docker", "entryPoints": ["udp"]}],
    },
    "odd": {"http": {"not": "a list"}, "tcp": "text", "udp": [5]},
    "empty": {"http": [], "tcp": [], "udp": []},
}

SERVICES = {
    "none": None,
    "some": {"http": [{"name": "dash@docker", "loadBalancer": {"servers": [{"url": "http://dash:80"}]}},
                      {"name": "web@file", "loadBalancer": {"servers": [{"url": "http://from-api"}]}},
                      {"name": "missing@file", "loadBalancer": {"servers": [{"url": "http://api-missing"}]}},
                      {"name": "weird", "loadBalancer": {"servers": []}}, {"name": "nolb"},
                      {"name": "noaddr@docker", "loadBalancer": {"servers": [{"address": "x:1"}]}}],
             "tcp": [{"name": "redis@docker", "loadBalancer": {"servers": [{"address": "redis:6379"}]}},
                     {"name": "nope@file", "loadBalancer": {"servers": [{"address": "api:1"}]}}],
             "udp": [{"name": "u@docker", "loadBalancer": {"servers": [{"address": "u:53"}]}}]},
}

EPMW = {
    "none": {},
    "some": {"web": ["redirect@file", "geo"], "websecure": ["sec@file"], "pg": ["x"]},
}

VALUES = [None, 0, 1, -1, 1.5, True, False, "", "x", "Host(`m`)", "http://m:1", [], ["a"], [{"url": "http://l"}], {}, {"k": "v"},
          {"url": "http://d"}, {"address": "a:1"}, "{{ t }}", "a@b", 99999999999999999999]


def _leaves(node, path=()):
    if isinstance(node, dict):
        yield path, node
        for k, v in node.items():
            yield from _leaves(v, path + (k,))
    elif isinstance(node, list):
        yield path, node
        for i, v in enumerate(node):
            yield from _leaves(v, path + (i,))
    else:
        yield path, node


def _set(root, path, value):
    if not path:
        return value
    cur = root
    for p in path[:-1]:
        cur = cur[p]
    cur[path[-1]] = value
    return root


def mutations(load, dump, count, seed=7):
    rnd = random.Random(seed)
    bases = [n for n in ("basic", "multi-backend", "tls-forms", "lists", "composites", "transports", "bare-servers", "tcp",
                         "tcp-proxy", "udp", "mixed", "headers-variants", "service-refs", "composite-no-lb")]
    out = []
    parsed = {n: load(CONFIGS[n]) for n in bases}
    for i in range(count):
        name = bases[rnd.randrange(len(bases))]
        data = copy.deepcopy(parsed[name])
        for _ in range(rnd.randint(1, 3)):
            spots = list(_leaves(data))
            path, _ = spots[rnd.randrange(len(spots))]
            if not path:
                continue
            data = _set(data, path, copy.deepcopy(VALUES[rnd.randrange(len(VALUES))]))
        out.append((f"mut-{i}-{name}", dump(data)))
    return out
