import inspect
import os
import re
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
OUT = ROOT / "internal" / "policy" / "policy.txt"
WRITES = {"POST", "PUT", "DELETE", "PATCH"}
SKIP = {"_config_edit.<locals>.inner", "_agents_locked.<locals>.inner"}
INLINE = {
    "csrf": re.compile(r"\b_check_csrf\("),
    "auth": re.compile(r"\b(_is_authenticated|_auth_required|_auth_enabled)\(|session\.get\(['\"]authenticated"),
    "apikey": re.compile(r"\b_check_api_key\("),
}


def load_app():
    tmp = Path(tempfile.mkdtemp(prefix="tm-policy-"))
    (tmp / "manager.yml").write_text("setup_complete: true\nauth_enabled: true\npassword_hash: x\n")
    (tmp / "dynamic.yml").write_text("http:\n  routers: {}\n")
    os.environ.update(
        SETTINGS_PATH=str(tmp / "manager.yml"),
        CONFIG_PATHS=str(tmp / "dynamic.yml"),
        BACKUP_DIR=str(tmp / "backups"),
        TRAEFIK_API_URL="http://traefik.invalid",
        STATIC_CONFIG_PATH=str(tmp / "traefik.yml"),
        GIT_CONFIG_GLOBAL=str(tmp / "gitconfig"),
    )
    sys.path.insert(0, str(ROOT / "contract" / "tools"))
    import host_v1

    host_v1.use()
    import logging

    logging.disable(logging.CRITICAL)
    import core.monitor as monitor

    monitor.start = lambda: False
    import app

    return app


def limit_names(app):
    from flask_limiter._limits import RouteLimit

    return {id(v): k.lstrip("_") for k, v in vars(app).items() if isinstance(v, RouteLimit)}


def route_limit(fn):
    from flask_limiter._limits import RouteLimit

    for cell in fn.__closure__ or ():
        if isinstance(cell.cell_contents, RouteLimit):
            return cell.cell_contents
    raise SystemExit(f"no RouteLimit in {fn.__code__.co_qualname}")


def checks_for(app, names, view, method):
    out = []
    limits = []
    limit_at = None
    fn = view
    while getattr(fn, "__wrapped__", None) is not None:
        q = fn.__code__.co_qualname
        if q == "login_required.<locals>.decorated":
            out.append("login")
        elif q == "csrf_protect.<locals>.decorated":
            if method in WRITES:
                out.append("csrf")
        elif q == "session_only.<locals>.decorated":
            out.append("session_only")
        elif q == "RouteLimit.__call__.<locals>.__inner":
            lim = route_limit(fn)
            limit_at = len(out)
            methods = {m.upper() for m in lim.methods} if lim.methods else None
            if methods is None or method in methods:
                name = names.get(id(lim))
                if name is None:
                    value = lim.limit_provider if isinstance(lim.limit_provider, str) else "dynamic"
                    name = f"rate({value})"
                limits.append(f"limit:{name}")
        elif q not in SKIP:
            raise SystemExit(f"unknown decorator {q} on {view.__name__}: add it to contract/tools/policy.py")
        fn = fn.__wrapped__
    if limits:
        out[limit_at:limit_at] = limits
    try:
        src = inspect.getsource(fn)
    except (OSError, TypeError):
        src = ""
    inline = [k for k, rx in INLINE.items() if rx.search(src)]
    return out, inline


def build(app):
    names = limit_names(app)
    exempt = getattr(app, "_PASSWORD_CHANGE_EXEMPT", set())
    lines = []
    for rule in app.app.url_map.iter_rules():
        if rule.endpoint == "static":
            flag = "pwchange-exempt" if "static" in exempt else "-"
            lines.append((rule.rule, "GET", "\t".join(["GET", rule.rule, "static", "public", flag])))
            continue
        view = app.app.view_functions[rule.endpoint]
        for method in sorted(rule.methods - {"HEAD", "OPTIONS"}):
            checks, inline = checks_for(app, names, view, method)
            if "login" not in checks:
                checks.insert(0, "public")
            flags = [f"inline-{k}" for k in inline]
            if rule.endpoint in exempt:
                flags.append("pwchange-exempt")
            lines.append((rule.rule, method, "\t".join([method, rule.rule, rule.endpoint, ",".join(checks), ",".join(flags) or "-"])))
    lines.sort(key=lambda t: (t[0], t[1]))
    return "".join(line + "\n" for _, _, line in lines)


if __name__ == "__main__":
    text = build(load_app())
    OUT.parent.mkdir(parents=True, exist_ok=True)
    OUT.write_text(text)
    print(f"{text.count(chr(10))} method routes written to {OUT.relative_to(ROOT)}")
