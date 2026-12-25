import base64
import gzip
import html
import io
import json
import os
import re
import shutil
import sys
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-setup-"
os.environ["TM_VIEWS_SECRET_KEY"] = "setup-corpus-secret-key-0123456789abcdef"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import CALLERS, CFG, CSRF, HASH, KEY, KEYS, NOW, OTP_KEY, OUTBOUND, PW, ROOT, SECRET, SESSIONS, SETTINGS, TMP, V1, pyotp  # noqa: E402

import requests  # noqa: E402
from flask.json.tag import TaggedJSONSerializer  # noqa: E402
from requests.compat import urlencode  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

from core import config as cfg_mod  # noqa: E402
from core import docker_api  # noqa: E402
from core import env as env_mod  # noqa: E402
from core import git as git_mod  # noqa: E402
from core import i18n  # noqa: E402
from core import reachability  # noqa: E402

tm = harness.tm
tags = TaggedJSONSerializer()
os.umask(0o022)
C = str(CFG)
FORM = "application/x-www-form-urlencoded"
NEW = "Brand-New-Pass-2"
HEADERS = {}
DROP = {"set-cookie", "vary", "date", "content-type"}
DYNAMIC = "http:\n  routers: {}\n"
ENV_SRC = (V1 / "core" / "env.py").read_text()
ENV_BLOCK = ENV_SRC[ENV_SRC.index("_config_dir = os.environ.get('CONFIG_DIR', '').strip()"):
                    ENV_SRC.index("MULTI_CONFIG = len(CONFIG_PATHS) > 1") + len("MULTI_CONFIG = len(CONFIG_PATHS) > 1")]
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY", "CONFIG_DIR", "CONFIG_PATH",
          "TRAEFIK_INSECURE_SKIP_VERIFY", "DOMAINS", "CERT_RESOLVER", "LOG_LINE_STEPS"):
    os.environ.pop(k, None)
os.environ["HOSTNAME"] = "f00dcafe0001"
env_mod.BACKUP_DIR = str(CFG / "backups")
TREE, DOCKER, GIT = [], [None], [None]
_reset = harness.reset


def reset(spec, rates=None):
    for p in CFG.iterdir():
        if p.name not in (".secret_key", ".otp_key"):
            shutil.rmtree(p) if p.is_dir() and not p.is_symlink() else p.unlink()
    (CFG / "dynamic.yml").write_text(DYNAMIC)
    _reset(spec, rates)
    if spec["yaml"] is MISSING:
        (CFG / "manager.yml").unlink()
    for e in TREE:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        if e.get("dir"):
            p.mkdir()
        elif "link" in e:
            p.symlink_to(e["link"].replace("<CFG>", C))
        else:
            p.write_text(e["file"])
    exec(ENV_BLOCK, env_mod.__dict__)
    tm.ACTIVE_CONFIG_DIR = env_mod.ACTIVE_CONFIG_DIR
    env_mod._config_scan_at, env_mod._config_scan_mtime = 0.0, 0
    cfg_mod.forget_parse()
    env_mod.BASE_PATH = env_mod.base_path()
    tm.app.config["APPLICATION_ROOT"] = env_mod.BASE_PATH or "/"
    tm.app.config["SESSION_COOKIE_SECURE"] = os.environ.get("COOKIE_SECURE", "false").lower() == "true"


inner = tm.app.wsgi_app


def outer(environ, start_response):
    def start(status, headers, exc_info=None):
        HEADERS.clear()
        HEADERS.update({k: v for k, v in headers if k.lower() not in DROP})
        return start_response(status, headers, exc_info)
    app = tm._BasePathMiddleware(inner, env_mod.BASE_PATH) if env_mod.BASE_PATH else inner
    return app(environ, start)


class _Container:
    def __init__(self, spec):
        self.id, self.name, self.labels = spec["id"], spec["name"], spec["labels"]


class _Refused(Exception):
    response = type("R", (), {"status_code": 403})()


class _Docker:
    def list(self):
        if DOCKER[0] is None:
            raise OSError("no Docker")
        if DOCKER[0] == "refused":
            raise _Refused()
        return [_Container(c) for c in DOCKER[0]]

    containers = property(lambda self: self)


docker_api.client = lambda timeout=None: _Docker()
SENT_HEADERS = ("Content-Type", "Authorization", "X-Api-Key")
RAISES = {"refused": requests.exceptions.ConnectionError, "timeout": requests.exceptions.ConnectTimeout, "read_timeout": requests.exceptions.ReadTimeout}


def fake_send(self, request, **kw):
    timeout = kw.get("timeout")
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": request.body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": kw.get("verify", True) is not False, "timeout": timeout})
    spec = OUTBOUND["script"].get(request.url)
    if spec and spec.get("raise"):
        raise RAISES[spec["raise"]](spec["raise"])
    r = requests.Response()
    r.url, r.request = request.url, request
    r.status_code, r.reason, r._content, r.headers = 404, "Not Found", b"", CaseInsensitiveDict()
    if spec:
        r.status_code, r.reason = spec["status"], spec.get("reason", "OK")
        r._content = spec["body"].encode()
        r.headers = CaseInsensitiveDict(spec["headers"])
    r.encoding = requests.utils.get_encoding_from_headers(r.headers)
    return r


DNS = {"traefik": ["172.18.0.2"], "lapi.test": ["172.18.0.3"], "git.test": ["172.18.0.4"], "meta.test": ["169.254.169.254"], "both.test": ["172.18.0.5", "169.254.1.1"]}


def fake_dns(host, port, *a, **kw):
    import ipaddress
    import socket
    try:
        ips = [str(ipaddress.ip_address(host))]
    except ValueError:
        if host not in DNS:
            raise socket.gaierror(-2, "Name or service not known") from None
        ips = DNS[host]
    return [(10 if ":" in ip else 2, 1, 6, "", (ip, port or 0)) for ip in ips]


def fake_git(args, cwd=None, credentials=None, extra_config=None, pin_url=None, env_extra=None):
    if git_mod._git_pin(pin_url, cwd) is None:
        return "", "", git_mod.PIN_REFUSED
    OUTBOUND["git"] = {"url": args[-1], "username": (credentials or {}).get("username", ""), "token": (credentials or {}).get("token", "")}
    return "", GIT[0] or "", 1 if GIT[0] is not None else 0


reachability.socket.getaddrinfo = fake_dns
requests.sessions.Session.send = fake_send
tm._git_run = fake_git
harness.reset = reset
tm.app.wsgi_app = outer
for table in (SETTINGS, CALLERS, SESSIONS):
    table.clear()

TRAEFIK = "http://traefik:8080"
MISSING = "\n"


def ok(obj):
    return {"status": 200, "headers": {"Content-Type": "application/json"}, "body": json.dumps(obj)}


EPS = [{"name": "web", "address": ":80"}, {"name": "secure-in", "address": ":443"}]
LIVE = {f"{TRAEFIK}/api/entrypoints?per_page=1000": ok(EPS), f"{TRAEFIK}/api/overview": ok({"providers": ["Docker", "File", "Redis"]})}
URL = f"traefik_api_url: {TRAEFIK}\n"
FRESH = f"auth_enabled: true\nsetup_complete: false\notp_enabled: false\nsession_epoch: 2\n{URL}"
WITH_PW = FRESH + f"password_hash: '{HASH}'\n"
TEMPORARY = WITH_PW + "must_change_password: true\n"
DONE = WITH_PW.replace("setup_complete: false", "setup_complete: true") + KEYS
RESET = DONE + "setup_password_reset: true\nmust_change_password: true\n"
OTP = f"otp_secret: {SECRET}\n"
RESET_OTP = RESET.replace("otp_enabled: false", "otp_enabled: true") + OTP
OIDC = "oidc_enabled: true\noidc_provider_url: https://id.example.test/realm\noidc_client_id: tm\noidc_client_secret: s3cret\n"


def shut(yaml):
    return yaml.replace("auth_enabled: true", "auth_enabled: false")


def setting(name, yaml, **env):
    SETTINGS[name] = {"yaml": yaml, "env": dict({"CONFIG_PATHS": C + "/dynamic.yml"}, **{k: v.replace("<CFG>", C) for k, v in env.items()})}


setting("no-file", MISSING)
setting("fresh", FRESH)
setting("with-password", WITH_PW + KEYS)
setting("temporary", TEMPORARY + KEYS)
setting("done", DONE)
setting("done-must-change", DONE + "must_change_password: true\n")
setting("reset", RESET)
setting("reset-otp", RESET_OTP)
setting("reset-otp-unreadable", RESET_OTP.replace(SECRET, "gAAAAABnotarealtoken=="))
setting("reset-otp-corrupt", RESET_OTP.replace(SECRET, "'0189!!'"))
setting("reset-fresh", TEMPORARY + "setup_password_reset: true\n")
setting("reset-no-password", RESET.replace(f"password_hash: '{HASH}'\n", ""))
setting("reset-admin", RESET, ADMIN_PASSWORD="env-Pass-1")
setting("reset-open", shut(RESET))
setting("reset-oidc-only", shut(RESET) + OIDC)
setting("fresh-admin", FRESH, ADMIN_PASSWORD="env-Pass-1")
setting("temporary-admin", TEMPORARY, ADMIN_PASSWORD="env-Pass-1")
setting("fresh-open", shut(FRESH))
setting("fresh-env-open", FRESH, AUTH_ENABLED="false")
setting("fresh-env-on", shut(FRESH), AUTH_ENABLED="true")
setting("fresh-oidc-only", shut(FRESH) + OIDC)
setting("old-with-password", WITH_PW.replace("otp_enabled: false\n", ""))
setting("fresh-secure", FRESH, COOKIE_SECURE="true")
setting("fresh-base", FRESH, BASE_PATH="/tm")
setting("fresh-dir", FRESH, CONFIG_DIR="<CFG>/dyn")
setting("fresh-channels", FRESH + "notification_channels:\n- {id: ch_1, name: Old, kind: ntfy, url: 'https://n.test/a', categories: [config]}\n")
setting("fresh-user", FRESH + "traefik_api_user: u\ntraefik_api_password: p\n")
setting("limit-2", RESET_OTP, LOGIN_FAILURE_LIMIT="2 per minute", OTP_FAILURE_LIMIT="2 per minute")
setting("limit-off", RESET_OTP, LOGIN_FAILURE_LIMIT="off", OTP_FAILURE_LIMIT="off")
setting("locked", "domains: [\n")
SETTINGS["no-file"]["env"]["TRAEFIK_API_URL"] = TRAEFIK

AUTH = {"authenticated": True, "epoch": 2, "last_active": NOW - 60, "csrf_token": CSRF, "auth_method": "password", "login_time": "2025-12-18T23:15:00+00:00"}
VISITOR = {"csrf_token": CSRF}


def caller(name, session, **headers):
    SESSIONS[name] = session
    CALLERS[name] = (name, {k.replace("_", "-"): v for k, v in headers.items()})


caller("anon", None)
caller("visitor", VISITOR)
caller("visitor-old", dict(VISITOR, left="over"))
caller("visitor-fetch", VISITOR, X_Requested_With="fetch")
caller("visitor-header", VISITOR, X_CSRF_Token=CSRF)
caller("visitor-key", VISITOR, X_Api_Key=KEY)
caller("visitor-french", VISITOR, Accept_Language="fr")
caller("visitor-proxied", VISITOR, X_Forwarded_For="198.51.100.4")
caller("key", None, X_Api_Key=KEY)
caller("signed-in", AUTH)
caller("signed-in-header", AUTH, X_CSRF_Token=CSRF)
caller("signed-in-permanent", dict(AUTH, _permanent=True), X_CSRF_Token=CSRF)
caller("signed-in-oidc", dict(AUTH, auth_method="oidc"), X_CSRF_Token=CSRF)
caller("not-quite", dict(AUTH, authenticated="yes"), X_CSRF_Token=CSRF)
caller("stale", dict(AUTH, epoch=1), X_CSRF_Token=CSRF)
caller("idle", dict(AUTH, last_active=NOW - 7200), X_CSRF_Token=CSRF)
OLD_SESSIONS = {"stale", "idle"}

cases = []


def summary(page):
    def words(markup):
        return " ".join(html.unescape(re.sub(r"<[^>]*>", " ", markup)).split())
    return json.dumps([
        ["lang", *re.search(r'<html lang="([^"]*)" dir="([^"]*)"', page).groups()],
        *[["banner", kind, words(rest)] for kind, rest in re.findall(r'<div (?:id="globalError" )?class="banner banner-(\w+)[^"]*"[^>]*>(.*?)</div>', page, re.S)],
        *[["input", name, html.unescape(value)] for name, value in re.findall(r'<input type="(?:hidden|text)"[^>]* name="(\w+)"[^>]*? value="([^"]*)"', page)],
        *[["field", name] for name in re.findall(r'<input type="password"[^>]* name="(\w+)"', page)],
        *[["form", html.unescape(target)] for target in re.findall(r'<form[^>]* action="([^"]*)"', page)],
    ], ensure_ascii=False)


def snapshot():
    out = {}
    skip = (".secret_key", ".otp_key", "notifications.yml", ".rate_limits.json", "manager.yml")
    for p in sorted(CFG.rglob("*")):
        rel = str(p.relative_to(CFG))
        if rel.split("/")[0] == ".locks" or rel in skip or rel.endswith(".lock"):
            continue
        if p.is_symlink():
            out[rel] = "link:" + os.readlink(p).replace(C, "<CFG>")
            continue
        mode = p.stat().st_mode & 0o777
        out[rel + "/" if p.is_dir() else rel] = "dir:%o" % mode if p.is_dir() else "%o:" % mode + p.read_text().replace(C, "<CFG>")
    return out


def case(name, setting, caller, path="/setup", form=None, method=None, body=None, ctype=None, rates=None, tree=(), script=None, docker=None, git=None,
         differs="", status=None):
    if form is not None:
        body, ctype = urlencode(form), FORM
    method = method or ("GET" if body is None else "POST")
    TREE[:], DOCKER[0], GIT[0] = tree, docker, git
    OUTBOUND["script"], OUTBOUND["sent"] = LIVE if script is None else script, []
    OUTBOUND.pop("git", None)
    c = harness.run(setting, caller, (name, method, path, body, ctype), rates)
    if SETTINGS[setting]["yaml"] is MISSING:
        c["before"]["manager.yml"] = None
    if isinstance(body, bytes):
        c["body"], c["body_b64"] = None, base64.b64encode(body).decode()
    if c["status"] == 500 and status != 500 or status is not None and c["status"] != status:
        sys.exit(f"{setting}/{caller}/{name}: v1 answers {c['status']}")
    for key in ("session", "cookie"):
        c[key] = tags.tag(c[key]) if c[key] is not None else None
    c["cfg"] = c["sent_any_order"] = True
    c["sent"] = sorted(c["sent"], key=lambda s: s["url"])
    c["docker"], c["git"], c["git_asked"] = docker, git, OUTBOUND.get("git")
    c["tree"] = [{"path": "dynamic.yml", "file": DYNAMIC}] + [dict(e) for e in tree]
    c["after_tree"] = snapshot()
    c["resp_headers"] = dict(HEADERS)
    if "Allow" in HEADERS:
        c["resp_headers"]["Allow"] = ", ".join(sorted(HEADERS["Allow"].split(", ")))
    c["logs"] = [[level, text.replace(C, "<CFG>")] for level, text in c["logs"]]
    if c["resp_body"].startswith("<!DOCTYPE html>"):
        c["resp_body"] = summary(c["resp_body"])
        c["resp_headers"]["Content-Length"] = "*"
    elif method == "HEAD" and c["status"] == 200:
        c["resp_headers"]["Content-Length"] = "*"
    if not differs and setting in ("reset-otp-unreadable", "reset-otp-corrupt") and past_the_password(c):
        differs = NO_SECRET
    if differs:
        c["differs"], c["why"] = True, differs
    cases.append(c)
    return c


def past_the_password(c):
    return any(line in text for _, text in c["logs"] for line in ("Password reset completed", "OTP verify error", "wrong two-factor code")) \
        or any(text in c["resp_body"] for text in ("at least 8 characters", "Passwords do not match", "72 bytes"))


def wizard(**more):
    return dict({"csrf_token": CSRF, "domains": "a.test, b.test", "cert_resolver": "le", "traefik_api_url": TRAEFIK, "visible_tabs": '{"docker": true, "logs": 1, "x": true}',
                 "password": NEW, "confirm": NEW}, **more)


def back(**more):
    return dict({"csrf_token": CSRF, "current": PW, "password": NEW, "confirm": NEW, "code": RIGHT}, **more)


RIGHT = pyotp.TOTP(SECRET).at(int(NOW))
EARLIER, LATER, TOO_OLD = (pyotp.TOTP(SECRET).at(int(NOW) + d) for d in (-30, 30, -60))
FULL = dict(traefik_api_user=" admin ", traefik_api_password=" p w ", self_route_domain="tm.a.test", self_route_service="http://tm:5000", self_route_entry_point="ep",
            crowdsec_lapi_url="http://lapi.test:8080", crowdsec_api_key=" k1 ", crowdsec_machine_id="m", crowdsec_machine_password="mp",
            git_backup_repo="https://git.test/r.git", git_backup_branch="", git_backup_username="gu", git_backup_token="gt", git_backup_auto_push="on",
            notify_kind=" Telegram ", notify_token="t1", notify_token2="t2", geoip_enabled="on", default_theme=" Light ", default_language="pt-BR")
NO_SECRET = "refused: two-factor is on and its secret cannot be read"
OLD = "refused: a session that is over does not open setup"
STATES = [n for n in SETTINGS if not n.startswith("limit")]
for s in STATES:
    guarded = s.startswith(("with-password", "temporary", "fresh-admin"))
    for who in CALLERS:
        why = OLD if guarded and who in OLD_SESSIONS else ""
        case("page", s, who, differs=why)
        case("finish", s, who, form=wizard(), differs=why)
        case("finish-full", s, who, form=wizard(**FULL), differs=why)
        case("no-token", s, who, form={k: v for k, v in wizard().items() if k != "csrf_token"}, differs=why if "header" not in who else "")
        case("bad-token", s, who, form=wizard(csrf_token="d" * 64), differs=why)
        case("reset", s, who, form=back(), differs=why)
        case("reset-wrong", s, who, form=back(current="wrong"), differs=why)
        for path, body in (("/setup/test-crowdsec", {"url": "http://lapi.test:8080/", "key": "bouncer"}),
                           ("/setup/test-git", {"repo_url": "https://git.test/r.git", "username": "u", "token": "tkn"}),
                           ("/api/setup/test-connection", {"url": TRAEFIK, "user": "u", "password": "p"})):
            script = {"http://lapi.test:8080/v1/decisions": ok([]), f"{TRAEFIK}/api/version": ok({"Version": "3.6.1"})}
            case("probe", s, who, path, body=json.dumps(body), ctype="application/json", script=script)
            case("probe-token", s, who, path, body=json.dumps(dict(body, csrf_token=CSRF)), ctype="application/json", script=script)
    for method in ("HEAD", "PUT", "DELETE", "OPTIONS"):
        case("method", s, "visitor", method=method)
        case("method", s, "visitor", "/setup/test-git", method=method)
    case("page-get-probe", s, "visitor", "/setup/test-git")

NO_ROUTE = {"route_domain": ""}
FIELDS = [
    {}, {"domains": ""}, {"domains": " , "}, {"domains": "A.test\nb.test\ta.test,,c.test"}, {"domains": "a.test " * 40}, {"traefik_api_url": ""}, {"traefik_api_url": "ftp://x"},
    {"traefik_api_url": "//x"}, {"traefik_api_url": " https://u:pw@traefik "}, {"traefik_api_url": "HTTP://x"}, {"traefik_api_url": "javascript:alert(1)"},
    {"cert_resolver": ""}, {"cert_resolver": "None"}, {"cert_resolver": " none "}, {"cert_resolver": "a: b # c"},
    {"password": "short", "confirm": "short"}, {"password": "é" * 37, "confirm": "é" * 37}, {"password": "é" * 36, "confirm": "é" * 36},
    {"confirm": ""}, {"confirm": NEW + " "}, {"password": " " * 8, "confirm": " " * 8},
    {"visible_tabs": ""}, {"visible_tabs": "["}, {"visible_tabs": "[]"}, {"visible_tabs": "null"}, {"visible_tabs": '"docker"'}, {"visible_tabs": '{"docker": "false", "logs": 0}'},
    {"visible_tabs": '{"docker": []}'}, {"visible_tabs": '{"docker": {"a": 1}} x'}, {"visible_tabs": '{"docker": 0.0, "certs": 1e3}'},
    {"notify_kind": "discord"}, {"notify_kind": "pigeon", "notify_url": "http://n.test"}, {"notify_url": "http://n.test"}, {"notify_kind": "discord", "notify_url": "https://d.test/x"},
    {"notify_kind": "gotify", "notify_url": "https://g.test"}, {"notify_kind": "pushover", "notify_token": "a"}, {"notify_kind": "pushover", "notify_token": "a", "notify_token2": "b"},
    {"notify_kind": "telegram", "notify_username": "u"}, {"notify_kind": "unifiedpush", "notify_url": "https://u.test", "notify_username": "u", "notify_password": "p"},
    {"notify_kind": "NTFY", "notify_url": "https://n.test/t", "notify_password": " "}, {"notify_kind": "ntfy", "notify_url": "x" * 600},
    {"crowdsec_api_key": "k"}, {"crowdsec_lapi_url": "not a url"}, {"crowdsec_lapi_url": "http://l:8080"},
    {"git_backup_token": "t"}, {"git_backup_repo": "ext::sh -c id"}, {"git_backup_repo": "https://g.test/r", "git_backup_branch": " dev ", "git_backup_auto_push": "true"},
    {"geoip_enabled": "ON"}, {"geoip_enabled": "on"}, {"default_theme": "neon"}, {"default_theme": "SYSTEM"}, {"default_language": ""}, {"default_language": "xx"},
    {"default_language": "zh_Hans"}, {"default_language": "FR"}, {"traefik_api_user": "u"}, {"traefik_api_password": "p\n"},
    {"traefik_api_user": "a: b\n- c", "traefik_api_password": "'\"{{ x }}#"}, {"cert_resolver": "x\ny: z"}, {"cert_resolver": "{{ env }}"}, {"cert_resolver": "\u00e9\U0001f600"},
]
for i, fields in enumerate(FIELDS):
    for s, who in (("no-file", "visitor"), ("fresh", "visitor"), ("temporary", "signed-in"), ("fresh-channels", "visitor")):
        case(f"fields-{i}", s, who, form=wizard(**fields))
for i, form in enumerate([back(current=""), back(current=PW + " "), back(password="short", confirm="short"), back(password="é" * 40, confirm="é" * 40), back(confirm="x"),
                          back(password=PW, confirm=PW), back(code=""), back(code="000000"), back(code=f" {RIGHT} "), back(code=EARLIER), back(code=LATER), back(code=TOO_OLD),
                          back(code="abc"), back(current="x" * 100), back(current="\u00e9\0"), {"csrf_token": CSRF}, back(current="wrong", password="short"),
                          back(password="short", code="1"), back(next="//evil.test")]):
    for s in [n for n in SETTINGS if n.startswith("reset")]:
        case(f"reset-{i}", s, "visitor", form=form)
        case(f"reset-{i}", s, "signed-in", form=form)

SELF = [("plain", "tm.a.test", "", ""), ("own-service", "tm.a.test", " http://tm:5000 ", ""), ("ep", "tm.a.test", "", "web"), ("spaces", " tm.a.test ", "", " "),
        ("quotes", "tm'\"a.test", "", ""), ("yaml", "a: b # c", "- x", "*a"), ("number", "123", "1.5", "true"), ("unicode", "m\u00fcnchen.test", "http://t\u00e9:1", "\u00e9"),
        ("long", "a" * 300 + ".test", "http://" + "b" * 200, "e"), ("bang", "!x &y", "%z", "@w")]
FILES = {
    "empty": "", "routes": "http:\n  routers:\n    a:\n      rule: Host(`a.test`)\n      service: a\n  services:\n    a:\n      loadBalancer:\n        servers:\n          - url: http://a:80\n",
    "same-name": "http:\n  routers:\n    traefik-manager:\n      rule: Host(`old.test`)\n      service: traefik-manager\n  services:\n    traefik-manager:\n      loadBalancer:\n        servers:\n          - url: http://old:5000\n",
    "comment": "# top\nhttp:\n  # routers\n  routers: {}\ntcp:\n  routers: {}\n", "templates": "http:\n  routers:\n    a:\n      rule: 'Host(`{{ env \"X\" }}`)'\n      service: b\n",
}
for name, domain, service, ep in SELF:
    form = wizard(self_route_domain=domain, self_route_service=service, self_route_entry_point=ep)
    for s in ("fresh", "fresh-dir"):
        case(f"self-{name}", s, "visitor", form=form, tree=[{"path": "dyn", "dir": True}] if s == "fresh-dir" else ())
    case(f"self-{name}-none", "fresh", "visitor", form=dict(form, cert_resolver="none"))
for name, text in FILES.items():
    case(f"file-{name}", "fresh", "visitor", form=wizard(self_route_domain="tm.a.test"), tree=[{"path": "dynamic.yml", "file": text}])
case("file-broken", "fresh", "visitor", form=wizard(self_route_domain="tm.a.test"), tree=[{"path": "dynamic.yml", "file": "http: [\n"}],
     differs="the reason for a broken file has its line")
case("file-list", "fresh", "visitor", form=wizard(self_route_domain="tm.a.test"), tree=[{"path": "dynamic.yml", "file": "- a\n"}])
case("dir-missing", "fresh-dir", "visitor", form=wizard(self_route_domain="tm.a.test"))
case("dir-existing", "fresh-dir", "visitor", form=wizard(self_route_domain="tm.a.test"), tree=[{"path": "dyn/traefik-manager-self.yml", "file": "old: 1\n"}])
case("dir-link", "fresh-dir", "visitor", form=wizard(self_route_domain="tm.a.test"),
     tree=[{"path": "keep.txt", "file": "keep\n"}, {"path": "dyn/traefik-manager-self.yml", "link": "<CFG>/keep.txt"}])
for name, more in (("backtick", {"self_route_domain": "a`) || Host(`b"}), ("template", {"self_route_domain": "{{ env `X` }}"}),
                   ("template-service", {"self_route_domain": "a.test", "self_route_service": "{{ x }}"}), ("lines", {"self_route_domain": "a\nb: c"})):
    case(f"self-{name}", "fresh", "visitor", form=wizard(**more), differs="refused: a value that would become a rule or a template")

OWN = {"traefik.http.routers.tm.rule": "Host(`tm.labels.test`)", "traefik.http.services.tm.loadbalancer.server.url": "http://tm:5000"}
MINE = {"id": "f00dcafe0001aa", "name": "tm", "labels": OWN}
OTHER = {"id": "aa11", "name": "whoami", "labels": {"traefik.http.routers.w.rule": "Host(`whoami.test`)"}}
NAMED = {"id": "bb22", "name": "traefik-manager-demo", "labels": {"traefik.http.routers.d.rule": "Host(`demo.test`)"}}
for name, docker in (("mine", [OTHER, MINE]), ("no-service", [dict(MINE, labels={"traefik.http.routers.tm.rule": "Host(`x.test`) || Host(`y.test`)"})]),
                     ("not", [dict(MINE, labels={"traefik.http.routers.tm.rule": "!Host(`x.test`)"})]), ("none", [OTHER]), ("empty", []), ("refused", "refused")):
    case(f"docker-{name}", "fresh", "visitor", docker=docker)
case("docker-named", "fresh", "visitor", docker=[NAMED, MINE], differs="only the labels of our own container count")
HOSTNAME = os.environ["HOSTNAME"]
for name, host in (("empty", ""), ("short", "a"), ("text", "tm")):
    setting(f"hostname-{name}", FRESH, HOSTNAME=host)
case("docker-any", "hostname-empty", "visitor", docker=[OTHER, MINE], differs="without HOSTNAME there is no own container")
case("docker-any", "hostname-short", "visitor", docker=[OTHER, MINE], differs="a HOSTNAME that is no container id fits no container")
case("docker-any", "hostname-text", "visitor", docker=[OTHER, MINE])
for name, text in (("ours", FILES["same-name"]), ("other-port", FILES["same-name"].replace(":5000", ":80")), ("not-map", "http:\n  routers:\n    a: 1\n"),
                   ("two", FILES["routes"] + FILES["same-name"].split("services:")[0].split("routers:\n")[1]), ("broken", "http: [\n")):
    case(f"detect-{name}", "fresh", "visitor", tree=[{"path": "dynamic.yml", "file": text}], docker=[MINE])
for i, eps in enumerate([[], [{"name": "a", "address": ":80"}], [{"address": ":443"}], [{"name": "z", "address": "1.2.3.4:4430"}], [{"name": "u", "address": ":443/udp"}], None]):
    script = {} if eps is None else {f"{TRAEFIK}/api/entrypoints?per_page=1000": ok(eps)}
    case(f"entry-{i}", "fresh", "visitor", script=script)
    case(f"entry-{i}-finish", "fresh", "visitor", form=wizard(self_route_domain="tm.a.test"), script=script)
case("down", "fresh-user", "visitor", script={f"{TRAEFIK}/api/entrypoints?per_page=1000": {"raise": "refused"}, f"{TRAEFIK}/api/overview": {"raise": "refused"}})
case("moved", "fresh", "visitor", script={f"{TRAEFIK}/api/overview": {"status": 302, "headers": {"Location": "http://x"}, "body": ""}})

LAPI = "http://lapi.test:8080/v1/decisions"
CROWD = [({"url": "http://lapi.test:8080", "key": "k"}, {LAPI: {"status": s, "reason": "R", "headers": {}, "body": ""}}, "") for s in (200, 204, 302, 401, 403, 404, 500)]
CROWD += [({"url": "http://lapi.test:8080", "key": "k"}, {LAPI: {"raise": r}}, "a connection error has its short reason") for r in ("refused", "read_timeout")]
CROWD += [(b, {}, "") for b in ({}, {"url": ""}, {"url": None}, {"url": 5}, {"url": "ftp://x"}, {"url": "HTTP://lapi.test"}, {"url": "http://meta.test"}, {"url": "http://both.test"},
                                {"url": "http://nowhere.test"}, {"url": "http://169.254.169.254"}, {"url": "http://[::1]"}, {"url": "http://0.0.0.0"}, {"url": "file:///etc/passwd"},
                                {"url": " http://lapi.test:8080/// ", "key": " k "}, {"url": "http://lapi.test:8080", "key": 7}, [], 0, None)]
for i, (body, script, why) in enumerate(CROWD):
    case(f"crowdsec-{i}", "fresh", "visitor-header", "/setup/test-crowdsec", body=json.dumps(body), ctype="application/json", script=script, differs=why)
GITS = [({"repo_url": "https://git.test/r.git", "token": "tkn"}, g) for g in (None, "", "fatal: no tkn here tkn", "x" * 300)]
GITS += [(b, None) for b in ({}, {"repo_url": " "}, {"repo_url": "file:///etc"}, {"repo_url": "--upload-pack=x"}, {"repo_url": "ext::sh"}, {"repo_url": "git@git.test:r"},
                             {"repo_url": "ssh://git@git.test/r"}, {"repo_url": "git://git.test/r"}, {"repo_url": "https://meta.test/r"}, {"repo_url": "https://both.test/r"},
                             {"repo_url": "http://169.254.169.254/r"}, {"repo_url": "https://nowhere.test/r"}, {"repo_url": "https://git.test/r", "username": "u"},
                             {"repo_url": "https://git.test/r", "username": " u ", "token": " t "}, {"repo_url": 5}, None)]
for i, (body, git) in enumerate(GITS):
    case(f"git-{i}", "fresh", "visitor-header", "/setup/test-git", body=json.dumps(body), ctype="application/json", git=git)
VERSION = f"{TRAEFIK}/api/version"
CONN = [({"url": TRAEFIK}, {VERSION: v}, why) for v, why in ((ok({"Version": "3.1"}), ""), (ok({}), ""), (ok([1]), "own text for a failure outside, v1 shows a Python error"),
                                                            ({"status": 200, "headers": {}, "body": "<html>"}, "own text for a failure outside, v1 shows a Python error"))]
CONN += [({"url": TRAEFIK, "user": "u", "password": "p"}, {VERSION: {"status": s, "headers": {"Location": "http://meta.test"}, "body": ""}}, "") for s in (301, 401, 403, 404, 500)]
CONN += [({"url": TRAEFIK}, {VERSION: {"raise": "refused"}}, "a connection error has its short reason"), ({"url": TRAEFIK}, {VERSION: {"raise": "timeout"}}, ""),
         ({"url": TRAEFIK}, {VERSION: {"raise": "read_timeout"}}, "")]
CONN += [(b, {VERSION: ok({"Version": "3"})}, "") for b in ({}, {"url": "ftp://x"}, {"url": "http://meta.test"}, {"url": "http://both.test"}, {"url": "http://nowhere.test"}, {"url": f" {TRAEFIK} "},
                                                            {"url": TRAEFIK, "user": "u"}, {"url": TRAEFIK, "password": "p"}, {"url": 1}, None)]
for i, (body, script, why) in enumerate(CONN):
    case(f"traefik-{i}", "temporary", "signed-in-header", "/api/setup/test-connection", body=json.dumps(body), ctype="application/json", script=script, differs=why)
for path in ("/setup/test-crowdsec", "/setup/test-git", "/api/setup/test-connection"):
    for i, (body, ctype) in enumerate([("[1]", "application/json"), ('"x"', "application/json"), ("{", "application/json"), ("", "application/json"), ("a=1", FORM), ("x", "text/plain")]):
        case(f"body-{i}", "temporary", "signed-in-header", path, body=body, ctype=ctype, status=500 if i < 2 else None)

EXP = NOW + 30
COUNTS = {"a": "LIMITER/127.0.0.1/setup/5/1/minute", "b": "LIMITER/198.51.100.4/setup/5/1/minute", "l": "LIMITER/account/login-failures/30/1/minute",
          "h": "LIMITER/account/login-failures/200/1/hour", "t": "LIMITER/account/login-failures/2/1/minute", "o": "LIMITER/account/otp-failures/10/1/minute",
          "p": "LIMITER/account/otp-failures/30/1/hour", "q": "LIMITER/account/otp-failures/2/1/minute", "c": "LIMITER/127.0.0.1/setup_test_crowdsec/10/1/minute",
          "g": "LIMITER/127.0.0.1/setup_test_git/10/1/minute"}
for i, n in enumerate([dict(a=4), dict(a=5), dict(b=5), dict(l=29), dict(l=30), dict(h=200), dict(t=1), dict(t=2), dict(o=9), dict(o=10), dict(p=30), dict(q=1), dict(q=2),
                       dict(a=5, l=30), dict(l=30, o=10), dict(c=9, g=9), dict(c=10, g=10)]):
    rates = json.dumps({COUNTS[k]: [v, EXP] for k, v in n.items()})
    for who in ("visitor", "visitor-proxied"):
        for s in ("fresh", "done", "reset", "reset-otp", "limit-2", "limit-off", "temporary"):
            case(f"rate-{i}-finish", s, who, form=wizard(), rates=rates)
            case(f"rate-{i}-right", s, who, form=back(), rates=rates)
            case(f"rate-{i}-wrong", s, who, form=back(current="wrong"), rates=rates)
            case(f"rate-{i}-code", s, who, form=back(code="000000"), rates=rates)
            case(f"rate-{i}-page", s, who, rates=rates)
    for path in ("/setup/test-crowdsec", "/setup/test-git"):
        for s in ("fresh", "done"):
            case(f"rate-{i}", s, "visitor-header", path, body="{}", ctype="application/json", rates=rates)

for tag in i18n.available_tags():
    for s, who, form in (("fresh", "visitor", wizard(domains="")), ("fresh", "visitor", wizard(notify_kind="gotify", notify_token="x")), ("fresh", "visitor", wizard()),
                         ("reset", "visitor", back(current="x")), ("reset-otp", "visitor", back(code="1")), ("reset-admin", "visitor", back()), ("reset-oidc-only", "visitor", back()),
                         ("reset", "visitor", back()), ("temporary", "signed-in", wizard())):
        case("language", s, who, f"/{tag}/setup", form=form)
    for path in ("/setup/test-crowdsec", "/setup/test-git", "/api/setup/test-connection"):
        case("language", "temporary", "signed-in-header", f"/{tag}{path}", body="{}", ctype="application/json")
for prefix in ("", "/tm", "/tm/fr", "/fr"):
    case("base", "fresh-base", "visitor", prefix + "/setup")
    case("base", "fresh-base", "visitor", prefix + "/setup", form=wizard())

part = "".join(f'--b0\r\nContent-Disposition: form-data; name="{k}"\r\n\r\n{v}\r\n' for k, v in wizard().items()) + "--b0--\r\n"
case("multipart", "fresh", "visitor", body=part, ctype="multipart/form-data; boundary=b0")
case("text", "fresh", "visitor-header", body="domains=a.test", ctype="text/plain")
case("json", "fresh", "visitor", body=json.dumps(wizard()), ctype="application/json")
case("twice", "fresh", "visitor", body=urlencode(wizard()) + "&domains=z.test&password=other", ctype=FORM)
UNREAD = "refused: a body Go cannot read never reaches v1"
case("large", "fresh", "visitor", form=wizard(more="x" * 70000))
case("bytes", "fresh", "visitor", body=urlencode(wizard()).encode() + b"&cert_resolver=\xff", ctype=FORM)
case("many", "fresh", "visitor", body=urlencode(wizard()) + "&a=1" * 1200, ctype=FORM)
case("multipart-odd", "fresh", "visitor", body="hello\r\n" + part, ctype="multipart/form-data; boundary=b0")

meta = {"dns": DNS, "new_password": NEW, "env": {"BACKUP_DIR": "<CFG>/backups", "HOSTNAME": HOSTNAME}, "now": NOW,
        "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY, "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"],
        "settings": {k: {"yaml": v["yaml"], "env": {ek: ev.replace(C, "<CFG>") for ek, ev in v["env"].items()}} for k, v in SETTINGS.items()}}
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, separators=(",", ":")).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "views.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    print(f"{target.name}: {len(cases)} cases, up to date")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(blob)
target.write_bytes(buf.getvalue())
print(f"{len(cases)} cases, {sum(c.get('differs', False) for c in cases)} differ, {len(buf.getvalue()) >> 10} KB")
