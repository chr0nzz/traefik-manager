import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'routes.js'), 'utf8');

function grab(name) {
    const start = src.indexOf('function ' + name + '(');
    if (start < 0) {
        console.error('could not find ' + name + ' in routes.js');
        process.exit(1);
    }
    const end = src.indexOf('\n}\n', start);
    return src.slice(start, end + 3);
}

class FakeSelect {
    constructor(values) { this.options = values.map(v => ({ value: v })); this._v = values[0] || ''; }
    set innerHTML(v) { this.options = []; this._v = ''; }
    add(o) { this.options.push(o); if (this.options.length === 1) this._v = o.value; }
    insertBefore(o, ref) {
        const i = ref ? this.options.indexOf(ref) : this.options.length;
        this.options.splice(i, 0, o);
    }
    get value() { return this._v; }
    set value(v) { this._v = this.options.some(o => o.value === v) ? v : ''; }
}

const els = {};
const document = {
    getElementById: id => els[id] || null,
    createElement: () => ({ value: '', textContent: '' }),
};
const Option = function (text, value) { this.text = text; this.value = value; };
const { _fillResolverSelects, _setTcpResolver } = new Function('document', 'Option', 't', 'toggleWildcardSection',
    grab('_ensureResolverOption') + grab('_setTcpResolver') + grab('_fillResolverSelects')
    + '\nreturn { _fillResolverSelects, _setTcpResolver };')(document, Option, s => s, () => {});

let failures = 0;
function check(label, got, want) {
    if (JSON.stringify(got) !== JSON.stringify(want)) {
        failures++;
        console.error(`FAIL ${label}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
    }
}

function reset() {
    els.certResolver = new FakeSelect(['__disabled__', 'le', '__none__']);
    els.certResolverTcp = new FakeSelect(['le', '__none__']);
}

reset();
_setTcpResolver('le');
check('saved resolver is selected', els.certResolverTcp.value, 'le');
_setTcpResolver('');
check('a route without a resolver does not inherit the previous one', els.certResolverTcp.value, '__none__');
_setTcpResolver('__disabled__');
check('a config already holding __disabled__ opens as no resolver', els.certResolverTcp.value, '__none__');
_setTcpResolver('edge-only');
check('an unknown resolver is kept', els.certResolverTcp.value, 'edge-only');

for (const value of ['', '__disabled__']) {
    reset();
    _setTcpResolver(value);
    _fillResolverSelects(['agent-le']);
    check('agent list keeps no resolver', els.certResolverTcp.value, '__none__');
    check('tcp never offers the No TLS resolver', els.certResolverTcp.options.map(o => o.value), ['agent-le', '__none__']);
    check('http still offers No TLS', els.certResolver.options.some(o => o.value === '__disabled__'), true);
}

reset();
_setTcpResolver('edge-only');
_fillResolverSelects(['agent-le']);
check('agent list keeps the saved resolver', els.certResolverTcp.value, 'edge-only');

const body = src.slice(src.indexOf('function _resetRouteForm('), src.indexOf('async function _fillRouteSelects('));
check('the form reset goes through the helper', body.includes('_setTcpResolver('), true);
check('edit and clone go through the helper', src.split('_setTcpResolver(app.tls ? app.certResolver : _defaultResolver())').length - 1, 2);

if (failures) process.exit(1);
console.log('ok');
