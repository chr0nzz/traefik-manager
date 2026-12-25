import gzip
import io
import json
import os
import shutil
import sys
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-pages-"
os.environ["TM_VIEWS_SECRET_KEY"] = "pages-corpus-secret-key-0123456789abcdef"
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))
sys.path.insert(0, str(HERE.parents[1] / "routes" / "testdata"))

import harness  # noqa: E402
from harness import CALLERS, CFG, CSRF, HASH, KEY, KEYS, NOW, OTP_KEY, OUTBOUND, PW, ROOT, SECRET, SESSIONS, SETTINGS, TMP, V1  # noqa: E402

import flask  # noqa: E402
import requests  # noqa: E402
from flask.json.tag import TaggedJSONSerializer  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

import shapes  # noqa: E402
import coverage_of_templates as coverage  # noqa: E402
from core import config as cfg_mod  # noqa: E402
from core import docker_api  # noqa: E402
from core import env as env_mod  # noqa: E402
from core import i18n  # noqa: E402
from core import settings as settings_mod  # noqa: E402

tm = harness.tm
os.umask(0o022)
C = str(CFG)
ASSETS = "9.8.7-1765432100"
tm.ASSET_VERSION = ASSETS
env_mod.BACKUP_DIR = str(CFG / "backups")
DEFAULT_DYNAMIC = "http:\n  routers: {}\n"
ENV_SRC = (V1 / "core" / "env.py").read_text()
ENV_BLOCK = ENV_SRC[ENV_SRC.index("_config_dir = os.environ.get('CONFIG_DIR', '').strip()"):
                    ENV_SRC.index("MULTI_CONFIG = len(CONFIG_PATHS) > 1") + len("MULTI_CONFIG = len(CONFIG_PATHS) > 1")]
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY",
          "CONFIG_DIR", "CONFIG_PATH", "TRAEFIK_INSECURE_SKIP_VERIFY", "DOMAINS", "CERT_RESOLVER", "LOG_LINE_STEPS",
          "CROWDSEC_LAPI_URL", "CROWDSEC_API_KEY", "CROWDSEC_MACHINE_ID", "CROWDSEC_MACHINE_PASSWORD"):
    os.environ.pop(k, None)
os.environ["HOSTNAME"] = "f00dcafe0001"
seen = coverage.install(tm.app.jinja_env)
tags = TaggedJSONSerializer()

TREE = []
DOCKER = [None]
HEADERS = {}
_orig_reset = harness.reset


def _clear():
    for p in CFG.iterdir():
        if p.name in (".secret_key", ".otp_key"):
            continue
        if p.is_dir() and not p.is_symlink():
            shutil.rmtree(p)
        else:
            p.unlink()


def _reset(spec, rates=None):
    _clear()
    (CFG / "dynamic.yml").write_text(DEFAULT_DYNAMIC)
    _orig_reset(spec, rates)
    for e in TREE:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(e["file"])
    exec(ENV_BLOCK, env_mod.__dict__)
    tm.ACTIVE_CONFIG_DIR = env_mod.ACTIVE_CONFIG_DIR
    env_mod._config_scan_at = 0.0
    env_mod._config_scan_mtime = 0
    cfg_mod.forget_parse()
    settings_mod._refused_logged.clear()
    env_mod.BASE_PATH = env_mod.base_path()
    tm.app.config["APPLICATION_ROOT"] = env_mod.BASE_PATH or "/"
    tm.app.config["SESSION_COOKIE_SECURE"] = os.environ.get("COOKIE_SECURE", "false").lower() == "true"


harness.reset = _reset
inner = tm.app.wsgi_app
DROP = {"set-cookie", "vary", "date", "content-type"}


def outer(environ, start_response):
    def start(status, headers, exc_info=None):
        HEADERS.clear()
        HEADERS.update({k: v for k, v in headers if k.lower() not in DROP})
        return start_response(status, headers, exc_info)
    app = tm._BasePathMiddleware(inner, env_mod.BASE_PATH) if env_mod.BASE_PATH else inner
    return app(environ, start)


tm.app.wsgi_app = outer


class _Container:
    def __init__(self, spec):
        self.id, self.name, self.labels = spec["id"], spec["name"], spec["labels"]


class _Docker:
    def list(self):
        if DOCKER[0] is None:
            raise OSError("no Docker")
        return [_Container(c) for c in DOCKER[0]]

    containers = property(lambda self: self)


ENDPOINT = [""]


def _endpoint(sender, **kw):
    ENDPOINT[0] = flask.request.endpoint or ""


flask.request_started.connect(_endpoint, tm.app)
docker_api.client = lambda timeout=None: _Docker()
SENT_HEADERS = ("Content-Type", "Authorization", "X-Api-Key")


def _fake_send(self, request, **kw):
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": request.body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": kw.get("verify", True) is not False, "timeout": kw.get("timeout")})
    spec = OUTBOUND["script"].get(request.url)
    if spec and spec.get("raise"):
        raise requests.exceptions.ConnectionError(spec["raise"])
    r = requests.Response()
    r.url, r.request = request.url, request
    r.status_code, r.reason, r._content, r.headers = 404, "Not Found", b"", CaseInsensitiveDict()
    if spec:
        r.status_code, r.reason = spec["status"], "OK"
        r._content = spec["body"].encode()
        r.headers = CaseInsensitiveDict(spec["headers"])
    r.encoding = requests.utils.get_encoding_from_headers(r.headers)
    return r


requests.sessions.Session.send = _fake_send
SETTINGS.clear()
CALLERS.clear()
SESSIONS.clear()
cases = []


def register(table, prefix, value):
    for name, known in table.items():
        if known == value:
            return name
    name = f"{prefix}{len(table)}"
    table[name] = value
    return name


def snapshot():
    out = {}
    skip = (".secret_key", ".otp_key", "notifications.yml", ".rate_limits.json", "manager.yml")
    for p in sorted(CFG.rglob("*")):
        rel = str(p.relative_to(CFG))
        if rel.split("/")[0] == ".locks" or rel in skip or rel.endswith(".lock"):
            continue
        mode = p.stat().st_mode & 0o777
        out[rel + "/" if p.is_dir() else rel] = "dir:%o" % mode if p.is_dir() else "%o:" % mode + p.read_text().replace(C, "<CFG>")
    return out


TRAEFIK = "http://traefik:8080"


def ok(obj):
    return {"status": 200, "headers": {"Content-Type": "application/json"}, "body": json.dumps(obj)}


def traefik(entrypoints=None, overview=None, live=True):
    out = {}
    for proto in ("http", "tcp", "udp"):
        for kind, src in (("routers", shapes.LIVE["file-mirror"]), ("services", shapes.SERVICES["some"])):
            out[f"{TRAEFIK}/api/{proto}/{kind}?per_page=1000"] = ok(src[proto] if live else [])
    if entrypoints is not None:
        out[f"{TRAEFIK}/api/entrypoints?per_page=1000"] = ok(entrypoints)
    if overview is not None:
        out[f"{TRAEFIK}/api/overview"] = ok(overview)
    return out


DOWN = {f"{TRAEFIK}/api/{proto}/{kind}?per_page=1000": {"raise": "refused"}
        for proto in ("http", "tcp", "udp") for kind in ("routers", "services")}
EPS = [{"name": "web", "address": ":80"}, {"name": "secure-in", "address": ":443"}]
OVERVIEW = {"providers": ["Docker", "File", "KubernetesCRD", "Redis"]}
CONTAINERS = [{"id": "aa11", "name": "whoami", "labels": {"traefik.http.routers.w.rule": "Host(`whoami.test`)"}},
              {"id": "f00dcafe0001aa", "name": "tm", "labels": {
                  "traefik.http.routers.tm.rule": "Host(`tm.labels.test`)",
                  "traefik.http.services.tm.loadbalancer.server.url": "http://tm:5000"}}]


def case(name, path, yaml, env=None, session=None, headers=None, method="GET", form=None, body=None, ctype=None, tree=(),
         script=None, docker=None):
    env = dict({"CONFIG_PATHS": "<CFG>/dynamic.yml", "STATIC_CONFIG_PATH": "<CFG>/traefik.yml"}, **(env or {}))
    spec = {"yaml": yaml, "env": {k: v.replace("<CFG>", C) for k, v in env.items()}}
    setting = register(SETTINGS, "s", spec)
    caller = register(CALLERS, "c", (register(SESSIONS, "v", session), dict(headers or {})))
    TREE[:] = tree
    DOCKER[0] = docker
    OUTBOUND["script"], OUTBOUND["sent"] = script if script is not None else traefik(), []
    if form is not None:
        body, ctype = requests.compat.urlencode(form), "application/x-www-form-urlencoded"
    c = harness.run(setting, caller, (name, method, path, body, ctype))
    if any(c["request"] == name for c in cases):
        sys.exit(f"two cases are named {name}")
    if c["status"] == 500:
        sys.exit(f"{name}: v1 answers 500")
    c["session"] = tags.tag(session) if session is not None else None
    c["cookie"] = tags.tag(c["cookie"]) if c["cookie"] is not None else None
    c["tree"] = [{"path": "dynamic.yml", "file": DEFAULT_DYNAMIC}] + [dict(e) for e in tree]
    c["after_tree"] = snapshot()
    c["sent"] = sorted(c["sent"], key=lambda s: s["url"])
    c["sent_any_order"] = c["cfg"] = True
    c["docker"] = docker
    c["endpoint"] = ENDPOINT[0]
    c["resp_headers"] = dict(HEADERS)
    length = c["resp_headers"].pop("Content-Length")
    c["logs"] = [[level, text.replace(C, "<CFG>")] for level, text in c["logs"]]
    if method != "HEAD" and int(length) != len(c["resp_body"].encode()):
        sys.exit(f"{name}: Content-Length {length} is not the length of the page")
    c["resp_body"] = c["resp_body"].replace(C, "<CFG>")
    cases.append(c)
    return c


ACCOUNT = f"setup_complete: true\nauth_enabled: true\npassword_hash: '{HASH}'\nsession_epoch: 2\notp_enabled: false\n" + KEYS
URL = f"traefik_api_url: {TRAEFIK}\n"
BASE = ACCOUNT + URL
OPEN = BASE.replace("auth_enabled: true", "auth_enabled: false")
FULL = BASE + (
    "domains: [example.com, home.example.org]\ncert_resolver: 'letsencrypt, internal'\ndefault_theme: light\n"
    "ui_prefs: {routeViewMode: list, showStatCards: false, statBarScope: 'services,live', layoutMode: fixed}\n"
    "log_line_steps: [50, 250, 1000, 7]\ncrowdsec_lapi_url: http://crowdsec:8080\ncrowdsec_api_key: lapi-key\n")
HOSTILE = """a'b"c<img src=x onerror=alert(1)>&amp;`${1}`{{ 7*7 }}\\\u2028\u00e9\U0001f600</script><!--"""


def quoted(text):
    return '"' + "".join(ch if " " <= ch <= "~" and ch not in '"\\' else "\\U%08X" % ord(ch) for ch in text) + '"'


Q = quoted(HOSTILE)
HOSTILE_CONFIG = f"""http:
  routers:
    {Q}: {{rule: {quoted("Host(`" + HOSTILE + "`)")}, service: {Q}, middlewares: [{Q}], entryPoints: [{Q}], tls: {{certResolver: {Q}}}}}
  services:
    {Q}: {{loadBalancer: {{servers: [{{url: {quoted("http://" + HOSTILE)}}}]}}}}
  middlewares:
    {Q}: {{headers: {{customRequestHeaders: {{{Q}: {Q}}}}}}}
    "</pre></script><script>alert(2)</script>": {{plugin: {{x: "</pre>"}}}}
tcp:
  middlewares:
    {Q}: {{ipAllowList: {{sourceRange: [{Q}]}}}}
"""
HOSTILE_YAML = BASE + (f"domains: [{Q}, '</script><script>alert(3)</script>', \"x' onclick='alert(4)\"]\ncert_resolver: {Q}\n"
                       f"oidc_enabled: true\noidc_display_name: {Q}\nself_route: {{domain: {Q}, service_url: {Q}, entry_point: {Q}}}\n")
DYNAMIC = shapes.CONFIGS["mixed"] + "  services:\n    u: {loadBalancer: {servers: [{address: 'u:53'}]}}\n"
STATIC = shapes.STATIC["eps"] + "certificatesResolvers:\n  letsencrypt: {}\n  ' from-static ': {}\n  5: {}\n"
FILES = [{"path": "dynamic.yml", "file": DYNAMIC}, {"path": "b.yml", "file": shapes.OTHER["b.yml"]}, {"path": "traefik.yml", "file": STATIC}]
MULTI = {"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/b.yml"}
FOLDER = {"CONFIG_DIR": "<CFG>/conf", "CONFIG_PATHS": ""}
IN_FOLDER = [{"path": "conf/" + e["path"] if e["path"] != "traefik.yml" else e["path"], "file": e["file"]} for e in FILES]
AUTH = {"authenticated": True, "epoch": 2, "last_active": NOW - 60, "csrf_token": CSRF, "auth_method": "password",
        "login_time": "2025-12-18T23:15:00+00:00"}
NEW = {k: v for k, v in AUTH.items() if k != "csrf_token"}
OTP = {"otp_pending": True, "otp_nonce": "nonce-1", "otp_started": int(NOW) - 5, "otp_epoch": 2, "otp_next": "", "otp_remember": False,
       "otp_must_change": False, "otp_setup_complete": True, "csrf_token": CSRF}
VISITOR = {"csrf_token": CSRF}
FLASHES = [("success", "Saved"), ("error", "Not saved"), ("error", HOSTILE), (HOSTILE, "odd category")]
WITH_OTP = BASE.replace("otp_enabled: false", "otp_enabled: true") + f"otp_secret: {SECRET}\n"
OIDC = "oidc_enabled: true\noidc_provider_url: https://id.example.test/realm\noidc_client_id: tm\noidc_client_secret: s3cret\n"
FORCED = BASE + "must_change_password: true\n"
FRESH = f"auth_enabled: true\nsetup_complete: false\notp_enabled: false\n{URL}"
TEMPORARY = FRESH + f"password_hash: '{HASH}'\nmust_change_password: true\nsession_epoch: 2\n"
RESET = BASE + "setup_password_reset: true\nmust_change_password: true\n"
RESET_OTP = WITH_OTP + "setup_password_reset: true\nmust_change_password: true\n"
SELF = shapes.CONFIGS["self-route"].replace("http://tm:5000", "http://traefik-manager:5000")

MODES = {
    "index-full": ("/", FULL, dict(env=MULTI, session=AUTH, tree=FILES)),
    "index-empty": ("/", BASE, dict(session=NEW)),
    "signin": ("/login", BASE, dict(session=None)),
    "signin-hint": ("/login?next=%2Fx%3Fa%3D1%26b%3D2", FORCED + OIDC, dict(session={"_flashes": FLASHES})),
    "signin-oidc-only": ("/login", BASE.replace("auth_enabled: true", "auth_enabled: false") + OIDC, dict(session=None)),
    "code": ("/login/otp", WITH_OTP, dict(session=OTP)),
    "forced": ("/force-change-password", FORCED, dict(session=AUTH)),
    "setup": ("/setup", FRESH, dict(session=None, script=traefik(EPS, OVERVIEW), docker=CONTAINERS)),
    "setup-temporary": ("/setup", TEMPORARY, dict(session=AUTH, script=traefik())),
    "reset": ("/setup", RESET, dict(session=None, script=traefik(EPS, OVERVIEW))),
    "reset-code": ("/setup", RESET_OTP, dict(session=None, script=traefik())),
}
ERRORS = {
    "signin-wrong": ("/login", BASE, VISITOR, {"password": "wrong", "next": "/"}),
    "signin-no-local": ("/login?next=/x", OPEN + OIDC, VISITOR, {"password": PW}),
    "signin-code-unreadable": ("/login", WITH_OTP.replace(SECRET, "gAAAAABnotarealtoken=="), VISITOR, {"password": PW, "next": "/y"}),
    "code-wrong": ("/login/otp", WITH_OTP, OTP, {"code": "000000"}),
    "forced-short": ("/force-change-password", FORCED, AUTH, {"new_password": "short", "confirm_password": "short"}),
    "forced-differs": ("/force-change-password", FORCED, AUTH, {"new_password": "long-enough-1", "confirm_password": "long-enough-2"}),
    "setup-no-domain": ("/setup", FRESH, VISITOR, {"domains": " ", "traefik_api_url": TRAEFIK}),
    "setup-no-url": ("/setup", FRESH, VISITOR, {"domains": "a.test"}),
    "setup-bad-url": ("/setup", FRESH, VISITOR, {"domains": "a.test", "traefik_api_url": "ftp://x"}),
    "setup-long-password": ("/setup", FRESH, VISITOR, {"domains": "a.test", "traefik_api_url": TRAEFIK, "password": "\u00e9" * 40}),
    "setup-differs": ("/setup", FRESH, VISITOR, {"domains": "a.test", "traefik_api_url": TRAEFIK, "password": "long-enough-1", "confirm": "x"}),
    "setup-notify-kind": ("/setup", FRESH, VISITOR, {"domains": "a.test", "traefik_api_url": TRAEFIK, "password": "long-enough-1",
                                                     "confirm": "long-enough-1", "notify_kind": "pigeon", "notify_url": "http://n.test"}),
    "setup-notify-missing": ("/setup", FRESH, VISITOR, {"domains": "a.test", "traefik_api_url": TRAEFIK, "password": "long-enough-1",
                                                        "confirm": "long-enough-1", "notify_kind": "telegram", "notify_token": "t"}),
    "reset-wrong": ("/setup", RESET, VISITOR, {"current": "wrong", "password": "long-enough-1", "confirm": "long-enough-1"}),
    "reset-short": ("/setup", RESET, VISITOR, {"current": PW, "password": "short", "confirm": "short"}),
    "reset-differs": ("/setup", RESET, VISITOR, {"current": PW, "password": "long-enough-1", "confirm": "long-enough-2"}),
    "reset-code-wrong": ("/setup", RESET_OTP, VISITOR, {"current": PW, "password": "long-enough-1", "confirm": "long-enough-1", "code": "1"}),
}

LANGUAGES = i18n.available_tags()
if len(LANGUAGES) != 16:
    print(f"the languages changed: {len(LANGUAGES)}", file=sys.stderr)


def error_case(name, spec, prefix=""):
    path, yaml, session, form = spec
    return case(name, prefix + path, yaml, session=session, method="POST", form=dict({"csrf_token": CSRF}, **form),
                script=traefik(EPS, OVERVIEW))


for tag in LANGUAGES:
    for name, (path, yaml, args) in MODES.items():
        case(f"{tag}/{name}", f"/{tag}{path}", yaml, **args)
    for name, spec in ERRORS.items():
        error_case(f"{tag}/{name}", spec, "/" + tag)
    saved = f"default_language: {tag}\n"
    case(f"{tag}/saved/index", "/", BASE + saved, session=AUTH)
    case(f"{tag}/saved/signin", "/login", BASE + saved)
    case(f"{tag}/query/signin", f"/login?lang={tag}&next=%2F", BASE)
    case(f"{tag}/browser/signin", "/login", BASE, headers={"Accept-Language": tag})
    case(f"{tag}/base/index", f"/tm/{tag}/", FULL, env=dict(MULTI, BASE_PATH="/tm"), session=AUTH, tree=FILES)
    case(f"{tag}/base/signin", f"/tm/{tag}/login?a=1&lang=de&a=2", BASE + OIDC, env={"BASE_PATH": "/tm"})
    case(f"{tag}/key/index", "/", BASE + saved, headers={"X-Api-Key": KEY})

for name, (path, yaml, args) in MODES.items():
    env = dict(args.get("env") or {}, BASE_PATH="/tm")
    rest = {k: v for k, v in args.items() if k != "env"}
    case(f"base/{name}", "/tm" + path, yaml, env=env, **rest)
    case(f"base-left-out/{name}", path, yaml, env=env, **rest)
    case(f"secure/{name}", path, yaml, env=dict(args.get("env") or {}, COOKIE_SECURE="true"), **rest)
    case(f"head/{name}", path, yaml, method="HEAD", **args)
for name, spec in ERRORS.items():
    error_case(f"error/{name}", spec)
case("base/nested", "/a/b/", FULL, env={"BASE_PATH": "/a/b/"}, session=AUTH, tree=FILES)
case("base/odd", "/", BASE, env={"BASE_PATH": "no-slash"}, session=AUTH)
case("base/hostile", "/t'\"<m>/login", BASE + OIDC, env={"BASE_PATH": "/t'\"<m>"})

case("index/folder", "/", FULL, env=FOLDER, session=AUTH, tree=IN_FOLDER)
case("index/folder-one-file", "/", BASE, env=FOLDER, session=AUTH, tree=[{"path": "conf/one.yml", "file": DYNAMIC}])
case("index/hostile", "/", HOSTILE_YAML, env=MULTI, session=dict(AUTH, _flashes=FLASHES),
     tree=[{"path": "dynamic.yml", "file": HOSTILE_CONFIG}, {"path": "b.yml", "file": DYNAMIC},
           {"path": "traefik.yml", "file": f"certificatesResolvers:\n  {Q}: {{}}\n"}])
hostile_file = "a'b<img src=x onerror=alert(1)>&\"c.yml"
case("index/hostile-file", "/", BASE, env={"CONFIG_DIR": "<CFG>/conf", "CONFIG_PATHS": ""}, session=AUTH,
     tree=[{"path": "conf/" + hostile_file, "file": HOSTILE_CONFIG}, {"path": "conf/two.yml", "file": DYNAMIC}])
case("index/hostile-query", "/?next=</script><script>alert(1)</script>&lang=fr&x='\"&x=%00%ff+%2B", BASE, session=AUTH)
for name, text in (("shapes-headers", "headers-variants"), ("shapes-middlewares", "mw-shapes"), ("shapes-services", "composites"),
                   ("shapes-transports", "transports"), ("shapes-tcp", "tcp"), ("shapes-udp", "udp"), ("shapes-templates", "templates"),
                   ("shapes-numbers", "big-ints"), ("shapes-unicode", "unicode"), ("shapes-lists", "lists"), ("shapes-tls", "tls-forms"),
                   ("broken", "broken"), ("odd-sections", "routers-str"), ("no-content", "empty")):
    case(f"index/{name}", "/", BASE, session=AUTH, tree=[{"path": "dynamic.yml", "file": shapes.CONFIGS[text]}])
case("index/disabled-routes", "/", BASE + "disabled_routes: " + json.dumps(shapes.DISABLED["mix"]) + "\n", session=AUTH, tree=FILES)
case("index/traefik-down", "/", FULL, env=MULTI, session=AUTH, tree=FILES, script=DOWN)
case("index/static-broken", "/", FULL, session=AUTH, tree=[{"path": "traefik.yml", "file": "certificatesResolvers: ["}])
case("index/static-odd", "/", FULL, session=AUTH, tree=[{"path": "traefik.yml", "file": "certificatesResolvers: [a]\n"}])
case("index/no-static", "/", FULL, env={"STATIC_CONFIG_PATH": ""}, session=AUTH)
case("index/no-domains", "/", BASE + "domains: []\ncert_resolver: ''\n", session=AUTH)
case("index/three-domains", "/", BASE + "domains: [a.test, b.test, c.test]\ncert_resolver: ' le ,, x '\n", session=AUTH)
case("index/auth-off", "/", OPEN, session=None)
case("index/auth-off-known", "/", OPEN + "auth_external_ack: true\n", session=None)
case("index/auth-off-env", "/", BASE, env={"AUTH_ENABLED": "false"}, session=None)
case("index/oidc", "/", OPEN + OIDC, session=dict(AUTH, auth_method="oidc"))
case("index/remembered", "/", BASE, session=dict(AUTH, _permanent=True))
case("index/crowdsec-machine", "/", BASE + "crowdsec_lapi_url: http://c:1\ncrowdsec_machine_id: m\ncrowdsec_machine_password: p\n", session=AUTH)
case("index/crowdsec-no-key", "/", BASE + "crowdsec_lapi_url: http://c:1\n", session=AUTH)
case("index/log-steps-env", "/", BASE, env={"LOG_LINE_STEPS": "5,10,20,40"}, session=AUTH)
case("index/from-env", "/", ACCOUNT, env={"DOMAINS": "e.test,f.test", "CERT_RESOLVER": "enva,envb", "TRAEFIK_API_URL": TRAEFIK}, session=AUTH)
for theme in ("system", "light", "neon"):
    case(f"index/theme-{theme}", "/", BASE + f"default_theme: {theme}\n", session=AUTH)
case("index/preferences", "/", BASE + "ui_prefs: {showStatCards: true, compactStatCards: true, showApiLink: true, unknownKey: '</script>', "
     "staticPlacement: tab, statBarScope: none, routeViewMode: grid}\n", session=AUTH)
case("index/anonymous", "/", BASE)
case("index/expired", "/", BASE, session=dict(AUTH, last_active=NOW - 7200))
case("index/old-epoch", "/", BASE, session=dict(AUTH, epoch=1))
case("index/must-change", "/", FORCED, session=AUTH)
case("index/wrong-key", "/", BASE, headers={"X-Api-Key": "tm_wrong"})
case("index/unknown-language", "/xx/", BASE, session=AUTH)
case("index/settings-unreadable", "/", "domains: [\n", session=AUTH)

for name, value in (("path", "/x?a=1&b=2"), ("other-site", "https://evil.test/"), ("slashes", "//evil.test"), ("script", "javascript:alert(1)"),
                    ("quote", HOSTILE), ("control", "/a\r\nb\x00")):
    case(f"signin/next-{name}", "/login?" + requests.compat.urlencode({"next": value}), BASE)
case("signin/hostile", "/login", HOSTILE_YAML, session={"_flashes": FLASHES})
case("signin/flash-one", "/login", BASE, session={"_flashes": [("error", "One")], "csrf_token": CSRF})
case("signin/oidc-no-name", "/login", BASE + OIDC + "oidc_display_name: ''\n")
case("signin/auto", "/login", BASE + OIDC + "oidc_auto_login: true\n")
case("signin/auto-off", "/login?auto=0", BASE + OIDC + "oidc_auto_login: true\n")
case("signin/auto-tried", "/login", BASE + OIDC + "oidc_auto_login: true\n", session={"oidc_auto_tried": True})
case("signin/hint-admin-password", "/login", FORCED, env={"ADMIN_PASSWORD": "env-Pass-1"})
case("signin/signed-in", "/login", BASE, session=AUTH)
case("signin/auth-off", "/login", OPEN)
case("signin/theme-system", "/login", BASE + "default_theme: system\n")
case("code/not-pending", "/login/otp", WITH_OTP)
case("code/expired", "/login/otp", WITH_OTP, session=dict(OTP, otp_started=int(NOW) - 601))
case("forced/not-needed", "/force-change-password", BASE, session=AUTH)
case("forced/anonymous", "/force-change-password", FORCED)
case("forced/key", "/force-change-password", FORCED, headers={"X-Api-Key": KEY})
case("setup/hostile", "/setup", FRESH + HOSTILE_YAML.split(KEYS)[1].replace(URL, ""), script=traefik(EPS, {"providers": ["Docker", HOSTILE]}))
case("setup/hostile-detected", "/setup", FRESH, script=traefik([{"name": HOSTILE, "address": ":443"}]),
     docker=[{"id": "f00dcafe0001", "name": "x", "labels": {
         "traefik.http.routers.a.rule": "Host(`" + HOSTILE.replace("`", "") + "`)",
         "traefik.http.services.a.loadbalancer.server.url": HOSTILE}}])
case("setup/existing-route", "/setup", FRESH, tree=[{"path": "dynamic.yml", "file": SELF}], script=traefik(EPS))
case("setup/saved-route", "/setup", FRESH + "self_route: {domain: saved.test, service_url: 'http://s:1', entry_point: ep}\n", script=traefik(EPS))
case("setup/entrypoint-first", "/setup", FRESH, script=traefik([{"name": "only", "address": ":80"}]))
case("setup/traefik-down", "/setup", FRESH, script={})
case("setup/done", "/setup", BASE, session=AUTH)
case("setup/done-must-change", "/setup", FORCED, session=AUTH)
case("setup/password-set", "/setup", TEMPORARY)
case("setup/auth-off", "/setup", FRESH.replace("auth_enabled: true", "auth_enabled: false"))
case("setup/settings-unreadable", "/setup", "domains: [\n")

for name, path, env in (("plain", "", {}), ("base", "/tm", {"BASE_PATH": "/tm"}), ("base-left-out", "", {"BASE_PATH": "/tm"}),
                        ("language", "/fr", {}), ("base-language", "/tm/fa", {"BASE_PATH": "/tm"}), ("secure", "", {"COOKIE_SECURE": "true"})):
    case(f"manifest/{name}", path + "/static/manifest.json", BASE, env=env)
case("manifest/signed-in", "/static/manifest.json", BASE, session=AUTH)
case("manifest/must-change", "/static/manifest.json", FORCED, session=AUTH)
case("manifest/head", "/static/manifest.json", BASE, method="HEAD")

for name, spec in ERRORS.items():
    if name in ("signin-wrong", "code-wrong", "forced-short", "setup-no-domain", "reset-wrong"):
        path, yaml, session, form = spec
        case(f"no-csrf/{name}", path, yaml, session=session, method="POST", form=form)


def form_case(name, path, yaml, session, form, **args):
    return case(name, path, yaml, session=session, method="POST", form=dict({"csrf_token": CSRF}, **form),
                script=traefik(EPS, OVERVIEW), **args)


GOOD = {"password": PW}
form_case("done/signin", "/login", BASE, VISITOR, dict(GOOD, next="/x"))
form_case("done/signin-remember", "/fr/login", BASE, VISITOR, dict(GOOD, remember="on", next="//evil.test"))
form_case("done/signin-base", "/tm/login", BASE, VISITOR, dict(GOOD, next="/x"), env={"BASE_PATH": "/tm"})
form_case("done/signin-must-change", "/login", FORCED, VISITOR, GOOD)
form_case("done/signin-to-code", "/login", WITH_OTP, VISITOR, dict(GOOD, next="/x"))
harness.pyotp.totp.datetime.datetime.now(None)
CODE = harness.pyotp.TOTP(SECRET).at(int(NOW))
form_case("done/code", "/login/otp", WITH_OTP, dict(OTP, otp_next="/x"), {"code": CODE})
form_case("done/code-epoch", "/login/otp", WITH_OTP, dict(OTP, otp_epoch=1), {"code": CODE})
form_case("done/forced", "/force-change-password", FORCED, AUTH, {"new_password": "long-enough-1", "confirm_password": "long-enough-1"})
form_case("done/reset", "/setup", RESET_OTP, VISITOR, {"current": PW, "password": "long-enough-1", "confirm": "long-enough-1", "code": CODE})
form_case("done/setup", "/setup", FRESH, VISITOR, {
    "domains": "a.test, b.test", "cert_resolver": "le", "traefik_api_url": TRAEFIK, "password": "long-enough-1", "confirm": "long-enough-1",
    "visible_tabs": '{"docker": true}', "self_route_domain": "tm.a.test", "default_theme": "light", "default_language": "fr"})
form_case("done/setup-temporary", "/setup", TEMPORARY, AUTH, {"domains": "a.test", "traefik_api_url": TRAEFIK})
form_case("done/logout", "/logout", BASE, AUTH, {})
OUTBOUND.clear()

POOL = []
IDS = {}
LINES = []
WHERE = {}


def runs(text):
    page = []
    fresh = len(POOL)
    for line in text.split("\n"):
        if line not in IDS:
            IDS[line] = len(POOL)
            POOL.append(line)
        page.append(IDS[line])
    out = []
    i = 0

    def take(n):
        for line in page[i:i + n]:
            WHERE.setdefault(line, []).append(len(LINES))
            LINES.append(line)

    while i < len(page):
        here = len(LINES)
        if page[i] == fresh:
            n = 0
            while i + n < len(page) and page[i + n] == fresh + n:
                n += 1
            fresh += n
            out += [0, n]
            take(n)
            i += n
            continue
        best, back = 0, 0
        for start in reversed(WHERE[page[i]][-40:]):
            n = 0
            while i + n < len(page) and start + n < here and LINES[start + n] == page[i + n]:
                n += 1
            if n > best:
                best, back = n, here - start
        if not best:
            sys.exit("a line of a page is neither new nor in an earlier page")
        out += [back, best]
        take(best)
        i += best
    return out


pages = 0
for c in cases:
    if c["resp_body"].startswith("<!DOCTYPE html>"):
        pages += 1
        c["page"] = runs(c["resp_body"])
        c["resp_body"] = ""
problems = coverage.missing(seen, V1 / "templates")
if problems:
    sys.exit("the cases do not reach every part of the templates:\n" + "\n".join(problems))
meta = {"dns": {}, "new_password": "long-enough-1", "env": {"BACKUP_DIR": "<CFG>/backups", "HOSTNAME": os.environ["HOSTNAME"]}, "now": NOW,
        "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY, "inactivity_minutes": 30, "asset_version": ASSETS,
        "trusted_proxies": os.environ["TRUSTED_PROXIES"], "languages": list(LANGUAGES),
        "settings": {k: {"yaml": v["yaml"], "env": {ek: ev.replace(C, "<CFG>") for ek, ev in v["env"].items()}} for k, v in SETTINGS.items()}}
blob = json.dumps({"meta": meta, "pool": POOL, "cases": cases}, sort_keys=True, ensure_ascii=False, separators=(",", ":")).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "pages.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    print(f"{target.name}: {len(cases)} cases, {pages} pages, up to date")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(blob)
target.write_bytes(buf.getvalue())
print(f"{len(cases)} cases, {pages} pages, {len(blob) >> 10} KB of text, {len(buf.getvalue()) >> 10} KB stored")
