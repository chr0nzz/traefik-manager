import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
let fails = 0;
const ok = (cond, what) => { if (!cond) { console.log(`  FAIL ${what}`); fails++; } };

function load(stored) {
    const style = new Map(), store = new Map(stored ? [['tm-look', stored]] : []), attrs = {};
    const ctx = {
        matchMedia: () => ({ matches: false, addEventListener() {} }),
        localStorage: { getItem: k => store.get(k) ?? null, setItem: (k, v) => store.set(k, v) },
        CustomEvent: class { constructor(type, init) { Object.assign(this, { type }, init); } },
        document: { querySelector: () => null, dispatchEvent() {}, documentElement: { setAttribute: (k, v) => { attrs[k] = v; },
            style: { setProperty: (k, v) => style.set(k, v), removeProperty: k => style.delete(k) } } },
    };
    ctx.window = ctx;
    vm.runInNewContext(readFileSync(join(root, 'static/js/look.js'), 'utf8'), ctx);
    return { look: ctx.TMLook, style, store, attrs };
}

const { look, style, attrs } = load();
const css = readFileSync(join(root, 'static/css/app.css'), 'utf8');
const block = head => Object.fromEntries([...css.slice(css.indexOf(head), css.indexOf('}', css.indexOf(head))).matchAll(/--([a-z-]+):\s*([^;]+);/g)].map(m => [m[1], m[2]]));
const base = { dark: block(':root {'), light: block('[data-theme="light"] {') };
const HARD = ['#000000', '#ffffff', '#ffff00', '#0000ff', '#7f7f7f', '#24a1de'];

for (const preset of Object.keys(look.PRESETS)) for (const mode of ['dark', 'light']) for (const contrast of ['normal', 'high']) {
    const name = `${preset} ${mode} ${contrast}`, need = contrast === 'high' ? 7 : 4.5;
    const now = look.compute({ mode, themePreset: preset, contrast }, false), v = now.vars;
    for (const k of ['text', 'second', 'muted']) for (const g of ['bg', 'card']) ok(look.ratio(now.look[k], now.look[g]) >= need, `${name}: ${k} on ${g} ${look.ratio(now.look[k], now.look[g]).toFixed(2)}`);
    for (const k of ['green', 'yellow', 'red']) for (const g of ['bg', 'card']) ok(look.ratio(v[k] || base[mode][k], now.look[g]) >= Math.min(need, 7) - .2, `${name}: ${k} on ${g} ${look.ratio(v[k] || base[mode][k], now.look[g]).toFixed(2)}`);
    for (const accentColor of HARD) {
        const own = look.compute({ mode, themePreset: preset, contrast, accentColor }, false);
        ok(look.worst(own.accentShown, own.look) >= need, `${name}: own ${accentColor} shown as ${own.accentShown}`);
    }
}

for (const mode of ['dark', 'light']) {
    look.apply({ mode, themePreset: 'classic' });
    ok(style.size === 0, `classic ${mode} changes nothing in the style sheet`);
    const p = look.PRESETS.classic[mode], b = base[mode];
    ok(p.bg === b.bg && p.card === b.card && p.border === b.border && p.muted === b.muted && p.text === b.text, `classic ${mode} is the style sheet`);
}
look.apply({ mode: 'light', themePreset: 'clay', contrast: 'high' });
ok(style.get('--red') && attrs['data-theme'] === 'light', 'clay is applied');
look.apply({ mode: 'light', themePreset: 'classic' });
ok(style.size === 0, 'nothing is left of the preset before');

for (const bad of ['red', '#fff', '#12345g', 'url(x)', '#123456;}', '</style>', 7, null, {}]) {
    const now = look.compute({ mode: bad, themePreset: bad, accentColor: bad, contrast: bad }, false);
    ok(now.preset === look.DEFAULT && now.accent === '' && now.mode === 'dark' && !now.high, `refused: ${String(bad)}`);
}
ok(look.compute({ themePreset: 'constructor' }, false).preset === look.DEFAULT, 'no name of an object');
ok(Object.keys(load('{broken').look.cached()).length === 0, 'a broken copy in the browser');
ok(look.compute({ mode: 'system' }, true).dark && !look.compute({ mode: 'system' }, false).dark, 'system');
const nav = readFileSync(join(root, 'static/js/nav.js'), 'utf8');
const from = nav.indexOf('function navSorted(');
const navSorted = vm.runInNewContext(nav.slice(from, nav.indexOf('\n}\n', from) + 3) + 'navSorted');
const sorted = (defaults, order) => [...navSorted(defaults, order)].join(' ');
ok(sorted(['a', 'b', 'c'], []) === 'a b c', 'no order of its own');
ok(sorted(['a', 'b', 'c'], ['c', 'a', 'b']) === 'c a b', 'the saved order');
ok(sorted(['a', 'new', 'b', 'c'], ['c', 'b', 'a']) === 'c b a new', 'a tab of a later version comes after its neighbour');
ok(sorted(['new', 'a', 'b'], ['b', 'a']) === 'new b a', 'a new first tab is first');
ok(sorted(['a', 'b'], ['x', 'b', 'b', 'a']) === 'b a', 'unknown and double names');
console.log(fails ? `${fails} failed` : 'look: all fine');
process.exit(fails ? 1 : 0);
