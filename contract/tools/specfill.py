import json
import re
import sys
from collections import defaultdict
from http import HTTPStatus
from pathlib import Path

from ruamel.yaml.comments import CommentedMap, CommentedSeq

sys.path.insert(0, str(Path(__file__).resolve().parent))
from yamlrt import dump, yaml_rt

ROOT = Path(__file__).resolve().parents[2]
SPEC = ROOT / 'static' / 'openapi.yaml'
IDENT = re.compile(r'^[A-Za-z_][A-Za-z0-9_]*$')
ERROR_STATUSES = {
    400: 'BadRequest', 403: 'Forbidden', 404: 'NotFound', 405: 'MethodNotAllowed', 409: 'Conflict',
    413: 'TooLarge', 415: 'UnsupportedMediaType', 422: 'Unprocessable', 429: 'TooManyRequests',
    500: 'ServerError', 502: 'BadGateway', 503: 'Unavailable', 504: 'GatewayTimeout',
}


def flow(m):
    if isinstance(m, CommentedMap) and all(not isinstance(v, (dict, list)) or len(str(v)) < 60 for v in m.values()):
        m.fa.set_flow_style()
    return m


def jtype(v):
    if v is None:
        return 'null'
    if isinstance(v, bool):
        return 'boolean'
    if isinstance(v, int):
        return 'integer'
    if isinstance(v, float):
        return 'integer' if v == int(v) else 'number'
    if isinstance(v, str):
        return 'string'
    if isinstance(v, list):
        return 'array'
    return 'object'


def infer(samples):
    samples = list(samples)
    types = []
    for s in samples:
        t = jtype(s)
        if t not in types:
            types.append(t)
    if 'integer' in types and 'number' in types:
        types.remove('integer')
    real = [t for t in types if t != 'null']
    out = CommentedMap()
    if not real:
        return out
    if len(types) == 1:
        out['type'] = types[0]
    else:
        seq = CommentedSeq(real + (['null'] if 'null' in types else []))
        seq.fa.set_flow_style()
        out['type'] = seq
    if real == ['array']:
        items = [x for s in samples if isinstance(s, list) for x in s]
        if items:
            out['items'] = flow(infer(items))
    elif real == ['object']:
        dicts = [s for s in samples if isinstance(s, dict)]
        keys = []
        for d in dicts:
            for k in d:
                if k not in keys:
                    keys.append(k)
        if keys and all(IDENT.match(k) for k in keys):
            props = CommentedMap()
            for k in keys:
                props[k] = flow(infer(d[k] for d in dicts if k in d))
            out['properties'] = props
        elif keys:
            out['additionalProperties'] = flow(infer(v for d in dicts for v in d.values()))
    return flow(out)


def resolve(doc, ptr):
    node = doc
    for part in ptr.lstrip('#/').split('/'):
        if not part:
            continue
        part = part.replace('~1', '/').replace('~0', '~')
        node = node[int(part)] if isinstance(node, list) else node[part]
    return node


def is_error_body(v):
    return isinstance(v, dict) and (v.get('ok') is False or 'error' in v or 'message' in v) and not v.get('ok')


def ensure_error_components(doc, statuses):
    comps = doc['components']
    schemas = comps['schemas']
    if 'Error' not in schemas:
        err = CommentedMap()
        err['type'] = 'object'
        err['description'] = 'Error answer. Check the status code and `ok`, show `error` (translated for browser sessions, English for API keys).'
        props = CommentedMap()
        props['ok'] = flow(CommentedMap([('type', 'boolean'), ('example', False)]))
        props['error'] = flow(CommentedMap([('type', 'string')]))
        err['properties'] = props
        schemas['Error'] = err
    responses = comps['responses']
    for status in sorted(statuses):
        name = ERROR_STATUSES.get(status)
        if not name or name in responses:
            continue
        r = CommentedMap()
        r['description'] = HTTPStatus(status).phrase
        media = CommentedMap()
        media['schema'] = flow(CommentedMap([('$ref', '#/components/schemas/Error')]))
        r['content'] = CommentedMap([('application/json', media)])
        responses[name] = r


def response_for(status, values):
    if status == 401:
        return flow(CommentedMap([('$ref', '#/components/responses/Unauthorized')]))
    if status == 403 and all(isinstance(v, dict) and str(v.get('code', '')).startswith('confirm_') for v in values):
        return flow(CommentedMap([('$ref', '#/components/responses/ConfirmRefused')]))
    if status in ERROR_STATUSES and all(is_error_body(v) for v in values):
        return flow(CommentedMap([('$ref', '#/components/responses/' + ERROR_STATUSES[status])]))
    r = CommentedMap()
    r['description'] = HTTPStatus(status).phrase
    media = CommentedMap()
    media['schema'] = infer(values)
    r['content'] = CommentedMap([('application/json', media)])
    return r


def main(report_path):
    report = json.load(open(report_path))
    src = SPEC.read_text()
    doc = yaml_rt().load(src)
    by = defaultdict(list)
    for i in report:
        by[i['kind']].append(i)
    ensure_error_components(doc, {i['status'] for i in by['status'] + by['noschema'] if i['status'] >= 400})
    changed = defaultdict(int)

    statuses = defaultdict(list)
    for i in by['status']:
        statuses[(i['ptr'], i['status'])].append(i.get('value'))
    for (ptr, status), values in statuses.items():
        op = resolve(doc, ptr)
        resps = op.setdefault('responses', CommentedMap())
        key = str(status)
        if key not in resps:
            resps[key] = response_for(status, values)
            changed['status'] += 1

    noschema = defaultdict(list)
    for i in by['noschema']:
        noschema[(i['ptr'], i['status'])].append(i.get('value'))
    for (ptr, status), values in noschema.items():
        r = resolve(doc, ptr)
        if 'content' in r:
            continue
        media = CommentedMap()
        if status >= 400 and all(is_error_body(v) for v in values):
            media['schema'] = flow(CommentedMap([('$ref', '#/components/schemas/Error')]))
        else:
            media['schema'] = infer(values)
        r['content'] = CommentedMap([('application/json', media)])
        changed['noschema'] += 1

    fields = defaultdict(list)
    for i in by['field']:
        fields[(i['ptr'], i['key'])].append(i.get('value'))
    for (ptr, key), values in sorted(fields.items()):
        node = resolve(doc, ptr)
        props = node.get('properties')
        if props is None:
            props = CommentedMap()
            node['properties'] = props
        if key not in props:
            props[key] = infer(values)
            changed['field'] += 1

    for i in by['type'] + by['enum']:
        print(f"manual {i['kind']}: {i['ptr']} {i['msg']}")
    for i in by['noop']:
        print(f"manual noop: {i['method']} {i['path']} {i['status']}")
    SPEC.write_text(dump(doc, src))
    print(dict(changed))


if __name__ == '__main__':
    main(sys.argv[1])
