EP = {"address": ":8443"}
FULL_EP = {"address": "0.0.0.0:443/TCP", "redirect_to": "", "underscore_headers": "Delete", "middlewares": "a@file, b  c", "tls_enabled": True,
           "tls_cert_resolver": "le", "tls_options": "modern@file", "http3": True, "http3_advertised_port": "8443", "as_default": True,
           "read_timeout": "30", "write_timeout": "1m30s", "idle_timeout": "0.5h", "trusted_ips": ["10.0.0.0/8", " 1.2.3.4 ", ""],
           "proxy_trusted_ips": "192.168.0.0/16, fd00::/8", "forwarded_insecure": True, "proxy_insecure": True}
SECTIONS = {"entryPoints": "entrypoints", "certificatesResolvers": "resolvers", "experimental": "plugins", "providers": "providers"}


def ep(name, action="edit", **data):
    return {"section": "entrypoints", "action": action, "name": name, "data": data}


ENTRY = [ep("fresh", "add", **EP), ep("fresh", "add", **FULL_EP), ep("fresh", "add"), ep("web", "add", address=":81"),
         ep("web", **FULL_EP), ep("web"), ep("web", address=":80"), ep("web", address=":80", redirect_to="websecure"),
         ep("web", address=":80", redirect_to=" secure "), ep("websecure", address=":443"), ep("websecure", address=":443", http3=True),
         ep("websecure", address=":443", http3=True, http3_advertised_port=""), ep("websecure", address=":443", tls_enabled=True),
         ep("websecure", address=":443", tls_enabled=True, tls_cert_resolver="new", middlewares="x"),
         ep("websecure", address=":443", trusted_ips="10.0.0.0/8 192.168.1.1", read_timeout="60s", as_default=1),
         ep("web", address=":80", underscore_headers="keep"), ep("web", address=":80", headers_strategy_key="aliasHeadersStrategy", underscore_headers="reject"),
         ep("web", address=":80", headers_strategy_key="underscoreHeadersStrategy"), ep("websecure", address=":443", headers_strategy_key="aliasHeadersStrategy"),
         {**ep("renamed", address=":80"), "old_name": "web"}, {**ep("renamed", **FULL_EP), "old_name": "websecure"}, {**ep("renamed"), "old_name": "gone"},
         {**ep("websecure", address=":80"), "old_name": "web"}, {**ep(" web ", address=":80"), "old_name": " web "}, {**ep("x", "add", address=":1"), "old_name": "web"},
         {"section": "entrypoints", "action": "remove", "name": "web"}, {"section": "entrypoints", "action": "remove", "name": "websecure"},
         {"section": "entrypoints", "action": "remove", "name": "gone"}, {"section": "entrypoints", "action": "remove"},
         {"section": "entrypoints", "action": "set", "data": EP}, {"section": "entrypoints", "action": "odd", "name": "web", "data": EP},
         ep("q", "add", address=":443/udp"), ep("q", "add", address=":80/udp"), ep("q", "add", address=":443", http3=True), ep("q", "add", address=":53", http3={}),
         ep("q", "add", address=":53", http3=True), ep(80, "add", address=80), ep("caf\u00e9 \U0001f680", "add", address=":90")]
BAD_ENTRY = [ep("q", "add", **{**EP, **d}) for d in (
    *({"address": a} for a in ("x", ":0", ":65536", ":70000", "80", "1.2.3.4:80", "[::1]:80", "[::1]:80/udp", "::1:80", ":80/sctp", ":080", ":000443", "a b:80", None, 443, True,
                               4.5, [], {}, "host_a.b-c:1/TCP", ":80\n", "[g]:80", ":", "", " ", "\u00fc:80")),
    *({"read_timeout": v} for v in ("x", "1", "0", "007", "1.5", "1.5s", "10 s", "1h30m", "-1", "1us", "1\u00b5s", "1ns", None, 5, 5.5, True, "99999999999999999999999")),
    *({"http3": True, "http3_advertised_port": v} for v in ("x", "0", "65536", "065", "443", 443, None, 0, "1.0", "\u00b2", "-1", "9" * 30, [], True)),
    *({"trusted_ips": v} for v in ("x", "10.0.0.0/33", "10.0.0.1/8", "10.0.0.0/255.0.0.0", "10.0.0.0/0.255.255.255", "10.0.0.0/255.0.255.0", "::1", "::/0", "fe80::/129", "010.0.0.1",
                                   "1.2.3", "1.2.3.4/", "1.2.3.4/8/8", "1.2.3.4/08", "1.2.3.4/+8", "::1/64", "::ffff:1.2.3.4", "0.0.0.0/0.0.0.0", "1.2.3.4/0.0.0.0", "::/ffff::", None, 5, True, {}, {"a": 1},
                                   [1, "::1"], ["a b"], "x,y z", "10.0.0.0/8,,10.0.0.0/8")),
    {"proxy_trusted_ips": "bad", "trusted_ips": "worse"}, {"middlewares": None}, {"middlewares": ["a", "b"]}, {"middlewares": "a\u00a0b,\tc\n"}, {"redirect_to": None},
    {"underscore_headers": "other"}, {"underscore_headers": " KEEP "}, {"headers_strategy_key": "x", "underscore_headers": "keep"}, {"tls_enabled": "false"}, {"tls_enabled": 0},
    {"tls_enabled": True, "tls_options": "it's"}, {"middlewares": "true, 12, null, ~, a:b, #x"})]


def res(name, action="edit", **data):
    return {"section": "resolvers", "action": action, "name": name, "data": {"email": "new@example.com", "storage": "/new.json", **data}}


RESOLVERS = [res("fresh", "add"), res("fresh", "add", provider="cloudflare"), res("fresh", "add", challenge_type="httpChallenge"),
             res("fresh", "add", challenge_type="httpChallenge", http_entrypoint="alt"), res("fresh", "add", challenge_type="tlsChallenge"),
             res("fresh", "add", provider="ovh", dns_resolvers="1.1.1.1:53, 9.9.9.9:53", dns_delay="30", dns_disable_checks=True, ca_server=" https://ca/dir ", key_type="EC384",
                 eab_kid="k", eab_hmac="h", reuse_private_key=False),
             res("letsencrypt", provider="cloudflare"), res("letsencrypt", provider="cloudflare", dns_resolvers="1.1.1.1:53", dns_delay="2m"), res("letsencrypt", challenge_type="httpChallenge"),
             res("letsencrypt", challenge_type="tlsChallenge"), res("letsencrypt", challenge_type="odd"), res("letsencrypt", challenge_type=None),
             res("letsencrypt", provider="cloudflare", reuse_private_key=False), res("letsencrypt", provider="cloudflare", reuse_private_key=True),
             {**res("renamed", provider="x"), "old_name": "letsencrypt"}, {**res("renamed", provider="x"), "old_name": "gone"},
             {"section": "resolvers", "action": "add", "name": "bare", "data": {}}, {"section": "resolvers", "action": "edit", "name": "letsencrypt"},
             {"section": "resolvers", "action": "remove", "name": "letsencrypt"}, {"section": "resolvers", "action": "remove", "name": "gone"}]
BAD_RESOLVERS = [res("q", "add", **d) for d in (
    {"email": None}, {"email": 5}, {"email": 1.5}, {"email": True}, {"email": ["a"]}, {"email": {"b": [1]}}, {"email": ""}, {"email": "a: b"}, {"email": "x" * 100 + " y"}, {"storage": "true"},
    {"provider": None}, {"dns_delay": "x"}, {"dns_delay": "010"}, {"dns_delay": 7}, {"eab_kid": "k"}, {"eab_hmac": "h"}, {"eab_kid": "123", "eab_hmac": "0x1"}, {"ca_server": None},
    {"key_type": 5}, {"reuse_private_key": None}, {"reuse_private_key": "x"}, {"http_entrypoint": 80, "challenge_type": "httpChallenge"}, {"dns_disable_checks": "no"}, {"challenge_type": []})]


def plug(name, action="edit", **data):
    return {"section": "plugins", "action": action, "name": name, "data": data}


BOUNCER = {"moduleName": "github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin", "version": "v1.4.4"}
PLUGINS = [plug("fresh", "add", moduleName="github.com/a/b", version="v1"), plug("fresh", "add", moduleName="github.com/a/b", version="v1", local=True), plug("fresh", "add"),
           plug("bouncer", **BOUNCER), plug("bouncer", **{**BOUNCER, "version": "v2"}), plug("bouncer", **BOUNCER, local=True), plug("bouncer", moduleName=None, version=None),
           plug("geoblock", moduleName="github.com/PascalMinder/geoblock", version="v0.3.3"), plug("mine", moduleName="example.com/mine", local=True),
           plug("mine", moduleName="example.com/mine", version="v1"), plug("mine", "add", moduleName="example.com/mine", version="v1"), plug("bouncer", "add", moduleName="x", version=1.5),
           {**plug("renamed", **BOUNCER), "old_name": "bouncer"}, {**plug("renamed", moduleName="example.com/mine", local=True), "old_name": "mine"},
           {**plug("renamed", moduleName="m", version="v"), "old_name": "gone"},
           {"section": "plugins", "action": "remove", "name": "bouncer"}, {"section": "plugins", "action": "remove", "name": "mine"}, {"section": "plugins", "action": "remove", "name": "gone"}]


def put(section, **data):
    return {"section": section, "action": "set", "data": data}


LOGF = {"log_file": "/l.log"}
GENERAL = [put("api"), put("api", enabled=False), put("api", dashboard=False), put("api", dashboard=False, insecure=True, debug=True), put("api", dashboard=True, insecure=False), put("api", debug="x"),
           {"section": "api", "action": "edit", "name": "x"},
           put("log"), put("log", level="DEBUG"), put("log", level="error"), put("log", level="warn", log_format="json", log_file="/a.log", log_max_size="10", log_max_backups=3, log_max_age="07", log_compress=True),
           put("log", level="", log_max_size="10", log_compress=True), put("log", accessLog=True), put("log", level="INFO", accessLog=True, accessLogPath="/b.log", al_format="json", al_buffering="100",
               al_status_codes="200, 300-302 404", al_retry=True, al_min_duration="10ms", al_headers_mode="redact"),
           put("log", accessLog=True, al_headers_mode="keep"), put("log", accessLog=True, al_headers_mode="drop"),
           put("providers"), put("providers", docker=True), put("providers", file=True), put("providers", docker=True, file=True, dockerEndpoint="unix:///var/run/docker.sock", fileDirectory="/x"),
           put("providers", docker=True, dockerEndpoint="tcp://p:2375", dockerExposedByDefault=False, dockerWatch=False, file=True, fileDirectory="/new", fileWatch=False, providers_throttle="5s"),
           put("providers", docker=1, providers_throttle="10"),
           {"section": "providers", "action": "add", "name": "consul", "data": {"yaml_config": "endpoints:\n  - 127.0.0.1:8500\nrootKey: traefik\ntls: {ca: /x, n: 5, f: 1.50, b: True}\n"}},
           {"section": "providers", "action": "add", "name": "kubernetesCRD", "data": {}}, {"section": "providers", "action": "add", "name": "k", "data": {"yaml_config": "# only\n"}},
           {"section": "providers", "action": "edit", "name": "docker", "data": {"yaml_config": "network: 'other'\nlist:\n- \"a\"\n- 0x1F\n- ~\n- 010\n- 1e3\n"}},
           {"section": "providers", "action": "edit", "name": "swarm", "old_name": "docker", "data": {"yaml_config": "endpoint: x\n"}},
           {"section": "providers", "action": "edit", "name": "swarm", "old_name": "", "data": {"yaml_config": "endpoint: x\n"}},
           {"section": "providers", "action": "remove", "name": "docker"}, {"section": "providers", "action": "remove", "name": "file"}, {"section": "providers", "action": "remove", "name": "gone"},
           put("observability"), put("observability", ping=True), put("observability", prometheus=True), put("observability", prometheus=True, prom_ep_labels=False, prom_router_labels=True, prom_svc_labels=False),
           put("observability", ping=True, prometheus=True, tracing=True), put("observability", tracing=True, trace_service="tm", trace_sample="0.25", trace_endpoint="http://o:4318"),
           put("observability", tracing=True, trace_sample="1"),
           put("system"), put("system", check_new_version=False, send_usage=True, global_alias_headers=" Keep ", plugin_runtime="V2", rule_syntax="v2", strict_http_st=True, st_insecure=True,
               st_root_cas="/a.pem, /b.pem", st_max_idle="200", st_dial="30s", st_resp_header="5", st_idle_conn="90s", st_cipher_suites="TLS_AES_128_GCM_SHA256 TLS_AES_256_GCM_SHA384",
               st_min_version="VersionTLS12", st_max_version="VersionTLS13", st_curve_preferences=["X25519", "CurveP256"], tcp_st_cipher_suites=["TLS_AES_128_GCM_SHA256"],
               tcp_st_min_version="VersionTLS12", tcp_st_max_version="", tcp_st_curve_preferences=[]),
           put("system", global_alias_headers="", plugin_runtime="", strict_http_st=False, st_cipher_suites="", st_min_version="", st_max_version="", st_curve_preferences="",
               tcp_st_cipher_suites=None, tcp_st_min_version=None, tcp_st_max_version=None, tcp_st_curve_preferences=None),
           put("system", st_insecure=True, st_min_version="VersionTLS13"), put("system", tcp_st_min_version="VersionTLS13"), put("system", tcp_st_max_version="VersionTLS10", st_max_version="VersionTLS10"),
           put("system", strict_http_st="true"), put("system", plugin_runtime="v1"),
           {"section": "system", "action": "remove", "name": "x"}, {"section": "nope", "action": "set"}, {"section": "it's", "action": "set", "data": {}}]
BAD_GENERAL = [put("log", **d) for d in (
    {**LOGF, "log_max_size": "x"}, {**LOGF, "log_max_age": "1.5"}, {**LOGF, "log_max_backups": -1}, {**LOGF, "log_max_backups": "9" * 25}, {**LOGF, "log_max_size": None}, {"level": None}, {"level": 5},
    {"level": "tr\u00e4ce"}, {"log_format": "JSON"}, {"log_file": "a: b"})] + [put("log", accessLog=True, **d) for d in (
        {"al_buffering": "x"}, {"al_buffering": 0}, {"al_status_codes": "20"}, {"al_status_codes": "200,abc,3000"}, {"al_status_codes": 200}, {"al_min_duration": "fast"}, {"al_min_duration": 0}, {"accessLogPath": None},
        {"al_retry": "false"})] + [put("providers", docker=True, **d) for d in ({"providers_throttle": "x"}, {"providers_throttle": 0}, {"dockerEndpoint": None}, {"dockerWatch": None})] + [
    put("observability", tracing=True, trace_sample=v) for v in ("0", 1, 0.5, "1.0", "1.01", "-0.1", "x", "nan", "inf", "1e-5", ".5", "5.", "+0.5", "1_0", "0x1p-2", "", None, True, "-0", "0.30000000000000004", "1e-400")] + [
    put("system", **d) for d in ({"global_alias_headers": "x"}, {"global_alias_headers": None}, {"plugin_runtime": "v3"}, {"plugin_runtime": 2}, {"st_max_idle": "x"}, {"st_max_idle": 0}, {"st_dial": "x"}, {"st_idle_conn": "it's"},
        {"st_min_version": "x"}, {"st_min_version": "VersionTLS13", "st_max_version": "VersionTLS12"}, {"st_cipher_suites": "x"}, {"st_cipher_suites": 5}, {"tcp_st_curve_preferences": "x"},
        {"tcp_st_curve_preferences": [1]}, {"tcp_st_min_version": 5}, {"st_root_cas": None}, {"rule_syntax": None}, {"st_insecure": "no"})]
SHAPES = [{}, {"action": "set"}, {"section": "log"}, {"action": "add", "section": "resolvers"}, {"action": "add", "section": "resolvers", "name": "  "}, {"action": "add", "section": "resolvers", "name": None, "data": {}},
          {"action": "set", "section": "log", "data": None}, {"action": "set", "section": "log", "data": []}, {"action": "set", "section": "log", "data": "x"}, {"action": 5, "section": "log", "name": "x"},
          {"action": "set", "section": ["log"], "data": {}}, {"action": "remove", "section": "entrypoints", "name": ["web"]}, {"action": "edit", "section": "entrypoints", "name": "web", "old_name": None, "data": EP}]
ODD_PROVIDERS = ["a: [", "a:\n\tb: 1", "just text", "- a\n- b", "5", "a: 1\na: 2", "a: b: c", "'x", "a: 1\n---\nb: 2"]
EVERYWHERE = ENTRY + RESOLVERS + PLUGINS + GENERAL
ON_SOME = BAD_ENTRY + BAD_RESOLVERS + BAD_GENERAL + SHAPES + [
    {"section": "providers", "action": "edit", "name": "docker", "data": {"yaml_config": y}} for y in ODD_PROVIDERS]
