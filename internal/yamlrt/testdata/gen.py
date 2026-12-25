import io
import json
import os
import random
import string
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
os.environ.setdefault('SETTINGS_PATH', str(Path(tempfile.mkdtemp()) / 'manager.yml'))
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

from ruamel.yaml.comments import CommentedMap  # noqa: E402

from core import config as c  # noqa: E402


def keep(name, text):
    path = HERE / name
    if '--check' in sys.argv:
        if not path.exists() or path.read_text() != text:
            sys.exit(f'{path.relative_to(ROOT)} is out of date')
        return
    path.write_text(text)


def dump(data):
    b = io.StringIO()
    c.yaml.dump(data, b)
    return b.getvalue()


def rt(raw):
    sanitized, mapping = c.sanitize_go_templates(raw)
    data = c.yaml.load(sanitized)
    if data is None:
        data = {}
    out = dump(data)
    for k, v in mapping.items():
        out = out.replace(k, v)
    return data, mapping, out


def resolve(data, path):
    for p in path:
        data = data[p]
    return data


def apply(data, op):
    target = resolve(data, op.get('path', []))
    kind = op['op']
    if kind == 'set':
        target[op['key']] = op['value']
    elif kind == 'del':
        del target[op['key']]
    elif kind == 'append':
        target.append(op['value'])
    elif kind == 'remove':
        del target[op['index']]


def with_ops(raw, ops):
    sanitized, mapping = c.sanitize_go_templates(raw)
    data = c.yaml.load(sanitized)
    for op in ops:
        apply(data, op)
    out = dump(data)
    for k, v in mapping.items():
        out = out.replace(k, v)
    return out


ROUTER = {'rule': 'Host(`new.example.com`)', 'entryPoints': ['websecure'], 'service': 'new-svc',
          'tls': {'certResolver': 'letsencrypt'}, 'middlewares': []}
TRICKY = ['1.0', 'true', 'null', '', 'a: b', "it's", 'line1\nline2', '- x', '{{ .Name }}', ' lead', 'trail ',
          'café ✓', '#x', '*x', '@x', 'Host(`x`) && Path(`/y`)', '0x1F', '2026-01-01', 'yes', '~', 'tab\there']


def dynamic_ops(data):
    ops = []
    for proto in ('http', 'tcp'):
        block = data.get(proto) if isinstance(data, dict) else None
        if not isinstance(block, dict):
            continue
        routers = block.get('routers')
        if isinstance(routers, dict) and routers:
            names = list(routers)
            first, last = names[0], names[-1]
            if isinstance(routers[first], dict):
                ops.append([{'op': 'set', 'path': [proto, 'routers', first], 'key': 'service', 'value': 'edited-service'}])
                for i, t in enumerate(TRICKY):
                    ops.append([{'op': 'set', 'path': [proto, 'routers', first], 'key': 'tricky', 'value': t}])
            ops.append([{'op': 'set', 'path': [proto, 'routers'], 'key': 'added', 'value': ROUTER}])
            ops.append([{'op': 'del', 'path': [proto, 'routers'], 'key': last}])
            ops.append([{'op': 'del', 'path': [proto, 'routers'], 'key': first},
                        {'op': 'set', 'path': [proto, 'routers'], 'key': first, 'value': ROUTER}])
            eps = routers[first].get('entryPoints') if isinstance(routers[first], dict) else None
            if isinstance(eps, list):
                ops.append([{'op': 'append', 'path': [proto, 'routers', first, 'entryPoints'], 'value': 'extra'}])
                if eps:
                    ops.append([{'op': 'remove', 'path': [proto, 'routers', first, 'entryPoints'], 'index': 0}])
        elif isinstance(routers, dict):
            ops.append([{'op': 'set', 'path': [proto, 'routers'], 'key': 'added', 'value': ROUTER}])
    return ops


def rng_pick(stem):
    return TRICKY[sum(map(ord, stem)) % len(TRICKY)]


def rand_str(rng):
    pools = [string.ascii_letters, string.digits, ' :#-[]{},&*!|>\'"%@`?', 'é✓🚀\t\n', '._/']
    n = rng.randint(0, 12)
    return ''.join(rng.choice(rng.choice(pools)) for _ in range(n))


def rand_value(rng, depth=0):
    r = rng.random()
    if depth > 3 or r < 0.45:
        kind = rng.randint(0, 9)
        if kind == 0:
            return None
        if kind == 1:
            return rng.choice([True, False])
        if kind == 2:
            return rng.randint(-1000, 100000)
        if kind == 3:
            return rng.choice(TRICKY)
        return rand_str(rng)
    if r < 0.75:
        return {rand_key(rng): rand_value(rng, depth + 1) for _ in range(rng.randint(0, 4))}
    return [rand_value(rng, depth + 1) for _ in range(rng.randint(0, 4))]


def rand_scalar_tm(rng):
    kind = rng.randint(0, 9)
    if kind == 0:
        return rng.choice([True, False])
    if kind == 1:
        return rng.randint(-1000, 100000)
    if kind == 2:
        return rng.choice(TRICKY)
    if kind == 3:
        return None
    return rand_str(rng) or 'x'


def rand_value_tm(rng, depth=0):
    r = rng.random()
    if depth > 3 or r < 0.4:
        return rand_scalar_tm(rng)
    if r < 0.8:
        return {rand_key(rng): rand_value_tm(rng, depth + 1) for _ in range(rng.randint(0, 4))}
    items = []
    for _ in range(rng.randint(0, 4)):
        if rng.random() < 0.5 and depth < 3:
            items.append({rand_key(rng): rand_value_tm(rng, depth + 2) for _ in range(rng.randint(1, 3))})
        else:
            v = rand_scalar_tm(rng)
            items.append('x' if v is None else v)
    return items


def rand_key(rng):
    if rng.random() < 0.8:
        return ''.join(rng.choice(string.ascii_lowercase) for _ in range(rng.randint(1, 8)))
    return rand_str(rng).replace('\n', '').replace('\t', '').replace(':', '.') or 'k'


from ruamel.yaml.scalarstring import DoubleQuotedScalarString, LiteralScalarString, SingleQuotedScalarString  # noqa: E402


def styled(v, rng):
    if isinstance(v, dict):
        m = CommentedMap()
        for k, x in v.items():
            m[k] = styled(x, rng)
        if v and rng.random() < 0.15 and all(not isinstance(x, (dict, list)) for x in v.values()):
            m.fa.set_flow_style()
        return m
    if isinstance(v, list):
        from ruamel.yaml.comments import CommentedSeq
        s = CommentedSeq(styled(x, rng) for x in v)
        if v and rng.random() < 0.15 and all(not isinstance(x, (dict, list)) for x in v):
            s.fa.set_flow_style()
        return s
    if isinstance(v, str):
        r = rng.random()
        if '\n' in v and r < 0.4 and v.strip() == v and '\t' not in v:
            return LiteralScalarString(v)
        if r < 0.15 and "'" not in v and '\n' not in v and '\t' not in v:
            return SingleQuotedScalarString(v)
        if r < 0.3:
            return DoubleQuotedScalarString(v)
    return v


def inject_comments(text, rng):
    lines = text.split('\n')
    out = []
    block_indent = None
    for i, ln in enumerate(lines):
        stripped = ln.strip()
        ind = len(ln) - len(ln.lstrip(' '))
        if block_indent is not None:
            if stripped and ind <= block_indent:
                block_indent = None
            else:
                out.append(ln)
                continue
        nxt = lines[i + 1] if i + 1 < len(lines) else ''
        is_block_header = stripped.endswith(('|', '|-', '|+', '>', '>-', '>+')) or ': |' in ln or ': >' in ln or ln.rstrip().endswith(('- |', '- |-', '- >'))
        if rng.random() < 0.25 and stripped and not is_block_header and '"' not in ln and "'" not in ln and '#' not in ln:
            ln = ln + ' ' * rng.randint(1, 4) + '# c' + str(i)
        out.append(ln)
        if is_block_header:
            block_indent = ind
            continue
        if stripped and nxt.strip() and rng.random() < 0.2:
            nind = len(nxt) - len(nxt.lstrip(' '))
            out.append(rng.choice(['', ' ' * nind + '# gap' + str(i), '# col0 ' + str(i), '']))
    return '\n'.join(out)


def main():
    rng0 = random.Random(77)
    rnd = {}
    for i in range(400):
        v = {rand_key(rng0): rand_value_tm(rng0) for _ in range(rng0.randint(1, 6))}
        text = inject_comments(dump(styled(v, rng0)), rng0)
        try:
            c.yaml.load(text)
        except Exception:
            continue
        rnd[f'rnd-{i:03d}'] = text
    keep('random-docs.json', json.dumps(rnd, ensure_ascii=False, indent=0) + '\n')
    sources = {f.stem: f.read_bytes().decode('utf-8-sig').replace('\r\n', '\n').replace('\r', '\n')
               for f in sorted((HERE / 'corpus').glob('*.yml'))}
    sources.update(rnd)
    out = {'rt': {}, 'errors': [], 'edits': [], 'values': []}
    for stem in sorted(sources):
        raw = sources[stem]
        try:
            data, _, text = rt(raw)
        except Exception:
            out['errors'].append(stem)
            continue
        out['rt'][stem] = text
        cases = dynamic_ops(data) if isinstance(data, dict) else []
        if stem.startswith('fx-') and not any(stem.startswith(f'fx-{v}-') for v in ('1.0.4', '1.9.1', '1.16.3')):
            cases = cases[:3]
        if stem.startswith('rnd-') and isinstance(data, dict) and data:
            keys = list(data)
            cases += [[{'op': 'del', 'path': [], 'key': keys[0]}],
                      [{'op': 'set', 'path': [], 'key': keys[-1], 'value': rng_pick(stem)}],
                      [{'op': 'del', 'path': [], 'key': keys[-1]}, {'op': 'set', 'path': [], 'key': 'zz-new', 'value': {'a': [1, 'b'], 'c': None}}]]
        for i, ops in enumerate(cases):
            out['edits'].append({'name': f'{stem}.op{i:02d}', 'stem': stem, 'ops': ops, 'want': with_ops(raw, ops)})
    rng = random.Random(20261219)
    values = []
    for f in sorted((HERE / 'corpus').glob('fx-*.yml')):
        data = c.yaml_safe.load(f.read_text())
        if isinstance(data, dict):
            values.append((f.stem, json.loads(json.dumps(data, default=str))))
    for i in range(300):
        values.append((f'random-{i:03d}', {rand_key(rng): rand_value(rng) for _ in range(rng.randint(1, 6))}))
    for i, text in enumerate(['a\u0085b', 'a\u2028b', 'a\u2029', '\u2028', "it's\u0085", 'a\nb\u2028c']):
        values.append((f'breaks-{i}', {'k': text, f'k{i}\u2028': 'v', 'l': [text]}))
    for name, v in values:
        out['values'].append({'name': name, 'value': v, 'want': dump(v)})
    keep('golden.json', json.dumps(out, ensure_ascii=False, indent=0) + '\n')


if __name__ == '__main__':
    main()
