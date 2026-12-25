import io
import re

from ruamel.yaml import YAML

FLOW = re.compile(r'^(\s*(?:- )?[^\s:][^:]*: |\s*- )\{(\S.*\S)\}$')


def yaml_rt():
    y = YAML()
    y.preserve_quotes = True
    y.width = 4096
    y.indent(mapping=2, sequence=4, offset=2)
    return y


def _norm(line):
    indent = len(line) - len(line.lstrip(' '))
    rest = re.sub(r' +', ' ', line[indent:])
    return line[:indent] + re.sub(r'\{ ', '{', re.sub(r' \}', '}', rest))


def dump(data, original):
    buf = io.StringIO()
    yaml_rt().dump(data, buf)
    known = {}
    for line in original.splitlines():
        known.setdefault(_norm(line), []).append(line)
    out = []
    for line in buf.getvalue().splitlines():
        same = known.get(_norm(line))
        if same:
            out.append(same.pop(0) if len(same) > 1 else same[0])
            continue
        m = FLOW.match(line)
        out.append(style_new(f'{m.group(1)}{{ {m.group(2)} }}' if m else line))
    return '\n'.join(out) + '\n'


def style_new(line):
    line = re.sub(r"^(\s+)'(\d{3}|default)':", r'\1"\2":', line)
    return re.sub(r"'(#/components/[^']*)'", r'"\1"', line)
