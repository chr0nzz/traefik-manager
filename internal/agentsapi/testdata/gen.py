import json
import os
import sys

sys.dont_write_bytecode = True
os.environ["TM_VIEWS_PREFIX"] = "tm-agentsapi-"
os.environ["TM_VIEWS_SECRET_KEY"] = "agentsapi-corpus-secret-key-0123456789"
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import common  # noqa: E402
from common import AG, PW, case, finish, ok, record, seal, setting, store  # noqa: E402

A = "/api/agents"
ALL = ("anon", "badkey", "key", "session", "session-nocsrf", "oidc", "de", "stale")
CONF = {"confirm_password": PW}
FULL = record(1, traefik_api_password="tp", traefik_api_url="http://u:p@t:8080/x", crowdsec_lapi_url="http://cs:8080", crowdsec_api_key=seal("cs"),
              crowdsec_machine_password=seal("mp"), git_backup_repo="https://u:tok@git.test/r.git", git_backup_token=seal("gt"), domains=["a.com"],
              visible_tabs={"docker": True, "certs": False}, provider_tabs_seen=["docker"], install_method="cli", created_at="2025")
OTHER_KEY = "gAAAAABpRJ4gAQEBAQEBAQEBAQEBAQEBAZ1mAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=="
LOST = record(1, api_key=OTHER_KEY, crowdsec_api_key=OTHER_KEY, crowdsec_lapi_url="http://cs:8080", git_backup_token=OTHER_KEY, git_backup_repo="https://git.test/r.git",
              crowdsec_machine_password=OTHER_KEY)
BADSHAPE = {"text": "just text\n", "list": "- id: a1\n", "map": "agents:\n  a1: {name: x}\n", "json-text": '"x"\n', "agents-text": '{"agents": "x"}\n'}

for who in ALL:
    case("list", "GET", A, caller=who)
    case("create", "POST", A, {"name": "n", "url": "http://n:1", **CONF}, caller=who)
    case("update", "PUT", A + "/a1", {"name": "n"}, caller=who)
    case("delete", "DELETE", A + "/a1", CONF, caller=who)
    case("rotate", "POST", A + "/a1/rotate-key", CONF, caller=who)
    case("health", "GET", A + "/a1/health", caller=who, script={AG + "/health": ok({"version": "1"})})
    case("resolvers", "GET", A + "/a1/cert-resolvers", caller=who)
    case("routes", "GET", A + "/a1/routes", caller=who, any_order=True)
for tname, tree in {"full": store(FULL, record(2)), "lost": store(LOST), "none": [], "empty": store(), "same-id": store(record(1), record(1, name="twin")),
                    "odd": store("x", {"id": "h", "name": "no url"}, record(1)), "unicode": store(record(1, name="caf\u00e9 \U0001f600"))}.items():
    case(f"list-{tname}", "GET", A, tree=tree)
    if tname != "odd":
        case(f"create-{tname}", "POST", A, {"name": "n", "url": "http://n:1", **CONF}, tree=tree)
        case(f"update-{tname}", "PUT", A + "/a1", {"name": "new"}, tree=tree)
        case(f"delete-{tname}", "DELETE", A + "/a1", CONF, tree=tree)
        case(f"rotate-{tname}", "POST", A + "/a1/rotate-key", CONF, tree=tree)
for bname, text in BADSHAPE.items():
    tree = [{"path": "agents.yml", "file": text}]
    for who in ("session", "de"):
        case(f"bad-{bname}-list", "GET", A, tree=tree, caller=who)
        case(f"bad-{bname}-create", "POST", A, {"name": "n", "url": "http://n:1", **CONF}, tree=tree, caller=who)
        case(f"bad-{bname}-create-empty", "POST", A, {}, tree=tree, caller=who)
        case(f"bad-{bname}-update", "PUT", A + "/a1", {"name": "n"}, tree=tree, caller=who)
        case(f"bad-{bname}-delete", "DELETE", A + "/a1", CONF, tree=tree, caller=who)
        case(f"bad-{bname}-rotate", "POST", A + "/a1/rotate-key", CONF, tree=tree, caller=who)

RAW = {"empty": "", "null": "null", "list": "[1]", "list-empty": "[]", "text": '"x"', "zero": "0", "number": "5", "false": "false", "broken": "{x", "object": "{}"}
for bname, raw in RAW.items():
    case(f"create-body-{bname}", "POST", A, raw)
    case(f"update-body-{bname}", "PUT", A + "/a1", raw)
    case(f"delete-body-{bname}", "DELETE", A + "/a1", raw)
    case(f"rotate-body-{bname}", "POST", A + "/a1/rotate-key", raw)
case("create-ctype", "POST", A, json.dumps({"name": "n", "url": "http://n"}), ctype="text/plain")
case("update-ctype", "PUT", A + "/a1", json.dumps({"name": "n"}), ctype="text/plain")
URLS = ["", "  ", "x", "http://", "http:///x", "ftp://x", "HTTP://x", "http://h/", " http://h// ", "https://h:1/p/", "http://?q", None, 5, ["http://x"], True]
for i, u in enumerate(URLS):
    case(f"create-url-{i}", "POST", A, {"name": "n", "url": u, **CONF})
    case(f"update-url-{i}", "PUT", A + "/a1", {"url": u, "current_api_key": "agent-key-1"})
for i, n in enumerate(["", "  ", None, 5, "x" * 120, " pad ", "caf\u00e9 \U0001f600", ["a"], {"a": 1}, False]):
    case(f"create-name-{i}", "POST", A, {"name": n, "url": "http://h", **CONF})
    case(f"update-name-{i}", "PUT", A + "/a1", {"name": n})
VALUES = [None, "", " x ", 5, 1.5, True, False, ["a", 1], {"a": True}, "***", "cli"]
FIELDS = ["install_method", "traefik_api_url", "cert_resolver", "config_path", "backup_keep_count", "acme_writable", "traefik_container", "crowdsec_lapi_url",
          "crowdsec_api_key", "crowdsec_machine_password", "git_backup_enabled", "git_backup_branch", "git_backup_token", "git_backup_auto_push",
          "git_backup_commit_message", "git_backup_repo", "traefik_api_password", "traefik_insecure_skip_verify", "domains", "visible_tabs", "git_host_backup",
          "git_host_branch", "tma_port", "unknown", "id", "api_key", "created_at", "provider_tabs_seen", "backup_dir"]
for f in FIELDS:
    for i, v in enumerate(VALUES):
        case(f"create-{f}-{i}", "POST", A, {"name": "n", "url": "http://h", f: v, **CONF})
        case(f"update-{f}-{i}", "PUT", A + "/a1", {f: v}, tree=store(FULL, record(2)))
case("create-domains", "POST", A, {"name": "n", "url": "http://h", "domains": "a.com b.com", **CONF})
case("update-domains", "PUT", A + "/a1", {"domains": "A.com, b.com  a.com"})
case("update-tabs", "PUT", A + "/a1", {"visible_tabs": {"docker": 1, "nope": True, "certs": 0, "crowdsec": "x"}})
case("update-unknown", "PUT", A + "/zz", {"name": "n"})
case("update-unknown-url", "PUT", A + "/zz", {"url": "http://new", "current_api_key": "x"})
case("update-unknown-bad", "PUT", A + "/zz", {"url": "x"})
for kname, given in {"none": None, "right": "agent-key-1", "padded": " agent-key-1 ", "wrong": "nope", "empty": "", "number": 5, "list": ["agent-key-1"], "unicode": "caf\u00e9"}.items():
    for uname, u in {"new": "http://new:1", "same": AG, "same-slash": AG + "/", "case": AG.upper()}.items():
        d = {"url": u} if given is None else {"url": u, "current_api_key": given}
        case(f"url-{uname}-{kname}", "PUT", A + "/a1", d)
        case(f"url-{uname}-{kname}-lost", "PUT", A + "/a1", d, tree=store(LOST))
case("url-key-wrong-de", "PUT", A + "/a1", {"url": "http://new", "current_api_key": "nope"}, caller="de")
MOVES = {
    "tp-new": {"traefik_api_url": "http://other:8080"}, "tp-path": {"traefik_api_url": "http://u:p@t:8080/y"}, "tp-same": {"traefik_api_url": "http://t:8080/x/"},
    "tp-pw": {"traefik_api_url": "http://other", "traefik_api_password": "n"}, "tp-stars": {"traefik_api_url": "http://other", "traefik_api_password": "***"},
    "tp-empty": {"traefik_api_url": ""}, "tp-masked": {"traefik_api_url": "http://***@t:8080/x"}, "tp-masked-changed": {"traefik_api_url": "http://***@t:8080/z"},
    "cs-new": {"crowdsec_lapi_url": "http://other:8080"}, "cs-slash": {"crowdsec_lapi_url": "http://CS:8080/"}, "cs-key": {"crowdsec_lapi_url": "http://o", "crowdsec_api_key": "k2"},
    "cs-both": {"crowdsec_lapi_url": "http://o", "crowdsec_api_key": "k2", "crowdsec_machine_password": "p2"}, "cs-empty": {"crowdsec_lapi_url": ""},
    "cs-null": {"crowdsec_lapi_url": None}, "git-new": {"git_backup_repo": "https://git.test/other.git"}, "git-case": {"git_backup_repo": "https://U:TOK@git.test/r.git/"},
    "git-masked": {"git_backup_repo": "https://***@git.test/r.git"}, "git-token": {"git_backup_repo": "https://x/y", "git_backup_token": "t2"},
    "git-empty": {"git_backup_repo": ""}, "git-masked-changed": {"git_backup_repo": "https://***@git.test/x.git"},
}
for mname, d in MOVES.items():
    case(f"move-{mname}", "PUT", A + "/a1", d, tree=store(FULL, record(2)))
    case(f"move-{mname}-lost", "PUT", A + "/a1", d, tree=store(LOST))
GIT = setting("git_backup_branch: ' trunk '\n")
HOSTED = store(record(1, git_host_backup=True), record(2, git_host_backup=True, git_host_branch="taken"), record(3, name="Third One", git_host_backup=True), record(4))
BRANCH = {
    "set": {"git_host_branch": "mine"}, "taken": {"git_host_branch": "taken"}, "host": {"git_host_branch": "trunk"}, "main": {"git_host_branch": "main"},
    "derived": {"git_host_branch": "third-one"}, "unsafe": {"git_host_branch": "a b;$(x)"}, "dash": {"git_host_branch": "-x"}, "empty": {"git_host_branch": ""},
    "null": {"git_host_branch": None}, "number": {"git_host_branch": 5}, "rename-taken": {"name": "Taken"}, "rename-third": {"name": "third one"}, "rename-symbols": {"name": "!!"},
    "rename-host": {"name": "Trunk"}, "rename-free": {"name": "Free \u00c9dge"}, "off": {"git_host_backup": False, "git_host_branch": "taken"}, "on": {"git_host_backup": True},
    "on-name": {"git_host_backup": True, "name": "taken"},
}
for bname, d in BRANCH.items():
    for aid in ("a1", "a4", "zz"):
        case(f"branch-{bname}-{aid}", "PUT", A + "/" + aid, d, tree=HOSTED, s=GIT)
        case(f"branch-{bname}-{aid}-main", "PUT", A + "/" + aid, d, tree=HOSTED)

for aname, d in {"none": {}, "wrong": {"confirm_password": "no"}, "code": {"confirm_code": "123"}, "number": {"confirm_password": 5}}.items():
    for who in ("session", "key", "oidc", "de"):
        for s in ("normal", "otp", "authoff", "oidc"):
            tag = f"confirm-{aname}-{s}"
            case(tag + "-create", "POST", A, {"name": "n", "url": "http://h", **d}, caller=who, s=s)
            case(tag + "-delete", "DELETE", A + "/a1", d, caller=who, s=s)
            case(tag + "-rotate", "POST", A + "/a1/rotate-key", d, caller=who, s=s)
case("rotate-unknown", "POST", A + "/zz/rotate-key", CONF)
case("rotate-unknown-unconfirmed", "POST", A + "/zz/rotate-key", {})
case("delete-unknown", "DELETE", A + "/zz", CONF)
OWNED = ("disabled_routes:\n  agent_a1::web: {protocol: http}\n  agent_a11::web: {protocol: http}\n  web: {protocol: http}\n"
         "managed_middlewares:\n  agent_a1::tp::x: {kind: k}\n  tp::x: {kind: k}\n")
CLONES = store(record(1), record(2)) + [{"path": "backups/git-agent-a1/f", "file": "x"}, {"path": "backups/git-agent-a2/f", "file": "x"}]
case("delete-owned", "DELETE", A + "/a1", CONF, s=setting(OWNED), tree=CLONES)
case("delete-owned-other", "DELETE", A + "/a2", CONF, s=setting(OWNED), tree=CLONES)
case("delete-owned-ledger", "DELETE", A + "/a1", CONF, s=setting("managed_middlewares:\n  agent_a1::tp::x: {kind: k}\n"), tree=CLONES)

H = {
    "ok": ok({"version": "1.17.0", "status": "ok"}), "no-version": ok({}), "charset": ok({"version": "x"}, ctype="application/json; charset=utf-8"),
    "text": ok("hi", ctype="text/plain"), "no-type": ok("{}", ctype=None), "bad-json": ok("<html>"), "empty": ok(""), "version-number": ok({"version": 5}),
    "version-null": ok({"version": None}), "s500": ok({"version": "1"}, 500, reason="Internal Server Error"), "s404": ok("nope", 404, "text/plain", "Not Found"),
    "s301": ok("", 301, None, "Moved", Location="https://x"), "s302-json": ok({"version": "1"}, 302), "s204": ok("", 204, None),
    **{k: {"raise": k} for k in common.RAISE},
}
for hname, spec in H.items():
    for who in ("session", "de"):
        case(f"health-{hname}", "GET", A + "/a1/health", script={AG + "/health": spec}, caller=who)
UPPER = store(record(1, url="http://AGENT.test:9000"))
for rname in ("health", "routes", "cert-resolvers"):
    case(f"upper-{rname}", "GET", f"{A}/a1/{rname}", tree=UPPER, any_order=True)
case("health-unknown", "GET", A + "/zz/health")
case("health-path", "GET", A + "/a1/health", tree=store(record(1, url="http://h/base/")), script={"http://h/base/health": ok({"version": "1"})})

R = f"GET {AG}/api/traefik/routers"
ST = f"GET {AG}/api/static"
LIVE = {"http": [{"tls": {"certResolver": "le"}}, {"tls": {"certResolver": " pad "}}, {"tls": {}}, {"tls": None}, {}, 5, {"tls": {"certResolver": "le"}}, {"tls": "x"},
                 {"tls": {"certResolver": 7}}], "tcp": [{"tls": {"certResolver": "tcp"}}], "udp": [{"tls": {"certResolver": "never"}}]}
STATIC = {
    "ok": ok({"content": "certificatesResolvers:\n  le: {}\n  dns: {acme: {}}\n  ' x ': {}\n"}), "none": ok({"content": "log: {}\n"}), "empty": ok({"content": ""}),
    "broken": ok({"content": "a: [\n"}), "list": ok({"content": "- a\n"}), "resolvers-list": ok({"content": "certificatesResolvers: [a]\n"}), "dup": ok({"content": "a: 1\na: 2\ncertificatesResolvers: {z: {}}\n"}),
    "null": ok({"content": None}), "no-content": ok({}), "json-null": ok("null"), "not-json": ok("x"), "s404": ok({"error": "x"}, 404), "s301": ok("", 301), "refused": {"raise": "refused"},
    "toml": ok({"content": "[certificatesResolvers.le]\n"}),
}
for sname, spec in STATIC.items():
    case(f"resolvers-static-{sname}", "GET", A + "/a1/cert-resolvers", script={R: ok(LIVE), ST: spec}, tree=store(record(1, cert_resolver="one, two ,,one")))
for lname, spec in {"list": ok("[]"), "null": ok("null"), "text": ok("x"), "s500": ok("{}", 500), "s302": ok("{}", 302), "timeout": {"raise": "read_timeout"},
                    "http-text": ok({"http": "abc"}), "http-null": ok({"http": None, "tcp": LIVE["tcp"]})}.items():
    case(f"resolvers-live-{lname}", "GET", A + "/a1/cert-resolvers", script={R: spec, ST: STATIC["ok"]})
case("resolvers-unknown", "GET", A + "/zz/cert-resolvers")

SV = f"GET {AG}/api/traefik/services"
CF = f"GET {AG}/api/configs"
DYN = ("http:\n  routers:\n    web: {rule: Host(`w`), service: web, middlewares: [m, web-headers]}\n    tpl: {rule: 'Host(`t`)', service: shared}\n"
       "    ext: {rule: Host(`e`), service: x@docker, tls: {certResolver: le}}\n    comp: {rule: a, service: w1}\n"
       "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}], serversTransport: web-transport}}\n    w1: {weighted: {services: [{name: web, weight: 1}]}}\n"
       "  middlewares:\n    web-headers: {headers: {stsSeconds: 1}}\n  serversTransports:\n    web-transport: {insecureSkipVerify: true}\n"
       "tcp:\n  routers:\n    db: {rule: HostSNI(`*`), service: db}\n  services:\n    db: {loadBalancer: {servers: [{address: 'd:1'}]}}\n"
       "udp:\n  routers:\n    dns: {entryPoints: [dns], service: dns}\n")
BFILE = "http:\n  routers:\n    lan: {rule: Host(`l`), service: shared}\n  services:\n    shared: {loadBalancer: {servers: [{url: 'http://s'}]}}\n    web: {loadBalancer: {servers: [{url: 'http://second'}]}}\n"
ROUTERS = {"http": [{"name": "web@file", "provider": "file", "rule": "Host(`w`)", "tls": {"options": "modern@file"}}, {"name": "tpl@file", "provider": "file", "rule": "Host(`real`)"},
                    {"name": "dock@docker", "provider": "docker", "rule": "Host(`d`)", "service": "dock", "status": "enabled", "tls": {"certResolver": "le"}},
                    {"name": "api@internal", "provider": "internal", "rule": "x", "service": "api@internal"}],
           "tcp": [{"name": "db@file", "provider": "file", "tls": {}}], "udp": [], "reachable": True, "complete": True}
SERVICES = {"http": [{"name": "dock@docker", "loadBalancer": {"servers": [{"url": "http://10.0.0.1"}]}}, {"name": "x@docker", "loadBalancer": {"servers": [{"url": "http://x"}]}}], "tcp": [], "udp": []}


TPL = "http:\n  routers:\n    tpl: {rule: 'Host(`{{ env \"H\" }}`)', service: shared}\n    dead: {rule: '{{ x }}', service: \"{{ s }}\"}\n"


def files(*pairs, **more):
    return ok({"files": [{"name": n, "content": t} for n, t in pairs], **more})


GOOD = {CF: files(("dynamic.yml", DYN), ("b.yml", BFILE), single=False), R: ok(ROUTERS), SV: ok(SERVICES)}
OWN = setting("disabled_routes:\n  agent_a1::dynamic.yml::off: {protocol: http, router: {rule: Host(`o`), service: shared}, service: {}, configFile: dynamic.yml}\n"
              "  agent_a1::t: {protocol: tcp, router: {rule: x, service: t}, service: {loadBalancer: {servers: [{address: 'a:1'}]}}, configFile: b.yml}\n"
              "  agent_a1::odd: 5\n  agent_a2::no: {protocol: http, router: {rule: x}}\n  local: {protocol: http, router: {rule: x}}\n"
              "managed_middlewares:\n  agent_a1::web-headers: {kind: route-headers, route: web}\n  agent_a1::svc::w1: {kind: composite-service}\n  web-headers: {kind: route-headers}\n"
              "self_route: {domain: tm.x, router_name: shared}\n")


def view(name, script, **kw):
    case(f"routes-{name}", "GET", A + "/a1/routes", script=script, any_order=True, **kw)


for s in ("normal", OWN):
    tag = "own-" if s == OWN else ""
    view(tag + "good", GOOD, s=s)
    view(tag + "one-file", {**GOOD, CF: files(("dynamic.yml", DYN), single=True)}, s=s)
    view(tag + "no-live", {CF: GOOD[CF], R: ok({}), SV: ok({})}, s=s)
view("german", {**GOOD, R: ok({"error": "x", "code": "traefik_unavailable", "params": {"detail": "boom"}}, 502, reason="Bad Gateway")}, caller="de")
for cname, text in {"broken": "http: [\n", "dup": "http: {}\nhttp: {}\n", "list": "- a\n", "text": "x\n", "empty": "", "null": "null\n", "http-text": "http: x\ntcp: {routers: 5}\n",
                    "crlf": BFILE.replace("\n", "\r\n"), "cr": BFILE.replace("\n", "\r"), "crlf-comment": "# c\r\n" + BFILE.replace("\n", "\r\n"), "comments": "# c\n" + BFILE + "# end\n",
                    "crlf-template": TPL.replace("\n", "\r\n"), "template-live": TPL, "template-middleware": TPL + "  middlewares:\n    m: {headers: {}}\n", "templates": "http:\n  routers:\n    a: {rule: {{ x }}, service: '{{ s }}'}\n", "template-key": "http:\n  routers:\n    '{{ k }}': {rule: x}\n",
                    "null-sections": "http:\n  routers:\ntcp:\n", "anchor": "http:\n  routers:\n    a: &x {rule: r}\n    b: *x\n", "unicode": BFILE.replace("`l`", "`caf\u00e9`")}.items():
    view(f"file-{cname}", {**GOOD, CF: files(("dynamic.yml", text), ("b.yml", BFILE))})
    view(f"file-{cname}-only", {**GOOD, CF: files(("dynamic.yml", text))}, caller="de")
for lname, spec in {"no-files": ok({}), "files-null": ok({"files": None}), "files-empty": ok({"files": []}), "list": ok("[]"), "null": ok("null"), "not-json": ok("<html>"),
                    "s500": ok({"error": "x"}, 500, reason="Internal Server Error"), "s401": ok({"error": "unauthorized", "code": "unauthorized"}, 401, reason="Unauthorized"),
                    "s301": ok("", 301), "items": ok({"files": [5, {"name": "a.yml"}, {"content": "x: 1"}, {"name": None, "content": "http: {}"}]}),
                    "path-name": files(("sub/a.yml", "- x\n")), **{k: {"raise": k} for k in common.RAISE}}.items():
    for who in ("session", "de"):
        view(f"configs-{lname}", {**GOOD, CF: spec}, caller=who)
for lname, spec in {"incomplete": ok({**ROUTERS, "complete": False}), "tcp-error": ok({**ROUTERS, "complete": False, "tcp_error": "tcp failed", "udp_error": "udp failed"}),
                    "udp-error": ok({**ROUTERS, "complete": False, "udp_error": "udp failed"}), "list": ok("[]"), "null": ok("null"), "not-json": ok("<html>"), "empty-body": ok(""),
                    "s500-text": ok("plain error", 500, "text/plain"), "s500-html": ok("<b>x</b>", 502, "text/html"), "s500-empty": ok("", 503), "s500-json": ok({"error": "e"}, 500),
                    "s500-json-no-error": ok({"x": 1}, 500), "s401": ok({"error": "u", "code": "unauthorized"}, 401), "s301": ok("", 301), "http-null": ok({"http": None}), "http-text": ok({"http": "ab"}),
                    **{k: {"raise": k} for k in common.RAISE}}.items():
    for who in ("session", "de"):
        view(f"routers-{lname}", {**GOOD, R: spec}, caller=who)
        view(f"services-{lname}", {**GOOD, SV: spec}, caller=who)
view("both-down", {CF: GOOD[CF], R: {"raise": "refused"}, SV: {"raise": "dns"}})
case("routes-unknown", "GET", A + "/zz/routes")
finish("views.json.gz")
