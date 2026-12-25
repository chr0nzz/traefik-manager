import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join, relative, sep } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { maskActions } from '../page_actions.mjs';

const ROOT = join(fileURLToPath(new URL('.', import.meta.url)), '..', '..');
const acorn = await import(pathToFileURL(join(ROOT, 'scripts', 'i18n', 'node_modules', 'acorn', 'dist', 'acorn.mjs')).href);

const TAG = /<[a-zA-Z/!]/;
const ESCAPED = new Set(['_esc', 'tmEscapeHtml', '_jsArg']);
const HTML_TEXT = new Set(['th', 'thn', 'thc']);
const NUMBERS = new Set(['parseInt', 'parseFloat', 'Number', 'Boolean', 'isNaN', 'isFinite', 'BigInt']);
const FORMATTED = new Set(['tmDigits', 'tmNumber', 'tmDate', 'tmAgo', 'encodeURIComponent']);
const NUMBER_METHODS = new Set(['toFixed', 'indexOf', 'lastIndexOf', 'getTime', 'includes', 'startsWith', 'endsWith', 'test', 'some', 'every', 'has', 'charCodeAt', 'findIndex', 'getFullYear', 'getHours', 'getMinutes']);
const SAME_TEXT = new Set(['trim', 'filter', 'slice', 'reverse', 'sort', 'concat', 'toString', 'toUpperCase', 'toLowerCase', 'values', 'flat', 'fill', 'padStart', 'padEnd', 'splice']);
const SINK_PROPS = new Set(['innerHTML', 'outerHTML', 'srcdoc']);
const LINK_PROPS = new Set(['href', 'src', 'action', 'formAction']);
const LINK_ATTRS = new Set(['href', 'src', 'action', 'formaction', 'xlink:href', 'data', 'ping', 'background']);
const IMAGE_TAGS = new Set(['img', 'source', 'audio', 'video', 'track']);
const KEEPS_START = new Set(['trim', 'trimStart', 'toLowerCase', 'toString', 'concat', 'padEnd']);
const OWN_LINKS = new Set(['tmIconUrl', 'encodeURIComponent']);
const STARTS_SAFE = /^(?:https?:\/\/|mailto:|tel:|\/|#|\?|\.\.?\/)/i;
const RUNS = /^[\s\u0000-\u001f]*(?:javascript|vbscript|data)\s*:/i;
const WEB_ONLY = /^\^\(?(?:\?:)?https?\??:/;
const SINK_CALLS = { insertAdjacentHTML: 1, write: 0, writeln: 0, createContextualFragment: 0 };

function files(dir, suffix) {
    return readdirSync(dir).sort().flatMap(name => {
        const full = join(dir, name);
        if (statSync(full).isDirectory()) return name === 'vendor' ? [] : files(full, suffix);
        return name.endsWith(suffix) ? [full] : [];
    });
}

function inlineScripts(html) {
    const out = [];
    const re = /<script\b([^>]*)>([\s\S]*?)<\/script\s*>/gi;
    let m;
    while ((m = re.exec(html))) {
        if (/\bsrc\s*=/i.test(m[1]) || /\btype\s*=\s*["']?(?!text\/javascript|module)/i.test(m[1])) continue;
        const start = m.index + m[0].indexOf('>') + 1;
        out.push({ code: maskActions(m[2]), line: html.slice(0, start).split('\n').length - 1 });
    }
    return out;
}

function children(node) {
    const out = [];
    for (const key of Object.keys(node)) {
        if (key === 'loc' || key === 'parent' || key === 'unit') continue;
        const value = node[key];
        if (Array.isArray(value)) value.forEach(v => v && typeof v.type === 'string' && out.push(v));
        else if (value && typeof value.type === 'string') out.push(value);
    }
    return out;
}

const EACH = new Set(['map', 'forEach', 'flatMap', 'filter', 'find', 'some', 'every']);
const push = (map, key, value) => (map.has(key) ? map.get(key).push(value) : map.set(key, [value]));
const MARKUP = 'value of [name, value, true]';
const isFunction = n => /Function/.test(n.type);
const unwrap = n => (n && (n.type === 'ParenthesizedExpression' || n.type === 'AwaitExpression' || n.type === 'ChainExpression') ? unwrap(n.expression || n.argument) : n);

function patternNames(p, path, out) {
    if (!p) return out;
    if (p.type === 'Identifier') out.push([p.name, path]);
    else if (p.type === 'AssignmentPattern') patternNames(p.left, path, out);
    else if (p.type === 'RestElement') patternNames(p.argument, null, out);
    else if (p.type === 'ArrayPattern') p.elements.forEach((e, i) => patternNames(e, path && [...path, i], out));
    else if (p.type === 'ObjectPattern') {
        p.properties.forEach(q => (q.type === 'RestElement' ? patternNames(q, null, out)
            : patternNames(q.value, path && !q.computed ? [...path, q.key.name ?? q.key.value] : null, out)));
    }
    return out;
}

class Program {
    constructor() {
        this.global = new Map();
        this.calls = new Map();
        this.refs = new Map();
        this.methods = new Map();
        this.props = new Map();
        this.sinks = [];
        this.links = [];
        this.handlers = [];
        this.attributed = [];
        this.linkMode = false;
        this.units = [];
    }

    add(code, file, line) {
        const ast = acorn.parse(code, { ecmaVersion: 'latest', sourceType: 'script', locations: true, allowReturnOutsideFunction: true });
        const unit = { file, line, code };
        this.units.push(unit);
        ast.scope = this.global;
        this.walk(ast, null, this.global, unit);
    }

    bind(scope, name, value) {
        if (!scope.has(name)) scope.set(name, []);
        scope.get(name).push(value);
    }

    find(node, name) {
        for (let n = node; n; n = n.parent) {
            if (n.scope && n.scope.has(name)) return n.scope.get(name);
        }
        return null;
    }

    walk(node, parent, fnScope, unit) {
        node.parent = parent;
        node.unit = unit;
        let inner = fnScope;
        if (isFunction(node)) {
            if (node.type === 'FunctionDeclaration') this.bind(this.blockScope(parent) || fnScope, node.id.name, { fn: node });
            node.scope = new Map();
            inner = node.scope;
            node.params.forEach((p, i) => patternNames(p, [], []).forEach(([name]) => {
                const path = patternNames(p, [], []).find(([x]) => x === name)[1];
                this.bind(inner, name, { param: node, index: i, path, rest: p.type === 'RestElement', def: p.type === 'AssignmentPattern' ? p.right : null });
            }));
        } else if (['BlockStatement', 'ForStatement', 'ForOfStatement', 'ForInStatement', 'CatchClause', 'SwitchStatement'].includes(node.type)) {
            node.scope = new Map();
            if (node.type === 'CatchClause' && node.param) patternNames(node.param, null, []).forEach(([name]) => this.bind(node.scope, name, { unknown: true }));
        }
        if (node.type === 'VariableDeclaration') {
            const target = node.kind === 'var' ? inner : (this.blockScope(parent) || inner);
            const loop = parent && (parent.type === 'ForOfStatement' || parent.type === 'ForInStatement') && parent.left === node ? parent : null;
            for (const d of node.declarations) {
                for (const [name, path] of patternNames(d.id, [], [])) {
                    if (loop) this.bind(target, name, loop.type === 'ForOfStatement' ? { item: loop.right, path } : { unknown: true });
                    else if (d.init) this.bind(target, name, { expr: d.init, path });
                    else this.bind(target, name, { empty: true });
                }
            }
        }
        if (node.type === 'AssignmentExpression' && node.left.type === 'Identifier') (unit.assigned ??= []).push(node);
        if (node.type === 'Property' && !node.computed && isFunction(node.value)) push(this.methods, node.key.name ?? node.key.value, node.value);
        if (node.type === 'AssignmentExpression' && node.left.type === 'MemberExpression') {
            const prop = node.left.computed ? (node.left.property.type === 'Literal' ? String(node.left.property.value) : null) : node.left.property.name;
            if (LINK_PROPS.has(prop) || prop === 'location') this.links.push(node.right);
            if (prop && isFunction(node.right)) push(this.methods, prop, node.right);
            else if (prop) push(this.props, prop, node.right);
            if (SINK_PROPS.has(prop)) this.sinks.push(node.right);
            else if (node.left.object.type === 'Identifier' && node.left.object.name === 'window' && prop) this.bind(this.global, prop, { expr: node.right, path: [] });
        }
        if (node.type === 'AssignmentExpression' && node.left.type === 'Identifier' && node.left.name === 'location') this.links.push(node.right);
        if (node.type === 'CallExpression') {
            const c = node.callee;
            this.attributed.push([node, c]);
            const name = c.type === 'Identifier' ? c.name : c.type === 'MemberExpression' && !c.computed ? c.property.name : null;
            if (c.type === 'MemberExpression' && name in SINK_CALLS && node.arguments[SINK_CALLS[name]]) this.sinks.push(node.arguments[SINK_CALLS[name]]);
            if (name) push(this.calls, name, node);
            if (c.type === 'Identifier' && name === 'tmHtml' && node.arguments[0]) this.sinks.push(node.arguments[0]);
            if (c.type === 'MemberExpression' && EACH.has(name) && node.arguments[0]?.type === 'Identifier') push(this.refs, node.arguments[0].name, node);
        }
        if (node.type === 'TemplateLiteral' && parent?.type !== 'TaggedTemplateExpression' && node.quasis.some(q => TAG.test(q.value.cooked || ''))) this.sinks.push(node);
        if (node.type === 'BinaryExpression' && node.operator === '+' && parent?.type !== 'BinaryExpression' && this.leaves(node).some(l => l.type === 'Literal' && typeof l.value === 'string' && TAG.test(l.value))) this.sinks.push(node);
        children(node).forEach(c => this.walk(c, node, inner, unit));
    }

    attributes(node, c) {
        const args = node.arguments;
        const name = c.type === 'Identifier' ? c.name : c.type === 'MemberExpression' && !c.computed ? c.property.name : null;
        const on = c.type !== 'MemberExpression' ? null : c.object.type === 'Identifier' ? c.object.name : c.object.type === 'MemberExpression' && !c.object.computed ? c.object.property.name : null;
        if ((name === 'setAttribute' && args.length > 1) || (name === 'setAttributeNS' && args.length > 2)) {
            const [key, value] = args.slice(-2).map(unwrap);
            if (key.type !== 'Literal') {
                if (!this.harmlessNames(key)) this.handlers.push(key);
                return;
            }
            const attr = String(key.value).toLowerCase();
            if (/^on/.test(attr)) this.handlers.push(value);
            else if (attr === 'srcdoc') this.sinks.push(value);
            else if (LINK_ATTRS.has(attr)) this.links.push(value);
        }
        if (on === 'Object' && name === 'assign' && args.length > 1) {
            const element = unwrap(args[0]).type !== 'ObjectExpression';
            for (const arg of args.slice(1).map(unwrap)) {
                if (arg.type !== 'ObjectExpression') continue;
                for (const p of arg.properties) {
                    const key = p.type === 'SpreadElement' || p.computed ? null : String(p.key.name ?? p.key.value);
                    if (SINK_PROPS.has(key)) this.sinks.push(p.value);
                    else if (element && LINK_PROPS.has(key)) this.links.push(p.value);
                }
            }
        }
        if (on === 'location' && (name === 'assign' || name === 'replace') && args[0]) this.links.push(args[0]);
        if (on === 'window' && name === 'open' && args[0]) this.links.push(args[0]);
    }

    harmlessNames(key) {
        const holder = key.type === 'Identifier' ? this.eachList(key) : null;
        return !!holder && holder.elements.every(e => e?.type === 'Literal' && !/^on|^srcdoc$/i.test(e.value) && !LINK_ATTRS.has(String(e.value).toLowerCase()));
    }

    eachList(key) {
        for (let n = key; n; n = n.parent) {
            if (!isFunction(n) || n.params[0]?.type !== 'Identifier' || n.params[0].name !== key.name) continue;
            const call = n.parent;
            const list = call?.type === 'CallExpression' && call.callee.type === 'MemberExpression' && EACH.has(call.callee.property.name) ? unwrap(call.callee.object) : null;
            return list?.type === 'ArrayExpression' ? list : null;
        }
        return null;
    }

    link(node, path, seen) {
        switch (node.type) {
        case 'Literal':
            return RUNS.test(String(node.value ?? '')) ? this.bad(node) : null;
        case 'TemplateLiteral': {
            const start = node.quasis[0].value.cooked || '';
            if (start || !node.expressions.length) return !node.expressions.length ? (RUNS.test(start) ? this.bad(node) : null) : STARTS_SAFE.test(start) ? null : this.bad(node);
            return this.unsafe(node.expressions[0], [], seen);
        }
        case 'BinaryExpression': {
            if (node.operator !== '+') return null;
            const [first, ...rest] = this.leaves(node);
            if (first.type === 'Literal' && rest.length) return first.value === '' ? this.unsafe(rest[0], [], seen) : STARTS_SAFE.test(String(first.value)) ? null : this.bad(node);
            return this.unsafe(first, [], seen);
        }
        case 'ConditionalExpression': {
            const test = unwrap(node.test);
            const guarded = test.type === 'CallExpression' && test.callee.type === 'MemberExpression' && test.callee.property.name === 'test' && test.callee.object.type === 'Literal' && test.callee.object.regex
                && WEB_ONLY.test(test.callee.object.regex.pattern) && this.sameName(test.arguments[0], node.consequent);
            return guarded ? this.unsafe(node.alternate, path, seen) : undefined;
        }
        case 'MemberExpression':
            return !node.computed && ['pathname', 'origin'].includes(node.property.name) && /(^|\.)location\.\w+$/.test(node.unit.code.slice(node.start, node.end)) ? null : undefined;
        case 'CallExpression': {
            const c = unwrap(node.callee);
            const name = c.type === 'Identifier' ? c.name : c.type === 'MemberExpression' && !c.computed ? c.property.name : null;
            if (c.type === 'Identifier') {
                if (OWN_LINKS.has(name) || NUMBERS.has(name)) return null;
                if (name === 'tmUrl' || name === '_esc' || name === 'tmEscapeHtml' || name === 'String') return node.arguments.length ? this.unsafe(node.arguments[0], path, seen) : null;
                return ESCAPED.has(name) || HTML_TEXT.has(name) || FORMATTED.has(name) ? this.bad(node) : undefined;
            }
            if (c.type === 'MemberExpression' && KEEPS_START.has(name)) return this.unsafe(c.object, path, seen);
            return !path.length && SAME_TEXT.has(name) && !['filter', 'values', 'flat'].includes(name) || ['replace', 'replaceAll', 'split', 'charAt', 'join'].includes(name) ? this.bad(node) : undefined;
        }
        }
        return undefined;
    }

    sameName(a, b) {
        const names = n => {
            if (!n) return [];
            return [...(n.type === 'Identifier' && !['String'].includes(n.name) ? [n.name] : []), ...children(n).flatMap(names)];
        };
        const [x, y] = [new Set(names(a)), new Set(names(b))];
        ['trim'].forEach(m => { x.delete(m); y.delete(m); });
        return x.size === 1 && y.size === 1 && [...x][0] === [...y][0];
    }

    blockScope(node) {
        for (let n = node; n; n = n.parent) if (n.scope) return n.scope;
        return null;
    }

    finish() {
        this.attributed.forEach(([node, c]) => this.attributes(node, c));
        for (const unit of this.units) {
            for (const node of unit.assigned || []) {
                const found = this.find(node, node.left.name);
                const value = node.operator === '=' || node.operator === '+=' || node.operator.endsWith('||=') || node.operator === '??=' ? { expr: node.right, path: [] } : { number: true };
                if (found) found.push(value);
                else this.bind(this.global, node.left.name, value);
            }
        }
    }

    leaves(node) {
        node = unwrap(node);
        return node.type === 'BinaryExpression' && node.operator === '+' ? [...this.leaves(node.left), ...this.leaves(node.right)] : [node];
    }

    returns(fn) {
        if (fn.body.type !== 'BlockStatement') return [fn.body];
        const out = [];
        const look = n => {
            if (isFunction(n)) return;
            if (n.type === 'ReturnStatement' && n.argument) out.push(n.argument);
            children(n).forEach(look);
        };
        children(fn.body).forEach(look);
        return out;
    }

    functionsNamed(node, name) {
        const found = this.find(node, name);
        if (!found) return null;
        const out = [];
        for (const v of found) {
            const e = v.fn || (v.expr && v.path?.length === 0 && isFunction(unwrap(v.expr)) ? unwrap(v.expr) : null);
            if (!e) {
                if (v.empty) continue;
                return null;
            }
            out.push(e);
        }
        return out.length ? out : null;
    }

    all(list, path, seen) {
        for (const n of list) {
            const why = this.unsafe(n, path, seen);
            if (why) return why;
        }
        return null;
    }

    bad(node) { return { node, text: node.unit.code.slice(node.start, node.end) }; }

    value(v, node, path, seen) {
        if (v.empty || v.number) return null;
        if (v.unknown || !v.path && !v.fn) return this.bad(node);
        if (v.fn) return this.bad(node);
        if (v.item) return this.unsafe(v.item, ['*', ...v.path, ...path], seen);
        if (v.param) return this.param(v, node, path, seen);
        return this.unsafe(v.expr, [...v.path, ...path], seen);
    }

    param(v, node, path, seen) {
        const fn = v.param;
        const holder = fn.parent;
        if (holder?.type === 'CallExpression' && holder.callee.type === 'MemberExpression' && EACH.has(holder.callee.property.name) && holder.arguments[0] === fn) {
            if (v.index === 1) return null;
            if (v.index === 0) return this.unsafe(holder.callee.object, ['*', ...v.path, ...path], seen);
            return this.bad(node);
        }
        if (holder?.type === 'CallExpression' && holder.callee.type === 'MemberExpression' && /^replace(All)?$/.test(holder.callee.property.name) && holder.arguments[1] === fn) {
            return this.unsafe(holder.callee.object, [], seen);
        }
        let name = fn.type === 'FunctionDeclaration' ? fn.id.name : null;
        if (!name && holder?.type === 'VariableDeclarator' && holder.id.type === 'Identifier') name = holder.id.name;
        if (!name && holder?.type === 'Property' && !holder.computed) name = holder.key.name ?? holder.key.value;
        if (!name && holder?.type === 'AssignmentExpression' && holder.left.type === 'MemberExpression' && !holder.left.computed) name = holder.left.property.name;
        if (!name || v.rest) return this.bad(node);
        const own = c => {
            const found = this.functionsNamed(c, name);
            return !found || found.includes(fn);
        };
        const calls = (this.calls.get(name) || []).filter(own);
        const refs = (this.refs.get(name) || []).filter(own);
        if (!calls.length && !refs.length) return this.bad(node);
        for (const c of refs) {
            const why = v.index === 0 ? this.unsafe(c.callee.object, ['*', ...v.path, ...path], seen) : v.index === 1 ? null : this.bad(node);
            if (why) return why;
        }
        for (const c of calls) {
            const arg = c.arguments[v.index];
            if (!arg) {
                const why = v.def ? this.unsafe(v.def, [...v.path, ...path], seen) : null;
                if (why) return why;
                continue;
            }
            if (arg.type === 'SpreadElement') return this.bad(arg);
            const why = this.unsafe(arg, [...v.path, ...path], seen);
            if (why) return why;
        }
        return null;
    }

    unsafe(raw, path, seen) {
        const node = unwrap(raw);
        if (path.length > 6) return this.bad(node);
        const key = node.unit.file + ':' + node.unit.line + ':' + node.start + ':' + node.end + ':' + path.join('.');
        if (seen.has(key)) return null;
        seen = new Set(seen).add(key);
        if (this.linkMode) {
            const why = this.link(node, path, seen);
            if (why !== undefined) return why;
        }
        switch (node.type) {
        case 'Literal':
        case 'UpdateExpression':
            return null;
        case 'UnaryExpression':
            return null;
        case 'TemplateLiteral':
            return this.all(node.expressions, [], seen);
        case 'BinaryExpression':
            return node.operator === '+' ? this.all([node.left, node.right], [], seen) : null;
        case 'ConditionalExpression':
            if (node.test.type === 'Identifier' && /^(isHtml|html)$/.test(node.test.name) && node.consequent.type === 'Identifier') {
                const own = this.find(node, node.consequent.name)?.[0];
                if (own?.param && own.path?.at(-1) === 1) return this.param({ ...own, path: [...own.path.slice(0, -1), MARKUP] }, node.consequent, path, seen) || this.unsafe(node.alternate, path, seen);
            }
            return this.all([node.consequent, node.alternate], path, seen);
        case 'LogicalExpression':
            return this.all(node.operator === '&&' ? [node.right] : [node.left, node.right], path, seen);
        case 'AssignmentExpression':
            return this.unsafe(node.right, path, seen);
        case 'ArrayExpression': {
            const list = node.elements.filter(Boolean);
            if (path[0] === MARKUP) {
                const flag = node.elements[2];
                return !flag || (flag.type === 'Literal' && !flag.value) ? null : this.unsafe(node.elements[1], path.slice(1), seen);
            }
            if (path.length && typeof path[0] === 'number') return node.elements[path[0]] ? this.unsafe(node.elements[path[0]], path.slice(1), seen) : null;
            const rest = path.length ? path.slice(1) : [];
            return this.all(list.filter(e => e.type !== 'SpreadElement'), rest, seen) || this.all(list.filter(e => e.type === 'SpreadElement').map(e => e.argument), ['*', ...rest], seen);
        }
        case 'ObjectExpression': {
            if (!path.length) return this.bad(node);
            const props = node.properties;
            const hits = path[0] === '*' ? props : props.filter(p => p.type === 'SpreadElement' || p.computed || String(p.key.name ?? p.key.value) === String(path[0]));
            for (const p of hits) {
                const why = p.type === 'SpreadElement' ? this.unsafe(p.argument, path, seen) : this.unsafe(p.value, path.slice(1), seen);
                if (why) return why;
            }
            return null;
        }
        case 'MemberExpression': {
            const prop = node.computed ? null : node.property.name;
            if (SINK_PROPS.has(prop)) return null;
            if (prop === 'length' || prop === 'size' || prop === 'offsetWidth' || prop === 'offsetHeight') return null;
            const last = node.computed ? (node.property.type === 'Literal' ? node.property.value : '*') : prop;
            if (node.object.type === 'Identifier' && node.object.name === 'window' && prop && this.global.has(prop)) {
                for (const v of this.global.get(prop)) {
                    const why = this.value(v, node, path, seen);
                    if (why) return why;
                }
                return null;
            }
            return this.unsafe(node.object, [last, ...path], seen) || (typeof last === 'string' && last !== '*' && this.props.has(last) ? this.all(this.props.get(last), path, seen) : null);
        }
        case 'Identifier': {
            if (['undefined', 'NaN', 'Infinity'].includes(node.name)) return null;
            const found = this.find(node, node.name);
            if (!found) return this.bad(node);
            for (const v of found) {
                const why = this.value(v, node, path, seen);
                if (why) return why.node === node ? this.bad(node) : why;
            }
            const grown = this.pushed(node, found);
            return grown ? this.all(grown.nodes, path.length ? path.slice(1) : [], seen) : null;
        }
        case 'CallExpression':
        case 'NewExpression':
            return this.call(node, path, seen);
        case 'SequenceExpression':
            return this.unsafe(node.expressions.at(-1), path, seen);
        default:
            return this.bad(node);
        }
    }

    pushed(node, found) {
        const nodes = [];
        for (const name of ['push', 'unshift', 'add', 'set']) {
            for (const c of this.calls.get(name) || []) {
                if (c.callee.type !== 'MemberExpression' || c.callee.object.type !== 'Identifier' || c.callee.object.name !== node.name) continue;
                if (this.find(c, node.name) === found) nodes.push(...(name === 'set' ? c.arguments.slice(1) : c.arguments));
            }
        }
        return nodes.length ? { nodes } : null;
    }

    call(node, path, seen) {
        const c = unwrap(node.callee);
        if (c.type === 'Identifier') {
            if (ESCAPED.has(c.name) || HTML_TEXT.has(c.name) || NUMBERS.has(c.name) || FORMATTED.has(c.name)) return null;
            if (c.name === 'tmList') return this.unsafe(node.arguments[0], ['*'], seen);
            if (c.name === 'tmHtml' || c.name === 'String') return node.arguments.length ? this.unsafe(node.arguments[0], [], seen) : null;
            const fns = this.functionsNamed(node, c.name);
            if (fns) return this.all(fns.flatMap(f => this.returns(f)), path, seen);
            if (this.methods.has(c.name)) return this.all(this.methods.get(c.name).flatMap(f => this.returns(f)), path, seen);
            if (node.type === 'NewExpression' && (c.name === 'Map' || c.name === 'Set' || c.name === 'Array')) return node.arguments.length && c.name !== 'Array' ? this.unsafe(node.arguments[0], c.name === 'Map' ? ['*', 1, ...path.slice(1)] : path, seen) : null;
            return this.bad(node);
        }
        if (isFunction(c)) return this.all(this.returns(c), path, seen);
        if (c.type !== 'MemberExpression' || c.computed) return this.bad(node);
        const name = c.property.name;
        const on = c.object.type === 'Identifier' ? c.object.name : null;
        if (on === 'Math' || (on === 'Date' && name === 'now') || NUMBER_METHODS.has(name)) return null;
        if (on === 'Object' && name === 'keys') {
            const table = unwrap(node.arguments[0]);
            const found = table.type === 'Identifier' ? this.find(table, table.name) : null;
            const fixed = found?.length === 1 && found[0].expr && unwrap(found[0].expr).type === 'ObjectExpression' && unwrap(found[0].expr).properties.length;
            return fixed ? null : this.bad(node);
        }
        if (on === 'Object' && name === 'entries') return path[1] === 0 ? this.bad(node) : this.unsafe(node.arguments[0], ['*', ...path.slice(2)], seen);
        if (on === 'Object' && name === 'fromEntries') return this.unsafe(node.arguments[0], ['*', 1, ...path.slice(1)], seen);
        if (on === 'Array' && name === 'from') return this.unsafe(node.arguments[0], path, seen);
        if (on === 'Object' && name === 'values') return this.unsafe(node.arguments[0], path, seen);
        if (name === 'map' || name === 'flatMap') {
            const fn = unwrap(node.arguments[0]);
            const list = fn && isFunction(fn) ? [fn] : fn?.type === 'Identifier' ? (ESCAPED.has(fn.name) || FORMATTED.has(fn.name) || NUMBERS.has(fn.name) ? [] : this.functionsNamed(node, fn.name)) : null;
            return list ? this.all(list.flatMap(f => this.returns(f)), name === 'flatMap' ? path : path.slice(1), seen) : this.bad(node);
        }
        if (name === 'join') return this.unsafe(c.object, ['*'], seen) || (node.arguments[0] ? this.unsafe(node.arguments[0], [], seen) : null);
        if (name === 'replace' || name === 'replaceAll') {
            const [rx, to] = node.arguments.map(unwrap);
            if (rx.type === 'Literal' && rx.regex && rx.regex.flags.includes('g') && /^\[\^[a-zA-Z0-9_-]+\]\+?$/.test(rx.regex.pattern) && to.type === 'Literal') return null;
            return this.unsafe(c.object, [], seen) || (isFunction(to) ? this.all(this.returns(to), [], seen) : this.unsafe(to, [], seen));
        }
        if (name === 'split') return this.unsafe(c.object, [], seen);
        if (name === 'charAt') return this.unsafe(c.object, [], seen);
        if (name === 'get' && node.arguments.length === 1) return this.unsafe(c.object, ['*', ...path], seen);
        if (name === 'entries' && !node.arguments.length) return path[1] === 0 ? this.bad(node) : this.unsafe(c.object, ['*', ...path.slice(2)], seen);
        if (name === 'pop' || name === 'shift') return this.unsafe(c.object, ['*', ...path], seen);
        if (name === 'find') return this.unsafe(c.object, ['*', ...path], seen);
        if (SAME_TEXT.has(name)) return this.unsafe(c.object, path, seen);
        if (on === 'window') {
            const fns = this.functionsNamed(node, name);
            return fns ? this.all(fns.flatMap(f => this.returns(f)), path, seen) : this.bad(node);
        }
        if (this.methods.has(name)) return this.all(this.methods.get(name).flatMap(f => this.returns(f)), path, seen);
        return this.bad(node);
    }

    check() {
        this.finish();
        const out = new Map();
        const note = (why, part, kind) => {
            const where = n => n.unit.file + ':' + (n.unit.line + n.loc.start.line);
            const node = unwrap(part);
            const key = node.unit.file + ':' + node.unit.line + ':' + node.start;
            if (!out.has(key)) out.set(key, { file: node.unit.file, line: node.unit.line + node.loc.start.line, text: node.unit.code.slice(node.start, node.end), kind, from: where(why.node), source: why.text });
        };
        for (const sink of this.sinks) {
            for (const part of this.parts(sink)) {
                const why = this.unsafe(part.node, [], new Set());
                if (why) note(why, part.node, part.handler ? 'handler' : 'html');
                else if (part.handler && this.escapedOnly(part.node)) note(this.bad(unwrap(part.node)), part.node, 'handler');
                else if (part.link) this.noteLink(part.node, note);
                else if (part.oddLink) note(this.bad(unwrap(part.node)), part.node, 'link');
            }
        }
        for (const link of this.links) this.noteLink(link, note);
        for (const value of this.handlers) if (value.type !== 'Literal') note(this.bad(value), value, 'handler');
        return [...out.values()].sort((a, b) => a.file.localeCompare(b.file) || a.line - b.line);
    }

    noteLink(node, note) {
        this.linkMode = true;
        const why = this.unsafe(node, [], new Set());
        this.linkMode = false;
        if (why) note(why, node, 'link');
    }

    linkAt(before) {
        const m = /<([a-z][\w-]*)\b[^<>]*\s([a-z:]+)=(["'])([^"'<>]*)$/i.exec(before);
        if (!m || !LINK_ATTRS.has(m[2].toLowerCase()) || m[2].toLowerCase() === 'src' && IMAGE_TAGS.has(m[1].toLowerCase())) return {};
        const start = m[4].trimStart();
        return start === '' ? { link: true } : { oddLink: !start.includes('\u0001') && !STARTS_SAFE.test(start) };
    }

    escapedOnly(raw) {
        const node = unwrap(raw);
        if (node.type === 'ConditionalExpression') return this.escapedOnly(node.consequent) || this.escapedOnly(node.alternate);
        if (node.type === 'LogicalExpression') return this.escapedOnly(node.left) || this.escapedOnly(node.right);
        return node.type === 'CallExpression' && node.callee.type === 'Identifier' && (node.callee.name !== '_jsArg' && ESCAPED.has(node.callee.name) || HTML_TEXT.has(node.callee.name));
    }

    parts(raw) {
        const node = unwrap(raw);
        if (node.type === 'TemplateLiteral') {
            let before = '', marked = '';
            return node.expressions.map((e, i) => {
                before += node.quasis[i].value.cooked || '';
                marked += node.quasis[i].value.cooked || '';
                const at = this.linkAt(marked);
                marked += '\u0001';
                const handler = /\son[a-z]+=(?:"[^"]*|'[^']*)$/i.test(before);
                before += 'x';
                return { node: e, handler, ...at };
            });
        }
        if (node.type === 'BinaryExpression' && node.operator === '+') {
            let before = '', marked = '';
            return this.leaves(node).flatMap(l => {
                if (l.type === 'Literal') { before += String(l.value); marked += String(l.value); return []; }
                const at = this.linkAt(marked);
                marked += '\u0001';
                const handler = /\son[a-z]+=(?:"[^"]*|'[^']*)$/i.test(before);
                before += 'x';
                return [{ node: l, handler, ...at }];
            });
        }
        return [{ node, handler: false }];
    }
}

const EXCEPTIONS = [
    { file: 'static/js/core.js', kind: 'html', text: 'svgText', reason: 'static/world-map.svg, a file of Traefik Manager' },
    { file: 'static/js/core.js', kind: 'link', text: '_tmLanguageUrl()', reason: 'the path of this page, without its language' },
    { file: 'static/js/dashboard-tab.js', kind: 'link', text: 'url', reason: 'the src of an img, which runs nothing' },
    { file: 'static/js/settings-modal.js', kind: 'link', text: '_esc(href)', reason: 'safeUrl() returns http and https addresses only' },
];

export function check(root = ROOT) {
    const rel = f => relative(root, f).split(sep).join('/');
    const app = new Program();
    for (const f of files(join(root, 'static', 'js'), '.js')) app.add(readFileSync(f, 'utf8'), rel(f), 0);
    const signIn = new Program();
    signIn.add(readFileSync(join(root, 'static', 'js', 'i18n.js'), 'utf8'), 'static/js/i18n.js', 0);
    for (const f of files(join(root, 'internal', 'pages', 'templates'), '.html')) {
        const to = rel(f) === 'internal/pages/templates/login.html' ? signIn : app;
        for (const s of inlineScripts(readFileSync(f, 'utf8'))) to.add(s.code, rel(f), s.line);
    }
    const found = [...app.check(), ...signIn.check()];
    const known = p => EXCEPTIONS.find(e => e.file === p.file && e.text === p.text && e.kind === p.kind);
    for (const e of root === ROOT ? EXCEPTIONS : []) {
        if (!found.some(p => known(p) === e)) found.push({ file: e.file, line: 0, kind: 'exception', text: e.text, from: '', source: 'not needed any more' });
    }
    return found.filter(p => !known(p) || p.kind === 'exception');
}

export function checkText(code) {
    const p = new Program();
    p.add(code, 'text.js', 0);
    return p.check();
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
    const found = check(process.argv[2] || ROOT);
    const short = text => text.replace(/\s+/g, ' ').slice(0, 110);
    for (const p of found) console.log(`${p.file}:${p.line}: ${p.kind}: ${short(p.text)}` + (p.source === p.text ? '' : `  <- ${p.from}: ${short(p.source)}`));
    console.log(`${found.length} values reach markup or a link without a check`);
    process.exit(found.length ? 1 : 0);
}
