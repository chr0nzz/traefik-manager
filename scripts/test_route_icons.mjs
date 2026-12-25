import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const read = f => readFileSync(join(root, 'static', 'js', f), 'utf8');
const fn = (src, start) => {
    const at = src.indexOf(start);
    if (at < 0) throw new Error('moved: ' + start);
    return src.slice(at, src.indexOf('\n}', at) + 2) + (start.startsWith('window.') ? ';' : '');
};

let fails = 0;
const eq = (label, got, want) => {
    const ok = got === want;
    console.log(`  ${ok ? 'ok  ' : 'FAIL'} ${label}  -> ${got}`);
    if (!ok) fails++;
};

function page(base) {
    const core = read('core.js'), routes = read('routes.js'), dash = read('dashboard-tab.js'), map = read('routemap.js');
    return new Function('window', 'TM_BASE', `
        let _rmConfig = { route_overrides: {} };
        ${fn(core, 'function _esc(')}
        ${fn(core, 'function tmUrl(')}
        ${fn(core, 'function tmIconUrl(')}
        ${fn(routes, 'function _routeIconSlug(')}
        ${fn(routes, 'function _routeIconUrl(')}
        ${fn(routes, 'function _routeIconHtml(')}
        ${fn(dash, 'window.rmIconSlug = ')}
        ${fn(dash, 'function rmGetIconUrl(')}
        ${fn(map, 'window.rmIconFallback = ')}
        return { cfg: c => { _rmConfig = c; }, route: _routeIconUrl, dash: rmGetIconUrl, html: _routeIconHtml, fallback: window.rmIconFallback };
    `)({ _showRouteIcons: true }, base);
}

const route = { id: 'r1', name: 'web', service_name: 'home-assistant-svc@file' };
for (const base of ['', '/tm']) {
    console.log(`base path "${base}"`);
    const p = page(base);
    const both = (label, want, r = route) => { eq(label + ', Routes', p.route(r), want); eq(label + ', Dashboard and map', p.dash(r), want); };
    both('found by name', base + '/api/dashboard/icon/home-assistant');
    p.cfg({ route_overrides: { r1: { icon_type: 'slug', icon_slug: 'Plex' } } });
    both('a typed slug', base + '/api/dashboard/icon/plex');
    p.cfg({ route_overrides: { r1: { icon_type: 'slug', icon_slug: '../../x"y' } } });
    both('a hostile slug', base + '/api/dashboard/icon/xy');
    p.cfg({ route_overrides: { r1: { icon_type: 'url', icon_url: 'https://example.com/a.png' } } });
    both('a typed address stays', 'https://example.com/a.png');
    p.cfg({ route_overrides: {} });
    both('Traefik Manager itself', base + '/static/icons/icon.png', { id: 'x', name: 'traefik-manager' });
    both('no name left', '', { id: 'x', name: '@' });
    const img = { dataset: { slug: 'home-assistant-beta' }, style: {} };
    p.fallback(img);
    eq('the next shorter name', img.src, base + '/api/dashboard/icon/home-assistant');
}

console.log('markup');
const p = page('');
p.cfg({ route_overrides: { r1: { icon_type: 'url', icon_url: 'x" onerror="alert(1)' } } });
eq('a quote in the address stays inside it', /src="x&quot; onerror=&quot;alert\(1\)" data-slug/.test(p.html(route)), true);

console.log(fails ? `\n${fails} check(s) failed` : '\nall checks passed');
process.exit(fails ? 1 : 0);
