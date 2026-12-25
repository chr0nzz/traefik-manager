import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]

FULL = """# Traefik static config
global:
  checkNewVersion: true   # tell me
  sendAnonymousUsage: false

api:
  dashboard: true
  insecure: false

# entry points
entryPoints:
  web:
    address: ":80"   # plain
    http:
      redirections:
        entryPoint:
          to: websecure
          scheme: https
  websecure:
    address: ':443'
    asDefault: true
    http:
      tls:
        certResolver: letsencrypt
        options: modern@file
      middlewares:
        - secure-headers@file
        - "crowdsec@file"
    http3:
      advertisedPort: 443
    forwardedHeaders:
      trustedIPs:
        - "10.0.0.0/8"   # lan
        - 192.168.1.1
    transport:
      respondingTimeouts:
        readTimeout: 60s
        idleTimeout: 180
      lifeCycle:
        graceTimeOut: 10s
  dns:
    address: ":53/udp"
  metrics:
    address: 127.0.0.1:8082

certificatesResolvers:
  letsencrypt:
    acme:
      email: "me@example.com"
      storage: /letsencrypt/acme.json
      dnsChallenge:
        provider: cloudflare
        resolvers:
          - "1.1.1.1:53"
          - "8.8.8.8:53"
        propagation:
          delayBeforeChecks: 30
  http:
    acme:
      email: me@example.com
      storage: '/letsencrypt/http.json'
      httpChallenge:
        entryPoint: web
      eab:
        kid: k1
        hmacEncoded: h1

experimental:
  plugins:
    bouncer:
      moduleName: "github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin"
      version: "v1.4.4"
      hash: abc123
    geoblock:
      moduleName: github.com/PascalMinder/geoblock
      version: v0.3.2
      settings:
        envs: [GEO]
  localPlugins:
    mine:
      moduleName: example.com/mine

providers:
  providersThrottleDuration: 2s
  docker:
    endpoint: "tcp://socket-proxy:2375"
    exposedByDefault: false
    network: proxy   # shared
  file:
    directory: /etc/traefik/dynamic
    watch: true

log:
  level: INFO
  filePath: "/var/log/traefik.log"
  maxSize: 10
accessLog:
  filePath: /var/log/access.log
  bufferingSize: 100
  filters:
    statusCodes: ["200", "300-302"]
    minDuration: 10ms
  fields:
    defaultMode: keep
    headers:
      defaultMode: drop
      names:
        User-Agent: keep

metrics:
  prometheus:
    addEntryPointsLabels: true
    buckets: [0.1, 0.3, 1.2]
ping: {}
tracing:
  serviceName: edge
  sampleRate: 0.5
  otlp:
    http:
      endpoint: http://otel:4318/v1/traces
      headers:
        x: y

serversTransport:
  insecureSkipVerify: true
  rootCAs:
    - /certs/ca.pem
  maxIdleConnsPerHost: 7
  minVersion: VersionTLS12
  forwardingTimeouts:
    dialTimeout: 5s
tcpServersTransport:
  dialTimeout: 30s
  tls:
    minVersion: VersionTLS12
    cipherSuites: [TLS_AES_128_GCM_SHA256]
core:
  defaultRuleSyntax: v3
"""

DOCS = {
    "full": FULL,
    "empty": "",
    "comment-only": "# nothing here\n",
    "empty-map": "{}\n",
    "null": "~\n",
    "doc-start": "---\napi:\n  dashboard: true\nentryPoints:\n  web:\n    address: :80\n",
    "minimal": "entryPoints:\n  web:\n    address: :80\n",
    "no-newline": "entryPoints:\n  web:\n    address: \":80\"",
    "wide-indent": "entryPoints:\n    web:\n        address: \":80\"\n        http:\n            middlewares:\n                -   a\n                -   b\nproviders:\n    docker: {}\n",
    "compact-lists": "entryPoints:\n  web:\n    address: ':80'\n    forwardedHeaders:\n      trustedIPs:\n      - 10.0.0.0/8\n      - 172.16.0.0/12\n    http:\n      middlewares:\n      - one\nserversTransport:\n  rootCAs:\n  - /a.pem\n  - /b.pem\n",
    "flow": "entryPoints: {web: {address: ':80'}, websecure: {address: ':443', http: {tls: {certResolver: le}}}}\napi: {dashboard: true, insecure: true, debug: true}\nproviders: {file: {directory: /dyn, watch: true}, docker: {exposedByDefault: false}}\ncertificatesResolvers: {le: {acme: {email: a@b.c, storage: acme.json, tlsChallenge: {}}}}\nlog: {level: DEBUG}\nexperimental: {plugins: {bouncer: {moduleName: github.com/a/b, version: v1.0.0}}}\n",
    "nulls": "api:\nlog:\naccessLog:\nping:\nmetrics:\n  prometheus:\ntracing:\nglobal:\ncore:\nserversTransport:\ntcpServersTransport:\n  tls:\nentryPoints:\n  web:\n  websecure:\n    address:\n    http:\n    transport:\nproviders:\n  docker:\n  file:\ncertificatesResolvers:\n  letsencrypt:\n    acme:\nexperimental:\n  plugins:\n    bouncer:\n",
    "null-blocks": "entryPoints:\nproviders:\ncertificatesResolvers:\nexperimental:\n",
    "scalars": "api: true\nlog: x\naccessLog: 5\nping: yes\nmetrics: [a]\ntracing: t\nglobal: 1\ncore: c\nserversTransport: s\ntcpServersTransport: t\nentryPoints:\n  web: x\n  websecure: [1]\nproviders:\n  docker: 1\n  file: f\ncertificatesResolvers:\n  letsencrypt: x\nexperimental:\n  plugins: x\n  localPlugins: []\n",
    "comments": "# top\n\n# second\nentryPoints:  # eps\n  # before web\n  web:  # web entry\n    # before address\n    address: \":80\"  # plain http\n    # after address\n\n    http:   # http block\n      middlewares:   # list\n        # first\n        - a   # one\n        # between\n        - b\n      # end of http\n  # before secure\n  websecure:\n    address: \":443\"\n\n\n# providers follow\nproviders:\n  docker:  # d\n    watch: false  # w\n    # keep\n    network: x\n  # file provider\n  file:\n    directory: /x\n# api\napi:\n  dashboard: true   # d\n  insecure: true  # i\n\nlog:\n  level: WARN   # l\n  # tail of log\n# end\n",
    "comments-blocks": "entryPoints:\n  web:  # w\n    address: ':80'\n    http:  # h\n      redirections:  # r\n        entryPoint:  # e\n          to: websecure  # t\n          scheme: https\n      # after redirect\n      tls:  # tls\n        certResolver: x  # c\n    transport:  # tr\n      respondingTimeouts:  # rt\n        readTimeout: 5s  # five\n    # tail web\n  websecure:  # s\n    # head\n    address: ':443'\n    forwardedHeaders:  # fh\n      # in fh\n      trustedIPs:  # ips\n        # first ip\n        - 10.0.0.0/8  # ten\n        # last ip\n      insecure: true\ncertificatesResolvers:  # crs\n  letsencrypt:  # le\n    acme:  # acme\n      email: a@b.c  # mail\n      storage: /a.json\n      dnsChallenge:  # dns\n        provider: x  # p\n        resolvers:  # rs\n          - 1.1.1.1:53  # one\n      eab:  # eab\n        kid: a\n        hmacEncoded: b\n    # tail le\nexperimental:\n  plugins:  # pl\n    # before bouncer\n    bouncer:  # b\n      moduleName: github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin  # m\n      version: v1.4.4\n      # tail bouncer\n    geoblock:\n      moduleName: g  # g\n  localPlugins:  # lp\n    mine:  # mi\n      moduleName: example.com/mine  # em\nproviders:  # prov\n  # d\n  docker:  # do\n    network: x  # n\n\n  file: {directory: /d}  # flow\n\n# tail\n",
    "comments-sparse": "\n\n# licence\n\nlog:   # l\n    # indented\n    level: DEBUG\n\n    filePath: /x   # f\n\n\nentryPoints:\n\n    web:\n\n        address: ':80'\n\n    websecure:\n\n        address: ':443'\n\n        http:\n            middlewares:\n\n                - a\n\n                - b\n\n# end\n\n",
    "quotes": "\"entryPoints\":\n  'web':\n    \"address\": '0.0.0.0:80'\n  \"web secure\":\n    address: \"[::]:443\"\n    http3: {}\n'log':\n  'level': \"INFO\"\nproviders:\n  \"file\":\n    directory: '/etc/traefik/dyn amic'\ncertificatesResolvers:\n  \"letsencrypt\":\n    acme:\n      email: 'me@example.com'\n      storage: \"/a.json\"\n      dnsChallenge:\n        provider: 'route53'\n",
    "ports": "entryPoints:\n  web:\n    address: 80\n  udp443:\n    address: :443/UDP\n  h3:\n    address: \"[::1]:443\"\n    http3: {}\n  h3b:\n    address: 10.0.0.1:444/tcp\n    http3:\n      advertisedPort: 8443\n  udp444:\n    address: 10.0.0.2:444/udp\n  web-2.x_y:\n    address: traefik.lan:8080\n",
    "alias-strategy": "entryPoints:\n  web:\n    address: :80\n    http:\n      aliasHeadersStrategy: Reject\n  websecure:\n    address: :443\n    http:\n      underscoreHeadersStrategy: keep\n      sanitizePath: true\nglobal:\n  aliasHeadersStrategy: delete\n",
    "scalar-anchors": "x-mail: &mail me@example.com\nentryPoints:\n  web:\n    address: &addr \":80\"\n  copy:\n    address: *addr\ncertificatesResolvers:\n  letsencrypt:\n    acme:\n      email: *mail\n      storage: /a.json\n      tlsChallenge: {}\n",
    "block-anchors": "entryPoints:\n  web: &w\n    address: ':80'\n    http:\n      middlewares: [a]\n  websecure: *w\nlog: &l\n  level: INFO\n",
    "long": "entryPoints:\n  web:\n    address: \":80\"\n    http:\n      middlewares: [very-long-middleware-name-one@file, very-long-middleware-name-two@file, very-long-middleware-name-three@file]\n    forwardedHeaders:\n      trustedIPs: [\"173.245.48.0/20\", \"103.21.244.0/22\", \"103.22.200.0/22\", \"103.31.4.0/22\", \"141.101.64.0/18\", \"108.162.192.0/18\"]\nproviders:\n  docker:\n    defaultRule: \"Host(`{{ normalize .Name }}.example.com`) && PathPrefix(`/some/very/long/path/that/wraps`) || Host(`x`)\"\n    constraints: Label(`traefik.tags`, `one`) && Label(`traefik.tags`, `two`) && Label(`traefik.tags`, `three`)\n",
    "folded": "providers:\n  docker:\n    constraints: >-\n      Label(`a`, `b`) &&\n      Label(`c`, `d`)\n    defaultRule: |\n      Host(`x`)\n  # after\n  file:\n    filename: /a.yml\nlog:\n  level: >\n    DEBUG\n  filePath: |-\n    /var/log/x.log\n",
    "types": "log:\n  maxSize: 0x10\n  maxBackups: 010\n  compress: True\n  level: \"ERROR\"\nserversTransport:\n  maxIdleConnsPerHost: 1_000\ntracing:\n  sampleRate: 1e-2\nmetrics:\n  prometheus:\n    buckets:\n      - 0.1\n      - .5\n      - 5.\nother: 2026-01-02\n",
    "lower": "entrypoints:\n  web:\n    address: \":80\"\n  websecure:\n    address: \":443\"\nproviders:\n  file:\n    directory: /d\n",
    "tls-high": "serversTransport:\n  maxVersion: VersionTLS11\n  minVersion: \"VersionTLS10\"\n  curvePreferences:\n    - X25519   # keep\ntcpServersTransport:\n  tls:\n    maxVersion: VersionTLS11\n    insecureSkipVerify: true\n",
    "tls-only": "serversTransport:\n  cipherSuites:\n    - TLS_AES_128_GCM_SHA256\ntcpServersTransport:\n  tls:\n    minVersion: VersionTLS13\n",
    "redirect-odd": "entryPoints:\n  web:\n    address: \":80\"\n    http:\n      redirections:\n        entryPoint:\n          to: websecure\n          scheme: https\n          permanent: false   # 302 while testing\n          priority: 10\n  other:\n    address: :81\n    http:\n      redirections: x\n",
    "scalar-doc": "just text\n",
    "list-doc": "- a\n- b\n",
    "merge": "x: &x\n  address: :80\nentryPoints:\n  web:\n    <<: *x\n",
    "int-key": "entryPoints:\n  80:\n    address: :80\n",
    "tagged": "log:\n  level: !!str INFO\n",
    "broken": "entryPoints: [unclosed\n",
    "duplicate": "log:\n  level: INFO\nlog:\n  level: DEBUG\n",
    "two-docs": "log:\n  level: INFO\n---\nlog:\n  level: DEBUG\n",
    "templated": "log:\n  filePath: {{ env \"LOG\" }}\n",
    "flow-comments": "entryPoints:\n  web:\n    address: \":80\"\n    http:\n      middlewares: [a,  # one\n        b]\n",
}
V1_ONLY = {"merge", "int-key", "tagged", "broken", "duplicate", "two-docs", "templated", "flow-comments"}
NOT_MAPPING = {"scalar-doc", "list-doc"}


def load():
    out = dict(DOCS)
    for name, path in (("fixture", "contract/fixture/config/traefik.yml"), ("rig-static", "scripts/screenshots/config/traefik-static.yml"),
                       ("rig", "scripts/screenshots/traefik/traefik.yml")):
        out[name] = (ROOT / path).read_text()
    for page in ("static", "hardening", "mobile", "api"):
        text = (ROOT / "docs" / f"{page}.md").read_text()
        for i, m in enumerate(re.finditer(r"^( *)```ya?ml[^\n]*\n(.*?)^ *```", text, re.S | re.M)):
            pad = len(m.group(1))
            body = "".join(line[pad:] if line.strip() else line for line in m.group(2).splitlines(True))
            if re.search(r"^(entryPoints|api|providers|log|accessLog|certificatesResolvers|experimental|serversTransport):", body, re.M):
                out[f"docs-{page}-{i}"] = body
    return out
