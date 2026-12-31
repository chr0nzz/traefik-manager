const SD_STRIP_CAP = 150;
const SD_ANOM_CAP  = 600;
const SD_SEP = '<span class="tm-sep"> &middot; </span>';

const SD_PROV = {
    docker:            { g: 'ph-cube',          tab: 'docker' },
    swarm:             { g: 'ph-graph',         tab: 'swarm' },
    kubernetes:        { g: 'ph-circles-three', tab: 'kubernetes' },
    kubernetescrd:     { g: 'ph-circles-three', tab: 'kubernetes' },
    kubernetesingress: { g: 'ph-circles-three', tab: 'kubernetes' },
    kubernetesgateway: { g: 'ph-circles-three', tab: 'kubernetes' },
    nomad:             { g: 'ph-circles-four',  tab: 'nomad' },
    ecs:               { g: 'ph-cloud',         tab: 'ecs' },
    consulcatalog:     { g: 'ph-address-book',  tab: 'consulcatalog' },
    consul:            { g: 'ph-database',      tab: 'consul' },
    redis:             { g: 'ph-database',      tab: 'redis' },
    etcd:              { g: 'ph-database',      tab: 'etcd' },
    zookeeper:         { g: 'ph-database',      tab: 'zookeeper' },
    http:              { g: 'ph-link',          tab: 'http_provider' },
    file:              { g: 'ph-file-text',     tab: 'services' },
    internal:          { g: 'ph-traffic-signal', tab: 'internal' },
};

const SD_CARD_META = {
    http: {
        title: t('HTTP Routers'), icon: 'ph-arrows-split', accent: 'var(--blue)', label: t('HTTP routers'),
        none: () => t('no HTTP routers configured'),
        noneFrom: p => t('no HTTP routers from provider {sdScope}', { sdScope: p }),
        listGone: () => t('total from /api/overview, the HTTP router list is unavailable'),
        overviewOnly: n => tn('{n} HTTP router reported by /api/overview, the object list could not be read',
                              '{n} HTTP routers reported by /api/overview, the object list could not be read', n, { n: _sdNum(n) }),
        unread: () => t('HTTP routers could not be read from the Traefik API'),
        aria: (n, details) => tn('{n} HTTP router: {details}', '{n} HTTP routers: {details}', n, { n: _sdNum(n), details }),
    },
    stream: {
        title: t('TCP / UDP Routers'), icon: 'ph-arrows-left-right', accent: 'var(--teal)', label: t('stream routers'),
        none: () => t('no stream routers configured'),
        noneFrom: p => t('no stream routers from provider {sdScope}', { sdScope: p }),
        listGone: () => t('total from /api/overview, the stream router list is unavailable'),
        overviewOnly: n => tn('{n} stream router reported by /api/overview, the object list could not be read',
                              '{n} stream routers reported by /api/overview, the object list could not be read', n, { n: _sdNum(n) }),
        unread: () => t('stream routers could not be read from the Traefik API'),
        aria: (n, details) => tn('{n} stream router: {details}', '{n} stream routers: {details}', n, { n: _sdNum(n), details }),
    },
    service: {
        title: t('Services'), icon: 'ph-hard-drives', accent: 'var(--green)', label: tc('label', 'services'),
        none: () => t('no services configured'),
        noneFrom: p => t('no services from provider {sdScope}', { sdScope: p }),
        listGone: () => t('total from /api/overview, the service list is unavailable'),
        overviewOnly: n => tn('{n} service reported by /api/overview, the object list could not be read',
                              '{n} services reported by /api/overview, the object list could not be read', n, { n: _sdNum(n) }),
        unread: () => t('services could not be read from the Traefik API'),
        aria: (n, details) => tn('{n} service: {details}', '{n} services: {details}', n, { n: _sdNum(n), details }),
    },
    middleware: {
        title: t('Middlewares'), icon: 'ph-stack', accent: 'var(--purple)', label: tc('label', 'middlewares'),
        none: () => t('no middlewares configured'),
        noneFrom: p => t('no middlewares from provider {sdScope}', { sdScope: p }),
        listGone: () => t('total from /api/overview, the middleware list is unavailable'),
        overviewOnly: n => tn('{n} middleware reported by /api/overview, the object list could not be read',
                              '{n} middlewares reported by /api/overview, the object list could not be read', n, { n: _sdNum(n) }),
        unread: () => t('middlewares could not be read from the Traefik API'),
        aria: (n, details) => tn('{n} middleware: {details}', '{n} middlewares: {details}', n, { n: _sdNum(n), details }),
    },
};

const SD_MARK = { n: '\u0001' };

const SD_PROV_ALIAS = {
    kubernetescrd:     'kubernetes',
    kubernetesingress: 'kubernetes',
    kubernetesgateway: 'kubernetes',
};

const SD_ORDER = { err: 0, warn: 1, idle: 2, ok: 3 };

const SD_PROVIDER_TABS = {
    docker:         new Set(['docker']),
    swarm:          new Set(['swarm']),
    internal:       new Set(['internal']),
    kubernetes:     new Set(['kubernetes']),
    nomad:          new Set(['nomad']),
    ecs:            new Set(['ecs']),
    consul:         new Set(['consul']),
    consulcatalog:  new Set(['consulcatalog']),
    redis:          new Set(['redis']),
    etcd:           new Set(['etcd']),
    zookeeper:      new Set(['zookeeper']),
    http_provider:  new Set(['http']),
};

let _sdScope = null;
let _sdModel = null;
let _sdStamp = 0;
let _sdAgeTimer = null;
let _sdBound = false;

function _sdNum(n) { return tmNumber(n); }

function _sdShort(name) { return String(name || '').split('@')[0]; }

function _sdList(v) { return Array.isArray(v) ? v : []; }

function _sdProvKey(p) {
    const k = String(p || '').toLowerCase();
    return SD_PROV_ALIAS[k] || k;
}

function _sdProvider(o) {
    const p = o && o.provider;
    if (p) return _sdProvKey(p);
    const n = String((o && o.name) || '');
    const at = n.lastIndexOf('@');
    return at === -1 ? 'file' : _sdProvKey(n.slice(at + 1));
}

function _sdPlain(html) {
    const d = document.createElement('div');
    d.innerHTML = String(html || '');
    return (d.textContent || '').replace(/\s+/g, ' ').trim();
}

function _sdTerse(reason) {
    let r = String(reason || '').replace(/\s+/g, ' ').trim();
    r = r.replace(/(?:the )?(service|middleware|router) "([^"@]+)(?:@[^"]*)?" does not exist/gi, 'missing $1 $2');
    r = r.replace(/(?:the )?(service|middleware|router) "([^"@]+)(?:@[^"]*)?" not found/gi, 'missing $1 $2');
    if (r.length <= 40) return r;
    return r.slice(0, 39).replace(/[\s,;:.-]+$/, '') + '…';
}

function _sdProvMeta(p) {
    const k = String(p || '').toLowerCase();
    if (SD_PROV[k]) return SD_PROV[k];
    if (k.indexOf('plugin-') === 0) return { g: 'ph-puzzle-piece', tab: 'plugins' };
    return { g: 'ph-plug', tab: '' };
}

function _sdBucket(o) {
    const s = String((o && o.status) || '').toLowerCase();
    if (s === 'enabled')  return 'enabled';
    if (s === 'disabled') return 'disabled';
    if (s === 'warning')  return 'warning';
    return 'unknown';
}

function _sdErrors(o) {
    const e = o && o.error;
    if (!e) return [];
    const list = Array.isArray(e) ? e : [e];
    return list.map(x => (typeof x === 'string' ? x : (x && x.message) || JSON.stringify(x)))
               .map(x => String(x).trim())
               .filter(Boolean);
}

function _sdUsing(r) {
    if (Array.isArray(r && r.using))       return r.using.filter(Boolean).map(String);
    if (Array.isArray(r && r.entryPoints)) return r.entryPoints.filter(Boolean).map(String);
    return [];
}

function _sdBackends(s) {
    const m = s && s.serverStatus;
    if (!m || typeof m !== 'object') return null;
    const keys = Object.keys(m);
    if (!keys.length) return null;
    let up = 0;
    keys.forEach(k => { if (String(m[k]).toUpperCase() === 'UP') up++; });
    if (up === keys.length && !(s.loadBalancer && s.loadBalancer.healthCheck)) return null;
    return { total: keys.length, up: up, down: keys.length - up };
}

function _sdComposite(s) {
    if (!s || typeof s !== 'object') return '';
    if (s.weighted)            return 'weighted';
    if (s.mirroring)           return 'mirroring';
    if (s.failover)            return 'failover';
    if (s.highestRandomWeight) return 'highestRandomWeight';
    return '';
}

function _sdCompositeReason(kind) {
    if (kind === 'weighted')  return t('weighted service, health lives on its children');
    if (kind === 'mirroring') return t('mirroring service, health lives on its children');
    if (kind === 'failover')  return t('failover service, health lives on its children');
    return t('highest random weight service, health lives on its children');
}

function _sdCellReason(o) {
    if (o.reason) return o.reason;
    if (o.cell === 'err')  return tc('label', 'error');
    if (o.cell === 'warn') return t('warning');
    if (o.cell === 'idle') return tc('label', 'idle');
    return o.cell;
}

function _sdSection(o) {
    const s = (o && typeof o === 'object') ? o : {};
    const n = k => (typeof s[k] === 'number' && isFinite(s[k]) ? s[k] : null);
    return { total: n('total'), warnings: n('warnings'), errors: n('errors') };
}

function _sdSumSections(list) {
    let total = null, warnings = null, errors = null;
    list.forEach(s => {
        if (s.total    !== null) total    = (total    || 0) + s.total;
        if (s.warnings !== null) warnings = (warnings || 0) + s.warnings;
        if (s.errors   !== null) errors   = (errors   || 0) + s.errors;
    });
    return { total: total, warnings: warnings, errors: errors };
}

function _sdOverview(ov) {
    const o = (ov && typeof ov === 'object' && !ov.error) ? ov : {};
    const leg = (proto, kind) => _sdSection(((o[proto] || {})[kind]) || {});
    return {
        routersHttp: leg('http', 'routers'),
        routersTcp:  leg('tcp',  'routers'),
        routersUdp:  leg('udp',  'routers'),
        svcHttp:     leg('http', 'services'),
        svcTcp:      leg('tcp',  'services'),
        svcUdp:      leg('udp',  'services'),
        mwHttp:      leg('http', 'middlewares'),
        mwTcp:       leg('tcp',  'middlewares'),
        features:    (o.features && typeof o.features === 'object') ? o.features : null,
        providers:   _sdList(o.providers)
            .map(p => _sdProvKey(p))
            .filter(p => p && p !== 'plugin'),
    };
}

function _sdObj(raw, kind, ctx) {
    const name = String((raw && raw.name) || '');
    const o = {
        name: name,
        short: _sdShort(name),
        provider: _sdProvider(raw),
        status: _sdBucket(raw),
        rawStatus: String((raw && raw.status) || ''),
        errors: _sdErrors(raw),
        cell: 'ok',
        reason: '',
        kind: kind,
        raw: raw || {},
    };
    if (o.status === 'disabled') {
        o.cell = 'err';
        o.reason = o.errors.length ? t('disabled - {v0}', { v0: o.errors[0] }) : t('disabled');
        return o;
    }
    if (o.status === 'warning') {
        o.cell = 'warn';
        o.reason = o.errors.length ? o.errors[0] : t('warning');
        return o;
    }
    if (o.status === 'unknown')  {
        o.cell = 'idle';
        o.reason = (raw && raw.status) ? t('unreported status "{status}"', { status: raw.status }) : t('no status reported');
        return o;
    }
    if (kind === 'http' || kind === 'stream') {
        o.using = _sdUsing(raw);
        o.service = _sdShort(raw && raw.service);
        if (!o.using.length) { o.cell = 'idle'; o.reason = t('enabled, bound to no entry point'); o.unbound = true; }
        return o;
    }
    if (kind === 'service') {
        o.backends = _sdBackends(raw);
        o.composite = _sdComposite(raw);
        if (!o.backends) {
            if (o.composite) { o.reason = _sdCompositeReason(o.composite); return o; }
            o.cell = 'idle'; o.reason = t('no health check configured'); o.unchecked = true; return o;
        }
        if (o.backends.down > 0 && o.backends.up === 0) {
            o.cell = 'err';
            o.reason = tn('{n} of {n} backend DOWN', 'all {n} backends DOWN', o.backends.total);
            o.down = true;
        } else if (o.backends.down > 0) {
            o.cell = 'warn';
            o.reason = tn('{down} of {n} backend DOWN', '{down} of {n} backends DOWN', o.backends.total, { down: o.backends.down });
            o.degraded = true;
        }
        return o;
    }
    if (kind === 'middleware') {
        const short = (ctx && ctx.refShort && ctx.refShort.get(o.provider)) || null;
        const used = _sdList(raw && raw.usedBy).length > 0
            || !!(ctx && ctx.refFull && ctx.refFull.has(o.name.toLowerCase()))
            || !!(short && short.has(o.short));
        if (!used) { o.cell = 'idle'; o.reason = t('referenced by no router'); o.unused = true; }
        return o;
    }
    return o;
}

function _sdTally(objs) {
    const t = { total: objs.length, err: 0, warn: 0, idle: 0, ok: 0,
                disabled: 0, warning: 0, unknown: 0, unbound: 0, unused: 0, unchecked: 0, degraded: 0,
                composite: 0, down: 0 };
    objs.forEach(o => {
        t[o.cell]++;
        if (o.status === 'disabled') t.disabled++;
        if (o.status === 'warning')  t.warning++;
        if (o.status === 'unknown')  t.unknown++;
        if (o.down)      t.down++;
        if (o.unbound)   t.unbound++;
        if (o.unused)    t.unused++;
        if (o.unchecked) t.unchecked++;
        if (o.degraded)  t.degraded++;
        if (o.composite) t.composite++;
    });
    return t;
}

function _sdProvStats(objs) {
    const map = new Map();
    objs.forEach(o => {
        let e = map.get(o.provider);
        if (!e) { e = { p: o.provider, n: 0, bad: 0, warn: 0 }; map.set(o.provider, e); }
        e.n++;
        if (o.cell === 'err')  e.bad++;
        if (o.cell === 'warn') e.warn++;
    });
    return [...map.values()].sort((a, b) => b.n - a.n || a.p.localeCompare(b.p));
}

function _sdWorstFirst(objs) {
    return objs.filter(o => o.cell === 'err' || o.cell === 'warn')
               .sort((a, b) => SD_ORDER[a.cell] - SD_ORDER[b.cell] || a.name.localeCompare(b.name));
}

function _sdCells(objs) {
    const c = { err: [], warn: [], idle: [], ok: 0, fine: [] };
    objs.forEach(o => {
        if (o.cell === 'ok') { c.ok++; c.fine.push(_sdTip(o)); return; }
        c[o.cell].push(_sdTip(o));
    });
    return c;
}

const SD_TIP_NAMES = 4;

function _sdTipList(list) {
    const names = list.map(_sdShort);
    const more = names.length - SD_TIP_NAMES;
    return names.slice(0, SD_TIP_NAMES).join(', ') + (more > 0 ? ' ' + tn('+{n} more', '+{n} more', more, { n: _sdNum(more) }) : '');
}

function _sdTipState(o) {
    const h = o.kind === 'service' ? o.backends : null;
    if (o.status === 'disabled') return ['down', tc('status', 'Disabled')];
    if (o.cell === 'err')  return ['down', o.down ? t('Unreachable') : tc('label', 'error')];
    if (o.cell === 'warn') return ['warn', o.degraded ? tc('label', 'degraded') : t('warning')];
    if (o.unchecked) return ['idle', t('No health check')];
    if (o.unused)    return ['idle', tc('label', 'unused')];
    if (o.unbound)   return ['idle', tc('label', 'unbound')];
    if (o.cell === 'idle') return ['idle', tc('label', 'idle')];
    if (h) return ['up', tn('Healthy, {up} of {n} backend up', 'Healthy, {up} of {n} backends up', h.total, { up: h.up })];
    if (o.composite) return ['info', t('Made of other services')];
    return ['up', tc('label', 'healthy')];
}

function _sdTipCheck(names) {
    for (const name of names) {
        const h = window._rhByName(_sdShort(name));
        if (!h || !h.state || h.state === 'unknown') continue;
        const words = { up: tc('label', 'up'), down: tc('label', 'down'), degraded: tc('label', 'degraded') };
        return [words[h.state] || h.state, h.latency_ms != null ? Math.round(h.latency_ms) + ' ms' : '', _rhAgo(h.at || _rhMeta.checked_at)].filter(Boolean).join(' · ');
    }
    return '';
}

function _sdTip(o) {
    const raw = o.raw || {}, rows = [], row = (label, value) => { if (value) rows.push([label, String(value)]); };
    const [k, s] = _sdTipState(o);
    const tip = { k, s, h: o.short || o.name, p: o.provider, r: rows };
    const wrong = o.cell === 'err' || o.cell === 'warn';
    if (o.kind === 'service') {
        const lb = raw.loadBalancer || {}, check = lb.healthCheck;
        const users = _sdList(raw.usedBy), servers = raw.serverStatus && typeof raw.serverStatus === 'object' ? Object.entries(raw.serverStatus) : [];
        if (o.composite) row(tc('label', 'Type'), o.composite);
        if (check) row(t('Health check'), [check.path || check.mode || 'TCP', check.interval ? t('every {time}', { time: check.interval }) : ''].filter(Boolean).join(', '));
        if (users.length) row(t('Used by'), _sdTipList(users));
        const checked = _sdTipCheck(users);
        if (checked) row(t('Route check'), checked);
        const known = !!o.backends;
        const list = servers.length ? servers : _sdList(lb.servers).map(x => [x.url || x.address || '', '']).filter(x => x[0]);
        const up = v => String(v).toUpperCase() === 'UP';
        tip.b = list.sort((a, b) => up(a[1]) - up(b[1])).slice(0, SD_TIP_NAMES)
            .map(([name, v]) => [name, known ? (up(v) ? 'up' : 'down') : 'idle', known ? String(v) : '']);
        if (list.length > SD_TIP_NAMES) tip.tipMore = tn('+{n} more', '+{n} more', list.length - SD_TIP_NAMES, { n: _sdNum(list.length - SD_TIP_NAMES) });
        if (o.unchecked) tip.tipText = t('Traefik does not test this service and always sends requests to it.');
        else if (o.composite) tip.tipText = _sdCompositeReason(o.composite);
    } else if (o.kind === 'middleware') {
        row(tc('label', 'Type'), raw.type);
        const users = _sdList(raw.usedBy);
        if (users.length) row(t('Used by'), _sdTipList(users));
        if (o.unused) tip.tipText = o.reason;
    } else {
        row(tc('label', 'Rule'), raw.rule);
        row(tc('label', 'Service'), raw.service);
        row(t('Entry points'), _sdUsing(raw).join(', '));
        row('TLS', raw.tls ? (raw.tls.certResolver || (raw.tls.passthrough ? 'passthrough' : t('on'))) : '');
        const mws = _sdList(raw.middlewares);
        if (mws.length) row(tc('label', 'Middlewares'), _sdTipList(mws));
        row(t('Route check'), _sdTipCheck([o.name]));
        if (o.unbound) tip.tipText = o.reason;
    }
    if (wrong || o.status === 'unknown') tip.tipText = o.errors.length ? o.errors.join(' ') : _sdCellReason(o);
    return tip;
}

function _sdStrip(cells, aria, extraCls) {
    const err = cells.err || [], warn = cells.warn || [], idle = cells.idle || [], ok = cells.ok || 0, fine = cells.fine || [];
    const anomalies = err.length + warn.length + idle.length;
    const total = anomalies + ok;
    const cell = (cls, title) =>
        '<i class="sig-cell' + (cls ? ' sig-cell-' + cls : '') + '"'
        + (title ? tmTip(title) : '') + '></i>';
    let html = '';
    let budget = SD_ANOM_CAP;
    let dropped = 0;
    [['err', err], ['warn', warn], ['idle', idle]].forEach(pair => {
        pair[1].forEach(t => {
            if (budget > 0) { html += cell(pair[0], t); budget--; } else { dropped++; }
        });
    });
    const room = Math.max(0, SD_STRIP_CAP - Math.min(anomalies, SD_ANOM_CAP));
    const shownOk = Math.min(ok, room);
    for (let i = 0; i < shownOk; i++) html += cell('', fine[i]);
    const hidden = (ok - shownOk) + dropped;
    if (hidden > 0) {
        html += `<span class="sig-more" title="${thn('{n} more object not drawn individually', '{n} more objects not drawn individually', hidden, { n: _sdNum(hidden) })}">+${_sdNum(hidden)}</span>`;
    }
    if (total === 0) {
        html = `<span class="sig-more" style="margin-inline-start:0">${cells.blind ? th('no data') : th('nothing configured')}</span>`;
    }
    return '<div class="sig-strip' + (extraCls ? ' ' + extraCls : '') + '" tabindex="0" role="img" aria-label="'
         + _esc(aria) + '">' + html + '</div>';
}

function _sdFlag(f, words) {
    const body = words === 'full'
        ? _esc(f.what).split(SD_MARK.n).join('<b>' + _sdNum(f.n) + '</b>')
        : '<b>' + _sdNum(f.n) + '</b>'
          + (words === false ? '' : '<span class="sig-fl">' + _esc(f.label) + '</span>');
    return '<button type="button" class="sig-flag ' + f.cls + '" data-sd="' + _esc(f.go || '') + '"'
         + ' title="' + _esc(f.tip || '') + '">'
         + '<i class="' + f.ic + '"></i>' + body
         + '</button>';
}

function _sdProvSplit(objs) {
    const by = new Map();
    _sdList(objs).forEach(o => by.set(o.provider, (by.get(o.provider) || 0) + 1));
    return [...by.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
}

function _sdOwnList(go) {
    return /^tab=(services|middlewares)/.test(String(go || ''));
}

function _sdExc(cls, ic, n, label, what, baseGo, objs) {
    const split = _sdProvSplit(objs);
    let go = baseGo;
    if (split.length === 1 && split[0][0] !== 'file' && split[0][0] !== 'internal' && _sdOwnList(baseGo)) {
        const tab = _sdProvMeta(split[0][0]).tab;
        if (tab && tab !== 'services' && tab !== 'live') go = 'tab=' + tab;
    }
    const foreign = split.some(x => x[0] !== 'file');
    const bits = [String(what || '').split(SD_MARK.n).join(_sdNum(n))];
    if (foreign && split.length) bits.push(tmList(split.map(x => tn('{n} from {provider}', '{n} from {provider}', x[1], { n: _sdNum(x[1]), provider: x[0] }))));
    if (go !== baseGo) bits.push(t('opens the {v0} tab, where this provider is read-only', { v0: split[0][0] }));
    else if (foreign && _sdOwnList(baseGo)) bits.push(t('that list only holds objects from your own config files, so open the provider tab for the rest'));
    return { cls: cls, ic: ic, n: n, label: label, what: what, go: go, tip: bits.join(' - ') };
}

function _sdProvFoot(provs, note) {
    if (!provs.length) {
        return '<div class="sig-foot"><span class="sig-foot-note">' + _esc(note || t('no objects')) + '</span></div>';
    }
    const items = provs.map(p => {
        const meta  = _sdProvMeta(p.p);
        const cls   = p.bad ? ' sig-prov-bad' : p.warn ? ' sig-prov-warn' : '';
        const glyph = p.bad ? '<i class="ph-fill ph-x-circle sig-pg"></i>'
                    : p.warn ? '<i class="ph-fill ph-warning sig-pg"></i>' : '';
        const tip = [
            tn('{provider}: {n} object.', '{provider}: {n} objects.', p.n, { n: _sdNum(p.n), provider: p.p }),
            p.bad  ? tn('{n} of them is failing.', '{n} of them are failing.', p.bad, { n: _sdNum(p.bad) }) : '',
            p.warn ? tn('{n} of them has a warning.', '{n} of them have warnings.', p.warn, { n: _sdNum(p.warn) }) : '',
            t('Click to scope every card to this provider.'),
        ].filter(Boolean).join(' ');
        return '<button type="button" class="sig-prov' + cls + '" data-sd="scope=' + _esc(p.p) + '"'
             + ' title="' + _esc(tip) + '"><i class="ph-bold ' + meta.g + '"></i><b>'
             + _sdNum(p.n) + '</b>' + glyph + '</button>';
    }).join('');
    return '<div class="sig-foot"><span class="sig-provs">' + items + '</span></div>';
}

function _sdCard(c) {
    const meta = SD_CARD_META[c.key];
    const flags = c.flags.length
        ? c.flags.map(f => _sdFlag(f)).join('')
        : `<span class="sig-ok"><i class="sig-dot"></i>${thc('label', 'healthy')}</span>`;
    return '<article class="sig-card" data-health="' + c.health + '" style="--tm-accent:' + meta.accent + '">'
         + '<div class="sig-head">'
         + '<span class="sig-ic"><i class="ph-fill ' + meta.icon + '"></i></span>'
         + '<span class="sig-title">' + _esc(meta.title) + '</span>'
         + '<button type="button" class="sig-explore" data-sd="' + _esc(c.explore) + '">'
         + _esc(c.exploreLabel) + ' <i class="ph-bold ph-arrow-right"></i></button>'
         + '</div>'
         + '<div class="sig-metric"><span class="sig-total">'
         + (c.total === null ? '-' : _sdNum(c.total)) + '</span>'
         + '<span class="sig-flags">' + flags + '</span></div>'
         + '<div class="sig-sub" title="' + _esc(c.subFull || _sdPlain(c.subHtml)) + '">' + c.subHtml + '</div>'
         + _sdStrip(c.cells, c.aria)
         + _sdProvFoot(c.provs, c.provNote)
         + '</article>';
}

function _sdSubParts(main, tail) {
    return {
        html: '<span class="sig-sub-main">' + main + '</span>'
            + (tail ? '<span class="sig-sub-tail">' + SD_SEP + tail + '</span>' : ''),
        full: _sdPlain(main + (tail ? SD_SEP + tail : '')),
    };
}

function _sdSubOffender(objs, tail) {
    const worst = _sdWorstFirst(objs);
    if (!worst.length) return _sdSubParts(tail || '', '');
    const first = worst[0];
    const more = worst.length - 1;
    const head = '<b>' + _esc(first.name || first.short) + '</b> ';
    const count = more > 0 ? ', ' + thn('+{n} more', '+{n} more', more, { n: _sdNum(more) }) : '';
    if (tail && !more && String(first.reason || '').toLowerCase() === String(tail).toLowerCase()) tail = '';
    const parts = _sdSubParts(head + _esc(_sdTerse(first.reason)) + count, tail);
    parts.full = _sdPlain(head + _esc(first.reason) + count + (tail ? SD_SEP + tail : ''));
    return parts;
}

function _sdSubPlain(text) {
    return _sdSubParts(_esc(text), '');
}

function _sdHealth(t) {
    if (t.err > 0 || t.disabled > 0) return 'down';
    if (t.warn > 0 || t.warning > 0 || t.degraded > 0) return 'warn';
    return 'up';
}

function _sdAria(key, total, tally) {
    const meta = SD_CARD_META[key];
    if (total === 0) return meta.none();
    const bits = [];
    if (tally.disabled)  bits.push(tn('{count} disabled', '{count} disabled', tally.disabled, { count: tally.disabled }));
    if (tally.down)      bits.push(tn('{count} unreachable', '{count} unreachable', tally.down, { count: tally.down }));
    if (tally.warning)   bits.push(tn('{count} warning', '{count} warnings', tally.warning, { count: tally.warning }));
    if (tally.degraded)  bits.push(tn('{count} degraded', '{count} degraded', tally.degraded, { count: tally.degraded }));
    if (tally.unbound)   bits.push(tn('{count} unbound', '{count} unbound', tally.unbound, { count: tally.unbound }));
    if (tally.unused)    bits.push(tn('{count} unused', '{count} unused', tally.unused, { count: tally.unused }));
    if (tally.composite) bits.push(tn('{count} composite', '{count} composite', tally.composite, { count: tally.composite }));
    if (tally.unchecked) bits.push(tn('{count} unchecked', '{count} unchecked', tally.unchecked, { count: tally.unchecked }));
    if (tally.unknown)   bits.push(tn('{count} unreported', '{count} unreported', tally.unknown, { count: tally.unknown }));
    bits.push(tn('{count} healthy', '{count} healthy', tally.ok, { count: _sdNum(tally.ok) }));
    return meta.aria(total, bits.join(', '));
}

function _sdAgo(ms) {
    const s = Math.max(0, Math.round((Date.now() - ms) / 1000));
    if (s < 60) return t('{s}s ago', { s });
    const m = Math.floor(s / 60);
    if (m < 60) return t('{m}m ago', { m });
    const h = Math.floor(m / 60);
    if (h < 24) return t('{h}h ago', { h });
    return t('{floor}d ago', { floor: Math.floor(h / 24) });
}

function _sdUptime(startDate) {
    const started = Date.parse(startDate || '');
    if (!started || !isFinite(started)) return null;
    let s = Math.floor((Date.now() - started) / 1000);
    if (s < 0) return null;
    const d = Math.floor(s / 86400); s -= d * 86400;
    const h = Math.floor(s / 3600);  s -= h * 3600;
    const m = Math.floor(s / 60);
    if (d) return t('up {d}d {h}h', { d, h });
    if (h) return t('up {h}h {m}m', { h, m });
    return t('up {m}m', { m });
}

const SD_UDP = { tag: 'UDP', cls: 'd-proto-udp', key: 'udp' };
const SD_TCP = { tag: 'TCP', cls: 'd-proto-tcp', key: 'tcp' };

function _sdEpProto(ep, info) {
    const addr  = String((ep && ep.address) || '');
    const httpN = (info && info.httpN) || 0;
    const tcpN  = (info && info.tcpN)  || 0;
    const udpN  = (info && info.udpN)  || 0;
    if (httpN === 0 && tcpN > 0) return SD_TCP;
    if (httpN === 0 && udpN > 0) return SD_UDP;
    if (httpN === 0 && /\/udp$/i.test(addr)) return SD_UDP;
    if (httpN === 0 && /\/tcp$/i.test(addr)) return SD_TCP;
    const port = addr.replace(/\/(tcp|udp)$/i, '').replace(/^.*:/, '');
    const tls = !!(ep && ep.http && ep.http.tls) || !!(info && info.tls)
             || port === '443' || port === '8443';
    return { tag: tls ? 'HTTPS' : 'HTTP', cls: 'd-proto-http', key: 'http' };
}

function _sdEpGlyphs(ep, info) {
    const http = (ep && ep.http) || {};
    const tls  = http.tls || null;
    const red  = (http.redirections && http.redirections.entryPoint) || null;
    const mws  = _sdList(http.middlewares);
    const pp   = _sdList(ep.proxyProtocol && ep.proxyProtocol.trustedIPs);
    const g = [];
    if (ep.asDefault) g.push(['ph-fill ph-star', 'd-warn', t('asDefault - routers that name no entry point bind here')]);
    if (tls) g.push(['ph-bold ph-lock-key', 'd-on',
        (tls.certResolver ? t('TLS terminated, certResolver {resolver}', { resolver: tls.certResolver }) : t('TLS terminated, no certResolver set'))]);
    if (ep.http3) g.push(['ph-bold ph-lightning', 'd-mw',
        (ep.http3.advertisedPort ? t('HTTP/3 advertised on port {port}', { port: ep.http3.advertisedPort }) : t('HTTP/3 advertised'))]);
    if (mws.length) g.push(['ph-bold ph-stack', 'd-mw',
        tn('Entry point middleware {mws} is prepended into every router on this entry point', 'Entry point middlewares {mws} are prepended into every router on this entry point', mws.length, { mws: tmList(mws) })]);
    if (red) g.push(['ph-bold ph-arrow-bend-up-right', 'd-blue',
        _sdRedirectText(red)]);
    if (!red && _sdEpProto(ep, info).tag === 'HTTP') {
        g.push(['ph-bold ph-lock-simple-open', 'd-off',
            t('No entry-point-level TLS, and no router on it reports TLS either')]);
    }
    if (info.internalOnly) g.push(['ph-bold ph-traffic-signal', 'd-off', t('Serves internal routers only')]);
    if (pp.length) g.push(['ph-bold ph-shield-check', 'd-off', t('PROXY protocol trusted from {pp}', { pp: tmList(pp) })]);
    return g.map(x => '<i class="' + x[0] + ' d-glyph ' + x[1] + '" title="' + _esc(x[2]) + '"></i>').join('');
}

function _sdRedirectText(red) {
    const to = red.to || t('another entry point');
    if (red.permanent === false) {
        return red.scheme ? t('Temporary redirect to {to} over {scheme}', { to, scheme: red.scheme }) : t('Temporary redirect to {to}', { to });
    }
    return red.scheme ? t('Permanent redirect to {to} over {scheme}', { to, scheme: red.scheme }) : t('Permanent redirect to {to}', { to });
}

function _sdEpFacts(ep, info) {
    const http = (ep && ep.http) || {};
    const tls  = http.tls || null;
    const red  = (http.redirections && http.redirections.entryPoint) || null;
    const mws  = _sdList(http.middlewares);
    const rt   = (ep.transport && ep.transport.respondingTimeouts) || {};
    const pp   = _sdList(ep.proxyProtocol && ep.proxyProtocol.trustedIPs);
    const fh   = _sdList(ep.forwardedHeaders && ep.forwardedHeaders.trustedIPs);
    const f = [], proto = _sdEpProto(ep, info);
    if (proto.key === 'udp') f.push(t('UDP, no TLS'));
    else if (proto.key === 'tcp') f.push(t('TCP is not in the access log'));
    else if (proto.tag === 'HTTP' && info.n > 0) f.push(t('plain HTTP, no TLS'));
    if (ep.asDefault) f.push('asDefault');
    if (tls) f.push(tls.certResolver ? t('TLS resolver {certResolver}', { certResolver: tls.certResolver }) : t('TLS, no certResolver'));
    if (tls && tls.options) f.push(t('TLS options {options}', { options: tls.options }));
    if (ep.http3) f.push('HTTP/3');
    if (red) {
        f.push(t('redirects to {to}', { to: red.to || t('another entry point') }));
        f.push(red.permanent === false ? t('302 temporary') : t('301 permanent'));
    }
    if (mws.length) f.push(mws.join(', '));
    if (pp.length) f.push('proxyProtocol ' + pp.join(' '));
    if (fh.length) f.push('forwardedHeaders ' + fh.join(' '));
    if (ep.udp && ep.udp.timeout && proto.key === 'udp') f.push(t('udp timeout {timeout}', { timeout: ep.udp.timeout }));
    if (rt.idleTimeout && rt.idleTimeout !== '0s') f.push(t('idle {timeout}', { timeout: rt.idleTimeout }));
    if (rt.readTimeout && rt.readTimeout !== '0s') f.push(t('read {timeout}', { timeout: rt.readTimeout }));
    if (ep.allowACMEByPass) f.push(t('ACME bypass allowed'));
    if (ep.reusePort) f.push('reusePort');
    return f;
}

function _sdEpKind(ep, info) {
    const p    = _sdEpProto(ep, info);
    const http = (ep && ep.http) || {};
    const red  = (http.redirections && http.redirections.entryPoint) || null;
    if (red) return (red.permanent === false
            ? t('redirects everything to {to}, 302 temporary', { to: red.to || t('another entry point') })
            : t('redirects everything to {to}, 301 permanent', { to: red.to || t('another entry point') }));
    if (info.blind) return t('router list unavailable, bindings unknown');
    if (info.n === 0) return t('no router binds this entry point');
    if (p.key === 'udp') return t('raw UDP datagrams');
    if (p.key === 'tcp') return t('raw TCP passthrough');
    if (info.internalOnly) return t('Traefik dashboard and API');
    if (p.tag === 'HTTPS') return (http.tls && http.tls.certResolver ? t('HTTPS front door, TLS via {resolver}', { resolver: http.tls.certResolver }) : t('HTTPS front door'));
    return t('plain HTTP entry point');
}

function _sdEpSeenHtml(name, key, tag) {
    const d = key === 'http' && typeof pqLogged === 'function' ? pqLogged(0) : null;
    if (!d) return '';
    const found = pqOfEntryPoint(d, name), seen = pqSeen(d, found);
    if (tag === 'HTTP' && !seen.share && !found.counts.without) return '';
    const text = seen.state === 'unknown' ? [seen.why, pqPeriod(d)] : [pqSeenCount(d, seen)];
    if (seen.conflicted) text.push(tn('{n} request in a TLS profile conflict', '{n} requests in a TLS profile conflict', seen.conflicted, { n: _sdNum(seen.conflicted) }));
    return pqSeenBadge(seen) + '<span class="sig-ep-pqn" title="' + _esc([pqPeriodTip(d), ...seen.notes].join(' ')) + '">' + text.map(_esc).join(SD_SEP) + '</span>';
}

function _sdEpSeenPaint() {
    document.querySelectorAll('#overviewSection .sig-ep-pq').forEach(el => {
        const html = _sdEpSeenHtml(el.dataset.ep, el.dataset.key, el.dataset.tag);
        if (el.dataset.drawn === html) return;
        el.dataset.drawn = html;
        el.innerHTML = html;
    });
}

function _sdEpSeenLoad() {
    if (typeof pqLogLoad !== 'function' || !document.querySelector('#overviewSection .sig-ep-pq')) return;
    pqLogLoad(0).then(_sdEpSeenPaint);
}

function _sdEpRow(ep, info) {
    const p = _sdEpProto(ep, info);
    const health = info.err > 0 ? 'down' : (!info.blind && info.n === 0) ? 'idle' : (info.warn > 0 ? 'warn' : 'up');
    const base = 'tab=services;proto=' + p.key + ';ep=' + ep.name;
    const go = _sdExc('', '', info.n, '', '', base, info.objs).go;
    const flags = [];
    const disabledN = info.err - (info.down || 0);
    if (disabledN) flags.push(_sdExc('d-bad',  'ph-fill ph-x-circle', disabledN,  tc('label', 'disabled'), tn('{n} router disabled', '{n} routers disabled', disabledN, SD_MARK), base + ';apistatus=disabled', info.objs.filter(o => o.cell === 'err' && !o.down)));
    if (info.down) flags.push(_sdExc('d-bad',  'ph-fill ph-warning-octagon', info.down, tc('label', 'unreachable'), tn('{n} route unreachable', '{n} routes unreachable', info.down, SD_MARK), base + ';apistatus=unreachable', info.objs.filter(o => o.down)));
    const degradedN = info.degraded || 0;
    const warnN = info.warn - degradedN;
    if (degradedN) flags.push(_sdExc('d-warn', 'ph-fill ph-warning-diamond', degradedN, tc('label', 'degraded'), tn('{n} route degraded', '{n} routes degraded', degradedN, SD_MARK), base + ';apistatus=degraded', info.objs.filter(o => o.degraded)));
    if (warnN) flags.push(_sdExc('d-warn', 'ph-fill ph-warning',  warnN, tc('label', 'warnings'), tn('{n} router warning', '{n} router warnings', warnN, SD_MARK), base + ';apistatus=warning', info.objs.filter(o => o.cell === 'warn' && !o.degraded)));
    const flagHtml = flags.length
        ? flags.map(f => _sdFlag(f, false)).join('')
        : info.blind ? `<span class="sig-idle-txt">${th('no data')}</span>`
        : info.n === 0 ? `<span class="sig-idle-txt">${thc('label', 'idle')}</span>`
        : '<span class="sig-ok"><i class="sig-dot"></i></span>';
    const facts = _sdEpFacts(ep, info);
    const aria = info.blind
        ? t('router bindings for {name} could not be read from the Traefik API', { name: ep.name })
        : info.n === 0
        ? t('no routers bound to {name}', { name: ep.name })
        : (info.err || info.warn)
        ? tn('{count} router on {name}: {disabled}, {down}, {degraded}, {warnings}',
             '{count} routers on {name}: {disabled}, {down}, {degraded}, {warnings}', info.n, {
                 count: _sdNum(info.n), name: ep.name,
                 disabled: tn('{count} disabled', '{count} disabled', disabledN, { count: _sdNum(disabledN) }),
                 down: tn('{count} unreachable', '{count} unreachable', info.down || 0, { count: _sdNum(info.down || 0) }),
                 degraded: tn('{count} degraded', '{count} degraded', degradedN, { count: _sdNum(degradedN) }),
                 warnings: tn('{count} warning', '{count} warnings', warnN, { count: _sdNum(warnN) }) })
        : tn('{count} router on {name}, live', '{count} routers on {name}, all live', info.n, { count: _sdNum(info.n), name: ep.name });
    return `<div class="sig-ep-row" data-health="${health}" tabindex="0" role="button" data-sd="${_esc(go)}"><span class="sig-ep-id"><span class="d-proto ${p.cls} sig-proto">${p.tag}</span><span class="sig-ep-name">${_esc(ep.name)}</span>${_sdEpGlyphs(ep, info)}</span><span class="sig-ep-addr">${_esc(ep.address || '')}</span><span class="sig-ep-strip">${_sdStrip(info.cells, aria, 'sig-strip-xs')}</span><span class="sig-ep-n${info.blind || info.n === 0 ? ' sig-ep-n0' : ''}" title="${info.blind ? th('Router list unavailable') : th('Routers bound, counted from router.using[]')}">${info.blind ? '-' : _sdNum(info.n)}</span><span class="sig-ep-flags">${flagHtml}</span><span class="sig-ep-sub">${facts.length ? facts.map(_esc).join(SD_SEP) : th('no extra configuration')}</span><span class="sig-ep-kind">${_esc(_sdEpKind(ep, info))}</span><span class="sig-ep-pq" data-ep="${_esc(ep.name)}" data-key="${_esc(p.key)}" data-tag="${_esc(p.tag)}">${_sdEpSeenHtml(ep.name, p.key, p.tag)}</span></div>`;
}

function _sdPqSteps() {
    return (typeof LG_LINE_STEPS !== 'undefined' && Array.isArray(LG_LINE_STEPS) && LG_LINE_STEPS.length) ? LG_LINE_STEPS : [100, 200, 500, 1000];
}

function _sdPqLines() {
    const pref = key => (typeof tmPref === 'function' ? tmPref(key) : undefined);
    const saved = Number(pref('pqLines'));
    return pref('pqWhole') !== true && _sdPqSteps().includes(saved) ? saved : 0;
}

function _sdPqSetLines(n) {
    const v = n === 'all' ? 0 : Number(n);
    if (v && !_sdPqSteps().includes(v)) return;
    if (typeof tmSetPref === 'function') {
        tmSetPref('pqWhole', !v);
        if (v) tmSetPref('pqLines', v);
    }
    _sdPqPaint();
    _sdPqLoad();
}

function _sdPqStepsHtml() {
    const cur = _sdPqLines();
    return '<div class="sig-key sig-pq-steps" role="group" aria-label="' + _esc(t('Log lines')) + '">'
        + '<span class="sig-key-lab">' + _esc(tc('label', 'log lines')) + '</span>'
        + [..._sdPqSteps(), 0].map(v => '<button type="button" class="sig-key-item' + (v === cur ? ' sig-key-on' : '')
            + '" data-sd="pqlines=' + (v || 'all') + '" aria-pressed="' + (v === cur) + '"><b>' + (v ? _esc(tmDigits(v)) : thc('button', 'All')) + '</b></button>').join('')
        + '</div>';
}

function _sdPqKept() {
    const c = typeof tabCacheGet === 'function' ? tabCacheGet('pq') : null;
    return c && c.data && Array.isArray(c.data.routers) ? c : null;
}

function _sdPqShown() {
    const lines = _sdPqLines(), kept = _sdPqKept();
    const data = pqLogged(lines) || (kept && kept.picked === lines && !_serverOffline() && !pqLogGone(lines) ? kept.data : null);
    if (!data) return null;
    const share = pqShareOf(data);
    return { data, share, seen: share.tls > 0 || !!(kept && kept.seen) };
}

function _sdPqHtml() {
    const now = _sdPqShown();
    if (!now || !now.seen) return '';
    const s = now.share, d = now.data;
    const flags = !s.tls ? '' : s.classic
        ? _sdFlag({ cls: 'd-warn', ic: 'ph-bold ph-shield-warning', n: s.classic, label: tc('label', 'classic'), go: 'tab=logs;pq=classic',
            tip: tn('{n} TLS request used a classic key exchange. Click to see them in Logs.', '{n} TLS requests used a classic key exchange. Click to see them in Logs.', s.classic, { n: _sdNum(s.classic) }) })
        : s.other
        ? _sdFlag({ cls: 'd-warn', ic: 'ph-bold ph-question', n: s.other, label: tc('label', 'not recognized'), go: '', tip: pqOtherTip(d) })
        : `<span class="sig-ok"><i class="sig-dot"></i>${thc('label', 'all post-quantum')}</span>`;
    return '<article class="sig-card sig-pq-card" data-health="' + (s.classic ? 'warn' : 'up') + '" style="--tm-accent:var(--purple)">'
         + '<div class="sig-head"><span class="sig-ic"><i class="ph-fill ph-shield-check"></i></span>'
         + '<span class="sig-title">' + _esc(t('Post-quantum')) + '</span>'
         + '<button type="button" class="sig-explore" data-sd="tab=logs">' + _esc(tc('button', 'Explore')) + ' <i class="ph-bold ph-arrow-right"></i></button></div>'
         + '<div class="sig-metric"><span class="sig-total">' + (s.tls ? _esc(s.text) : '-') + '</span><span class="sig-flags">' + flags + '</span></div>'
         + '<div class="sig-sub"><span class="sig-sub-main">'
         + (s.tls ? th('{pq} of {tls} TLS requests used a post-quantum key exchange', { pq: tmHtml('<b>' + _sdNum(s.pq) + '</b>'), tls: _sdNum(s.tls) })
             : pqReason(d))
         + '</span><span class="sig-sub-tail" title="' + _esc(pqPeriodTip(d)) + '">' + SD_SEP + _esc(pqPeriod(d)) + '</span></div>'
         + (pqDefaultStrict(_sdPqPaint) ? '<p class="sig-pq-strict">' + th('Only post-quantum encryption is allowed here. Refused clients are not in the log.') + '</p>' : '')
         + _sdPqStepsHtml()
         + (typeof _tabVisible === 'function' && _tabVisible('tls') ? '<button type="button" class="sig-explore pqr-link" data-sd="ready=1">' + _esc(t('Who would be locked out by post-quantum only?')) + ' <i class="ph-bold ph-arrow-right" aria-hidden="true"></i></button>' : '')
         + '</article>';
}

let _sdPqDrawn = '';

function _sdPqPaint() {
    const grid = document.getElementById('statsGrid');
    if (!grid) return;
    const old = grid.querySelector('.sig-pq-card');
    const html = _sdPqHtml();
    if (old && html === _sdPqDrawn) return;
    _sdPqDrawn = html;
    if (old) old.remove();
    if (html) grid.insertAdjacentHTML('beforeend', html);
}

async function _sdPqLoad() {
    if (typeof tmPref === 'function' && tmPref('showPqCard') === false) return;
    if (typeof pqLogLoad !== 'function') return;
    const lines = _sdPqLines(), server = _pqServer(), before = _sdPqKept();
    const data = await pqLogLoad(lines);
    if (server !== _pqServer() || lines !== _sdPqLines()) return;
    if (!data) {
        _sdPqPaint();
        return;
    }
    const seen = pqShareOf(data).tls > 0 || !!(before && before.seen);
    if (typeof tabCachePut === 'function') tabCachePut('pq', { data: { ...data, routers: [] }, picked: lines, seen });
    _sdPqPaint();
}

function _sdGo(spec) {
    const p = {};
    String(spec || '').split(';').forEach(kv => {
        const i = kv.indexOf('=');
        if (i > 0) p[kv.slice(0, i)] = kv.slice(i + 1);
    });
    if (Object.prototype.hasOwnProperty.call(p, 'scope')) {
        _sdScope = (!p.scope || _sdScope === p.scope) ? null : p.scope;
        if (_sdModel) _sdRender(_sdModel);
        return;
    }
    if (p.ready) { pqReadyOpen(); return; }
    if (p.pqlines) { _sdPqSetLines(p.pqlines); return; }
    if (p.pq && typeof _logFacet !== 'undefined') _logFacet.pq = p.pq === 'classic' ? 'classic' : 'pq';
    if (p.tab && typeof switchTab === 'function') switchTab(p.tab);
    if (p.proto && typeof filterProto === 'function') filterProto(p.proto);
    if (p.apistatus && typeof filterApiStatus === 'function') filterApiStatus(p.apistatus);
    if (p.ep && typeof filterRouteEntryPoint === 'function') filterRouteEntryPoint(p.ep);
    if (p.svcstatus && typeof pickLiveStatus === 'function') {
        const labels = { all: t('All Status'), success: tc('button', 'Success'), warning: t('Warnings'), error: tc('button', 'Errors') };
        pickLiveStatus(p.svcstatus, labels[p.svcstatus] || t('All Status'), true);
    }
    if (p.provider && typeof pickLiveProvider === 'function') pickLiveProvider(p.provider, p.provider, true);
}

function _sdBind() {
    if (_sdBound) return;
    _sdBound = true;
    const inRoot = el => {
        const r = document.getElementById('overviewSection');
        return !!(r && el && r.contains(el));
    };
    document.addEventListener('click', e => {
        const el = e.target.closest && e.target.closest('[data-sd]');
        if (!el || !inRoot(el)) return;
        e.preventDefault();
        _sdGo(el.getAttribute('data-sd'));
    });
    document.addEventListener('keydown', e => {
        if (e.key !== 'Enter' && e.key !== ' ') return;
        const el = e.target.closest && e.target.closest('.sig-ep-row[data-sd]');
        if (!el || !inRoot(el)) return;
        e.preventDefault();
        _sdGo(el.getAttribute('data-sd'));
    });
}

function _sdTickAge() {
    clearInterval(_sdAgeTimer);
    _sdAgeTimer = setInterval(() => {
        const el = document.getElementById('sigAge');
        if (!el) { clearInterval(_sdAgeTimer); _sdAgeTimer = null; return; }
        el.textContent = _sdAgo(_sdStamp);
    }, 15000);
}

function _sdBuild(data) {
    const routers  = data.routers || {};
    const services = data.services || {};
    const mws      = data.middlewares || {};
    const avail    = {
        http:       !!data.routers,
        stream:     !!data.routers,
        service:    !!data.services,
        middleware: !!data.middlewares,
    };

    const httpR = _sdList(routers.http);
    const tcpR  = _sdList(routers.tcp);
    const udpR  = _sdList(routers.udp);
    const httpS = _sdList(services.http);
    const tcpS  = _sdList(services.tcp);
    const udpS  = _sdList(services.udp);
    const httpM = _sdList(mws.http);
    const tcpM  = _sdList(mws.tcp);
    const eps   = _sdList(data.entrypoints).filter(ep => ep && ep.name);

    const refFull = new Set();
    const refShort = new Map();
    const addRef = (ref, provider) => {
        const s = String(ref || '').trim();
        if (!s) return;
        if (s.indexOf('@') !== -1) { refFull.add(s.toLowerCase()); return; }
        let set = refShort.get(provider);
        if (!set) { set = new Set(); refShort.set(provider, set); }
        set.add(s);
    };
    [httpR, tcpR, udpR].forEach(arr => arr.forEach(r => {
        _sdList(r.middlewares).forEach(m => addRef(m, _sdProvider(r)));
    }));
    [httpM, tcpM].forEach(arr => arr.forEach(m => {
        _sdList(m && m.chain && m.chain.middlewares).forEach(x => addRef(x, _sdProvider(m)));
    }));
    eps.forEach(ep => _sdList(ep.http && ep.http.middlewares).forEach(m => addRef(m, 'file')));
    const ctx = { refFull: refFull, refShort: refShort };

    const pairs = [];
    const mk = (arr, kind, proto) => arr.map(raw => {
        const obj = _sdObj(raw, kind, ctx);
        obj.proto = proto;
        pairs.push({ raw: raw, obj: obj });
        return obj;
    });

    const objs = {
        http:   mk(httpR, 'http', 'http'),
        stream: mk(tcpR, 'stream', 'tcp').concat(mk(udpR, 'stream', 'udp')),
        service: httpS.map(s => _sdObj(s, 'service', ctx))
            .concat(tcpS.map(s => _sdObj(s, 'service', ctx)))
            .concat(udpS.map(s => _sdObj(s, 'service', ctx))),
        middleware: httpM.map(m => _sdObj(m, 'middleware', ctx))
            .concat(tcpM.map(m => _sdObj(m, 'middleware', ctx))),
    };

    return {
        objs: objs,
        pairs: pairs,
        avail: avail,
        counts: { httpSvc: httpS.length, allSvc: httpS.length + tcpS.length + udpS.length },
        entrypoints: eps,
        overview: _sdOverview(data.overview),
        version: (data.version && !data.version.error) ? data.version : null,
        reachable: !!(data.version || data.overview || data.routers || data.services || data.middlewares),
    };
}

function _sdScoped(objs) {
    return _sdScope ? objs.filter(o => o.provider === _sdScope) : objs;
}

function _sdCardModel(key, objs, ov, avail) {
    const t     = _sdTally(objs);
    const provs = _sdProvStats(objs);
    const cells = _sdCells(objs);
    const groups = {
        disabled: objs.filter(o => o.status === 'disabled'),
        warning:  objs.filter(o => o.status === 'warning'),
        unknown:  objs.filter(o => o.status === 'unknown'),
        unbound:  objs.filter(o => o.unbound),
        down:     objs.filter(o => o.down),
        unused:   objs.filter(o => o.unused),
        degraded: objs.filter(o => o.degraded),
        composite: objs.filter(o => o.composite),
    };
    let total = objs.length;
    let truncated = 0;
    if (!_sdScope && ov) {
        if (ov.total !== null && ov.total > total) { truncated = ov.total - total; total = ov.total; }
        if (ov.errors   !== null && ov.errors   > t.disabled) t.disabled = ov.errors;
        if (ov.warnings !== null && ov.warnings > t.warning)  t.warning  = ov.warnings;
    }
    const listed = !!avail;
    const known = listed || !!(ov && ov.total !== null);
    if (!known) total = null;
    return { key: key, objs: objs, t: t, provs: provs, cells: cells, groups: groups,
             total: total, truncated: truncated, known: known, listed: listed };
}

function _sdBackendRoll(objs) {
    return _sdList(objs).reduce((a, o) => {
        if (o.backends) {
            a.total += o.backends.total;
            a.up    += o.backends.up;
            a.down  += o.backends.down;
            a.checked++;
        } else if (o.composite) {
            a.composite++;
        }
        return a;
    }, { total: 0, up: 0, down: 0, checked: 0, composite: 0 });
}

function _sdBackendTxt(b, total) {
    const bits = [];
    if (b.checked) {
        bits.push(b.down === 0 ? thn('{up} of {n} backend up', '{up} of {n} backends up', b.total, { up: _sdNum(b.up), n: _sdNum(b.total) })
                               : thn('{down} of {n} backend down', '{down} of {n} backends down', b.total, { down: _sdNum(b.down), n: _sdNum(b.total) }));
    }
    if (b.composite) bits.push(thn('{count} composite', '{count} composite', b.composite, { count: _sdNum(b.composite) }));
    if (bits.length) return bits.join(SD_SEP);
    return total ? th('no health checks configured') : '';
}

function _sdShowSkeleton() {
    const panel = document.getElementById('statsPanel');
    if (panel && _sdSkeletonHtml !== null) panel.innerHTML = _sdSkeletonHtml;
}

window._sdServerChanged = function() {
    _rhMap = {};
    _rhMeta.loaded = false;
    _rhMeta.checked_at = null;
    _sdApiStatusMap = null;
    _sdModel = null;
    _sdScope = null;
    _sdShowSkeleton();
    ['sigRuntime', 'entrypointsBar'].forEach(id => {
        const el = document.getElementById(id);
        if (el) el.innerHTML = '';
    });
    document.querySelector('#statsGrid .sig-pq-card')?.remove();
    const cached = tabCacheGet('stats');
    if (cached && cached.overview !== undefined && !_serverOffline()) _sdApplyPayloads(cached);
};

function _sdRender(model) {
    _sdBind();
    const panel = document.getElementById('statsPanel');
    if (_sdSkeletonHtml === null && panel) _sdSkeletonHtml = panel.innerHTML;
    const gridEl = document.getElementById('statsGrid');
    const verdEl = document.getElementById('sigVerdict');
    const keyEl  = document.getElementById('sigKey');
    const rtEl   = document.getElementById('sigRuntime');
    const barEl  = document.getElementById('entrypointsBar');
    const ov     = model.overview;

    const av = model.avail || {};
    _sdApplyHealth(model.objs.http);
    const m = {
        http:       _sdCardModel('http',       _sdScoped(model.objs.http),       _sdSumSections([ov.routersHttp]), av.http),
        stream:     _sdCardModel('stream',     _sdScoped(model.objs.stream),     _sdSumSections([ov.routersTcp, ov.routersUdp]), av.stream),
        service:    _sdCardModel('service',    _sdScoped(model.objs.service),    _sdSumSections([ov.svcHttp, ov.svcTcp, ov.svcUdp]), av.service),
        middleware: _sdCardModel('middleware', _sdScoped(model.objs.middleware), _sdSumSections([ov.mwHttp, ov.mwTcp]), av.middleware),
    };
    const blind    = ['http', 'stream', 'service', 'middleware'].filter(k => !m[k].known);
    const unlisted = ['http', 'stream', 'service', 'middleware'].filter(k => !m[k].listed);

    const emptyTxt = k => _sdScope ? SD_CARD_META[k].noneFrom(_sdScope) : SD_CARD_META[k].none();

    const cards = [];
    const h = m.http;
    const hGo = 'tab=services;proto=http';
    cards.push({
        key: 'http', total: h.total, health: _sdHealth(h.t), cells: h.cells, provs: h.provs,
        aria: _sdAria('http', h.total, h.t),
        explore: hGo, exploreLabel: tc('button', 'Explore'),
        sub: h.total === 0 ? _sdSubPlain(emptyTxt('http')) : _sdSubOffender(h.objs,
            (h.truncated ? thn('{ok} live of {n} listed', '{ok} live of {n} listed', h.objs.length, { ok: _sdNum(h.t.ok), n: _sdNum(h.objs.length) }) : th('{ok} live', { ok: _sdNum(h.t.ok) }))
            + (h.t.unbound ? SD_SEP + thn('{count} unbound', '{count} unbound', h.t.unbound, { count: _sdNum(h.t.unbound) }) : '')),
        flags: [
            h.t.disabled && _sdExc('d-bad',  'ph-fill ph-x-circle', h.t.disabled, tc('label', 'disabled'), tn('{n} router disabled', '{n} routers disabled', h.t.disabled, SD_MARK), hGo + ';apistatus=disabled', h.groups.disabled),
            h.t.down     && _sdExc('d-bad',  'ph-fill ph-warning-octagon', h.t.down, tc('label', 'unreachable'), tn('{n} route unreachable', '{n} routes unreachable', h.t.down, SD_MARK), hGo + ';apistatus=unreachable', h.groups.down),
            h.t.degraded && _sdExc('d-warn', 'ph-fill ph-warning-diamond', h.t.degraded, tc('label', 'degraded'), tn('{n} route degraded', '{n} routes degraded', h.t.degraded, SD_MARK), hGo + ';apistatus=degraded', h.groups.degraded),
            h.t.warning  && _sdExc('d-warn', 'ph-fill ph-warning',  h.t.warning,  tc('label', 'warnings'), tn('{n} router warning', '{n} router warnings', h.t.warning, SD_MARK), hGo + ';apistatus=warning',  h.groups.warning),
            h.t.unbound  && _sdExc('d-off',  'ph-bold ph-plug',     h.t.unbound,  tc('label', 'unbound'), tn('{n} router bound to no entry point', '{n} routers bound to no entry point', h.t.unbound, SD_MARK), hGo + ';apistatus=unbound',  h.groups.unbound),
            h.t.unknown  && _sdExc('d-off',  'ph-bold ph-question', h.t.unknown,  tc('label', 'unreported'), tn('{n} router with no reported status', '{n} routers with no reported status', h.t.unknown, SD_MARK), hGo,                         h.groups.unknown),
        ].filter(Boolean),
    });

    const s = m.stream;
    const tcpN = s.objs.filter(o => o.proto === 'tcp').length;
    const udpN = s.objs.filter(o => o.proto === 'udp').length;
    const streamProto = (tcpN === 0 && udpN > 0) ? 'udp' : 'tcp';
    const sGo = 'tab=services;proto=' + streamProto;
    cards.push({
        key: 'stream', total: s.total, health: _sdHealth(s.t), cells: s.cells, provs: s.provs,
        aria: _sdAria('stream', s.total, s.t),
        explore: sGo, exploreLabel: tc('button', 'Explore {protocol}', { protocol: streamProto.toUpperCase() }),
        sub: s.total === 0 ? _sdSubPlain(emptyTxt('stream')) : _sdSubOffender(s.objs,
            '<span class="d-proto d-proto-tcp">TCP</span> ' + _sdNum(tcpN) + SD_SEP
          + '<span class="d-proto d-proto-udp">UDP</span> ' + _sdNum(udpN)
          + (s.t.ok === s.total ? SD_SEP + th('all forwarding') : '')),
        flags: [
            s.t.disabled && _sdExc('d-bad',  'ph-fill ph-x-circle', s.t.disabled, tc('label', 'disabled'), tn('{n} stream router disabled', '{n} stream routers disabled', s.t.disabled, SD_MARK), sGo + ';apistatus=disabled', s.groups.disabled),
            s.t.warning  && _sdExc('d-warn', 'ph-fill ph-warning',  s.t.warning,  tc('label', 'warnings'), tn('{n} stream router warning', '{n} stream router warnings', s.t.warning, SD_MARK), sGo + ';apistatus=warning',  s.groups.warning),
            s.t.unbound  && _sdExc('d-off',  'ph-bold ph-plug',     s.t.unbound,  tc('label', 'unbound'), tn('{n} router bound to no entry point', '{n} routers bound to no entry point', s.t.unbound, SD_MARK), sGo + ';apistatus=unbound',  s.groups.unbound),
        ].filter(Boolean),
    });

    const v = m.service;
    const b = _sdBackendRoll(v.objs);
    const backendTxt = _sdBackendTxt(b, v.total);
    cards.push({
        key: 'service', total: v.total, health: _sdHealth(v.t), cells: v.cells, provs: v.provs,
        aria: _sdAria('service', v.total, v.t),
        explore: 'tab=live', exploreLabel: tc('button', 'Explore'),
        sub: v.total === 0 ? _sdSubPlain(emptyTxt('service')) : _sdSubOffender(v.objs, backendTxt),
        flags: [
            v.t.disabled && _sdExc('d-bad',  'ph-fill ph-x-circle',            v.t.disabled, tc('label', 'disabled'), tn('{n} service disabled', '{n} services disabled', v.t.disabled, SD_MARK), 'tab=live;svcstatus=error',   v.groups.disabled),
            v.t.down     && _sdExc('d-bad',  'ph-fill ph-arrow-fat-line-down', v.t.down,     tc('label', 'down'), tn('{n} service down', '{n} services down', v.t.down, SD_MARK), 'tab=live;svcstatus=error',   v.groups.down),
            v.t.degraded && _sdExc('d-warn', 'ph-fill ph-warning-diamond',     v.t.degraded, tc('label', 'degraded'), tn('{n} service degraded', '{n} services degraded', v.t.degraded, SD_MARK), 'tab=live;svcstatus=warning', v.groups.degraded),
            v.t.warning  && _sdExc('d-warn', 'ph-fill ph-warning',             v.t.warning,  tc('label', 'warnings'), tn('{n} service warning', '{n} service warnings', v.t.warning, SD_MARK), 'tab=live;svcstatus=warning', v.groups.warning),
            v.t.composite && _sdExc('d-off', 'ph-bold ph-share-network',        v.t.composite, tc('label', 'composite'), tn('{n} composite service', '{n} composite services', v.t.composite, SD_MARK), 'tab=live',                   v.groups.composite),
        ].filter(Boolean),
    });

    const w = m.middleware;
    cards.push({
        key: 'middleware', total: w.total, health: _sdHealth(w.t), cells: w.cells, provs: w.provs,
        aria: _sdAria('middleware', w.total, w.t),
        explore: 'tab=middlewares', exploreLabel: tc('button', 'Explore'),
        sub: w.total === 0 ? _sdSubPlain(emptyTxt('middleware')) : _sdSubOffender(w.objs,
            th('{max} in use', { max: _sdNum(Math.max(0, w.total - w.t.unused)) }) + (w.t.unused ? SD_SEP + thn('{count} unused', '{count} unused', w.t.unused, { count: _sdNum(w.t.unused) }) : '')),
        flags: [
            w.t.disabled && _sdExc('d-bad',  'ph-fill ph-x-circle',   w.t.disabled, tc('label', 'disabled'), tn('{n} middleware disabled', '{n} middlewares disabled', w.t.disabled, SD_MARK), 'tab=middlewares', w.groups.disabled),
            w.t.warning  && _sdExc('d-warn', 'ph-fill ph-warning',    w.t.warning,  tc('label', 'warnings'), tn('{n} middleware warning', '{n} middleware warnings', w.t.warning, SD_MARK), 'tab=middlewares', w.groups.warning),
            w.t.unused   && _sdExc('d-off',  'ph-bold ph-link-break', w.t.unused,   tc('label', 'unused'), tn('{n} unused middleware', '{n} unused middlewares', w.t.unused, SD_MARK), 'tab=middlewares', w.groups.unused),
        ].filter(Boolean),
    });

    cards.forEach(c => {
        c.subFull = c.sub.full;
        c.subHtml = c.sub.html;
        c.provNote = c.total === 0 ? emptyTxt(c.key) : t('no provider data');
    });

    cards.forEach(c => {
        const cm = m[c.key];
        if (cm.listed) return;
        c.provs = [];
        c.cells = { err: [], warn: [], idle: [], ok: 0, blind: true };
        if (cm.known) {
            c.provNote = t('provider breakdown needs the object list');
            c.subFull = SD_CARD_META[c.key].listGone();
            c.subHtml = _esc(c.subFull);
            c.aria = SD_CARD_META[c.key].overviewOnly(c.total);
            return;
        }
        c.total = null;
        c.health = 'warn';
        c.flags = [];
        c.provNote = t('no provider data');
        c.subFull = t('Traefik API unreachable');
        c.subHtml = _esc(c.subFull);
        c.aria = SD_CARD_META[c.key].unread();
    });

    if (gridEl) {
        gridEl.innerHTML = cards.map(_sdCard).join('') + _sdPqHtml();
        _sdPqLoad();
    }

    const total4 = ['http', 'stream', 'service', 'middleware']
        .reduce((a, k) => a + (m[k].total || 0), 0);

    if (verdEl) {
        const items = [];
        const svcDown = new Set(m.service.groups.down.map(o => o.short));
        const svcDeg  = new Set(m.service.groups.degraded.map(o => o.short));
        const rtDown  = m.http.groups.down.filter(o => !svcDown.has(o.service));
        const rtDeg   = m.http.groups.degraded.filter(o => !svcDeg.has(o.service));
        if (m.http.t.disabled)       items.push(_sdExc('d-bad',  'ph-fill ph-x-circle',            m.http.t.disabled,       '', tn('{n} router disabled', '{n} routers disabled', m.http.t.disabled, SD_MARK),     'tab=services;proto=http;apistatus=disabled', m.http.groups.disabled));
        if (rtDown.length)           items.push(_sdExc('d-bad',  'ph-fill ph-warning-octagon',     rtDown.length,           '', tn('{n} route unreachable', '{n} routes unreachable', rtDown.length, SD_MARK), 'tab=services;proto=http;apistatus=unreachable', rtDown));
        if (rtDeg.length)            items.push(_sdExc('d-warn', 'ph-fill ph-warning-diamond',     rtDeg.length,            '', tn('{n} route degraded', '{n} routes degraded', rtDeg.length, SD_MARK),    'tab=services;proto=http;apistatus=degraded', rtDeg));
        if (m.http.t.warning)        items.push(_sdExc('d-warn', 'ph-fill ph-warning',             m.http.t.warning,        '', tn('{n} router warning', '{n} router warnings', m.http.t.warning, SD_MARK),      'tab=services;proto=http;apistatus=warning',  m.http.groups.warning));
        if (m.stream.t.disabled)     items.push(_sdExc('d-bad',  'ph-fill ph-x-circle',            m.stream.t.disabled,     '', tn('{n} stream router disabled', '{n} stream routers disabled', m.stream.t.disabled, SD_MARK),      sGo + ';apistatus=disabled',                  m.stream.groups.disabled));
        if (m.service.t.disabled)    items.push(_sdExc('d-bad',  'ph-fill ph-x-circle',            m.service.t.disabled,    '', tn('{n} service disabled', '{n} services disabled', m.service.t.disabled, SD_MARK),    'tab=live;svcstatus=error',                   m.service.groups.disabled));
        if (m.service.t.down)        items.push(_sdExc('d-bad',  'ph-fill ph-arrow-fat-line-down', m.service.t.down,        '', tn('{n} service down', '{n} services down', m.service.t.down, SD_MARK),        'tab=live;svcstatus=error',                   m.service.groups.down));
        if (m.service.t.degraded)    items.push(_sdExc('d-warn', 'ph-fill ph-warning-diamond',     m.service.t.degraded,    '', tn('{n} service degraded', '{n} services degraded', m.service.t.degraded, SD_MARK),    'tab=live;svcstatus=warning',                 m.service.groups.degraded));
        if (m.service.t.warning)     items.push(_sdExc('d-warn', 'ph-fill ph-warning',             m.service.t.warning,     '', tn('{n} service warning', '{n} service warnings', m.service.t.warning, SD_MARK),     'tab=live;svcstatus=warning',                 m.service.groups.warning));
        if (m.middleware.t.disabled) items.push(_sdExc('d-bad',  'ph-fill ph-x-circle',            m.middleware.t.disabled, '', tn('{n} middleware disabled', '{n} middlewares disabled', m.middleware.t.disabled, SD_MARK), 'tab=middlewares',                            m.middleware.groups.disabled));

        const issues = items.reduce((a, x) => a + x.n, 0);
        const offenders = new Set();
        ['http', 'stream', 'service', 'middleware'].forEach(k => {
            m[k].provs.forEach(p => { if (p.bad || p.warn) offenders.add(p.p); });
        });
        const names = [...offenders].sort();
        let where = '';
        if (names.length === 1)      where = `${th('all inside {b}', { b: tmHtml(`<b>${_esc(names[0])}</b>`) })}`;
        else if (names.length === 2) where = `${th('all inside {b} and {b2}', { b: tmHtml(`<b>${_esc(names[0])}</b>`), b2: tmHtml(`<b>${_esc(names[1])}</b>`) })}`;
        else if (names.length > 2)   where = thn('across {n} provider', 'across {n} providers', names.length, { n: _sdNum(names.length) });
        else if (b.total > 0)        where = thn('{up} of {n} backend up', '{up} of {n} backends up', b.total, { up: _sdNum(b.up), n: _sdNum(b.total) });
        else if (total4 > 0)         where = thn('{n} object', '{n} objects', total4, { n: _sdNum(total4) });

        const shown = items.slice(0, 4);
        const rest  = items.length - shown.length;
        const dead  = blind.length === 4;
        const off   = unlisted.length ? unlisted : blind;
        let txt, quiet;
        if (dead) {
            txt = model.reachable ? t('Traefik API not answering') : t('Traefik API unreachable');
            quiet = t('Could not read routers, services or middlewares. Check TRAEFIK_API_URL and that api.insecure or an api@internal route is enabled.');
        } else if (off.length) {
            const labels = off.map(k => SD_CARD_META[k].label);
            txt = issues ? tn('{count} issue', '{count} issues', issues, { count: _sdNum(issues) }) : t('Partial data');
            quiet = t('No object list for: {objects}. The strips and provider counts are incomplete.', { objects: tmList(labels) });
        } else if (issues) {
            txt = tn('{count} issue', '{count} issues', issues, { count: _sdNum(issues) });
            quiet = '';
        } else if (total4 === 0) {
            txt = _sdScope ? t('Nothing from {sdScope}', { sdScope: _sdScope }) : t('Nothing configured');
            quiet = _sdScope ? t('no routers, services or middlewares come from provider {sdScope}', { sdScope: _sdScope })
                             : t('Traefik is running with an empty dynamic configuration');
        } else {
            txt = t('All healthy');
            quiet = t('no errors or warnings reported');
        }
        verdEl.className = 'sig-verdict';
        verdEl.setAttribute('data-health', (issues || off.length) ? 'down' : 'up');
        verdEl.innerHTML =
            `<i class="ph-fill ${issues || off.length ? 'ph-warning-octagon' : 'ph-check-circle'} sig-verdict-ic"></i><span class="sig-verdict-txt">${_esc(txt)}</span><span class="sig-verdict-items">${shown.length ? shown.map(f => _sdFlag(f, 'full')).join('')
                            + (rest > 0 ? '<span class="sig-mono">' + thn('+{n} more', '+{n} more', rest, { n: _sdNum(rest) }) + '</span>' : '') : ''}${quiet ? '<span class="sig-mono">' + _esc(quiet) + '</span>' : ''}</span><span class="sig-verdict-meta">${!dead && where ? where + SD_SEP : ''}<b id="sigAge">${_esc(_sdAgo(_sdStamp))}</b></span>`;
    }

    if (keyEl) {
        const key = new Map();
        ['http', 'stream', 'service', 'middleware'].forEach(k => {
            _sdProvStats(model.objs[k]).forEach(p => key.set(p.p, (key.get(p.p) || 0) + p.n));
        });
        if (unlisted.length < 4) ov.providers.forEach(p => { if (!key.has(p)) key.set(p, 0); });
        const list = [...key.entries()].map(x => ({ p: x[0], n: x[1] }))
                                       .sort((a, c) => c.n - a.n || a.p.localeCompare(c.p));
        const truncated = ['http', 'stream', 'service', 'middleware'].reduce((a, k) => a + m[k].truncated, 0);
        const caveats = [];
        if (_sdScope) caveats.push(t('Every card is scoped to provider {sdScope}. Click to clear.', { sdScope: _sdScope }));
        if (truncated > 0) caveats.push(tn('{n} object is counted in the totals but was not returned by the list endpoint, so it is missing from the strips and provider counts.', '{n} objects are counted in the totals but were not returned by the list endpoint, so they are missing from the strips and provider counts.', truncated, { n: _sdNum(truncated) }));
        if (unlisted.length) caveats.push(t('These counts only cover the object lists that could be read.'));
        keyEl.className = 'sig-key';
        keyEl.innerHTML = `<span class="sig-key-lab">${thc('label', 'providers')}</span>${list.map(k => {
                const meta = _sdProvMeta(k.p);
                const glyph = '<i class="ph-bold ' + meta.g + '"></i>' + _esc(k.p) + '<b>' + _sdNum(k.n) + '</b>';
                if (!k.n) {
                    return '<span class="sig-key-item sig-key-empty" title="'
                         + _esc(t('{p} is loaded by Traefik but owns no routers, services or middlewares', { p: k.p }))
                         + '">' + glyph + '</span>';
                }
                const on = _sdScope === k.p;
                return '<button type="button" class="sig-key-item' + (on ? ' sig-key-on' : '') + '"'
                     + ' data-sd="scope=' + _esc(k.p) + '"'
                     + ' title="' + _esc(on ? t('Clear the {p} scope', { p: k.p }) : t('Scope every card to {p}', { p: k.p })) + '">'
                     + glyph + '</button>';
            }).join('')}${caveats.length ? '<span class="sig-key-scope" data-sd="scope=" title="' + _esc(caveats.join(' ')) + '">'
                  + '<i class="ph-bold ph-funnel"></i>' + (_sdScope ? _esc(_sdScope) : th('partial')) + '</span>' : ''}`;
    }

    if (barEl) {
        const eps = model.entrypoints;
        if (eps.length) {
            const epBlind = !av.http;
            const info = new Map();
            eps.forEach(ep => info.set(ep.name, {
                n: 0, err: 0, warn: 0, idle: 0, ok: 0, down: 0, degraded: 0, tls: false,
                httpN: 0, tcpN: 0, udpN: 0, blind: epBlind, objs: [],
                cells: { err: [], warn: [], idle: [], ok: 0, fine: [], blind: epBlind },
                providers: new Set(), internalOnly: false,
            }));
            model.pairs.forEach(pair => {
                const o = pair.obj;
                _sdUsing(pair.raw).forEach(name => {
                    const i = info.get(name);
                    if (!i) return;
                    i.n++;
                    if (o.proto === 'tcp') i.tcpN++;
                    else if (o.proto === 'udp') i.udpN++;
                    else i.httpN++;
                    if (pair.raw && pair.raw.tls) i.tls = true;
                    i.providers.add(o.provider);
                    i.objs.push(o);
                    if (o.down) i.down++;
                    if (o.degraded) i.degraded++;
                    if (o.cell === 'ok') { i.ok++; i.cells.ok++; i.cells.fine.push(_sdTip(o)); }
                    else { i[o.cell]++; i.cells[o.cell].push(_sdTip(o)); }
                });
            });
            let httpN = 0, strN = 0, idleN = 0;
            eps.forEach(ep => {
                const i = info.get(ep.name);
                i.internalOnly = i.n > 0 && i.providers.size === 1 && i.providers.has('internal');
                if (_sdEpProto(ep, i).key === 'http') httpN += i.n; else strN += i.n;
                if (!i.blind && i.n === 0) idleN++;
            });
            const summary = epBlind ? t('router list unavailable') : [
                tn('{n} HTTP', '{n} HTTP', httpN, { n: _sdNum(httpN) }),
                strN  ? tn('{n} stream', '{n} stream', strN, { n: _sdNum(strN) }) : '',
                idleN ? tn('{n} idle', '{n} idle', idleN, { n: _sdNum(idleN) }) : '',
            ].filter(Boolean).join(' · ');
            barEl.innerHTML = `<div class="sig-ep-head"><i class="ph-fill ph-door-open sig-ep-headic"></i><span class="sc-sec-label">${th('Entry Points')}</span><span class="d-n">${tmDigits(eps.length)}</span><span class="sc-sec-rule"></span><span class="sig-ep-tot">${_esc(summary)}</span></div><div class="sig-ep-rows" id="entrypointsList">${eps.map(ep => _sdEpRow(ep, info.get(ep.name))).join('')}</div>`;
            _sdEpSeenLoad();
        } else {
            barEl.innerHTML = '';
        }
        if (typeof _applyEntrypointsVisibility === 'function') _applyEntrypointsVisibility();
    }

    if (rtEl) {
        const ver = model.version;
        const f = [];
        if (ver && ver.Version) f.push({ ic: 'ph-traffic-signal', t: 'v' + ver.Version + (ver.Codename ? ' ' + ver.Codename : '') });
        const up = ver && _sdUptime(ver.startDate);
        if (up) f.push({ ic: 'ph-clock-clockwise', t: up });
        const feat = ov.features;
        if (feat) {
            const met = (feat.metrics && String(feat.metrics).toLowerCase() !== 'false') ? String(feat.metrics) : '';
            const tra = (feat.tracing && String(feat.tracing).toLowerCase() !== 'false') ? String(feat.tracing) : '';
            f.push({ ic: 'ph-chart-line', t: met ? t('metrics {provider}', { provider: met }) : t('metrics off'), on: !!met, off: !met });
            f.push({ ic: 'ph-scroll',     t: feat.accessLog ? t('access log on') : t('access log off'), on: !!feat.accessLog, off: !feat.accessLog });
            f.push({ ic: 'ph-crosshair',  t: tra ? t('tracing {provider}', { provider: tra }) : t('tracing off'), on: !!tra, off: !tra });
        }
        rtEl.className = 'sig-runtime';
        rtEl.innerHTML = f.map(x => '<span class="sig-f ' + (x.on ? 'sig-f-on' : x.off ? 'sig-f-off' : '') + '">'
            + '<i class="ph-bold ' + x.ic + '"></i>' + _esc(x.t) + '</span>').join('');
    }

    _sdTickAge();
}

let _sdApiStatusMap = null;
let _sdSkeletonHtml = null;
let _rhMap  = {};
const _rhMeta = { enabled: true, interval: 300, checked_at: null, loaded: false };
window._rhMeta = _rhMeta;
window._rhGet  = function(rid) { return (rid && _rhMap[rid]) || null; };
window._rhByName = function(name) {
    if (!name) return null;
    if (_rhMap[name]) return _rhMap[name];
    const hits = Object.keys(_rhMap).filter(rid => !rid.includes(',') && (rid.includes('::') ? rid.slice(rid.indexOf('::') + 2) : rid) === name);
    return hits.length === 1 ? _rhMap[hits[0]] : null;
};
window._rhOf = function(ref) {
    const app = typeof ref === 'string' ? findRoute(ref) : ref;
    if (!app || _protoOf(app) !== 'http') return null;
    if (String(app.liveName || '').endsWith('@file')) return window._rhByName(app.name);
    const own = _rhMap[routeKey(app)], shared = _rhMap[app.id];
    const pool = typeof _rmAllRoutes !== 'undefined' && _rmAllRoutes.includes(app) ? _rmAllRoutes : routePool();
    const alone = findRoutes({ id: app.id, protocol: 'http', enabled: true }, pool).length < 2;
    if (!alone || !shared) return own || null;
    return own && (own.at || 0) > (shared.at || 0) ? own : shared;
};

function _sdApplyHealth(objs) {
    (objs || []).forEach(o => {
        if (o.baseCell === undefined) { o.baseCell = o.cell; o.baseReason = o.reason; }
        o.cell = o.baseCell; o.reason = o.baseReason; o.down = false; o.degraded = false;
        if (o.status !== 'enabled' || o.baseCell !== 'ok' || o.kind === 'stream') return;
        const h = window._rhByName(o.short);
        if (!h) return;
        const sv = h.servers || {};
        if (h.state === 'down') {
            o.cell = 'err'; o.down = true;
            o.reason = (h.source === 'traefik' || h.source === 'servers') ? tn('backend down, 0 of {n} server up', 'backend down, 0 of {n} servers up', sv.total)
                : (h.error ? t('backend unreachable, {error}', { error: h.error }) : t('backend unreachable'));
        } else if (h.state === 'degraded') {
            o.cell = 'warn'; o.degraded = true;
            o.reason = tn('backend degraded, {up} of {n} server up', 'backend degraded, {up} of {n} servers up', sv.total, { up: sv.up });
        }
    });
}

function _rhIngest(data) {
    if (!data || typeof data !== 'object' || !data.routes) return;
    _rhMeta.enabled    = data.enabled !== false;
    _rhMeta.interval   = data.interval || 300;
    _rhMeta.checked_at = data.checked_at || null;
    _rhMeta.loaded     = true;
    const next = {};
    Object.keys(data.routes).forEach(rid => { next[rid] = data.routes[rid]; });
    Object.keys(_rhMap).forEach(rid => {
        const mine = _rhMap[rid], theirs = next[rid];
        if (mine && mine.manual && (!theirs || (mine.at || 0) > (theirs.at || 0))) next[rid] = mine;
    });
    _rhMap = next;
}

window._rhRemember = function(rid, res) {
    if (!rid || !res) return;
    _rhMap[rid] = { state: res.state || (res.ok ? 'up' : 'down'), source: res.source || 'ping', manual: true,
                    at: Math.floor(Date.now() / 1000), latency_ms: res.latency_ms,
                    status_code: res.status_code, error: res.error, via_target: res.via_target, self: res.self,
                    unverified: res.unverified, note: res.note,
                    servers: res.servers, down_servers: res.down_servers };
};

window._rhLoad = async function(server) {
    try {
        const r = await fetch('/api/routes/health' + (server ? '?agent_id=' + encodeURIComponent(server) : ''));
        if (r.ok) _rhIngest(await r.json());
    } catch (e) {}
};

window._rhPoll = async function() {
    await window._rhLoad((typeof _activeAgent !== 'undefined' && _activeAgent) ? _activeAgent.id : '');
    if (_sdModel) _sdRender(_sdModel);
    _sdApplyRouteCards();
    const pods = document.getElementById('dashPodsContainer');
    if (pods && !pods.classList.contains('hidden') && typeof dashRender === 'function') dashRender();
};

function _rhAgo(at) {
    if (!at) return '';
    const s = Math.max(0, Math.floor(Date.now() / 1000) - at);
    if (s < 60)   return t('just now');
    if (s < 3600) return t('{floor}m ago', { floor: Math.floor(s / 60) });
    return t('{floor}h ago', { floor: Math.floor(s / 3600) });
}

function _sdHealthDot(h, noHost) {
    if (h) {
        const when = h.manual ? t('pinged {ago}', { ago: _rhAgo(h.at) }) : t('checked {ago}', { ago: _rhAgo(h.at) });
        const sv   = h.servers || {};
        if (h.state === 'up') {
            const what = h.self ? t('Online (self)')
                : h.unverified ? (h.note ? t('Proxy answered {status_code}, backend not verified. {note}', { status_code: h.status_code, note: h.note }) : t('Proxy answered {status_code}, backend not verified', { status_code: h.status_code }))
                : (h.source === 'traefik' || h.source === 'servers') ? tn('Backend up, {up} of {n} server', 'Backend up, {up} of {n} servers', sv.total, { up: sv.up })
                : h.via_target ? t('Backend online · {latency_ms}ms', { latency_ms: h.latency_ms })
                : t('Online · {latency_ms}ms ({status_code})', { latency_ms: h.latency_ms, status_code: h.status_code });
            return { cls: 'status-online', title: what + ' · ' + when };
        }
        if (h.state === 'degraded') {
            return { cls: 'status-checking', title: (h.down_servers || []).length
                ? tn('Backend degraded, {up} of {n} server up ({servers} down) · {when}', 'Backend degraded, {up} of {n} servers up ({servers} down) · {when}', sv.total, { up: sv.up, servers: tmList(h.down_servers), when })
                : tn('Backend degraded, {up} of {n} server up · {when}', 'Backend degraded, {up} of {n} servers up · {when}', sv.total, { up: sv.up, when }) };
        }
        if (h.state === 'down') {
            const why = (h.source === 'traefik' || h.source === 'servers') ? tn('Backend down, 0 of {n} server up', 'Backend down, 0 of {n} servers up', sv.total)
                : (h.error ? t('Unreachable: {error}', { error: h.error }) : t('Unreachable'));
            return { cls: 'status-offline', title: why + ' · ' + when };
        }
        if (h.state === 'pending') {
            return { cls: 'status-checking', title: (h.error ? t('Last check failed: {error}, confirming on the next pass', { error: h.error }) : t('Last check failed, confirming on the next pass')) };
        }
    }
    if (_rhMeta.loaded && !_rhMeta.enabled) return { cls: 'status-unknown', title: t('Router loaded, route checks are off in Settings') };
    if (noHost) return { cls: 'status-unknown', title: t('Router loaded, the rule has no host to check. Set a link on the Dashboard and it will be checked') };
    return { cls: 'status-unknown', title: t('Router loaded, not checked yet') };
}

window._rhDot = _sdHealthDot;

function _sdApplyRouteCards() {
    if (!_sdApiStatusMap) return;
    const map = _sdApiStatusMap;
    document.querySelectorAll('.route-card').forEach(card => {
        const routeName = card.dataset.protocol + ':' + (card.dataset.routekey || '');
        const statusEl = card.querySelector('.status-dot');
        const entry = map[routeName];
        const apiStatus = entry ? entry.status : null;
        const apiError  = (entry && entry.error.length) ? entry.error.join(' · ') : null;
        card.dataset.apistatus = apiStatus || 'unknown';
        card.dataset.apibound = (entry && entry.unbound) ? 'unbound' : '';
        if (entry) card.dataset.eps = entry.eps.join('|');
        const health = window._rhOf(card.dataset.key);
        card.dataset.health = !health ? '' : health.state === 'down' ? 'unreachable' : health.state;
        if (!statusEl) return;
        if (apiStatus === 'disabled') {
            statusEl.className = 'status-dot status-offline';
            statusEl.title = apiError ? t('Error: {apiError}', { apiError }) : tc('tooltip', 'Disabled');
            if (apiError) {
                let errEl = card.querySelector('.card-error-msg');
                if (!errEl) {
                    errEl = document.createElement('div');
                    errEl.className = 'card-error-msg';
                    errEl.style.cssText = 'margin-top:8px;padding:6px 10px;border-radius:6px;font-size:11px;font-family:monospace;color:var(--red);background:color-mix(in srgb, var(--red) 8%, transparent);border:1px solid color-mix(in srgb, var(--red) 25%, transparent);word-break:break-word;line-height:1.4';
                    card.appendChild(errEl);
                }
                errEl.innerHTML = '<i class="ph-bold ph-warning-circle" style="font-size:11px;margin-inline-end:4px"></i>' + _esc(apiError);
            }
        } else if (apiStatus === 'warning') {
            statusEl.className = 'status-dot status-checking';
            statusEl.title = apiError ? t('Warning: {apiError}', { apiError }) : tc('tooltip', 'Warning');
        } else if (apiStatus && apiStatus !== 'enabled') {
            statusEl.className = 'status-dot status-unknown';
            statusEl.title = t('Status: {entry}', { entry: entry && entry.raw || apiStatus });
        } else if (apiStatus === 'enabled' && card.dataset.protocol !== 'http') {
            statusEl.className = 'status-dot status-online';
            statusEl.title = t('Enabled, stream routes are not reachability checked');
        } else if (apiStatus === 'enabled' || health) {
            const hosts = (card.dataset.domains || '').split('|').filter(d => d && !d.includes('{') && !d.includes('*'));
            const d = _sdHealthDot(health, !hosts.length);
            statusEl.className = 'status-dot ' + d.cls;
            statusEl.title = d.title;
        } else {
            statusEl.className = 'status-dot status-unknown';
            statusEl.title = t('Status unknown (API unavailable)');
        }
    });
}

function _sdApplyPayloads(p) {
    if (p.version && p.version.Version) {
        _currentVersion = p.version.Version;
        document.getElementById('versionText').textContent = t('v{currentVersion}', { currentVersion: _currentVersion });
        const vtm = document.getElementById('versionTextMobile');
        if (vtm) vtm.textContent = t('v{currentVersion}', { currentVersion: _currentVersion });
        if (tmPref('showTraefikBadge')) {
            document.getElementById('versionBadge')?.classList.remove('hidden');
            document.getElementById('versionBadgeMobile')?.classList.remove('hidden');
            document.getElementById('versionBadgeMobile')?.classList.add('flex');
        }
    }

    const model = _sdBuild({
        overview:    p.overview || null,
        routers:     p.routers || null,
        services:    p.services || null,
        middlewares: p.middlewares || null,
        version:     p.version || null,
        entrypoints: Array.isArray(p.entrypoints) ? p.entrypoints : [],
    });

    if (_sdScope) {
        const known = new Set();
        ['http', 'stream', 'service', 'middleware'].forEach(k => model.objs[k].forEach(o => known.add(o.provider)));
        if (!known.has(_sdScope)) _sdScope = null;
    }

    _sdStamp = Date.now();
    _sdModel = model;
    _sdRender(model);

    Object.entries(SD_PROVIDER_TABS).forEach(([tab, providers]) => {
        setTabCount(tab, model.pairs.filter(p => providers.has(p.obj.provider)).length || '-');
    });
    if (model.avail.service) setTabCount('live', model.counts.allSvc);

    _sdApiStatusMap = {};
    model.pairs.forEach(pair => {
        const at = pair.obj.proto + ':' + pair.obj.short;
        if (_sdApiStatusMap[at] && pair.obj.provider !== 'file') return;
        _sdApiStatusMap[at] = {
            status: pair.obj.status,
            raw: pair.obj.rawStatus,
            error: pair.obj.errors,
            unbound: !!pair.obj.unbound,
            eps: _sdUsing(pair.raw),
        };
    });
    _sdApplyRouteCards();
    if (typeof filterRoutes === 'function' && document.getElementById('searchRoutes')) filterRoutes();
    return model;
}

async function loadOverviewStats() {
    const runServer = _activeAgent ? _activeAgent.id : '';
    _sdPqLoad();
    try {
        const [overview, routers, services, middlewares, version, entrypoints, health] = await Promise.allSettled([
            agentFetch('/api/traefik/overview').then(r => r.json()),
            agentFetch('/api/traefik/routers').then(r => r.json()),
            agentFetch('/api/traefik/services').then(r => r.json()),
            agentFetch('/api/traefik/middlewares').then(r => r.json()),
            agentFetch('/api/traefik/version').then(r => r.json()),
            agentFetch('/api/traefik/entrypoints').then(r => r.json()),
            fetch('/api/routes/health' + (runServer ? '?agent_id=' + encodeURIComponent(runServer) : '')).then(r => r.json()),
        ]);
        if (runServer !== (_activeAgent ? _activeAgent.id : '')) return;
        if (health.status === 'fulfilled') _rhIngest(health.value);

        const val = (res, fallback) => {
            if (res.status !== 'fulfilled') return fallback;
            const v = res.value;
            if (!v || typeof v !== 'object' || v.error) return fallback;
            return v;
        };

        const payloads = {
            overview:    val(overview, null),
            routers:     val(routers, null),
            services:    val(services, null),
            middlewares: val(middlewares, null),
            version:     val(version, null),
            entrypoints: (entrypoints.status === 'fulfilled' && Array.isArray(entrypoints.value)) ? entrypoints.value : [],
        };
        const apiUp = !!(payloads.version && payloads.version.Version);
        const dotColor = apiUp ? 'var(--green)' : 'var(--red)';
        const dotEl  = document.getElementById('apiStatusDot');
        const dotElM = document.getElementById('apiStatusDotMobile');
        if (dotEl)  dotEl.style.background  = dotColor;
        if (dotElM) dotElM.style.background = dotColor;
        if (apiUp) {
            checkForUpdate(payloads.version.Version);
            checkTraefikAdvisories(payloads.version.Version);
        }

        tabCachePut('stats', payloads);
        const model = _sdApplyPayloads(payloads);

        if (model.entrypoints.length && !_activeAgent) {
            const epNames = model.entrypoints.map(e => e.name);
            try {
                const srRes = await fetch('/api/settings/self-route');
                const sr = await srRes.json();
                if (!_activeAgent && sr.domain && sr.entry_point && !epNames.includes(sr.entry_point)) {
                    _showSelfRouteEpWarning(sr.entry_point, sr.default_entry_point || epNames[0]);
                }
            } catch (e) {}
        }

    } catch (e) {
        console.warn('Traefik API unavailable:', e);
    }

    agentFetch('/api/traefik/certs').then(r => r.json()).then(res => {
        const n = (res.certs || []).length;
        setTabCount('certs', n || '-');
    }).catch(() => {});

    agentFetch('/api/traefik/plugins').then(r => r.json()).then(res => {
        const n = (res.plugins || []).length;
        setTabCount('plugins', n || '-');
    }).catch(() => {});
}
