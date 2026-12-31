(function() {

const RML_KEY = 'tm.routemap.live';
const RML_POLL_MS = 3000;
const RML_LINES = 300;
const RML_WINDOW_MS = 5 * 60 * 1000;
const RML_RATE_MS = 30 * 1000;
const RML_HEAT_MS = 60 * 1000;
const RML_SEEN_MAX = 4000;
const RML_MAX_DOTS = 140;
const RML_MAX_SPAWN = 40;
const RML_CS_TTL = 2 * 60 * 1000;
const RML_CS_PER_POLL = 2;
const RML_ITEMS_MAX = 5000;
const RML_SPEED = 0.32;

const core = {
    isCrowdsecMw(name) {
        return /crowdsec/i.test(String(name || '').split('@')[0]);
    },

    routeIndex(routes) {
        const idx = new Map();
        (routes || []).forEach(r => {
            if (!r || !r.name) return;
            const prov = r.provider || 'file';
            const name = String(r.name);
            const bare = name.split('@')[0];
            if (_protoOf(r) !== 'http' || r.enabled === false) return;
            new Set([name, bare + '@' + prov, bare, String(r.id || '')]).forEach(k => {
                if (k) idx.set(k, idx.has(k) ? null : r);
            });
        });
        return idx;
    },

    resolve(entry, idx) {
        if (!entry || !entry.router || !idx) return null;
        const name = String(entry.router);
        return idx.get(name) || idx.get(name.split('@')[0]) || null;
    },

    reached(entry) {
        if (entry.origin != null) return entry.origin > 0;
        return !!entry.serviceUrl;
    },

    classify(entry, route, banned) {
        if (!entry) return 'unmatched';
        if (!route) return 'unmatched';
        const s = Number(entry.status) || 0;
        if ((s === 403 || s === 429) && banned) return 'blocked';
        if ((s === 401 || s === 403 || s === 407 || s === 429) && !core.reached(entry)) return 'rejected';
        if (s >= 500) return 'error';
        return 'ok';
    },

    epOf(entry, route) {
        const eps = route ? (Array.isArray(route.entryPoints) ? route.entryPoints : route.entryPoints ? [route.entryPoints] : []) : [];
        if (entry && entry.ep && (!eps.length || eps.includes(entry.ep))) return entry.ep;
        return eps[0] || (entry && entry.ep) || '';
    },

    hops(entry, route, kind, groupOf) {
        const out = ['client:internet'];
        const ep = core.epOf(entry, route);
        if (ep) out.push('ep:' + ep);
        if (!route || kind === 'unmatched') return out;
        const grp = groupOf ? groupOf(route) : '';
        out.push(grp ? 'group:' + grp : 'route:' + routeKey(route));
        const mws = grp ? [] : window.rmParts.mws(route);
        if (kind === 'blocked') {
            const cs = mws.find(core.isCrowdsecMw);
            if (cs) out.push('mw:' + cs);
            return out;
        }
        if (kind === 'rejected') {
            const stop = mws.find(m => !core.isCrowdsecMw(m)) || mws[0];
            if (stop) out.push('mw:' + stop);
            return out;
        }
        if (mws.length) out.push('mw:' + mws[0]);
        if (route.service_name) out.push('svc:' + window.rmParts.svc(route));
        return out;
    },

    fresh(lines, seen) {
        const out = [];
        (lines || []).forEach(l => {
            if (typeof l !== 'string' || !l) return;
            if (seen.has(l)) return;
            seen.add(l);
            out.push(l);
        });
        if (seen.size > RML_SEEN_MAX) {
            const keep = Array.from(seen).slice(-Math.floor(RML_SEEN_MAX / 2));
            seen.clear();
            keep.forEach(k => seen.add(k));
        }
        return out;
    },

    pick(items, budget) {
        if (items.length <= budget) return items.slice();
        const loud = items.filter(i => i.kind !== 'ok');
        const calm = items.filter(i => i.kind === 'ok');
        const out = loud.slice(0, budget);
        const room = budget - out.length;
        if (room > 0) {
            const step = calm.length / room;
            for (let i = 0; i < room; i++) out.push(calm[Math.floor(i * step)]);
        }
        return out;
    },

    decisionId(raw) {
        const n = Number(raw);
        return Number.isInteger(n) && n > 0 ? n : null;
    },

    pct(values, p) {
        const v = values.filter(x => typeof x === 'number' && isFinite(x)).sort((a, b) => a - b);
        if (!v.length) return null;
        return v[Math.min(v.length - 1, Math.floor((p / 100) * v.length))];
    },

    summarize(items) {
        const n = items.length;
        const err = items.filter(i => i.kind === 'error').length;
        const blk = items.filter(i => i.kind === 'blocked').length;
        const rej = items.filter(i => i.kind === 'rejected').length;
        const durs = items.map(i => i.entry.durMs);
        const ips = new Map();
        items.forEach(i => { if (i.entry.ip) ips.set(i.entry.ip, (ips.get(i.entry.ip) || 0) + 1); });
        const top = Array.from(ips.entries()).sort((a, b) => b[1] - a[1]).slice(0, 5);
        return { n, err, blk, rej, p50: core.pct(durs, 50), p95: core.pct(durs, 95), top };
    },

    counted(row, idx) {
        const entry = { router: String((row && row.router) || ''), ep: String((row && row.entryPoint) || '') };
        const route = core.resolve(entry, idx);
        if (route || !entry.ep || !entry.router.startsWith(entry.ep + '-')) return { entry, route };
        return { entry, route: core.resolve({ router: entry.router.slice(entry.ep.length + 1) }, idx) };
    },

    postQuantum(data, idx, type, id, groupOf) {
        if (!data || !Array.isArray(data.routers)) return null;
        const found = { pq: 0, classic: 0, other: 0, without: 0, conflicted: 0 };
        if (type === 'client') {
            Object.keys(found).forEach(k => { found[k] = Number(data[k]) || 0; });
            return found;
        }
        data.routers.forEach(r => {
            const { entry, route } = core.counted(r, idx);
            if (!core.hops(entry, route, 'ok', groupOf).includes(type + ':' + id)) return;
            Object.keys(found).forEach(k => { found[k] += Number(r[k]) || 0; });
        });
        return found;
    },
};
window.RMLiveCore = core;

if (typeof document === 'undefined' || !document.getElementById) return;

const st = {
    on: localStorage.getItem(RML_KEY) !== 'off',
    seen: new Set(),
    primed: false,
    items: [],
    dots: [],
    paths: new Map(),
    idx: null,
    cs: new Map(),
    csOff: false,
    logErr: '',
    timer: null,
    raf: 0,
    lastPoll: 0,
    busy: false,
    sel: null,
    geo: '',
    reduce: window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches,
};

const $ = id => document.getElementById(id);
const api = () => window._rmLiveApi || null;
const tabActive = () => { const el = $('tab-routemap'); return !!(el && el.classList.contains('active')) && !document.hidden; };

function groupOf(route) {
    const a = api();
    const g = a && a.graph();
    if (!g || !route) return '';
    if (g.hasNode && g.hasNode('route:' + routeKey(route))) return '';
    const prov = route.provider || 'file';
    return g.hasNode && g.hasNode('group:' + prov) ? prov : '';
}

function nodeEl(rmid) {
    const cont = $('rmTopoContainer');
    return cont ? cont.querySelector(`[data-rmid="${CSS.escape(rmid)}"]`) : null;
}

function nowMs() { return Date.now(); }

function entryTime(entry, fallback) {
    let t0 = null;
    if (typeof _lgTime === 'function') t0 = _lgTime(entry);
    return (t0 && isFinite(t0) && t0 <= fallback + 60000) ? t0 : fallback;
}

function prune() {
    const now = nowMs(), cut = now - RML_WINDOW_MS;
    if (st.items.length && st.items[0].at < cut) st.items = st.items.filter(i => i.at >= cut);
    if (st.items.length > RML_ITEMS_MAX) st.items = st.items.slice(-RML_ITEMS_MAX);
    st.cs.forEach((v, k) => { if (now - v.at > RML_CS_TTL * 3) st.cs.delete(k); });
}

async function csLookup(ips) {
    if (st.csOff || !ips.length) return;
    const now = nowMs();
    const todo = ips.filter(ip => { const c = st.cs.get(ip); return !c || now - c.at > RML_CS_TTL; }).slice(0, RML_CS_PER_POLL);
    for (const ip of todo) {
        try {
            const res = await agentFetch('/api/crowdsec/decisions/search?per=5&ip=' + encodeURIComponent(ip));
            if (res.status === 503 || res.status === 404 || res.status === 401 || res.status === 403) { st.csOff = true; return; }
            if (!res.ok) return;
            const data = await res.json();
            const rows = Array.isArray(data && data.rows) ? data.rows : [];
            const hit = rows.find(d => d && (d.type === 'ban' || d.type === 'captcha'));
            st.cs.set(ip, { at: nowMs(), banned: !!hit, id: hit ? core.decisionId(hit.id) : null, scenario: hit ? String(hit.scenario || '') : '', type: hit ? String(hit.type || '') : '' });
        } catch (_) { return; }
    }
}

function setHint(text) {
    const el = $('rmLiveHint');
    if (el) el.textContent = text || '';
}

async function poll() {
    if (st.busy || !st.on || !tabActive() || typeof parseLogLine !== 'function') return;
    const a = api();
    if (!a || !a.graph()) return;
    st.busy = true;
    st.lastPoll = nowMs();
    const server = _serverNow();
    try {
        const res = await agentFetch('/api/traefik/logs?lines=' + RML_LINES);
        let data = {};
        try { data = await res.json() || {}; } catch (_) {}
        if (server !== _serverNow()) return;
        if (!res.ok || data.error) {
            st.logErr = data.error || t('Could not read the access log');
            setHint(t('Live traffic needs the access log. Set it up on the Logs tab.'));
            paintStats();
            return;
        }
        st.logErr = '';
        setHint('');
        const lines = Array.isArray(data.lines) ? data.lines : [];
        const raw = core.fresh(lines, st.seen);
        const first = !st.primed;
        st.primed = true;
        const arrived = nowMs();
        const parsed = raw.map(l => parseLogLine(l)).filter(Boolean);
        const suspects = [...new Set(parsed.filter(e => e.status === 403 || e.status === 429).map(e => e.ip).filter(Boolean))];
        await csLookup(suspects);
        if (server !== _serverNow()) return;
        st.idx = core.routeIndex(a.allRoutes());
        if (typeof pqLogLoad === 'function') pqLogLoad(0).then(() => { if (st.sel) renderPanel(); });
        const fresh = parsed.map(entry => {
            const route = core.resolve(entry, st.idx);
            const cs = entry.ip ? st.cs.get(entry.ip) : null;
            const kind = core.classify(entry, route, !!(cs && cs.banned));
            return { entry, route, kind, at: first ? entryTime(entry, arrived) : arrived };
        });
        st.items = st.items.concat(fresh);
        prune();
        paintStats();
        paintHeat();
        if (!first && !st.reduce) spawn(fresh);
        if (st.sel) renderPanel();
    } catch (e) {
        if (server !== _serverNow()) return;
        st.logErr = (typeof _netErrText === 'function') ? _netErrText(e, t('Could not read the access log')) : String(e);
    } finally {
        st.busy = false;
    }
}

function spawn(items) {
    const room = Math.max(0, RML_MAX_DOTS - st.dots.length);
    const chosen = core.pick(items, Math.min(RML_MAX_SPAWN, room));
    if (!chosen.length) return;
    const gap = RML_POLL_MS / chosen.length;
    chosen.forEach((it, i) => setTimeout(() => launch(it), Math.round(i * gap + Math.random() * gap * 0.5)));
}

function segmentsFor(it) {
    const hops = core.hops(it.entry, it.route, it.kind, groupOf);
    const segs = [];
    for (let i = 0; i < hops.length - 1; i++) {
        const p = st.paths.get(hops[i] + '|' + hops[i + 1]);
        if (p) segs.push({ p, len: p.getTotalLength() });
    }
    return { segs, last: hops[hops.length - 1] };
}

function launch(it) {
    if (!tabActive() || !st.on) return;
    const svg = $('rmLiveSvg');
    if (!svg || st.dots.length >= RML_MAX_DOTS) return;
    const { segs, last } = segmentsFor(it);
    if (!segs.length) return;
    const c = document.createElementNS('http://www.w3.org/2000/svg', 'circle');
    c.setAttribute('r', '3.4');
    c.setAttribute('class', 'rm-pkt rm-pkt-' + it.kind);
    svg.appendChild(c);
    st.dots.push({ c, segs, seg: 0, d: 0, last, it });
    if (!st.raf) st.raf = requestAnimationFrame(frame);
}

let lastFrame = 0;
function frame(ts) {
    const dt = lastFrame ? Math.min(64, ts - lastFrame) : 16;
    lastFrame = ts;
    for (let i = st.dots.length - 1; i >= 0; i--) {
        const dot = st.dots[i];
        dot.d += dt * RML_SPEED;
        let seg = dot.segs[dot.seg];
        while (seg && dot.d >= seg.len) {
            dot.d -= seg.len;
            dot.seg++;
            seg = dot.segs[dot.seg];
        }
        if (!seg) {
            finish(dot);
            dot.c.remove();
            st.dots.splice(i, 1);
            continue;
        }
        const pt = seg.p.getPointAtLength(dot.d);
        dot.c.setAttribute('cx', pt.x.toFixed(1));
        dot.c.setAttribute('cy', pt.y.toFixed(1));
    }
    if (st.dots.length) st.raf = requestAnimationFrame(frame);
    else { st.raf = 0; lastFrame = 0; }
}

function finish(dot) {
    const kind = dot.it.kind;
    if (kind === 'ok' || kind === 'unmatched') return;
    const el = nodeEl(dot.last);
    if (el) {
        el.classList.remove('rm-hit-' + kind);
        void el.offsetWidth;
        el.classList.add('rm-hit-' + kind);
        setTimeout(() => el.classList.remove('rm-hit-' + kind), 900);
    }
    if (kind !== 'blocked' && kind !== 'rejected') return;
    const seg = dot.segs[dot.segs.length - 1];
    const svg = $('rmLiveSvg');
    if (!seg || !svg) return;
    const pt = seg.p.getPointAtLength(seg.len);
    const txt = document.createElementNS('http://www.w3.org/2000/svg', 'text');
    txt.setAttribute('x', pt.x.toFixed(1));
    txt.setAttribute('y', (pt.y - 12).toFixed(1));
    txt.setAttribute('class', 'rm-flash rm-flash-' + kind);
    txt.textContent = kind === 'blocked' ? t('{status} banned', { status: dot.it.entry.status }) : String(dot.it.entry.status);
    svg.appendChild(txt);
    setTimeout(() => txt.remove(), 1000);
}

function clearDots() {
    st.dots.forEach(d => d.c.remove());
    st.dots = [];
    const svg = $('rmLiveSvg');
    if (svg) svg.querySelectorAll('.rm-flash').forEach(n => n.remove());
}

function paintStats() {
    const rps = $('rmStatRps'), err = $('rmStatErr'), blk = $('rmStatBlk');
    if (!rps) return;
    if (!st.on || st.logErr) { rps.textContent = '-'; err.textContent = '-'; blk.textContent = '-'; return; }
    const now = nowMs();
    const recent = st.items.filter(i => now - i.at <= RML_RATE_MS).length;
    rps.textContent = (recent / (RML_RATE_MS / 1000)).toFixed(recent >= 30 ? 0 : 1);
    err.textContent = String(st.items.filter(i => i.kind === 'error').length);
    blk.textContent = String(st.items.filter(i => i.kind === 'blocked').length);
}

function paintHeat() {
    const svg = $('rmSvg');
    if (!svg) return;
    const edges = svg.querySelectorAll('path.rm-edge');
    if (!st.on) {
        edges.forEach(p => p.classList.remove('rm-edge-hot'));
        edges.forEach(p => p.style.removeProperty('stroke-width'));
        return;
    }
    const now = nowMs();
    const count = new Map();
    st.items.forEach(i => {
        if (now - i.at > RML_HEAT_MS) return;
        const hops = core.hops(i.entry, i.route, i.kind, groupOf);
        for (let k = 0; k < hops.length - 1; k++) {
            const key = hops[k] + '|' + hops[k + 1];
            count.set(key, (count.get(key) || 0) + 1);
        }
    });
    edges.forEach(p => {
        const n = count.get(p.dataset.from + '|' + p.dataset.to) || 0;
        if (n) {
            p.classList.add('rm-edge-hot');
            p.style.strokeWidth = String(Math.min(5, 1.5 + Math.log2(1 + n) * 0.7));
        } else {
            p.classList.remove('rm-edge-hot');
            p.style.removeProperty('stroke-width');
        }
    });
}

function afterDraw(mobile) {
    const svg = $('rmSvg'), live = $('rmLiveSvg');
    if (!svg || !live) return;
    const geo = ['width', 'height', 'viewBox'].map(a => svg.getAttribute(a) || '').join('/');
    ['width', 'height', 'viewBox'].forEach(a => { const v = svg.getAttribute(a); if (v) live.setAttribute(a, v); });
    st.paths.clear();
    svg.querySelectorAll('path.rm-edge').forEach(p => {
        if (p.dataset.from && p.dataset.to) st.paths.set(p.dataset.from + '|' + p.dataset.to, p);
    });
    if (geo !== st.geo) { st.geo = geo; clearDots(); }
    paintHeat();
    if (st.sel) {
        const el = nodeEl(st.sel.type + ':' + st.sel.id);
        if (el) el.classList.add('rm-node-active');
    }
}

function paintToggle() {
    const btn = $('rmLiveBtn'), lbl = $('rmLiveLabel');
    if (btn) btn.classList.toggle('on', st.on);
    if (lbl) lbl.textContent = st.on ? t('Live') : t('Paused');
}

function reset() {
    st.seen.clear();
    st.items = [];
    st.primed = false;
    st.cs.clear();
    st.csOff = false;
    st.logErr = '';
    clearDots();
    closePanel();
    paintStats();
}

function tick() {
    if (!st.on || !tabActive()) return;
    if (nowMs() - st.lastPoll >= RML_POLL_MS) poll();
    else paintStats();
}

const fmtMs = v => (v == null ? '-' : v >= 1000 ? (v / 1000).toFixed(2) + 's' : Math.round(v) + 'ms');

function itemsFor(type, id) {
    if (type === 'client') return st.items;
    return st.items.filter(i => core.hops(i.entry, i.route, i.kind, groupOf).includes(type + ':' + id));
}

function row(label, value) {
    if (value === undefined || value === null || value === '') return '';
    return `<dt>${_esc(label)}</dt><dd>${_esc(String(value))}</dd>`;
}

function statusClass(s) {
    if (s >= 500) return 'rm-s-err';
    if (s >= 400) return 'rm-s-warn';
    return 'rm-s-ok';
}

function pqTile(type, id) {
    const data = typeof pqLogged === 'function' ? pqLogged(0) : null;
    const counts = core.postQuantum(data, st.idx, type, id, groupOf);
    const share = counts ? pqShareOf(counts) : null;
    if (!share || !share.tls) return '';
    const tip = tn('{pq} of {n} TLS request used a post-quantum key exchange', '{pq} of {n} TLS requests used a post-quantum key exchange', share.tls, { pq: share.pq, n: share.tls })
        + (counts.conflicted ? ' \u00b7 ' + t('Another router on the same host uses another TLS profile, so Traefik uses the default profile for both.') : '');
    return `<div class="rm-side-k" title="${_esc(pqPeriodTip(data))}">${_esc(t('Access log, {period}', { period: pqPeriod(data) }))}</div>`
        + `<div class="rm-side-stats"><div title="${_esc(tip)}"><b>${_esc(share.text)}</b><span>${_esc(t('post-quantum'))}</span></div></div>`;
}

function renderPanel() {
    const body = $('rmNodeDetailBody');
    if (!body || !st.sel) return;
    const a = api();
    const { type, id } = st.sel;
    const all = a ? a.allRoutes() : [];
    const kinds = { client: t('Client'), ep: t('Entry point'), route: t('Router'), mw: t('Middleware'), svc: t('Service') };
    let title = window.rmParts.name(id);
    let desc = '';
    let facts = '';
    let actions = '';
    const using = type === 'mw' ? all.filter(r => window.rmParts.mws(r).includes(id))
               : type === 'svc' ? all.filter(r => window.rmParts.svc(r) === id)
               : type === 'ep' ? all.filter(r => core.epOf(null, r) === id || (Array.isArray(r.entryPoints) && r.entryPoints.includes(id)))
               : [];
    if (type === 'client') {
        title = t('Incoming traffic');
        desc = t('Every request that reached Traefik, read from the access log.');
    } else if (type === 'ep') {
        const ep = (a && a.eps()[id]) || {};
        facts += row(t('Address'), ep.address || '');
        facts += row(t('Routers'), using.length);
    } else if (type === 'route') {
        const r = findRoute(id, all) || {};
        title = r.name || title;
        const doms = [...String(r.liveRule || r.rule || '').matchAll(/Host\(`([^`]+)`\)/g)].map(m => m[1]);
        facts += row(t('Domain'), doms.join(', '));
        facts += row(t('Entry points'), (Array.isArray(r.entryPoints) ? r.entryPoints : [r.entryPoints]).filter(Boolean).join(', '));
        facts += row(t('Middlewares'), (r.middlewares || []).map(m => String(m).split('@')[0]).join(', '));
        facts += row(t('Service'), r.service_name || '');
        facts += row(t('Backend'), r.target && r.target !== 'N/A' ? r.target : '');
        if (r.tls) facts += row(t('TLS'), r.certResolver || t('on'));
        if (r.provider && r.provider !== 'file') facts += row(t('Provider'), r.provider);
        if (r.name) actions += `<button type="button" class="rm-side-btn" data-act="route">${_esc(t('Open route'))}</button>`;
    } else if (type === 'mw') {
        facts += row(t('Used by'), tn('{n} router', '{n} routers', using.length, { n: using.length }));
        if (core.isCrowdsecMw(id)) {
            desc = t('CrowdSec bouncer. Requests from banned addresses stop here.');
            actions += `<button type="button" class="rm-side-btn" data-act="crowdsec">${_esc(t('Open CrowdSec'))}</button>`;
        }
        actions += `<button type="button" class="rm-side-btn ghost" data-act="topology">${_esc(t('Show its routes'))}</button>`;
    } else if (type === 'svc') {
        const r = using.find(x => x.target && x.target !== 'N/A');
        facts += row(t('Backend'), r ? r.target : '');
        facts += row(t('Used by'), tn('{n} router', '{n} routers', using.length, { n: using.length }));
        actions += `<button type="button" class="rm-side-btn ghost" data-act="topology">${_esc(t('Show its routes'))}</button>`;
    }

    const items = itemsFor(type, id);
    const sum = core.summarize(items);
    let live = '';
    if (!st.on) {
        live = `<p class="rm-side-note">${_esc(t('Live traffic is paused.'))}</p>`;
    } else if (st.logErr) {
        live = `<p class="rm-side-note">${_esc(t('Live traffic needs the access log. Set it up on the Logs tab.'))}</p>`;
    } else {
        const mins = RML_WINDOW_MS / 60000;
        live += `<div class="rm-side-k">${_esc(tn('Last {n} minute', 'Last {n} minutes', mins, { n: mins }))}</div>`;
        live += `<div class="rm-side-stats">`
            + `<div><b>${sum.n}</b><span>${_esc(t('requests'))}</span></div>`
            + `<div><b>${sum.n ? Math.round((sum.err / sum.n) * 100) : 0}%</b><span>${_esc(t('errors'))}</span></div>`
            + `<div><b>${_esc(fmtMs(sum.p50))}</b><span>p50</span></div>`
            + `<div><b>${_esc(fmtMs(sum.p95))}</b><span>p95</span></div>`
            + (sum.blk ? `<div class="rm-side-blk"><b>${sum.blk}</b><span>${_esc(t('blocked'))}</span></div>` : '')
            + (sum.rej ? `<div><b>${sum.rej}</b><span>${_esc(t('stopped'))}</span></div>` : '')
            + `</div>`;
        live += pqTile(type, id);
        if (sum.top.length && (type === 'client' || type === 'ep' || type === 'mw')) {
            live += `<div class="rm-side-k">${_esc(t('Top clients'))}</div><ul class="rm-side-list">`;
            sum.top.forEach(([ip, n]) => {
                const cs = st.cs.get(ip);
                const unban = cs && cs.banned && cs.id && typeof csUnban === 'function'
                    ? `<button type="button" class="rm-side-mini" data-unban="${_esc(String(cs.id))}">${_esc(t('Unban'))}</button>` : '';
                const tag = cs && cs.banned ? `<span class="rm-tag-ban">${_esc(cs.type || 'ban')}</span>` : '';
                live += `<li><code>${_esc(ip)}</code>${tag}<span class="rm-side-n">${_esc(n)}</span>${unban}</li>`;
            });
            live += `</ul>`;
        }
        const blocked = items.filter(i => i.kind === 'blocked');
        if (blocked.length && (type === 'client' || type === 'mw' || type === 'route')) {
            live += `<div class="rm-side-k">${_esc(t('Recently blocked'))}</div><ul class="rm-side-list rm-side-blocked">`;
            const shown = new Set();
            blocked.slice().reverse().forEach(i => {
                const ip = i.entry.ip || '';
                if (!ip || shown.has(ip) || shown.size >= 6) return;
                shown.add(ip);
                const cs = st.cs.get(ip);
                const unban = cs && cs.banned && cs.id && typeof csUnban === 'function'
                    ? `<button type="button" class="rm-side-mini" data-unban="${_esc(String(cs.id))}">${_esc(t('Unban'))}</button>` : '';
                const why = cs && cs.scenario ? `<span class="rm-side-why" title="${_esc(cs.scenario)}">${_esc(cs.scenario.split('/').pop())}</span>` : '';
                live += `<li><code>${_esc(ip)}</code>${unban || '<span></span>'}<span class="rm-side-sub">${why}<span class="rm-side-path">${_esc(i.entry.path || '/')}</span></span></li>`;
            });
            live += `</ul>`;
        }
        const recent = items.slice(-8).reverse();
        if (recent.length) {
            live += `<div class="rm-side-k">${_esc(t('Recent requests'))}</div><ul class="rm-side-reqs">`;
            recent.forEach(i => {
                const e = i.entry;
                live += `<li class="rm-k-${_esc(i.kind)}"><span class="${statusClass(e.status)}">${_esc(String(e.status || '-'))}</span>`
                    + `<span class="rm-req-m">${_esc(e.method || '')}</span>`
                    + `<span class="rm-req-p" title="${_esc((e.domain || '') + (e.path || ''))}">${_esc(e.path || '/')}</span>`
                    + `<span class="rm-req-d">${_esc(e.duration || '')}</span></li>`;
            });
            live += `</ul>`;
        } else {
            live += `<p class="rm-side-note">${_esc(t('No requests in this window yet.'))}</p>`;
        }
    }

    const kindEl = $('rmNodeDetailKind'), titleEl = $('rmNodeDetailTitle');
    if (kindEl) kindEl.textContent = kinds[type] || type;
    if (titleEl) titleEl.textContent = title;
    body.innerHTML = '<div class="rm-side">'
        + (desc ? `<p class="rm-side-desc">${_esc(desc)}</p>` : '')
        + (facts ? `<dl class="rm-side-facts">${facts}</dl>` : '')
        + live
        + (actions ? `<div class="rm-side-actions">${actions}</div>` : '')
        + '</div>';
}

function onPanelClick(e) {
    const b = e.target.closest('button');
    if (!b || !st.sel) return;
    const a = api();
    if (b.dataset.unban) {
        const id = core.decisionId(b.dataset.unban);
        if (id) csUnban(id).then(() => { st.cs.clear(); });
        return;
    }
    const act = b.dataset.act;
    if (act === 'route') {
        const key = st.sel.id;
        closePanel();
        openRoute(key, a ? a.allRoutes() : []);
    } else if (act === 'crowdsec' && typeof switchTab === 'function') {
        closePanel();
        switchTab('crowdsec');
    } else if (act === 'topology' && a) {
        const { type, id } = st.sel;
        closePanel();
        a.openPopup(type, id);
    }
}

function select(type, id) {
    if (!['client', 'ep', 'route', 'mw', 'svc'].includes(type)) return false;
    const panel = $('rmNodeDetailPanel'), backdrop = $('rmNodeDetailBackdrop');
    if (!panel) return false;
    if (typeof closeOtherPanels === 'function') closeOtherPanels('rmNodeDetailPanel');
    document.querySelectorAll('#rmCols .rm-node-active').forEach(n => n.classList.remove('rm-node-active'));
    st.sel = { type, id };
    const el = nodeEl(type + ':' + id);
    if (el) el.classList.add('rm-node-active');
    renderPanel();
    const body = $('rmNodeDetailBody');
    if (body) body.scrollTop = 0;
    panel.classList.add('open');
    if (backdrop) backdrop.classList.add('open');
    document.documentElement.classList.add('tm-detail-narrow');
    const docked = typeof setDetailDockOpen === 'function' && setDetailDockOpen(true);
    if (!docked) document.body.style.overflow = 'hidden';
    reflowSoon();
    return true;
}

function closePanel() {
    const panel = $('rmNodeDetailPanel');
    const wasOpen = !!(panel && panel.classList.contains('open'));
    st.sel = null;
    document.querySelectorAll('#rmCols .rm-node-active').forEach(n => n.classList.remove('rm-node-active'));
    if (!wasOpen) return;
    panel.classList.remove('open');
    $('rmNodeDetailBackdrop')?.classList.remove('open');
    if (typeof setDetailDockOpen === 'function') setDetailDockOpen(false);
    document.documentElement.classList.remove('tm-detail-narrow');
    document.body.style.overflow = '';
    reflowSoon();
}

let reflowTimer = 0;
function reflowSoon() {
    clearTimeout(reflowTimer);
    reflowTimer = setTimeout(() => { const a = api(); if (a && a.reflow) a.reflow(); }, 340);
}

function toggle() {
    st.on = !st.on;
    localStorage.setItem(RML_KEY, st.on ? 'on' : 'off');
    if (!st.on) { clearDots(); setHint(''); }
    else { st.lastPoll = 0; tick(); }
    paintToggle();
    paintStats();
    paintHeat();
    if (st.sel) renderPanel();
}

window.rmLive = { select, closePanel, toggle, afterDraw, reset };
window.closeRmNodeDetail = closePanel;

const prevServer = window.rmServerChanged;
window.rmServerChanged = function() {
    if (typeof prevServer === 'function') prevServer.apply(this, arguments);
    reset();
};

document.addEventListener('visibilitychange', () => { if (document.hidden) clearDots(); });
const wire = () => {
    const body = $('rmNodeDetailBody');
    if (body && !body.dataset.wired) { body.dataset.wired = '1'; body.addEventListener('click', onPanelClick); }
    paintToggle();
};
if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', wire); else wire();
st.timer = setInterval(tick, 1000);

})();
