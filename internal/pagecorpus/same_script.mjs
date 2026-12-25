import { createRequire } from 'node:module';
import { createInterface } from 'node:readline';

const acorn = createRequire(new URL('../../scripts/i18n/package.json', import.meta.url))('acorn');
const SKIP = new Set(['start', 'end', 'loc', 'range', 'raw']);
const WHOLE = /^\d+$/;

function parse(kind, code) {
    return acorn.parse(code, {
        ecmaVersion: 'latest',
        sourceType: kind === 'module' ? 'module' : 'script',
        allowReturnOutsideFunction: kind === 'handler',
    });
}

function shown(value) {
    if (value && typeof value === 'object') return value.type || (Array.isArray(value) ? `list of ${value.length}` : 'object');
    const text = typeof value === 'bigint' ? `${value}n` : JSON.stringify(value);
    return `${typeof value} ${text && text.length > 160 ? text.slice(0, 160) + '...' : text}`;
}

function jsonText(node) {
    if (node.type !== 'CallExpression' || node.arguments.length !== 1) return null;
    const { callee, arguments: [arg] } = node;
    if (callee.type !== 'MemberExpression' || callee.computed || callee.object.name !== 'JSON' || callee.property.name !== 'parse') return null;
    return arg.type === 'Literal' && typeof arg.value === 'string' ? arg.value : null;
}

function literal(a, b, path) {
    if (a.regex || b.regex) {
        const [x, y] = [a, b].map(n => n.regex ? `/${n.regex.pattern}/${n.regex.flags}` : null);
        return x === y ? '' : `${path}: ${b.raw}, v1 has ${a.raw}`;
    }
    const digits = typeof a.value === 'number' && WHOLE.test(a.raw) && WHOLE.test(b.raw) && BigInt(a.raw) !== BigInt(b.raw);
    if (typeof a.value === typeof b.value && Object.is(a.value, b.value) && !digits) return '';
    return `${path}: ${shown(b.value)}, v1 has ${shown(a.value)}`;
}

function differ(a, b, path, json) {
    if (a === null || b === null || typeof a !== 'object' || typeof b !== 'object') {
        return typeof a === typeof b && Object.is(a, b) ? '' : `${path}: ${shown(b)}, v1 has ${shown(a)}`;
    }
    if (Array.isArray(a) !== Array.isArray(b) || a.type !== b.type) return `${path}: ${shown(b)}, v1 has ${shown(a)}`;
    if (Array.isArray(a)) {
        for (let i = 0; i < Math.min(a.length, b.length); i++) {
            const d = differ(a[i], b[i], `${path}[${i}]`, json);
            if (d) return d;
        }
        return a.length === b.length ? '' : `${path}: ${b.length} parts, v1 has ${a.length}`;
    }
    if (a.type === 'Literal') return literal(a, b, path);
    const [x, y] = [a, b].map(jsonText);
    if (x !== null && y !== null) {
        json.push([x, y]);
        return '';
    }
    for (const key of new Set([...Object.keys(a), ...Object.keys(b)])) {
        if (SKIP.has(key) && a.type) continue;
        if (!(key in a) || !(key in b)) return `${path}.${key}: only on one side`;
        const d = differ(a[key], b[key], `${path}.${key}`, json);
        if (d) return d;
    }
    return '';
}

function compare(kind, v1, other) {
    const trees = [];
    for (const [who, code] of [['the script of v1', v1], ['the script', other]]) {
        try {
            trees.push(parse(kind, code));
        } catch (e) {
            return { problem: `${who} cannot be parsed: ${e.message}`, json: [] };
        }
    }
    const json = [];
    return { problem: differ(trees[0], trees[1], kind, json), json };
}

for await (const line of createInterface({ input: process.stdin, crlfDelay: Infinity })) {
    process.stdout.write(JSON.stringify(compare(...JSON.parse(line))) + '\n');
}
