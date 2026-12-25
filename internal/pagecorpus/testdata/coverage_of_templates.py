from jinja2 import nodes

TEXTS = {"_", "gettext", "pgettext", "ngettext", "npgettext"}
MARK = "_tm_seen"
NO_REGION = "every language in locale/LINGUAS has a region, so the globe is never drawn instead of a flag"
NOT_REACHED = {
    ("modals/settings_modal.html", "current_lang.region", False): NO_REGION,
    ("modals/settings_modal.html", "lang.region", False): NO_REGION,
    ("sections/lang_menu.html", "lang.region", False): NO_REGION,
    ("sections/navbar.html", "lang.region", False): NO_REGION,
    ("sections/navbar.html", "html_lang_region", False): NO_REGION,
}


def _parts(tree, name):
    for node in list(tree.find_all((nodes.If, nodes.CondExpr, nodes.For, nodes.Call))):
        if isinstance(node, nodes.Call):
            if isinstance(node.node, nodes.Name) and node.node.name in TEXTS:
                words = " | ".join(str(a.value) for a in node.args if isinstance(a, nodes.Const))
                yield node, (name, node.lineno, "text", words), ("shown",)
        elif isinstance(node, nodes.For):
            yield node, (name, node.lineno, "for", ""), ("some",)
        else:
            yield node, (name, node.lineno, type(node).__name__, repr(node.test)), (True, False)


def _wrap(node, key):
    return nodes.Call(nodes.Name(MARK, "load"), [nodes.Const(key), node], [], None, None)


def _mark(tree, name):
    for node, key, _states in list(_parts(tree, name)):
        if isinstance(node, nodes.For):
            node.iter = _wrap(node.iter, key)
        elif isinstance(node, nodes.Call):
            inner = nodes.Call(node.node, node.args, node.kwargs, node.dyn_args, node.dyn_kwargs)
            node.node, node.args = nodes.Name(MARK, "load"), [nodes.Const(key), inner]
            node.kwargs, node.dyn_args, node.dyn_kwargs = [], None, None
        else:
            node.test = _wrap(node.test, key)
    return tree.set_environment(tree.environment)


def _region_of(node):
    test = getattr(node, "test", None)
    if isinstance(test, nodes.And):
        test = test.right
    if isinstance(test, nodes.Getattr) and test.attr == "region" and isinstance(test.node, nodes.Name):
        return test.node.name + ".region"
    return test.name if isinstance(test, nodes.Name) else None


def install(env):
    seen = set()
    parse = env._parse

    def note(key, value):
        kind = key[2]
        if kind == "for":
            value = list(value)
            if value:
                seen.add((key, "some"))
        else:
            seen.add((key, "shown" if kind == "text" else bool(value)))
        return value

    def marked(source, name, filename):
        return _mark(parse(source, name, filename), name)

    env.globals[MARK] = note
    env._parse = marked
    env.cache.clear()
    return seen


def missing(seen, folder):
    from jinja2 import Environment
    plain = Environment()
    out, unused = [], dict(NOT_REACHED)
    for path in sorted(folder.rglob("*.html")):
        name = path.relative_to(folder).as_posix()
        for node, key, states in _parts(plain.parse(path.read_text(), name), name):
            for state in states:
                if (key, state) in seen:
                    continue
                known = (name, _region_of(node), state)
                if known in NOT_REACHED:
                    unused.pop(known, None)
                    continue
                out.append(f"templates/{key[0]}:{key[1]}: {key[2]} {key[3][:120]} never {state}")
    out += [f"NOT_REACHED lists {known}, which is reached now" for known in unused]
    return sorted(set(out))
