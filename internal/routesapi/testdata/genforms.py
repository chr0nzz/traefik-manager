import os
import sys
from pathlib import Path

os.environ["TM_EDIT_VIEWS"] = "forms"
sys.path.insert(0, str(Path(__file__).resolve().parent))
sys.dont_write_bytecode = True
from editviews import AGENT, CSRF, FORM, JSON, MP, agent_script, answer, case, finish, fixtures, multipart, quote, section, setting, tree, urlencode  # noqa: E402

from harness import CALLERS, SESSIONS  # noqa: E402

from core import i18n  # noqa: E402

T = "http://traefik:8080"
QUIET = {f"{T}/api/http/middlewares?per_page=1000": answer([]), f"{T}/api/tcp/middlewares?per_page=1000": answer([])}
CALLERS["browser"] = ("auth", {})
CALLERS["empty-header"] = ("auth", {"X-CSRF-Token": CSRF, "X-Requested-With": ""})
CALLERS["other-header"] = ("auth", {"X-CSRF-Token": CSRF, "X-Requested-With": "XMLHttpRequest"})
CALLERS["upper-header"] = ("auth", {"X-CSRF-Token": CSRF, "X-Requested-With": "Fetch"})
SESSIONS["flashes"] = {**SESSIONS["auth"], "_flashes": [("error", "One")]}
CALLERS["flashes"] = ("flashes", {"X-CSRF-Token": CSRF})


def send(tag, st, files, path, form, caller="browser", ctype=None, **kw):
    if ctype is None and caller == "browser":
        body, ctype = multipart([("csrf_token", CSRF), *form.items()]), MP
    elif ctype is None:
        body, ctype = urlencode(form), FORM
    else:
        body = form
    case(tag, st, files, "POST", path, body, ctype, caller, **kw)


def route(name, **kw):
    return {"serviceName": name, "subdomain": name, "domain": "example.com", "targetIp": "10.0.0.5", "targetPort": "8080", "protocol": "http", "scheme": "http", "entryPoints": "https", "isEdit": "false", "originalId": "", "configFile": "", **kw}


def middleware(name, **kw):
    return {"middlewareName": name, "middlewareContent": "rateLimit:\n  average: 100\n", "isMwEdit": "false", "originalMwId": "", "mwProtocol": "http", "configFile": "", **kw}


OTHER = "http:\n  routers:\n    lan: {rule: Host(`lan`), service: lan, middlewares: [gzip]}\n  services:\n    lan: {loadBalancer: {servers: [{url: 'http://lan'}]}}\n"
MAIN = ("http:\n  routers:\n    web:\n      rule: Host(`web.example.com`)\n      service: web\n      middlewares: [gzip]\n    lone: {rule: Host(`lone.example.com`), service: lone}\n"
        "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n    lone: {loadBalancer: {servers: [{url: 'http://l'}]}}\n"
        "  middlewares:\n    gzip:\n      compress: {}\n    unused: {stripPrefix: {prefixes: [/x]}}\n"
        "tcp:\n  routers:\n    db: {rule: HostSNI(`*`), service: db}\n  services:\n    db: {loadBalancer: {servers: [{address: 'x:1'}]}}\n")
BROKEN = "http:\n  routers: [\n"

ST, FL = setting(), tree("single", MAIN)
ACTIONS = {
    "new": ("/save", route("fresh")), "edit": ("/save", route("web", isEdit="true", originalId="web")), "rename": ("/save", route("web2", isEdit="true", originalId="web")),
    "taken": ("/save", route("web")), "no-name": ("/save", route("")), "bad-name": ("/save", route("a/b")), "bad-protocol": ("/save", route("x", protocol="ftp")), "tcp": ("/save", route("fresh", protocol="tcp")),
    "service-ref": ("/save", route("x", serviceRef="")), "agent": ("/save", route("fresh", agent_id="zz")), "traversal": ("/save", route("fresh", configFile="../x.yml")),
    "delete": ("/delete/lone", {}), "delete-file": ("/delete/lone", {"configFile": "dynamic.yml"}), "delete-tcp": ("/delete/db", {"protocol": "tcp"}), "delete-gone": ("/delete/nothere", {}), "delete-html": ("/delete/" + quote("<b>'\""), {}),
    "delete-agent": ("/delete/lone", {"agent_id": "zz"}), "mw-new": ("/save-middleware", middleware("fresh")), "mw-edit": ("/save-middleware", middleware("gzip", isMwEdit="true", originalMwId="gzip")),
    "mw-rename": ("/save-middleware", middleware("zip", isMwEdit="true", originalMwId="unused")), "mw-taken": ("/save-middleware", middleware("unused", isMwEdit="true", originalMwId="gzip")), "mw-no-name": ("/save-middleware", middleware("")),
    "mw-bad-name": ("/save-middleware", middleware("a b/c")), "mw-empty": ("/save-middleware", middleware("x", middlewareContent=" ")), "mw-text": ("/save-middleware", middleware("x", middlewareContent="text")), "mw-agent": ("/save-middleware", middleware("x", agent_id="zz")),
    "mw-delete": ("/delete-middleware/unused", {}), "mw-delete-used": ("/delete-middleware/gzip", {}), "mw-delete-force": ("/delete-middleware/unused", {"force": "true"}), "mw-delete-agent": ("/delete-middleware/unused", {"agent_id": "zz"}),
}
WHO = ["browser", "session", "key", "anon", "stale", "badkey", "session-nocsrf", "german", "empty-header", "other-header", "upper-header", "flashes", "permanent", "oidc", "fetch"]
for name, (path, form) in ACTIONS.items():
    for who in WHO:
        send(name, ST, FL, path, form, who, script=QUIET, agent=name.endswith("agent") or name == "agent")
    send(f"{name}-de", ST, FL, "/de" + path, form, script=QUIET, agent=True)
    send(f"{name}-lang", ST, FL, path + "?lang=fr", form, script=QUIET, agent=True)
    send(f"{name}-query", ST, FL, path + "?agent_id=a1", form, script=QUIET, agent=True)
    send(f"{name}-no-type", ST, FL, path, "x", "session", "text/plain", script=QUIET)
for tag in i18n.available_tags():
    CALLERS[f"speaks-{tag}"] = ("auth", {"X-CSRF-Token": CSRF, "Accept-Language": tag})
    for name in ("new", "no-name", "agent", "delete", "delete-gone", "mw-new", "mw-delete", "mw-delete-used", "mw-empty"):
        path, form = ACTIONS[name]
        send(name, ST, FL, path, form, f"speaks-{tag}", script=QUIET, agent=True)

for layout in ("single", "multi", "dir"):
    st = setting(layout)
    for v, text in fixtures().items():
        files = tree(layout, text, OTHER)
        names = [str(n) for proto in ("http", "tcp") for n in section(text, proto, "routers")][:3]
        send(f"fx-{v}-new", st, files, "/save", route("fresh-one"))
        send(f"fx-{v}-mw", st, files, "/save-middleware", middleware("fresh-mw"))
        for name in names:
            send(f"fx-{v}-del-{name}", st, files, "/delete/" + quote(name, safe=""), {})
        for name in [str(n) for n in section(text, "http", "middlewares")][:2]:
            send(f"fx-{v}-mwdel-{name}", st, files, "/delete-middleware/" + quote(name, safe=""), {}, script=QUIET)
            send(f"fx-{v}-mwforce-{name}", st, files, "/delete-middleware/" + quote(name, safe=""), {"force": "true"})
    for shape, files in {"broken": tree(layout, BROKEN, OTHER), "other-broken": tree(layout, MAIN, BROKEN), "list": tree(layout, "- a\n", OTHER), "empty": tree(layout, "", OTHER), "twice": tree(layout, MAIN + "http: {}\n", OTHER)}.items():
        if shape == "other-broken" and layout == "single":
            continue
        for name in ("new", "edit", "delete", "delete-file", "delete-gone", "mw-new", "mw-edit", "mw-rename", "mw-delete", "mw-delete-force"):
            path, form = ACTIONS[name]
            send(f"file-{shape}-{name}", st, files, path, form, script=QUIET)

A = {"agent_id": "a1"}
FILES = [("dynamic.yml", MAIN), ("b.yml", OTHER)]
LIVE = {f"GET {AGENT}/api/traefik/middlewares": answer({"http": [], "tcp": []}), f"GET {AGENT}/api/static": answer({"content": ""})}
for tag, script in {"up": agent_script(FILES, LIVE), "refused": agent_script(FILES, {**LIVE, f"POST {AGENT}/api/configs": {"status": 500, "reason": "x"}}), "broken": agent_script([("dynamic.yml", BROKEN), ("b.yml", OTHER)], LIVE)}.items():
    for name in ("new", "edit", "no-name", "delete", "delete-gone", "mw-new", "mw-edit", "mw-delete", "mw-delete-used"):
        path, form = ACTIONS[name]
        send(f"ag-{tag}-{name}", ST, FL, path, {**form, **A, **({"configFile": "dynamic.yml"} if path.startswith("/save") else {})}, script=script, agent=True)

for name in ("new", "delete", "mw-new", "mw-delete"):
    path, form = ACTIONS[name]
    full = [("csrf_token", CSRF), *form.items()]
    good = multipart(full)
    for tag, body, ctype in (("wrong-token", multipart([("csrf_token", "d" * 64), *form.items()]), MP), ("large", multipart([*full, ("more", "x" * 70000)]), MP), ("cut", good[:-30], MP), ("no-boundary", good, "multipart/form-data"),
                             ("urlencoded-token", urlencode(full), FORM), ("semicolon", urlencode(full) + ";a=1", FORM), ("json", '{"csrf_token": "' + CSRF + '"}', JSON)):
        send(f"body-{tag}-{name}", ST, FL, path, body, "session-nocsrf", ctype, script=QUIET)
    for method in ("GET", "PUT"):
        case(f"method-{method}-{name}", ST, FL, method, path, None, None, "session")

finish()
