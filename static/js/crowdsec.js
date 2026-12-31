const ATK_CELL_CAP     = 240;
const ATK_ROW_CELL_CAP = 20;
const ATK_ROW_CAP      = 6;
const ATK_FEED_PAGE    = 20;
const ATK_EV_CAP       = 400;
const ATK_SUBSCRIBED   = { capi: 1, lists: 1 };
const ATK_BY_HAND      = { cscli: 1, manual: 1 };
let _csDecStale = '';
const ATK_ALERT_ONLY   = { asn: 1, cc: 1, uri: 1, user: 1, agent: 1, verb: 1, router: 1, host: 1, outcome: 1 };
const ATK_PULL_SCOPE   = /^(capi|lists)$/i;
const ATK_DEC_ONLY     = { origin: 1, type: 1 };

let _csDecSum     = null;
let _csVersion    = '';
let _csPaintedKey = '';
let _csDecPage    = null;
let _csDecKey     = '';
let _csPollTimer  = null;
const CS_POLL_MS  = 60000;
let _csAlerts     = [];
let _csLapiOk     = false;
let _csAlertsOk   = false;
let _csAltStatus  = 0;

function _csLimitParam() {
    const n = parseInt(window._tmAlertLimit || '0', 10);
    return (_activeAgent && n > 0) ? ('limit=' + n) : '';
}
let _csAltCapped  = false;
let _csAltLimit   = 0;
let _csAltErr     = '';
let _csDecErr     = '';
let _csFetched    = 0;
let _csSpan       = 0;
let _csHostGeo    = false;
let _csConfigured = true;
let _csBanType    = 'ban';
let _csAgeTimer   = null;
let _csSearchTimer = null;

const _atkFacet = { scenario: '', ip: '', asn: '', cc: '', uri: '', user: '', agent: '', verb: '', router: '', host: '', origin: '', type: '', outcome: '' };
let _atkView  = 'alerts';
let _atkPage  = 1;
let _atkOpen  = '';
let _atkQuery = '';

function _scenShort(s) { return String(s || '').replace(/^crowdsecurity\//, ''); }

function _uaShort(ua) {
    const s = String(ua || '');
    const inner = s.match(/\(compatible; ([A-Za-z0-9_.\-]+\/[0-9][^;)]*)/);
    if (inner) return inner[1];
    let m = s.match(/HeadlessChrome\/([0-9]+)/);
    if (m) return 'HeadlessChrome/' + m[1];
    m = s.match(/(Chrome|Firefox|Safari|Edg)\/([0-9]+)/);
    if (m) return m[1] + '/' + m[2];
    m = s.match(/^([A-Za-z0-9_.\-]+\/[0-9][^ )#]*)/);
    if (m) return m[1];
    return s.length > 26 ? s.slice(0, 25) + '...' : s;
}

function _atkClip(s, n) {
    const v = String(s || '');
    return v.length > n ? v.slice(0, n - 1) + '...' : v;
}

let _csRegionNames = null;
function _csCountryName(cc) {
    if (!cc) return '';
    if (typeof _geoNames !== 'undefined' && _geoNames[cc]) return _geoNames[cc];
    if (_csRegionNames === null) {
        try { _csRegionNames = new Intl.DisplayNames(['en'], { type: 'region' }); }
        catch (_) { _csRegionNames = false; }
    }
    if (_csRegionNames) {
        try { return _csRegionNames.of(cc) || cc; } catch (_) { return cc; }
    }
    return cc;
}

function _atkStamp(ms) {
    if (!ms) return 'unknown';
    const d = new Date(ms);
    const p = n => String(n).padStart(2, '0');
    return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate())
        + ' ' + p(d.getHours()) + ':' + p(d.getMinutes()) + ':' + p(d.getSeconds());
}

function _atkHhmm(ms) {
    if (!ms) return '--:--';
    const d = new Date(ms);
    return String(d.getHours()).padStart(2, '0') + ':' + String(d.getMinutes()).padStart(2, '0');
}

function _atkPct(n, total) {
    const p = total ? (n / total * 100) : 0;
    return p >= 10 ? String(Math.round(p)) : String(Math.round(p * 10) / 10);
}

function _atkMetaMap(raw) {
    const out = {};
    if (!Array.isArray(raw)) return out;
    raw.forEach(m => {
        if (!m || !m.key) return;
        let arr = null;
        try { arr = JSON.parse(m.value); } catch (_) { arr = null; }
        if (!Array.isArray(arr)) arr = (m.value === undefined || m.value === null || m.value === '') ? [] : [m.value];
        const vals = arr.map(v => String(v)).filter(Boolean);
        if (vals.length) out[m.key] = (out[m.key] || []).concat(vals);
    });
    return out;
}

function _atkCc(v) {
    const s = String(v == null ? '' : v);
    return /^[A-Za-z]{2}$/.test(s) ? s.toUpperCase() : '';
}

function _atkScope(scope, value) {
    const parts = /^([0-9a-fA-F.:]+)\/(\d{1,3})$/.exec(String(value || ''));
    const range = parts && Number(parts[2]) < (parts[1].includes(':') ? 128 : 32);
    return range && (scope || 'Ip') === 'Ip' ? 'Range' : (scope || 'Ip');
}

function _atkParseAlert(a, i) {
    const s = (a && a.source) || {};
    const meta = _atkMetaMap(a && a.meta);
    const cn = _atkCc(s.cn);
    const start = Date.parse(a.start_at || a.created_at || '');
    const stopRaw = Date.parse(a.stop_at || '');
    const st = isNaN(start) ? 0 : start;
    return {
        uuid: String(a.uuid || a.id || ('cs' + i)),
        scenario: a.scenario || 'unknown',
        version: a.scenario_version || '',
        events: Math.max(0, Number(a.events_count) || 0),
        capacity: Math.max(0, Number(a.capacity) || 0),
        leakspeed: String(a.leakspeed || ''),
        simulated: a.simulated === true,
        machine: a.machine_id || '',
        message: a.message || '',
        start: st,
        stop: isNaN(stopRaw) ? st : stopRaw,
        ip: s.ip || s.value || '',
        scope: _atkScope(s.scope, s.ip || s.value),
        cn: cn,
        cc: cn,
        asName: s.as_name || '',
        asNum: (s.as_number === undefined || s.as_number === null || s.as_number === '') ? '' : String(s.as_number),
        range: s.range || '',
        lat: (typeof s.latitude === 'number') ? s.latitude : null,
        lon: (typeof s.longitude === 'number') ? s.longitude : null,
        routers: meta.traefik_router_name_leaf || meta.traefik_router_name || [],
        hosts: meta.target_fqdn || [],
        uris: meta.target_uri || [],
        users: meta.target_user || [],
        verbs: meta.method || [],
        codes: meta.status || [],
        uas: meta.user_agent || [],
        handled: false,
        known: false,
    };
}

function _atkParseDecision(d) {
    return {
        id: Number(d.id) || 0,
        value: d.value || '',
        type: d.type || 'ban',
        scope: _atkScope(d.scope, d.value),
        origin: String(d.origin || '').toLowerCase(),
        scenario: d.scenario || '',
        duration: d.duration || '',
        own: !ATK_SUBSCRIBED[String(d.origin || '').toLowerCase()],
    };
}

function _atkFlag(f) {
    const dead = !f.go;
    const tag = f.tag === 'span' || dead;
    return (tag ? '<span' : '<button type="button"')
        + ' class="sig-flag ' + f.cls + (f.extra ? ' ' + f.extra : '') + (dead ? ' lg-static' : '') + '"'
        + (dead ? '' : ' data-atk="' + _esc(f.go) + '"')
        + ' title="' + _esc(_lgFlagTip(f)) + '">'
        + '<i class="' + f.ic + '"></i>'
        + (f.phrase ? _lgSplitUnit(f.phrase, '<b>' + _sdNum(f.n) + '</b>', 'sig-fl')
            : (f.n === '' ? '' : '<b>' + _sdNum(f.n) + '</b>')
            + (f.label && f.words !== false ? '<span class="sig-fl">' + _esc(f.label) + '</span>' : ''))
        + (tag ? '</span>' : '</button>');
}

function _atkProv(p) {
    const dead = p.n === 0 || !p.go;
    return (dead ? '<span' : '<button type="button"')
        + ' class="sig-prov' + (p.cls ? ' ' + p.cls : '') + (dead ? ' lg-static' : '') + '"'
        + (dead ? '' : ' data-atk="' + _esc(p.go) + '"')
        + ' title="' + _esc(p.tip || '') + '">'
        + '<i class="' + p.ic + '"></i>'
        + (p.phrase ? _lgSplitUnit(p.phrase, '<b>' + _sdNum(p.n) + '</b>', 'sig-pg')
            : '<b>' + _sdNum(p.n) + '</b><span class="sig-pg">' + _esc(p.label) + '</span>')
        + (dead ? '</span>' : '</button>');
}

function _atkOk(txt, ic) {
    return '<span class="sig-ok"><i class="' + (ic || 'sig-dot') + '"></i>' + _esc(txt) + '</span>';
}

function _atkSub(main, tail) {
    return '<div class="sig-sub"><span class="sig-sub-main">' + main + '</span>'
        + (tail ? '<span class="sig-sub-tail">' + SD_SEP + tail + '</span>' : '') + '</div>';
}

function _atkCard(c) {
    return '<article class="sig-card' + (c.cls ? ' ' + c.cls : '') + '" data-card="' + _esc(c.key) + '"'
        + (c.health ? ' data-health="' + c.health + '"' : '')
        + ' style="--tm-accent:' + c.accent + '">'
        + '<div class="sig-head"><span class="sig-ic"><i class="' + c.ic + '"></i></span>'
        + '<span class="sig-title">' + _esc(c.title) + '</span>'
        + (c.go ? '<button type="button" class="sig-explore" data-atk="' + _esc(c.go) + '" title="' + _esc(c.goTip || '') + '">'
            + _esc(c.goLabel) + ' <i class="ph-bold ph-arrow-right"></i></button>' : '')
        + '</div>'
        + '<div class="sig-metric"><span class="sig-total">' + tmDigits(c.total) + '</span>'
        + '<span class="sig-flags">' + (c.flags || '') + '</span></div>'
        + (c.sub || '')
        + (c.body || '')
        + (c.tail || '')
        + (c.foot ? '<div class="sig-foot"><span class="sig-provs">' + c.foot + '</span></div>' : '')
        + '</article>';
}

function _atkRow(r) {
    return '<div class="lg-row" role="button" tabindex="0"'
        + (r.health ? ' data-health="' + r.health + '"' : '')
        + ' data-atk="' + _esc(r.go) + '" title="' + _esc(r.tip) + '">'
        + '<span class="lg-id">' + (r.glyph ? '<span class="lg-g">' + r.glyph + '</span>' : '')
        + '<span class="lg-name">' + _esc(r.name) + '</span>'
        + '<span class="lg-kind">' + _esc(r.kind || '') + '</span></span>'
        + (r.bad || '<span class="lg-bad"></span>')
        + '<span class="lg-n">' + _sdNum(r.n) + '</span>'
        + '<span class="lg-pct">' + tmDigits(r.pct) + '%</span>'
        + '</div>';
}

const ATK_STRIP_TIP = {
    objects: {
        few:  (n, p) => tn('{count} object drawn as {drawn} cells, so a few cells stand for two', '{count} objects drawn as {drawn} cells, so a few cells stand for two', n, p),
        each: (n, p) => tn('{count} object drawn as {drawn} cells, so each cell stands for about {each}', '{count} objects drawn as {drawn} cells, so each cell stands for about {each}', n, p),
    },
    sources: {
        few:  (n, p) => tn('{count} source drawn as {drawn} cells, so a few cells stand for two', '{count} sources drawn as {drawn} cells, so a few cells stand for two', n, p),
        each: (n, p) => tn('{count} source drawn as {drawn} cells, so each cell stands for about {each}', '{count} sources drawn as {drawn} cells, so each cell stands for about {each}', n, p),
    },
    decisions: {
        few:  (n, p) => tn('{count} decision drawn as {drawn} cells, so a few cells stand for two', '{count} decisions drawn as {drawn} cells, so a few cells stand for two', n, p),
        each: (n, p) => tn('{count} decision drawn as {drawn} cells, so each cell stands for about {each}', '{count} decisions drawn as {drawn} cells, so each cell stands for about {each}', n, p),
    },
    events: {
        few:  (n, p) => tn('{count} event drawn as {drawn} cells, so a few cells stand for two', '{count} events drawn as {drawn} cells, so a few cells stand for two', n, p),
        each: (n, p) => tn('{count} event drawn as {drawn} cells, so each cell stands for about {each}', '{count} events drawn as {drawn} cells, so each cell stands for about {each}', n, p),
    },
};

function _atkStrip(groups, aria, opts) {
    const o = opts || {};
    const noun = o.noun || 'objects';
    const cap = o.cap || ATK_CELL_CAP;
    const live = groups.filter(g => g && g.n > 0);
    const total = live.reduce((a, g) => a + g.n, 0);
    const cell = (cls, title) => '<i class="sig-cell' + (cls ? ' ' + cls : '') + '"' + tmTip(title) + '></i>';
    let html = '';
    if (!total) {
        html = '<span class="sig-more" style="margin-inline-start:0">' + _esc(o.empty || t('none')) + '</span>';
    } else if (total <= cap) {
        live.forEach(g => { for (let i = 0; i < g.n; i++) html += cell(g.cls, g.at(i)); });
    } else {
        const per = total / cap;
        let drawn = 0;
        live.forEach((g, gi) => {
            const last = gi === live.length - 1;
            let want = last ? cap - drawn : Math.max(1, Math.round(g.n / per));
            want = Math.max(0, Math.min(want, cap - drawn));
            for (let i = 0; i < want; i++) {
                html += cell(g.cls, g.at(Math.min(g.n - 1, Math.floor(i * g.n / want))));
            }
            drawn += want;
        });
        const each = per >= 10 ? Math.round(per) : Math.round(per * 10) / 10;
        const legend = per < 1.5 ? t('{total} in {drawn}', { total: _sdNum(total), drawn: _sdNum(drawn) }) : t('1 cell = {each}', { each });
        const tip = (ATK_STRIP_TIP[noun] || ATK_STRIP_TIP.objects)[per < 1.5 ? 'few' : 'each'](total, { count: _sdNum(total), drawn: _sdNum(drawn), each: _sdNum(each) });
        html += '<span class="sig-more" title="' + _esc(tip) + '">' + _esc(legend) + '</span>';
    }
    return '<div class="sig-strip' + (o.cls ? ' ' + o.cls : '') + '" tabindex="0" role="img" aria-label="' + _esc(aria) + '">' + html + '</div>';
}

function _atkRank(rows, keyFn, opts) {
    const o = opts || {};
    const map = new Map();
    rows.forEach(r => {
        const keys = keyFn(r);
        (Array.isArray(keys) ? keys : [keys]).forEach(k => {
            if (k == null || k === '') return;
            let e = map.get(k);
            if (!e) { e = { key: k, n: 0, weight: 0, open: 0, sim: 0, kinds: new Map(), rows: [] }; map.set(k, e); }
            e.n++;
            e.weight += (o.weight ? o.weight(r) : 1);
            if (r.known && !r.handled) e.open++;
            if (r.simulated) e.sim++;
            e.rows.push(r);
            if (o.kind) { const kk = o.kind(r, k); if (kk) e.kinds.set(kk, (e.kinds.get(kk) || 0) + 1); }
        });
    });
    const list = Array.from(map.values());
    list.forEach(e => { e.kind = Array.from(e.kinds.keys()).slice(0, 3).join(' '); });
    list.sort((a, b) => (b.open - a.open) || (b.n - a.n) || (b.weight - a.weight)
        || String(a.key).localeCompare(String(b.key)));
    return list;
}

function _atkRankBody(list, opts) {
    const o = opts || {};
    const noun = o.noun || 'entries';
    const unit = o.unitN || 'alerts';
    const total = list.reduce((a, e) => a + e.n, 0) || 1;
    const shown = list.slice(0, ATK_ROW_CAP);
    const body = '<div class="lg-rows">' + shown.map(e => {
        const pct = _atkPct(e.n, total);
        return _atkRow({
            name: o.label ? o.label(e) : e.key,
            kind: o.kindLabel ? o.kindLabel(e) : e.kind,
            glyph: o.glyph ? o.glyph(e) : '',
            n: e.n,
            pct: pct,
            go: o.go(e),
            health: e.open === e.n ? 'down' : (e.open ? 'warn' : ''),
            bad: e.open ? _atkFlag({
                tag: 'span', extra: 'lg-bad', cls: e.open === e.n ? 'd-bad' : 'd-warn',
                ic: 'ph-bold ph-lock-open', n: e.open, words: false,
                tip: (unit === 'hits'
                        ? tn('{open} of {n} hit here came from a source that holds no active decision now', '{open} of {n} hits here came from a source that holds no active decision now', e.n, { open: _sdNum(e.open), n: _sdNum(e.n) })
                        : tn('{open} of {n} alert here came from a source that holds no active decision now', '{open} of {n} alerts here came from a source that holds no active decision now', e.n, { open: _sdNum(e.open), n: _sdNum(e.n) }))
                    + (e.open === e.n ? '. ' + t('Nothing on this row was ever stopped') : '')
                    + (e.sim ? '. ' + tn('{count} of them was simulated, so CrowdSec enforced nothing', '{count} of them were simulated, so CrowdSec enforced nothing', e.sim, { count: _sdNum(e.sim) }) : '')
            }) : '',
            tip: _atkRowTip(unit, o.tipName ? o.tipName(e) : String(e.key), e, pct)
                + ' ' + t('Click to filter the evidence below.')
        });
    }).join('') + '</div>';
    const tailFor = k => {
        const rest = list.slice(k);
        const hits = rest.reduce((a, e) => a + e.n, 0);
        return th('{more} ({total})', { more: _lgMore(noun, rest.length), total: _lgCount(unit, hits) });
    };
    let tail = '';
    if (list.length > shown.length) tail += '<div class="lg-tail">' + tailFor(ATK_ROW_CAP) + '</div>';
    if (list.length > 4) tail += '<div class="lg-tail lg-tail-c">' + tailFor(4) + '</div>';
    return { body: body, tail: tail };
}

function _atkRowTip(unit, name, e, pct) {
    const p = { name, n: _sdNum(e.n), pct, open: _sdNum(e.open) };
    if (unit === 'hits') {
        return e.open
            ? tn('{name} - {n} hit, {pct}%, {open} from sources with no active ban.', '{name} - {n} hits, {pct}%, {open} from sources with no active ban.', e.n, p)
            : tn('{name} - {n} hit, {pct}%, every source banned.', '{name} - {n} hits, {pct}%, every source banned.', e.n, p);
    }
    return e.open
        ? tn('{name} - {n} alert, {pct}%, {open} from sources with no active ban.', '{name} - {n} alerts, {pct}%, {open} from sources with no active ban.', e.n, p)
        : tn('{name} - {n} alert, {pct}%, every source banned.', '{name} - {n} alerts, {pct}%, every source banned.', e.n, p);
}

function _atkSpec(obj) {
    return Object.keys(obj).map(k => k + '=' + encodeURIComponent(obj[k])).join(';');
}

function _atkActive() { return Object.keys(_atkFacet).filter(k => _atkFacet[k]); }
function _atkClearFacets() { Object.keys(_atkFacet).forEach(k => { _atkFacet[k] = ''; }); }

function _atkRevealFeed() {
    revealBelowFold(document.querySelector('#csStats .atk-feed'));
}

function _atkOpenCsSettings() {
    if (typeof openSettingsModal !== 'function') return;
    openSettingsModal('system');
    setTimeout(() => {
        if (typeof switchSystemTab === 'function') {
            switchSystemTab('crowdsec', document.getElementById('system-tab-crowdsec'));
        }
    }, 60);
}

function _atkGo(spec) {
    const p = {};
    String(spec || '').split(';').forEach(kv => {
        const i = kv.indexOf('=');
        if (i <= 0) return;
        let v = kv.slice(i + 1);
        try { v = decodeURIComponent(v); } catch (_) {}
        p[kv.slice(0, i)] = v;
    });
    if ('clear' in p) {
        _atkClearFacets();
        if (p.clear === 'all') {
            _atkQuery = '';
            const box = document.getElementById('csSearch');
            if (box) box.value = '';
        }
        if (_atkViewAuto) { _atkView = 'alerts'; _atkViewAuto = false; }
        _atkPage = 1; _atkOpen = '';
        _csRender();
        _atkRevealFeed();
        return;
    }
    if ('cfg' in p) { _atkOpenCsSettings(); return; }
    if ('reload' in p) { _csDecPage = null; _csDecKey = ''; refreshCrowdSecTab(true); return; }
    if ('unban' in p) { csUnban(Number(p.unban)); return; }
    if ('ban' in p) { openCsBanModal(p.ban); return; }
    if ('page' in p) { _atkPage = Math.max(1, parseInt(p.page, 10) || 1); _atkOpen = ''; _csRender(); _atkRevealFeed(); return; }
    if ('open' in p) { _atkOpen = (_atkOpen === p.open) ? '' : p.open; _csRender(); _atkRevealFeed(); return; }
    if ('view' in p) {
        _atkView = p.view === 'decisions' ? 'decisions' : 'alerts';
        _atkViewAuto = false;
        _atkPage = 1; _atkOpen = '';
        if (Object.keys(p).length === 1) { _csRender(); _atkRevealFeed(); return; }
    }
    const keys = Object.keys(p).filter(k => k in _atkFacet);
    if (!keys.length) { _csRender(); _atkRevealFeed(); return; }
    const same = !('view' in p) && keys.every(k => _atkFacet[k] === p[k]);
    keys.forEach(k => { _atkFacet[k] = same ? '' : p[k]; });
    if (!('view' in p) && !same) {
        if (keys.some(k => ATK_DEC_ONLY[k])) {
            if (_atkView !== 'decisions') { _atkView = 'decisions'; _atkViewAuto = true; }
        } else if (keys.some(k => ATK_ALERT_ONLY[k]) && _atkView !== 'alerts') {
            _atkView = 'alerts'; _atkViewAuto = true;
        }
    }
    if (same && _atkViewAuto && !_atkActive().length) { _atkView = 'alerts'; _atkViewAuto = false; }
    _atkPage = 1; _atkOpen = '';
    _csRender();
    _atkRevealFeed();
}

let _atkViewAuto = false;
let _atkBound = false;
function _atkBind() {
    if (_atkBound) return;
    _atkBound = true;
    const root = () => document.getElementById('csStats');
    document.addEventListener('click', e => {
        const t = e.target.closest && e.target.closest('[data-atk]');
        if (!t) return;
        const r = root();
        if (!r || !r.contains(t)) return;
        if (t.hasAttribute('disabled')) return;
        e.preventDefault();
        _atkGo(t.getAttribute('data-atk'));
    });
    document.addEventListener('keydown', e => {
        if (e.key !== 'Enter' && e.key !== ' ') return;
        const t = e.target.closest && e.target.closest('.lg-row[data-atk], .sig-ep-row[data-atk]');
        if (!t) return;
        const r = root();
        if (!r || !r.contains(t)) return;
        e.preventDefault();
        _atkGo(t.getAttribute('data-atk'));
    });
}

function _atkTickAge() {
    clearInterval(_csAgeTimer);
    _csAgeTimer = setInterval(() => {
        const el = document.getElementById('atkAge');
        if (!el) { clearInterval(_csAgeTimer); _csAgeTimer = null; return; }
        el.textContent = _sdAgo(_csFetched);
    }, 15000);
}

function _csSearchInput() {
    clearTimeout(_csSearchTimer);
    _csSearchTimer = setTimeout(() => {
        _atkQuery = (document.getElementById('csSearch')?.value || '').trim();
        _atkPage = 1; _atkOpen = '';
        _csRender();
    }, 140);
}

function _atkMatchAlert(a, q, skip) {
    const f = _atkFacet;
    const on = k => !(skip && skip[k]) && f[k];
    if (on('scenario') && a.scenario !== f.scenario) return false;
    if (on('ip') && a.ip !== f.ip) return false;
    if (on('asn') && a.asNum !== f.asn) return false;
    if (on('cc') && a.cc !== f.cc) return false;
    if (on('uri') && a.uris.indexOf(f.uri) < 0) return false;
    if (on('user') && a.users.indexOf(f.user) < 0) return false;
    if (on('router') && a.routers.indexOf(f.router) < 0) return false;
    if (on('host') && a.hosts.indexOf(f.host) < 0) return false;
    if (on('verb') && a.verbs.indexOf(f.verb) < 0) return false;
    if (on('agent') && a.uas.map(_uaShort).indexOf(f.agent) < 0) return false;
    if (on('outcome')) {
        if (f.outcome === 'sim') { if (!a.simulated) return false; }
        else if (!a.known) return false;
        else if (f.outcome === 'banned' && !a.handled) return false;
        else if (f.outcome === 'loose' && a.handled) return false;
    }
    if (q) {
        const hay = (a.ip + ' ' + a.scenario + ' ' + a.asName + ' ' + a.cc + ' ' + a.message + ' ' + a.machine + ' '
            + a.uris.join(' ') + ' ' + a.uas.join(' ') + ' ' + a.users.join(' ') + ' ' + a.range + ' '
            + a.routers.join(' ') + ' ' + a.hosts.join(' ')).toLowerCase();
        if (hay.indexOf(q) < 0) return false;
    }
    return true;
}

function _csCountryCounts(alerts) {
    const counts = {};
    alerts.forEach(a => {
        const cc = a.cc;
        if (!cc) return;
        if (!counts[cc]) counts[cc] = { count: 0, name: _csCountryName(cc) };
        counts[cc].count++;
    });
    return counts;
}

function csGeo_click(cc) { _atkGo(_atkSpec({ cc: _atkCc(cc) })); }
function clearCsCountryFilter() { _atkFacet.cc = ''; _atkPage = 1; _csRender(); }

let _csRefreshing = false, _csRefreshQueued = false;
async function refreshCrowdSecTab(manual) {
    if (_csRefreshing) { _csRefreshQueued = true; return; }
    _csRefreshing = true;
    try {
        await _csRefreshInner(manual === true);
    } finally {
        _csRefreshing = false;
        _csSchedulePoll();
        if (_csRefreshQueued) { _csRefreshQueued = false; refreshCrowdSecTab(); }
    }
}

function _csSchedulePoll() {
    clearTimeout(_csPollTimer);
    _csPollTimer = setTimeout(() => {
        _csPollTimer = null;
        const here = typeof _activeTab !== 'undefined' && _activeTab === 'crowdsec';
        if (here && _csConfigured && document.visibilityState === 'visible') refreshCrowdSecTab();
        else _csSchedulePoll();
    }, CS_POLL_MS);
}

function _csSetConfigured(on) {
    _csConfigured = on;
    const notCfg = document.getElementById('csNotConfigured');
    const bar = document.getElementById('csFilterBar');
    const el = document.getElementById('csStats');
    if (notCfg) notCfg.style.setProperty('display', on ? 'none' : 'flex', 'important');
    if (bar) bar.style.display = on ? '' : 'none';
    if (el && !on) el.innerHTML = '';
    if (on) return;
    const onAgent = !!_activeAgent;
    const hostBlock  = document.getElementById('csNotCfgHost');
    const agentBlock = document.getElementById('csNotCfgAgent');
    const agentName  = document.getElementById('csNotCfgAgentName');
    if (hostBlock)  hostBlock.style.display  = onAgent ? 'none' : '';
    if (agentBlock) agentBlock.style.display = onAgent ? '' : 'none';
    if (agentName && onAgent) agentName.textContent = _activeAgent.name || t('this agent');
}

function _csSpinner() {
    const el = document.getElementById('csStats');
    if (!el) return;
    el.innerHTML = `<div class="text-center py-16" style="color:var(--muted)"><i class="ph-light ph-spinner-gap text-4xl block mb-3 animate-spin opacity-40"></i><p>${th('Loading CrowdSec…')}</p></div>`;
}

function _csEmptyDec() {
    return { ok: false, error: '', stale: '', total: 0, own: 0, subscribed: 0, wide: 0, origins: {}, types: {}, rows: [], rows_more: 0 };
}

function _csApplyDown(why) {
    _csDecSum = _csEmptyDec();
    _csLapiOk = false; _csAlertsOk = false;
    _csDecErr = why; _csAltErr = why; _csDecStale = '';
    _csAlerts = []; _csAltCapped = false; _csAltLimit = 0; _csAltStatus = 0; _csSpan = 0;
    _csVersion = ''; _csDecPage = null; _csDecKey = '';
    _csFetched = Date.now();
}

async function _csApplySummary(sum) {
    const dec = Object.assign(_csEmptyDec(), (sum && sum.decisions) || {});
    const alt = Object.assign({ ok: false, error: '', status: 0, limit: 0, capped: false, rows: [] }, (sum && sum.alerts) || {});
    dec.rows = (Array.isArray(dec.rows) ? dec.rows : []).map(_atkParseDecision);
    dec.origins = dec.origins && typeof dec.origins === 'object' ? dec.origins : {};
    dec.types = dec.types && typeof dec.types === 'object' ? dec.types : {};
    _csDecSum   = dec;
    _csLapiOk   = dec.ok === true;
    _csDecStale = _csLapiOk ? String(dec.stale || '') : '';
    _csDecErr   = _csLapiOk ? '' : (dec.error || t('CrowdSec LAPI unavailable'));
    if (!_csLapiOk && /\b403\b/.test(_csDecErr) && !/bouncer/i.test(_csDecErr)) {
        _csDecErr = t('{error}. CrowdSec only accepts a bouncer key on /v1/decisions, the machine token is refused there, so CROWDSEC_API_KEY has to be set as well.', { error: _csDecErr });
    }
    _csAlertsOk  = alt.ok === true;
    _csAltStatus = parseInt(alt.status, 10) || 0;
    _csAltErr    = _csAlertsOk ? '' : String(alt.error || '');
    _csAltCapped = alt.capped === true;
    _csAltLimit  = parseInt(alt.limit, 10) || 0;
    _csAlerts = (Array.isArray(alt.rows) ? alt.rows : [])
        .filter(a => !ATK_PULL_SCOPE.test(String(((a || {}).source || {}).scope || '')))
        .map((a, i) => {
            const row = _atkParseAlert(a, i);
            row.known = _csLapiOk;
            row.handled = _csLapiOk && !row.simulated && a.handled === true;
            return row;
        });
    _csAlerts.sort((x, y) => y.start - x.start);
    _csSpan = _csAlerts.length > 1 ? (_csAlerts[0].start - _csAlerts[_csAlerts.length - 1].start) : 0;
    _csVersion = String((sum && sum.version) || '');
    _csDecPage = null; _csDecKey = '';

    _csHostGeo = false;
    if (_csAlerts.length && !_csAlerts.some(a => a.cn)) {
        await loadGeoStatus();
        if (_geoEnabled && _geoAvailable) {
            await geoAggregate([...new Set(_csAlerts.map(a => a.ip).filter(Boolean))]);
            _csHostGeo = true;
            _csAlerts.forEach(a => {
                const g = _geoCache[a.ip];
                if (!a.cc && g) a.cc = _atkCc(g.country_code);
            });
        }
    }
}

async function _csRefreshInner(manual) {
    const el = document.getElementById('csStats');
    if (!el) return;
    if (!_activeAgent && !window._hostCsEnabled) { _csSetConfigured(false); return; }
    _csSetConfigured(true);
    const key = _tabCacheKey('crowdsec');
    let painted = _csPaintedKey === key;
    if (!painted) {
        _csVersion = '';
        const cached = tabCacheGet('crowdsec');
        if (cached && cached.decisions && cached.alerts) {
            await _csApplySummary(cached);
            _csFetched = cached.at || Date.now();
            _atkPage = 1; _atkOpen = '';
            _csRenderBanRecent();
            _csRender();
            painted = true;
            _csPaintedKey = key;
        } else {
            _csSpinner();
        }
    }
    const params = [];
    const lim = _csLimitParam();
    if (lim) params.push(lim);
    if (painted && _csVersion) params.push('version=' + encodeURIComponent(_csVersion));
    let res;
    try {
        res = await agentFetch('/api/crowdsec/summary' + (params.length ? '?' + params.join('&') : ''));
    } catch (e) {
        const why = _netErrText(e, t('Could not reach the CrowdSec LAPI'));
        if (painted) { showToast(why, 'error'); return; }
        _csApplyDown(why);
        _csPaintedKey = key;
        _csRender();
        return;
    }
    const moved = () => _tabCacheKey('crowdsec') !== key;
    if (moved()) return;
    if (res.status === 404 && _activeAgent) { _csSetConfigured(false); return; }
    let sum = null;
    try { sum = await res.json(); } catch (_) { sum = null; }
    if (moved()) return;
    if (!res.ok || !sum || typeof sum !== 'object') {
        const why = (sum && sum.error) || (t('CrowdSec summary failed (HTTP {status})', { status: res.status }));
        if (painted) { showToast(why, 'error'); return; }
        _csApplyDown(why);
        _csPaintedKey = key;
        _csRender();
        return;
    }
    if (sum.unchanged && painted && sum.version === _csVersion) {
        _csFetched = Date.now();
        const age = document.getElementById('atkAge');
        if (age) age.textContent = _sdAgo(_csFetched);
        if (manual) showToast(t('CrowdSec is up to date, nothing changed since the last read'), 'success', false);
        return;
    }
    await _csApplySummary(sum);
    if (moved()) return;
    _csFetched = Date.now();
    tabCachePut('crowdsec', Object.assign({ at: _csFetched }, sum));
    if (!painted) { _atkPage = 1; _atkOpen = ''; }
    _csPaintedKey = key;
    _csRenderBanRecent();
    _csRender();
}

function _csDecSpec() {
    const f = _atkFacet;
    const inDec = _atkView === 'decisions';
    const spec = { origin: f.origin || '', type: f.type || '', ip: f.ip || '', scenario: f.scenario || '',
                   q: inDec ? _atkQuery : '', page: inDec ? _atkPage : 1, per: ATK_FEED_PAGE };
    spec.key = _csVersion + '|' + JSON.stringify(spec);
    return spec;
}

function _csDecNeeded(spec) {
    return _atkView === 'decisions' || !!(spec.origin || spec.type || spec.ip || spec.scenario);
}

async function _csDecFetch(spec) {
    _csDecKey = spec.key;
    const qs = ['origin', 'type', 'ip', 'scenario', 'q', 'page', 'per']
        .filter(k => spec[k] !== '' && spec[k] !== undefined && spec[k] !== null)
        .map(k => k + '=' + encodeURIComponent(spec[k])).join('&');
    let page = { rows: [], total: 0, page: 1, pages: 1, per: ATK_FEED_PAGE, facet_totals: {}, key: spec.key, error: '' };
    try {
        const res = await agentFetch('/api/crowdsec/decisions/search?' + qs);
        let data = null;
        try { data = await res.json(); } catch (_) { data = null; }
        if (res.ok && data && Array.isArray(data.rows)) {
            page = { rows: data.rows.map(_atkParseDecision), total: Number(data.total) || 0,
                     page: Number(data.page) || 1, pages: Number(data.pages) || 1, per: Number(data.per) || ATK_FEED_PAGE,
                     facet_totals: (data.facet_totals && typeof data.facet_totals === 'object') ? data.facet_totals : {},
                     key: spec.key, error: '' };
        } else {
            page.error = (data && data.error) || ('HTTP ' + res.status);
        }
    } catch (e) {
        page.error = _netErrText(e, t('Could not read decisions'));
    }
    if (_csDecKey !== spec.key) return;
    _csDecPage = page;
    _csRender();
}

function _atkBlindCard(o) {
    return _atkCard({
        key: o.key, cls: 'lg-blind' + (o.wide ? ' lg-wide' : ''), accent: o.accent, ic: o.ic, title: o.title,
        total: '-', flags: _atkOk(o.state, 'ph-bold ph-info'),
        sub: _atkSub(o.sub),
        body: '<p class="lg-note">' + o.note + '</p>',
        go: o.go, goLabel: o.goLabel, goTip: o.goTip
    });
}

function _atkOwnFlag(own) {
    return own ? _atkFlag({ cls: 'd-warn', ic: 'ph-bold ph-shield-check', n: own, label: t('raised here'),
        go: _atkSpec({ view: 'decisions', origin: 'own' }),
        tip: tn('{own} decision in force did not come from a subscription. Its alerts are outside the retention window, or the decision was added by hand', '{own} decisions in force did not come from a subscription. Their alerts are outside the retention window, or the decision was added by hand', own, { own: _sdNum(own) }) }) : '';
}

function _atkCalmCard(key, accent, ic, title, wide, line, note, extra) {
    return _atkCard({
        key: key, cls: wide ? 'lg-wide' : '', accent: accent, ic: ic, title: title,
        total: '0', flags: _atkOk(line) + (extra || ''),
        sub: _atkSub(th('nothing to rank in the retained window')),
        body: '<p class="lg-note">' + note + '</p>'
    });
}

function _atkFilterNote(retained) {
    return thn('The retained window holds {retained} alert, and every filter on the window row is applied together, so this card has nothing left to rank. That is the filter talking, not the host.', 'The retained window holds {retained} alerts, and every filter on the window row is applied together, so this card has nothing left to rank. That is the filter talking, not the host.', retained, { retained: _sdNum(retained) });
}

function _atkFilteredCard(key, accent, ic, title, wide, retained) {
    return _atkCard({
        key: key, cls: 'lg-blind' + (wide ? ' lg-wide' : ''), accent: accent, ic: ic, title: title,
        total: '-', flags: _atkOk(t('filtered to nothing'), 'ph-bold ph-funnel'),
        sub: _atkSub(thn('{zero} of {retained} retained alert matches', '{zero} of {retained} retained alerts match', retained, { zero: tmHtml('<b>0</b>'), retained: _sdNum(retained) })),
        body: '<p class="lg-note">' + _atkFilterNote(retained) + '</p>',
        go: 'clear=all', goLabel: t('clear filters'), goTip: t('Remove every filter and look at the whole retained window')
    });
}

function _atkOwnNote(own) {
    return own
        ? tn('{count} ban in force was raised on this host, but the alerts that earned it are outside the retention window or the decision was added by hand.',
             '{count} bans in force were raised on this host, but the alerts that earned them are outside the retention window or the decision was added by hand.',
             own, { count: _sdNum(own) })
        : t('Every ban still in force was subscribed rather than earned.');
}

const ATK_NEEDS_MACHINE = 'cfg=machine';
const ATK_MACHINE_NOTE = `${th('Set {crowdsec_machine_id} and {crowdsec_machine_password} alongside the bouncer key. The two credentials are complementary rather than tiered: CrowdSec refuses the machine token on {v1_decisions}, so both must be present for the whole tab.', { crowdsec_machine_id: tmHtml(`<code>CROWDSEC_MACHINE_ID</code>`), crowdsec_machine_password: tmHtml(`<code>CROWDSEC_MACHINE_PASSWORD</code>`), v1_decisions: tmHtml(`<code>/v1/decisions</code>`) })}`;

function _atkCardSources(d) {
    if (!d.alertsOk) {
        return _atkBlindCard({
            key: 'sources', accent: 'var(--red)', ic: 'ph-fill ph-crosshair', title: t('Attacking sources'),
            state: t('needs a watcher login'), sub: `${th('sources are only listed on {v1_alerts}', { v1_alerts: tmHtml(`<b>/v1/alerts</b>`) })}`,
            note: `${th('A bouncer API key reads {v1_decisions} and nothing else. {ATK_MACHINE_NOTE}', { v1_decisions: tmHtml(`<code>/v1/decisions</code>`), ATK_MACHINE_NOTE: tmHtml(ATK_MACHINE_NOTE) })}`,
            go: ATK_NEEDS_MACHINE, goLabel: tc('button', 'settings'), goTip: t('Open Settings, System Monitoring, CrowdSec')
        });
    }
    if (!d.retained) {
        return _atkCalmCard('sources', 'var(--red)', 'ph-fill ph-crosshair', t('Attacking sources'), false,
            t('nobody tripped a scenario'),
            th('The alert read succeeded and came back empty, which is not the same as being unable to read it. {atkOwnNote}', { atkOwnNote: _atkOwnNote(d.own) }),
            _atkOwnFlag(d.own));
    }
    if (!d.alerts.length) {
        return _atkFilteredCard('sources', 'var(--red)', 'ph-fill ph-crosshair', t('Attacking sources'), false, d.retained);
    }
    const byIp = new Map();
    d.alerts.forEach(a => {
        if (!a.ip) return;
        let e = byIp.get(a.ip);
        if (!e) { e = { ip: a.ip, n: 0, ev: 0, handled: false, sim: false, cc: a.cc, last: 0, scen: new Set() }; byIp.set(a.ip, e); }
        e.n++; e.ev += a.events; e.handled = e.handled || a.handled; e.sim = e.sim || a.simulated;
        e.last = Math.max(e.last, a.start); e.scen.add(a.scenario);
    });
    const srcs = Array.from(byIp.values()).sort((a, b) => (b.ev - a.ev) || (b.n - a.n));
    const known = d.lapiOk;
    const banned = known ? srcs.filter(s => s.handled) : srcs;
    const loose = known ? srcs.filter(s => !s.handled) : [];
    const back = loose.filter(s => s.n > 1);
    const once = loose.filter(s => s.n === 1);
    const repeat = srcs.filter(s => s.n > 1);
    const sim = srcs.filter(s => s.sim);
    const label = s => ({ h: s.ip, k: !known ? 'info' : (s.handled ? 'up' : (s.sim ? 'idle' : (s.n > 1 ? 'down' : 'warn'))),
        s: !known ? t('ban state unknown') : (s.handled ? t('banned') : (s.sim ? t('simulated, nothing was enforced') : t('no active ban'))),
        r: [[t('Scenario'), Array.from(s.scen).map(_scenShort).slice(0, 3).join(', ')], [t('Activity'), [_lgCount('events', s.ev), _lgCount('alerts', s.n)].join(', ')],
            [tc('label', 'Country'), s.cc], [t('Last seen'), _sdAgo(s.last)]].filter(x => x[1]) });
    const top = srcs[0];
    const ccs = new Set(srcs.map(s => s.cc).filter(Boolean));
    return _atkCard({
        key: 'sources', accent: 'var(--red)', ic: 'ph-fill ph-crosshair', title: t('Attacking sources'),
        health: back.length ? 'down' : (loose.length ? 'warn' : ''),
        total: _sdNum(srcs.length),
        flags: !known
            ? _atkOk(t('ban state unknown'), 'ph-bold ph-info')
            : loose.length
            ? _atkFlag({ cls: back.length ? 'd-bad' : 'd-warn', ic: 'ph-bold ph-lock-open', n: loose.length, label: tc('label', 'loose'),
                go: _atkSpec({ outcome: 'loose' }),
                tip: tn('{loose_count} source tripped a scenario and holds no active decision right now. Usually an expired ban rather than a miss', '{loose_count} sources tripped a scenario and hold no active decision right now. Usually an expired ban rather than a miss', loose.length, { loose_count: _sdNum(loose.length) })
                + (sim.length ? '. ' + tn('{count} of them was simulated, so CrowdSec enforced nothing by design', '{count} of them were simulated, so CrowdSec enforced nothing by design', sim.length, { count: _sdNum(sim.length) }) : '') })
              + _atkFlag({ cls: 'd-off', ic: 'ph-bold ph-prohibit', n: banned.length, label: tc('label', 'banned'),
                go: _atkSpec({ outcome: 'banned' }),
                tip: tn('{banned_count} source holds an active ban raised by your own scenarios. Nothing to do about it', '{banned_count} sources hold an active ban raised by your own scenarios. Nothing to do about these', banned.length, { banned_count: _sdNum(banned.length) }) })
            : _atkOk(t('every source banned')),
        sub: _atkSub(top ? thn('worst {b} {ev} event', 'worst {b} {ev} events', top.ev, { b: tmHtml(`<b>${_esc(top.ip)}</b>`), ev: _sdNum(top.ev) }) : th('no sources'),
            ccs.size ? thn('{count} country', '{count} countries', ccs.size, { count: _sdNum(ccs.size) }) : ''),
        body: _atkStrip([
            { cls: 'sig-cell-err', n: back.length, at: i => label(back[i]) },
            { cls: 'sig-cell-warn', n: once.length, at: i => label(once[i]) },
            { cls: '', n: banned.length, at: i => label(banned[i]) }
        ], tn('{srcs_count} source, {loose_count} with no active ban', '{srcs_count} sources, {loose_count} with no active ban', srcs.length, { srcs_count: _sdNum(srcs.length), loose_count: _sdNum(loose.length) }),
            { noun: 'sources', empty: t('no sources') }),
        foot: _atkProv({ ic: 'ph-bold ph-repeat', n: repeat.length, label: tc('label', 'repeat'), go: '',
                tip: tn('{repeat_count} source tripped a scenario more than once, so it came back after the first ban', '{repeat_count} sources tripped a scenario more than once, so they came back after the first ban', repeat.length, { repeat_count: _sdNum(repeat.length) }) })
            + _atkProv({ ic: 'ph-bold ph-arrow-elbow-down-right', n: srcs.length - repeat.length, label: tc('label', 'one-shot'), go: '',
                tip: t('Seen exactly once. Mostly opportunistic scanners walking the whole address space') })
            + (sim.length ? _atkProv({ ic: 'ph-bold ph-eye-slash', n: sim.length, label: tc('label', 'simulated'), cls: 'sig-prov-warn',
                go: _atkSpec({ outcome: 'sim' }),
                tip: t('These alerts ran in simulation mode. CrowdSec saw them and enforced nothing') }) : ''),
        go: loose.length ? _atkSpec({ outcome: 'loose' }) : '', goLabel: tc('button', 'loose'),
        goTip: t('Show only alerts whose source holds no active ban')
    });
}

function _atkCardNetworks(d) {
    if (!d.alertsOk) {
        return _atkBlindCard({
            key: 'networks', accent: 'var(--purple)', ic: 'ph-fill ph-globe-hemisphere-west', title: t('Networks'),
            state: t('needs a watcher login'), sub: `${th('AS names ride on {alert_source}', { alert_source: tmHtml(`<b>alert.source</b>`) })}`,
            note: `${th('Decisions carry no enrichment at all. Everything on a bouncer key comes from the seven fields {v1_decisions} returns: {value}, {type}, {scope}, {origin}, {scenario}, {duration}, {id}. No country, no ASN, no events, no time. {ATK_MACHINE_NOTE}', { v1_decisions: tmHtml(`<code>/v1/decisions</code>`), value: tmHtml(`<code>value</code>`), type: tmHtml(`<code>type</code>`), scope: tmHtml(`<code>scope</code>`), origin: tmHtml(`<code>origin</code>`), scenario: tmHtml(`<code>scenario</code>`), duration: tmHtml(`<code>duration</code>`), id: tmHtml(`<code>id</code>`), ATK_MACHINE_NOTE: tmHtml(ATK_MACHINE_NOTE) })}`,
            go: ATK_NEEDS_MACHINE, goLabel: tc('button', 'settings'), goTip: t('Open Settings, System Monitoring, CrowdSec')
        });
    }
    if (!d.retained) {
        return _atkCalmCard('networks', 'var(--purple)', 'ph-fill ph-globe-hemisphere-west', tc('title', 'Networks'), false,
            t('no network reached a scenario'),
            `${th('Networks are counted from {source_as_name} on alerts. With no alerts there is nothing to attribute, even though addresses may still be blocked preventively.', { source_as_name: tmHtml(`<code>source.as_name</code>`) })}`,
            _atkOwnFlag(d.own));
    }
    if (!d.asnOn) {
        return _atkBlindCard({
            key: 'networks', accent: 'var(--purple)', ic: 'ph-fill ph-globe-hemisphere-west', title: t('Networks'),
            state: t('not enriched'), sub: `${th('this agent reports {ip} only', { ip: tmHtml(`<b>ip</b>`) })}`,
            note: `${th('CrowdSec resolves the AS and country itself, in the {crowdsecurity_geoip_enrich} parser on the machine that raised the alert. The LAPI never computes them, it stores whatever the agent sent. Install that parser on the reporting machine and these alerts start carrying {as_name}, {as_number} and {cn}.', { crowdsecurity_geoip_enrich: tmHtml(`<code>crowdsecurity/geoip-enrich</code>`), as_name: tmHtml(`<code>as_name</code>`), as_number: tmHtml(`<code>as_number</code>`), cn: tmHtml(`<code>cn</code>`) })}`,
            go: 'clear=all', goLabel: t('clear filters'), goTip: t('Remove every filter and look at the whole retained window')
        });
    }
    if (!d.alerts.length) {
        return _atkFilteredCard('networks', 'var(--purple)', 'ph-fill ph-globe-hemisphere-west', tc('title', 'Networks'), false, d.retained);
    }
    const list = _atkRank(d.alerts, a => a.asNum, { weight: a => a.events, kind: a => a.cc || '' });
    const nameOf = e => (e.rows[0].asName || ('AS' + e.key));
    const rb = _atkRankBody(list, {
        noun: 'networks', unitN: 'alerts',
        label: nameOf,
        kindLabel: e => 'AS' + e.key,
        glyph: e => _flagEmoji(e.rows[0].cc),
        go: e => _atkSpec({ asn: e.key }),
        tipName: e => nameOf(e) + ' (AS' + e.key + ')'
    });
    const withAs = d.alerts.filter(a => a.asNum).length;
    const ranges = new Set(d.alerts.map(a => a.range).filter(Boolean));
    return _atkCard({
        key: 'networks', accent: 'var(--purple)', ic: 'ph-fill ph-globe-hemisphere-west', title: t('Networks'),
        total: _sdNum(list.length),
        flags: _atkFlag({ cls: 'd-off', ic: 'ph-bold ph-tree-structure', n: ranges.size, label: tc('label', 'ranges'), tag: 'span',
            phrase: b => thn('{n} range', '{n} ranges', ranges.size, { n: b }),
            tip: tn('{size} distinct source range, from source.range. A subnet with several sources is usually one operator, not several', '{size} distinct source ranges, from source.range. A subnet with several sources is usually one operator, not several', ranges.size, { size: _sdNum(ranges.size) }) }),
        sub: _atkSub(list.length ? thn('worst {b} {n} alert', 'worst {b} {n} alerts', list[0].n, { b: tmHtml(`<b>${_esc(nameOf(list[0]))}</b>`), n: _sdNum(list[0].n) }) : th('no networks'),
            thn('{withAs} of {alerts_count} alert carries an AS', '{withAs} of {alerts_count} alerts carry an AS', d.alerts.length, { withAs: _sdNum(withAs), alerts_count: _sdNum(d.alerts.length) })),
        body: rb.body, tail: rb.tail
    });
}

function _atkCardScenarios(d) {
    if (!d.alertsOk) {
        return _atkBlindCard({
            key: 'scenarios', wide: true, accent: 'var(--orange)', ic: 'ph-fill ph-lightning', title: t('Scenarios'),
            state: t('needs a watcher login'), sub: th('the decision scenario is not the same question'),
            note: `${th('Ranking {v1_decisions} by scenario puts the community blocklist first on every instance and tells you what the blocklist contains rather than what attacked this host. Alerts carry the real triggering scenario plus {events_count}, so this card ranks those instead. {ATK_MACHINE_NOTE}', { v1_decisions: tmHtml(`<code>/v1/decisions</code>`), events_count: tmHtml(`<code>events_count</code>`), ATK_MACHINE_NOTE: tmHtml(ATK_MACHINE_NOTE) })}`,
            go: ATK_NEEDS_MACHINE, goLabel: tc('button', 'settings'), goTip: t('Open Settings, System Monitoring, CrowdSec')
        });
    }
    if (!d.retained) {
        return _atkCard({
            key: 'scenarios', cls: 'lg-wide', accent: 'var(--orange)', ic: 'ph-fill ph-lightning', title: t('Scenarios'),
            total: '0', flags: _atkOk(t('nothing tripped')) + _atkOwnFlag(d.own),
            sub: _atkSub(th('no local scenario has fired in the retained window')),
            body: `<p class="lg-note">${d.own ? _esc(_atkOwnNote(d.own)) + ' ' + th('Everything else in force came from a subscribed list rather than from something this host saw.') : th('Every ban in force came from a subscribed list, not from something this host saw. That is the normal resting state of a homelab behind CrowdSec.')}</p>`
        });
    }
    if (!d.alerts.length) {
        return _atkFilteredCard('scenarios', 'var(--orange)', 'ph-fill ph-lightning', tc('title', 'Scenarios'), true, d.retained);
    }
    const list = _atkRank(d.alerts, a => a.scenario, { weight: a => a.events });
    const leaky = list.filter(e => e.rows[0].capacity > 0);
    const evTotal = d.alerts.reduce((a, x) => a + x.events, 0);
    const rb = _atkRankBody(list, {
        noun: 'scenarios', unitN: 'alerts',
        label: e => _scenShort(e.key),
        kindLabel: e => {
            const c = e.rows[0];
            return c.capacity > 0 ? t('leaky {capacity}/{leakspeed}', { capacity: c.capacity, leakspeed: c.leakspeed }) : tc('label', 'trigger');
        },
        glyph: e => e.rows[0].capacity > 0 ? '<i class="ph-bold ph-drop-half-bottom"></i>' : '<i class="ph-bold ph-lightning"></i>',
        go: e => _atkSpec({ scenario: e.key }),
        tipName: e => (e.rows[0].capacity > 0
            ? t('{scenario} - leaky bucket, capacity {capacity}, leaks every {leakspeed}',
                { scenario: e.key, capacity: e.rows[0].capacity, leakspeed: e.rows[0].leakspeed })
            : t('{scenario} - trigger bucket, fires on the first matching event, so capacity and leakspeed say nothing here',
                { scenario: e.key }))
    });
    return _atkCard({
        key: 'scenarios', cls: 'lg-wide', accent: 'var(--orange)', ic: 'ph-fill ph-lightning', title: t('Scenarios'),
        total: _lgSplitUnit(b => thn('{n} alert', '{n} alerts', d.alerts.length, { n: b }), _sdNum(d.alerts.length), 'lg-unit'),
        flags: _atkFlag({ cls: 'd-off', ic: 'ph-bold ph-drop-half-bottom', n: leaky.length, label: tc('label', 'leaky'), tag: 'span',
                tip: t('Leaky buckets have capacity above 0, so they need sustained pressure to fire. A slow prober trickling under the leak rate never trips one') })
            + _atkFlag({ cls: 'd-off', ic: 'ph-bold ph-lightning', n: list.length - leaky.length, label: tc('label', 'trigger'), tag: 'span',
                tip: t('Trigger buckets have capacity 0 and fire on the first matching event. Capacity and leakspeed carry no meaning for these') }),
        sub: _atkSub(`${th('worst {b}', { b: tmHtml(`<b>${_esc(_scenShort(list[0].key))}</b>`) })}`, thn('{evTotal} event rolled up', '{evTotal} events rolled up', evTotal, { evTotal: _sdNum(evTotal) })),
        body: rb.body, tail: rb.tail
    });
}

function _atkKnownRoute(name) {
    return name && findRoutes({ name, protocol: 'http' }).length ? String(name) : '';
}

function _atkCardRoutes(d) {
    const key = 'routes';
    const accent = 'var(--purple)';
    const ic = 'ph-fill ph-arrows-split';
    const title = t('Targeted routes');
    if (!d.alertsOk) {
        return _atkBlindCard({
            key: key, wide: true, accent: accent, ic: ic, title: title,
            state: t('needs a watcher login'), sub: `${th('routers live in {alert_meta}', { alert_meta: tmHtml(`<b>alert.meta[]</b>`) })}`,
            note: `${th('CrowdSec writes {traefik_router_name} and {target_fqdn} into an alert only when they are listed in its context file. They name the router and the host an attacker went through. {ATK_MACHINE_NOTE}', { traefik_router_name: tmHtml(`<code>traefik_router_name</code>`), target_fqdn: tmHtml(`<code>target_fqdn</code>`), ATK_MACHINE_NOTE: tmHtml(ATK_MACHINE_NOTE) })}`,
            go: ATK_NEEDS_MACHINE, goLabel: tc('button', 'settings'), goTip: t('Open Settings, System Monitoring, CrowdSec')
        });
    }
    if (!d.retained) {
        return _atkCalmCard(key, accent, ic, title, true, t('nothing was aimed at'),
            `${th('Routers come from alert-level {meta}. No scenario fired, so nothing wrote one.', { meta: tmHtml(`<code>meta[]</code>`) })}`,
            _atkOwnFlag(d.own));
    }
    if (!d.alerts.length) {
        return _atkFilteredCard(key, accent, ic, title, true, d.retained);
    }
    if (!d.alerts.some(a => a.routers.length || a.hosts.length)) {
        return _atkCalmCard(key, accent, ic, title, true, t('no router in the evidence'),
            `${th('Add {traefik_router_name} and {target_fqdn} to your CrowdSec context file and they appear here, naming the route each attack came through.', { traefik_router_name: tmHtml(`<code>traefik_router_name</code>`), target_fqdn: tmHtml(`<code>target_fqdn</code>`) })}`, '');
    }
    const list = _atkRank(d.alerts, a => a.routers, { weight: a => a.events, kind: a => a.hosts[0] || '' });
    const hosts = _atkRank(d.alerts, a => a.hosts, { weight: a => a.events });
    const withR = d.alerts.filter(a => a.routers.length).length;
    const rb = _atkRankBody(list, {
        noun: 'routers', unitN: 'hits',
        label: e => String(e.key).split('@')[0],
        kindLabel: e => Array.from(e.kinds.keys())[0] || '',
        glyph: e => _atkKnownRoute(e.key)
            ? '<i class="ph-bold ph-arrows-split"></i>'
            : '<i class="ph-bold ph-question"></i>',
        go: e => _atkSpec({ router: e.key }),
        tipName: e => _atkKnownRoute(e.key) ? e.key : t('{key}, no route of that name here', { key: e.key })
    });
    return _atkCard({
        key: key, cls: 'lg-wide', accent: accent, ic: ic, title: title,
        total: _lgSplitUnit(b => thn('{n} router', '{n} routers', list.length, { n: b }), _sdNum(list.length), 'lg-unit'),
        flags: hosts.slice(0, 3).map(h => _atkFlag({
            cls: 'd-blue', ic: 'ph-bold ph-globe', n: h.n, label: h.key,
            go: _atkSpec({ host: h.key }), tip: tn('{n} alert named {key}. Click to filter the evidence below', '{n} alerts named {key}. Click to filter the evidence below', h.n, { n: _sdNum(h.n), key: h.key })
        })).join(''),
        sub: _atkSub(list.length ? `${th('most wanted {b}', { b: tmHtml(`<b>${_esc(String(list[0].key).split('@')[0])}</b>`) })}` : th('no routers'),
            thn('{withR} of {alerts_count} alert names a router', '{withR} of {alerts_count} alerts name a router', d.alerts.length, { withR: _sdNum(withR), alerts_count: _sdNum(d.alerts.length) })),
        body: rb.body, tail: rb.tail
    });
}

function _atkCardTargets(d) {
    const key = 'targets';
    const accent = 'var(--accent)';
    const ic = 'ph-fill ph-target';
    if (!d.alertsOk) {
        return _atkBlindCard({
            key: key, wide: true, accent: accent, ic: ic, title: t('Targeted paths'),
            state: t('needs a watcher login'), sub: `${th('paths live in {alert_meta}', { alert_meta: tmHtml(`<b>alert.meta[]</b>`) })}`,
            note: `${th('The alert-level {meta} array carries {target_uri}, {method}, {status} and {user_agent}, already deduplicated by the scenario. It is the only place this tab can learn what an attacker was going after. {ATK_MACHINE_NOTE}', { meta: tmHtml(`<code>meta[]</code>`), target_uri: tmHtml(`<code>target_uri</code>`), method: tmHtml(`<code>method</code>`), status: tmHtml(`<code>status</code>`), user_agent: tmHtml(`<code>user_agent</code>`), ATK_MACHINE_NOTE: tmHtml(ATK_MACHINE_NOTE) })}`,
            go: ATK_NEEDS_MACHINE, goLabel: tc('button', 'settings'), goTip: t('Open Settings, System Monitoring, CrowdSec')
        });
    }
    if (!d.retained) {
        return _atkCalmCard(key, accent, ic, t('Targeted paths'), true, t('nothing was aimed at'),
            `${th('Paths come from alert-level {meta}. No scenario fired, so nothing wrote one. This is a quiet host, not a host that cannot see.', { meta: tmHtml(`<code>meta[]</code>`) })}`,
            _atkOwnFlag(d.own));
    }
    if (!d.alerts.length) {
        return _atkFilteredCard(key, accent, ic, t('Targeted paths'), true, d.retained);
    }
    const httpOn = d.alerts.some(a => a.uris.length);
    const sshOn = d.alerts.some(a => a.users.length);
    if (httpOn) {
        const list = _atkRank(d.alerts, a => a.uris, { weight: a => a.events, kind: a => a.verbs.join('/') });
        const verbs = _atkRank(d.alerts, a => a.verbs, {});
        const withUri = d.alerts.filter(a => a.uris.length).length;
        const rb = _atkRankBody(list, {
            noun: 'paths', unitN: 'hits',
            label: e => e.key,
            kindLabel: e => Array.from(e.kinds.keys())[0] || '',
            glyph: () => '<i class="ph-bold ph-file-dashed"></i>',
            go: e => _atkSpec({ uri: e.key }),
            tipName: e => e.key
        });
        return _atkCard({
            key: key, cls: 'lg-wide', accent: accent, ic: ic, title: t('Targeted paths'),
            total: _lgSplitUnit(b => thn('{n} path', '{n} paths', list.length, { n: b }), _sdNum(list.length), 'lg-unit'),
            flags: verbs.slice(0, 3).map(v => _atkFlag({
                cls: v.key === 'GET' ? 'd-off' : 'd-blue', ic: 'ph-bold ph-arrow-bend-right-up', n: v.n, label: v.key,
                go: _atkSpec({ verb: v.key }), tip: tn('{n} alert used {key}. Click to filter the evidence below', '{n} alerts used {key}. Click to filter the evidence below', v.n, { n: _sdNum(v.n), key: v.key })
            })).join(''),
            sub: _atkSub(list.length ? `${th('most wanted {b}', { b: tmHtml(`<b>${_esc(list[0].key)}</b>`) })}` : th('no paths'),
                thn('{withUri} of {alerts_count} alert carries a path', '{withUri} of {alerts_count} alerts carry a path', d.alerts.length, { withUri: _sdNum(withUri), alerts_count: _sdNum(d.alerts.length) })),
            body: rb.body, tail: rb.tail
        });
    }
    if (sshOn) {
        const list = _atkRank(d.alerts, a => a.users, { weight: a => a.events });
        const withU = d.alerts.filter(a => a.users.length).length;
        const rb = _atkRankBody(list, {
            noun: 'accounts', unitN: 'hits',
            label: e => e.key, kindLabel: () => 'ssh',
            glyph: () => '<i class="ph-bold ph-user-focus"></i>',
            go: e => _atkSpec({ user: e.key }),
            tipName: e => t('login attempts against {key}', { key: e.key })
        });
        return _atkCard({
            key: key, cls: 'lg-wide', accent: accent, ic: 'ph-fill ph-user-focus', title: t('Targeted accounts'),
            total: _lgSplitUnit(b => thn('{n} account', '{n} accounts', list.length, { n: b }), _sdNum(list.length), 'lg-unit'),
            flags: _atkOk(t('no HTTP scenario fired'), 'ph-bold ph-info'),
            sub: _atkSub(list.length ? `${th('most wanted {b}', { b: tmHtml(`<b>${_esc(list[0].key)}</b>`) })}` : th('no accounts'),
                thn('{withU} of {alerts_count} alert names an account', '{withU} of {alerts_count} alerts name an account', d.alerts.length, { withU: _sdNum(withU), alerts_count: _sdNum(d.alerts.length) })),
            body: rb.body,
            tail: `${rb.tail}<p class="lg-note">${th('SSH buckets carry {target_user} where HTTP buckets carry {target_uri}. This card follows whichever the host actually produces.', { target_user: tmHtml(`<code>target_user</code>`), target_uri: tmHtml(`<code>target_uri</code>`) })}</p>`
        });
    }
    return _atkBlindCard({
        key: key, wide: true, accent: accent, ic: ic, title: t('Targeted paths'),
        state: t('no meta reported'), sub: `${th('no alert carries {target_uri} or {target_user}', { target_uri: tmHtml(`<b>target_uri</b>`), target_user: tmHtml(`<b>target_user</b>`) })}`,
        note: `${th('Alert-level {meta} is written by the scenario on the machine that raised the alert. It is absent on {cscli} alerts and on community blocklist pulls, so a host whose only alerts came from those sources has nothing to rank here.', { meta: tmHtml(`<code>meta[]</code>`), cscli: tmHtml(`<code>cscli</code>`) })}`,
        go: 'clear=all', goLabel: t('clear filters'), goTip: t('Remove every filter and look at the whole retained window')
    });
}

function _atkCardAgents(d) {
    if (!d.alertsOk) {
        return _atkBlindCard({
            key: 'agents', accent: 'var(--teal)', ic: 'ph-fill ph-robot', title: t('Tooling'),
            state: t('needs a watcher login'), sub: `${th('user agents live in {alert_meta}', { alert_meta: tmHtml(`<b>alert.meta[]</b>`) })}`,
            note: `${th('Same source as the paths card: alert-level {meta}, reachable only with machine credentials. {ATK_MACHINE_NOTE}', { meta: tmHtml(`<code>meta[]</code>`), ATK_MACHINE_NOTE: tmHtml(ATK_MACHINE_NOTE) })}`,
            go: ATK_NEEDS_MACHINE, goLabel: tc('button', 'settings'), goTip: t('Open Settings, System Monitoring, CrowdSec')
        });
    }
    if (!d.retained) {
        return _atkCalmCard('agents', 'var(--teal)', 'ph-fill ph-robot', tc('title', 'Tooling'), false, t('no tool announced itself'),
            `${th('User agents come from the same {meta} as the paths. Nothing got far enough to leave one.', { meta: tmHtml(`<code>meta[]</code>`) })}`,
            _atkOwnFlag(d.own));
    }
    if (!d.alerts.length) {
        return _atkFilteredCard('agents', 'var(--teal)', 'ph-fill ph-robot', tc('title', 'Tooling'), false, d.retained);
    }
    if (!d.alerts.some(a => a.uas.length)) {
        const httpFired = d.alerts.some(a => a.uris.length || a.verbs.length || a.codes.length);
        return _atkBlindCard({
            key: 'agents', accent: 'var(--teal)', ic: 'ph-fill ph-robot', title: t('Tooling'),
            state: httpFired ? t('not logged') : t('HTTP only'),
            sub: httpFired ? th('the access log carries no user agent') : th('no HTTP scenario fired here'),
            note: httpFired
                ? `${th('HTTP scenarios did fire and their paths, methods and status codes came through, so only the {user_agent} key is missing. Traefik drops request headers from its access log unless you keep them, so CrowdSec never sees one. Add {user_agent_keep} under {accesslog_fields_headers} in the static config, then restart Traefik.', { user_agent: tmHtml(`<code>user_agent</code>`), user_agent_keep: tmHtml(`<code>User-Agent: keep</code>`), accesslog_fields_headers: tmHtml(`<code>accessLog.fields.headers.names</code>`) })}`
                : `${th('The {user_agent} meta key is written by HTTP scenarios. SSH buckets such as {crowdsecurity_ssh_bf} share none of the HTTP keys, so this card stays out of the way rather than rendering an empty list.', { user_agent: tmHtml(`<code>user_agent</code>`), crowdsecurity_ssh_bf: tmHtml(`<code>crowdsecurity/ssh-bf</code>`) })}`,
            go: 'clear=all', goLabel: t('clear filters'), goTip: t('Remove every filter and look at the whole retained window')
        });
    }
    const list = _atkRank(d.alerts, a => a.uas.map(_uaShort), { weight: a => a.events });
    const withUa = d.alerts.filter(a => a.uas.length).length;
    const isBot = k => !/^Chrome|^Headless|^Firefox|^Safari|^Edg|^Mozilla/.test(k);
    const bots = list.filter(e => isBot(e.key));
    const rb = _atkRankBody(list, {
        noun: 'agents', unitN: 'hits',
        label: e => e.key,
        kindLabel: e => isBot(e.key) ? t('tool') : t('browser string'),
        glyph: e => isBot(e.key) ? '<i class="ph-bold ph-terminal-window"></i>' : '<i class="ph-bold ph-browser"></i>',
        go: e => _atkSpec({ agent: e.key }),
        tipName: e => (e.rows[0] && e.rows[0].uas[0]) || e.key
    });
    return _atkCard({
        key: 'agents', accent: 'var(--teal)', ic: 'ph-fill ph-robot', title: t('Tooling'),
        total: _sdNum(list.length),
        flags: _atkFlag({ cls: 'd-off', ic: 'ph-bold ph-terminal-window', n: bots.length, label: tc('label', 'tools'), tag: 'span',
            phrase: b => thn('{n} tool', '{n} tools', bots.length, { n: b }),
            tip: tn('{bots_count} agent names a tool outright. The rest are copied browser strings, which tells you the operator bothered to lie', '{bots_count} agents name a tool outright. The rest are copied browser strings, which tells you the operator bothered to lie', bots.length, { bots_count: _sdNum(bots.length) }) }),
        sub: _atkSub(list.length ? `${th('worst {b}', { b: tmHtml(`<b>${_esc(list[0].key)}</b>`) })}` : th('no agents'),
            thn('{withUa} of {alerts_count} alert carries one', '{withUa} of {alerts_count} alerts carry one', d.alerts.length, { withUa: _sdNum(withUa), alerts_count: _sdNum(d.alerts.length) })),
        body: rb.body, tail: rb.tail
    });
}

function _atkCardBans(d) {
    if (!d.lapiOk) {
        return _atkBlindCard({
            key: 'bans', accent: 'var(--green)', ic: 'ph-fill ph-shield-check', title: t('Bans in force'),
            state: t('LAPI unreachable'), sub: `${th('nothing was read from {v1_decisions}', { v1_decisions: tmHtml(`<b>/v1/decisions</b>`) })}`,
            note: th('This card reports the read failure instead of the zero it would otherwise invent. {decErr}', { decErr: d.decErr || '' }),
            go: 'cfg=lapi', goLabel: tc('button', 'settings'), goTip: t('Check the LAPI URL and the bouncer key in Settings')
        });
    }
    const sum = d.decSum;
    const origins = sum.origins;
    const nOrigin = k => Number(origins[k]) || 0;
    const total = sum.total;
    const own = sum.own;
    const subscribed = sum.subscribed;
    const local = nOrigin('crowdsec');
    const hand = Math.max(0, own - local);
    const cscli = nOrigin('cscli') + nOrigin('manual');
    const otherNames = Object.keys(origins).filter(k => k !== 'crowdsec' && !ATK_BY_HAND[k] && !ATK_SUBSCRIBED[k] && nOrigin(k) > 0);
    const otherOwn = otherNames.reduce((a, k) => a + nOrigin(k), 0);
    const capi = nOrigin('capi');
    const lists = nOrigin('lists');
    const bans = Number(sum.types.ban) || 0;
    const captcha = Number(sum.types.captcha) || 0;
    const wide = sum.wide;
    const rows = sum.rows;
    const lab = x => ({ h: x.value, k: x.type === 'ban' ? 'down' : 'warn', s: x.type,
        r: [[t('Source'), x.origin || t('unknown')], [t('Scenario'), _scenShort(x.scenario)], [t('Time left'), x.duration], [t('Scope'), x.scope !== 'Ip' ? x.scope : '']].filter(y => y[1]) });
    return _atkCard({
        key: 'bans', accent: d.stale ? 'var(--yellow)' : 'var(--green)',
        ic: d.stale ? 'ph-fill ph-clock-countdown' : 'ph-fill ph-shield-check',
        title: d.stale ? t('Bans in force (stale)') : t('Bans in force'),
        note: d.stale ? _esc(d.stale) : undefined,
        total: _sdNum(total),
        flags: _atkFlag({ cls: 'd-off', ic: 'ph-bold ph-prohibit', n: bans, label: tc('label', 'ban'),
                go: _atkSpec({ type: 'ban' }), tip: t('Show only ban decisions in the decisions view') })
            + (captcha ? _atkFlag({ cls: 'd-warn', ic: 'ph-bold ph-puzzle-piece', n: captcha, label: tc('label', 'captcha'),
                go: _atkSpec({ type: 'captcha' }), tip: t('Show only captcha decisions') }) : ''),
        sub: _atkSub(thn('{n} from this host', '{n} from this host', own, { n: tmHtml(`<b>${_sdNum(own)}</b>`) }), thn('{count} subscribed', '{count} subscribed', subscribed, { count: _sdNum(subscribed) })),
        body: _atkStrip([
            { cls: 'sig-cell-warn', n: hand, at: i => (i < rows.length ? lab(rows[i]) : t('added by hand')) },
            { cls: 'atk-cell-own', n: local, at: () => t('raised by your own scenarios') },
            { cls: 'sig-cell-idle', n: subscribed, at: () => t('subscribed from a blocklist') }
        ], tn('{total} decision, {own} from this host', '{total} decisions, {own} from this host', total, { total: _sdNum(total), own: _sdNum(own) }),
            { noun: 'decisions', empty: t('nothing blocked') }),
        foot: _atkProv({ ic: 'ph-bold ph-crosshair', n: local, label: 'crowdsec', go: _atkSpec({ origin: 'crowdsec' }),
                tip: t('Raised by your own scenarios. These are the only decisions that prove something reached this host') })
            + _atkProv({ ic: 'ph-bold ph-terminal', n: cscli, label: t('by hand'), cls: 'sig-prov-warn', go: _atkSpec({ origin: 'byhand' }),
                tip: t('Added by hand, from this UI or from the CLI. CrowdSec labels these cscli or manual depending on its version') })
            + _atkProv({ ic: 'ph-bold ph-users-three', n: capi, label: 'CAPI', go: _atkSpec({ origin: 'capi' }),
                tip: t('Pulled from the central API community blocklist. Preventive, not evidence of an attack on you') })
            + _atkProv({ ic: 'ph-bold ph-list-bullets', n: lists, label: tc('label', 'lists'), go: _atkSpec({ origin: 'lists' }),
                tip: t('Pulled from a subscribed third party blocklist') })
            + (otherOwn ? _atkProv({ ic: 'ph-bold ph-dots-three-circle', n: otherOwn, label: tc('label', 'other'), go: '',
                tip: t('Origins outside the four CrowdSec uses today: {map}. Counted as yours, because only CAPI and lists are subscriptions', { map: tmList(otherNames.map(k => k || tc('label', 'blank'))) }) }) : '')
            + (wide ? _atkProv({ ic: 'ph-bold ph-selection-all', n: wide, label: tc('label', 'wide'), go: '',
                tip: tn('{wide} decision is Range or Country scoped, so it covers far more addresses than one row suggests. The loose and banned split above matches on the exact address, so a source covered only by one of these reads as loose', '{wide} decisions are Range or Country scoped, so they cover far more addresses than one row suggests. The loose and banned split above matches on the exact address, so a source covered only by one of these reads as loose', wide, { wide: _sdNum(wide) }) }) : ''),
        go: 'view=decisions', goLabel: tc('button', 'decisions'), goTip: t('Open the decisions view, the secondary table behind the alert stream')
    });
}

function _atkDownPanel(d) {
    return `<section class="sig-ep"><div class="sig-ep-head"><i class="ph-fill ph-plugs sig-ep-headic d-bad"></i><span class="sc-sec-label">${th('Nothing was read')}</span><span class="sc-sec-rule"></span></div><div class="atk-empty"><i class="ph-fill ph-warning-octagon"></i><div class="atk-empty-t">${th('The LAPI did not answer')}</div><p class="lg-note">${th('Neither {v1_decisions} nor {v1_alerts} responded, so there are no cards to draw. A grid of zeroes would be an invention. {decErr}', { v1_decisions: tmHtml(`<code>/v1/decisions</code>`), v1_alerts: tmHtml(`<code>/v1/alerts</code>`), decErr: d.decErr || '' })}</p><div class="atk-empty-do">${_atkFlag({ cls: 'd-blue', ic: 'ph-bold ph-gear', n: '', label: t('check the LAPI url and key'), go: 'cfg=lapi', tip: t('Open Settings, System Monitoring, CrowdSec') })}${_atkFlag({ cls: 'd-blue', ic: 'ph-bold ph-arrows-clockwise', n: '', label: t('read again'), go: 'reload=1', tip: t('Refetch both endpoints') })}</div></div></section>`;
}

function _atkVerdict(d, sel) {
    let health = 'up', ic = 'ph-fill ph-shield-check', txt = t('Surface held');
    const items = [];
    if (!d.lapiOk && !d.alertsOk) {
        health = 'down'; ic = 'ph-fill ph-warning-octagon'; txt = t('LAPI unreachable');
        items.push(_atkFlag({ cls: 'd-bad', ic: 'ph-bold ph-plugs', n: '', label: t('nothing was read'),
            tip: d.decErr || t('Both the decisions and the alerts read failed') }));
        items.push(_atkFlag({ cls: 'd-blue', ic: 'ph-bold ph-gear', n: '', label: t('check LAPI url'), go: 'cfg=lapi', tip: t('Open Settings, System Monitoring, CrowdSec') }));
    } else if (!d.lapiOk) {
        health = 'warn'; ic = 'ph-fill ph-warning-circle'; txt = t('Attacks visible, bans are not');
        items.push(_atkFlag({ cls: 'd-warn', ic: 'ph-bold ph-key', n: '', label: t('no decisions read'),
            tip: t('{decErr} A bouncer API key is the only credential CrowdSec accepts on /v1/decisions, and the loose versus banned split needs it', { decErr: d.decErr || t('The decisions read failed.') }) }));
        items.push(_atkFlag({ cls: 'd-on', ic: 'ph-bold ph-crosshair', n: d.alerts.length, label: t('alerts readable'),
            phrase: b => thn('{n} alert readable', '{n} alerts readable', d.alerts.length, { n: b }),
            go: 'clear=all', tip: t('The machine login works, so every attack card above is live') }));
        items.push(_atkFlag({ cls: 'd-blue', ic: 'ph-bold ph-gear', n: '', label: t('add a bouncer key'), go: 'cfg=lapi',
            tip: t('Set CROWDSEC_API_KEY so the tab can read active decisions') }));
    } else if (!d.alertsOk) {
        health = 'warn'; ic = 'ph-fill ph-warning-circle'; txt = t('Bans visible, attacks are not');
        items.push(_atkFlag({ cls: 'd-warn', ic: 'ph-bold ph-key', n: '',
            label: d.altStatus ? t('/v1/alerts returns {altStatus}', { altStatus: d.altStatus }) : t('alerts not readable'),
            tip: t('{altErr} That is a permission boundary, not an absence of attacks', { altErr: d.altErr || t('A bouncer API key cannot read alerts.') }) }));
        items.push(_atkFlag({ cls: 'd-on', ic: 'ph-bold ph-shield-check', n: d.decTotal, label: t('bans in force'),
            phrase: b => thn('{n} ban in force', '{n} bans in force', d.decTotal, { n: b }),
            go: 'view=decisions', tip: t('The decisions view works on a bouncer key alone') }));
        items.push(_atkFlag({ cls: 'd-blue', ic: 'ph-bold ph-gear', n: '', label: t('add machine login'), go: ATK_NEEDS_MACHINE,
            tip: t('Set CROWDSEC_MACHINE_ID and CROWDSEC_MACHINE_PASSWORD') }));
    } else if (!d.retained) {
        ic = 'ph-fill ph-moon-stars'; txt = t('Nothing tripped a scenario');
        items.push(_atkFlag({ cls: 'd-on', ic: 'ph-bold ph-shield-check', n: d.decTotal, label: t('bans standing'),
            phrase: b => thn('{n} ban standing', '{n} bans standing', d.decTotal, { n: b }),
            go: 'view=decisions', tip: d.own
                ? tn('{own} of them was raised here rather than subscribed, but no alert in the retained window explains it', '{own} of them were raised here rather than subscribed, but no alert in the retained window explains them', d.own, { own: _sdNum(d.own) })
                : t('All of them subscribed, none earned by an attack on this host') }));
        items.push(d.own
            ? _atkOwnFlag(d.own)
            : `<span class="sig-mono">${th('no local detection in the retained window')}</span>`);
    } else if (!d.alerts.length) {
        ic = 'ph-fill ph-funnel'; txt = t('Nothing matches');
        items.push('<span class="sig-mono">' + thn('0 of {n} retained alert matches every filter at once', '0 of {n} retained alerts match every filter at once', d.retained, { n: _sdNum(d.retained) }) + '</span>');
        items.push(_atkFlag({ cls: 'd-blue', ic: 'ph-bold ph-x', n: '', label: t('clear filters'), go: 'clear=all',
            tip: t('Remove every filter and the search box') }));
    } else {
        const loose = sel.sources - sel.banned;
        const ev = d.alerts.reduce((a, x) => a + x.events, 0);
        if (loose > 0) { health = 'warn'; ic = 'ph-fill ph-warning-circle'; txt = t('Actively probed'); }
        items.push(_atkFlag({ cls: 'd-off', ic: 'ph-bold ph-crosshair', n: sel.sources, label: tc('label', 'sources'), go: 'clear=all',
            phrase: b => thn('{n} source', '{n} sources', sel.sources, { n: b }),
            tip: tn('{sources} distinct address tripped at least one scenario in the retained window', '{sources} distinct addresses tripped at least one scenario in the retained window', sel.sources, { sources: _sdNum(sel.sources) }) }));
        items.push(_atkFlag({ cls: 'd-off', ic: 'ph-bold ph-lightning', n: sel.scenarios, label: tc('label', 'scenarios'), tag: 'span',
            phrase: b => thn('{n} scenario', '{n} scenarios', sel.scenarios, { n: b }),
            tip: t('Distinct scenarios that fired') }));
        items.push(_atkFlag({ cls: 'd-off', ic: 'ph-bold ph-pulse', n: ev, label: tc('label', 'events'), tag: 'span',
            phrase: b => thn('{n} event', '{n} events', ev, { n: b }),
            tip: t('Sum of events_count, the raw log lines that rolled up into these alerts. Always larger than the alert count') }));
        if (d.capped) {
            items.push(_atkFlag({ cls: 'd-warn', ic: 'ph-bold ph-funnel', n: d.limit, label: t('alert cap reached'), tag: 'span',
                tip: t('CrowdSec returned as many alerts as the cap allows, so older ones are not counted here. Raise CROWDSEC_ALERT_LIMIT, or the alert limit in Settings, to see further back') }));
        }
        if (loose > 0) {
            items.push(_atkFlag({ cls: 'd-warn', ic: 'ph-bold ph-lock-open', n: loose, label: t('no active ban'),
                phrase: b => thn('{n} source with no active ban', '{n} sources with no active ban', loose, { n: b }),
                go: _atkSpec({ outcome: 'loose' }),
                tip: t('These sources tripped a scenario and hold no decision now. Usually an expired ban rather than a miss') }));
        } else {
            items.push(`<span class="sig-mono">${sel.sim ? th('every source that tripped a scenario is banned') : th('every source that tripped a scenario is banned, no scenario is in simulation mode')}</span>`);
        }
        if (sel.sim) {
            items.push(_atkFlag({ cls: 'd-warn', ic: 'ph-bold ph-eye-slash', n: sel.sim, label: tc('label', 'simulated'),
                go: _atkSpec({ outcome: 'sim' }),
                tip: t('Simulation mode: CrowdSec matched the scenario and enforced nothing') }));
        }
    }
    return `<div class="sig-verdict" data-health="${health}"><i class="${ic} sig-verdict-ic"></i><span class="sig-verdict-txt">${_esc(txt)}</span><span class="sig-verdict-items">${items.join('')}</span><span class="sig-verdict-meta">${(d.span ? th('{span} of alerts', { span: _lgSpanTxt(d.span) }) + SD_SEP : '') + th('read {ago}', { ago: tmHtml(`<b id="atkAge">${_esc(_sdAgo(d.fetched))}</b>`) })}</span></div>`;
}

function _atkKeyRow(d, sel) {
    const facets = _atkActive();
    let html = `<span class="sig-key-lab">${thc('label', 'window')}</span>`;
    if (d.alertsOk) {
        html += `<span class="sig-key-item lg-static" title="${th('Alerts the LAPI still retains. CrowdSec prunes on its own schedule, so this is a retention window, not the start of activity')}"><i class="ph-bold ph-siren"></i>${thn('retained {b} alert', 'retained {b} alerts', d.retained, { b: tmHtml(`<b>${_sdNum(d.retained)}</b>`) })}</span>`;
        if (d.span) {
            html += `<span class="sig-key-item lg-static" title="${th('Oldest retained alert to newest, {atkStamp} to {atkStamp2}', { atkStamp: _atkStamp(d.oldest), atkStamp2: _atkStamp(d.newest) })}"><i class="ph-bold ph-clock-counter-clockwise"></i>${th('span{b}', { b: tmHtml(`<b>${_esc(_lgSpanTxt(d.span))}</b>`) })}</span>`;
        }
    } else {
        html += `<span class="sig-key-item sig-key-empty" title="${_esc(t('{altErr} Zero is not the same as none', { altErr: d.altErr || t('The alerts endpoint refused the read.') }))}"><i class="ph-bold ph-siren"></i>${th('retained{b}alerts', { b: tmHtml(`<b>?</b>`) })}</span>`;
    }
    html += d.lapiOk
        ? `<span class="sig-key-item lg-static" title="${th('Active decisions after expired rows are dropped. The cursor walk stops at 200 pages of 1000, so 200,000 is the undocumented ceiling')}"><i class="ph-bold ph-shield-check"></i>${thn('{n} ban', '{n} bans', d.decTotal, { n: tmHtml(`<b>${_sdNum(d.decTotal)}</b>`) })}</span>`
        : `<span class="sig-key-item sig-key-empty" title="${th('The decisions read failed. Zero would be an invention, so this says nothing instead')}"><i class="ph-bold ph-shield-check"></i><b>?</b>${thc('label', 'bans')}</span>`;
    if (facets.length || _atkQuery) {
        html += `<span class="sig-key-lab">${thc('label', 'filters')}</span>`;
        facets.forEach(k => {
            const v = _atkFacet[k];
            const alertOnly = !!ATK_ALERT_ONLY[k];
            const decOnly = !!ATK_DEC_ONLY[k];
            const ignored = (_atkView === 'decisions' && alertOnly) || (_atkView === 'alerts' && decOnly);
            const hit = sel.facetHits[k] || 0;
            const tip = ignored
                ? (alertOnly ? t('{k} = {v}. This filter only applies to alerts and is ignored in this view. Click to clear', { k, v })
                   : t('{k} = {v}. This filter only applies to decisions and is ignored in this view. Click to clear', { k, v }))
                : hit
                ? tn('{k} = {v}, {hit} match. Click to clear', '{k} = {v}, {hit} matches. Click to clear', hit, { k, v, hit: _sdNum(hit) })
                : t('{k} = {v}, nothing matches this. Click to clear', { k, v });
            html += `<button type="button" class="sig-key-item ${hit && !ignored ? 'sig-key-on' : 'sig-key-empty'}" data-atk="${_esc(_atkSpec({ [k]: v }))}" title="${_esc(tip)}"><i class="ph-bold ph-funnel"></i>${_esc(k)}<b>${_esc(_atkClip(v, 24))}</b></button>`;
        });
        if (_atkQuery) {
            html += `<span class="sig-key-item sig-key-on lg-static" title="${th('Free text search over address, scenario, AS name, message, machine, paths, agents and accounts')}"><i class="ph-bold ph-magnifying-glass"></i><b>${_esc(_atkClip(_atkQuery, 24))}</b></span>`;
        }
        html += `<button type="button" class="sig-key-item" data-atk="clear=all" title="${th('Clear every filter and the search box')}"><i class="ph-bold ph-x"></i>${thc('button', 'clear')}</button>`;
    }
    if (_atkView === 'decisions') {
        html += `<span class="sig-key-lab">${thc('label', 'showing')}</span><span class="sig-key-item sig-key-on lg-static" title="${th('The feed below is listing active decisions rather than the alerts that caused them')}"><i class="ph-bold ph-shield-check"></i>${th('bans in force')}</span><button type="button" class="sig-key-item" data-atk="view=alerts" title="${th('Go back to the attack evidence, the primary view')}"><i class="ph-bold ph-crosshair"></i>${th('back to alerts')}</button>`;
    }
    const scoped = facets.length || _atkQuery;
    const scopeTxt = scoped
        ? tn('{alerts_count} of {retained} retained alert', '{alerts_count} of {retained} retained alerts', d.retained, { alerts_count: _sdNum(sel.alerts.length), retained: _sdNum(d.retained) })
        : t('local detections only');
    const scopeTip = d.alertsOk
        ? tn('Every card above summarizes the {retained} alert the LAPI still retains, not every attack this host has ever seen. The oldest alert here is the edge of retention, not the start of activity, and CrowdSec does not report how many it pruned. Subscribed blocklist rows are left out on purpose because they describe the internet rather than your host.', 'Every card above summarizes the {retained} alerts the LAPI still retains, not every attack this host has ever seen. The oldest alert here is the edge of retention, not the start of activity, and CrowdSec does not report how many it pruned. Subscribed blocklist rows are left out on purpose because they describe the internet rather than your host.', d.retained, { retained: _sdNum(d.retained) })
            + ' ' + (scoped ? tn('{count} of them matches every filter on this row at once. Click to drop the filters.', '{count} of them match every filter on this row at once. Click to drop the filters.', sel.alerts.length, { count: _sdNum(sel.alerts.length) }) : tn('Click to see the {count} subscribed ban that was excluded.', 'Click to see the {count} subscribed bans that were excluded.', sel.subscribed, { count: _sdNum(sel.subscribed) }))
        : t('Only decisions were read. The alert stream is the source of every scenario, path, network and agent on this tab, and a bouncer key cannot see it.');
    html += (d.alertsOk && d.lapiOk)
        ? '<button type="button" class="sig-key-scope" data-atk="'
            + _esc(scoped ? 'clear=all' : _atkSpec({ view: 'decisions', origin: 'subscribed' }))
            + '" title="' + _esc(scopeTip) + '"><i class="ph-bold ph-funnel-simple"></i>' + _esc(scopeTxt) + '</button>'
        : `<span class="sig-key-scope lg-static" title="${_esc(d.alertsOk
                ? t('Active decisions were not readable, so nothing here can say whether an attacking source is still banned.')
                : scopeTip)}"><i class="ph-bold ph-eye-slash"></i>${d.alertsOk ? th('alerts only') : th('decisions only')}</span>`;
    return '<div class="sig-key" id="csKey">' + html + '</div>';
}

function _atkRuntime(d) {
    const f = [];
    const on = (ok, ic, txt, tip) => '<span class="sig-f ' + (ok ? 'sig-f-on' : 'sig-f-off') + '" title="' + _esc(tip) + '">'
        + '<i class="' + ic + '"></i>' + _esc(txt) + '</span>';
    f.push(on(d.lapiOk, 'ph-bold ph-key', d.lapiOk ? t('bouncer key') : t('no decisions read'),
        t('Reads /v1/decisions. CrowdSec rejects the machine token on that endpoint, so this key is not optional even when a watcher login exists')));
    f.push(on(d.alertsOk, 'ph-bold ph-identification-card', d.alertsOk ? t('machine login') : t('no machine login'),
        t('Reads /v1/alerts, the only source of scenarios, paths, networks and agents on this tab. The token lives one hour')));
    f.push(on(d.enrich, 'ph-bold ph-globe-hemisphere-west', d.enrich ? 'geoip-enrich' : t('no {parser}', { parser: 'geoip-enrich' }),
        t('The crowdsecurity/geoip-enrich parser on the reporting machine fills source.cn, source.as_name and the coordinates. The LAPI never computes them, it stores what the agent sent')));
    f.push(on(d.httpOn, 'ph-bold ph-target', d.httpOn ? t('HTTP meta') : t('no HTTP meta'),
        t('Alert meta[] carries target_uri, method, status and user_agent only for HTTP buckets')));
    f.push(on(d.sshOn, 'ph-bold ph-user-focus', d.sshOn ? t('SSH meta') : t('no SSH meta'),
        t('SSH buckets carry target_user instead, and share none of the HTTP keys')));
    f.push(on(d.hostGeo, 'ph-bold ph-map-pin', d.hostGeo ? t('host GeoIP DB') : t('crowdsec coordinates'),
        d.hostGeo
            ? t('These alerts carry no country, so the map below was resolved by the host MaxMind database instead. Only alert sources are looked up, never the blocklist')
            : t('Countries below come straight from the alert, resolved by CrowdSec. No address is sent to the host GeoIP database')));
    return '<div class="sig-runtime" id="csRuntime">' + f.join('') + '</div>';
}

function _atkGeoPanel(alerts) {
    const counts = _csCountryCounts(alerts);
    if (!Object.keys(counts).length) return { html: '', counts: counts };
    return { html: _geoPanelHtml('csGeo', counts, _atkFacet.cc, 'clearCsCountryFilter()'), counts: counts };
}

function _atkAlertRow(a) {
    const open = _atkOpen === a.uuid;
    const drawn = Math.min(a.events, ATK_EV_CAP);
    const cellLab = i => ({ h: a.ip, k: a.simulated ? 'idle' : ((a.handled || !a.known) ? 'info' : 'warn'), s: t('Event {n} of {events}', { n: _sdNum(i + 1), events: _sdNum(a.events) }), r: [[t('Scenario'), _scenShort(a.scenario)]] });
    const strip = _atkStrip([{ cls: (a.handled || !a.known) ? '' : (a.simulated ? 'sig-cell-idle' : 'sig-cell-warn'), n: drawn, at: cellLab }],
        _lgCount('events', a.events), { noun: 'events', cap: ATK_ROW_CELL_CAP, cls: 'sig-strip-xs' });
    const target = a.uris.length
        ? (a.verbs.join('/') + ' ' + a.uris.join(' '))
        : (a.users.length ? t('accounts {names}', { names: a.users.join(' ') }) : t('no target meta reported'));
    const sub = [target, a.uas.length ? _uaShort(a.uas[0]) : t('no agent'),
        t('{start} to {end}', { start: _atkHhmm(a.start), end: _atkHhmm(a.stop) }),
        a.capacity > 0 ? t('leaky {capacity}/{leakspeed}', { capacity: a.capacity, leakspeed: a.leakspeed }) : tc('label', 'trigger')].join(' · ');
    let row = `<div class="sig-ep-row" role="button" tabindex="0"${a.handled || !a.known ? '' : a.simulated ? ' data-health="idle"' : ' data-health="warn"'} data-atk="${_esc(_atkSpec({ open: a.uuid }))}" title="${_esc(a.message || (a.ip + ' ' + a.scenario))}"><span class="sig-ep-id"><span class="sig-ep-name">${_esc(a.ip || t('unknown'))}</span><span class="sig-idle-txt">${_esc(_scenShort(a.scenario))}</span></span><span class="sig-ep-addr">${a.cc ? _flagEmoji(a.cc) + ' ' + _esc(a.cc) : `<span class="sig-idle-txt">${th('no geo')}</span>`}${a.asName ? SD_SEP + _esc(_atkClip(a.asName, 16)) : ''}</span><span class="sig-ep-strip">${strip}</span><span class="sig-ep-n">${_sdNum(a.events)}</span><span class="sig-ep-flags">${!a.known ? _atkFlag({ tag: 'span', cls: 'd-off', ic: 'ph-bold ph-question', n: '', label: tc('label', 'unknown'), words: false,
                tip: t('The decisions read failed, so whether this source is banned cannot be answered') }) : a.handled ? _atkFlag({ tag: 'span', cls: 'd-off', ic: 'ph-bold ph-prohibit', n: '', label: tc('label', 'banned'), words: false,
                tip: t('This source holds an active ban raised by your own scenarios. Nothing to do about it') }) : a.simulated ? _atkFlag({ tag: 'span', cls: 'd-warn', ic: 'ph-bold ph-eye-slash', n: '', label: tc('label', 'simulated'), words: false,
                    tip: t('Simulation mode: CrowdSec matched this scenario and enforced nothing') }) : _atkFlag({ tag: 'span', cls: 'd-warn', ic: 'ph-bold ph-lock-open', n: '', label: tc('label', 'loose'), words: false,
                    tip: t('No active decision for this source right now. The ban has probably expired') })}${!a.handled && a.ip ? `<button type="button" class="sig-flag d-off atk-ban" data-atk="${_esc(_atkSpec({ ban: a.ip }))}" title="${th('Ban this source. Opens the decision form with the address filled in, the type and duration stay yours to pick')}"><i class="ph-bold ph-gavel"></i></button>` : ''}<span class="sig-idle-txt">${_esc(a.start ? _sdAgo(a.start) : t('no time'))}</span></span><span class="sig-ep-sub">${_esc(sub)}</span><span class="sig-ep-kind">${_esc(_scenShort(a.scenario) + ' · ' + (a.uris[0] || a.users[0] || '-'))}</span></div>`;
    if (open) row += _atkAlertOpen(a);
    return row;
}

function _atkAlertOpen(a) {
    const kv = [];
    const push = (k, v) => kv.push('<span class="atk-k">' + _esc(k) + '</span><span class="atk-v">' + v + '</span>');
    const none = t => '<span class="atk-none">' + _esc(t) + '</span>';
    push(tc('label', 'source'), _atkFlag({ cls: 'd-blue', ic: 'ph-bold ph-crosshair', n: '', label: a.ip || tc('label', 'unknown'),
            go: _atkSpec({ ip: a.ip }), tip: t('Filter the evidence to this address') })
        + ' <span class="atk-none">' + _esc((a.range ? t('{scope} scope, in {range}, {kind}', { scope: a.scope, range: a.range, kind: (LG_IP_GLYPH[classifyIp(a.ip)] || LG_IP_GLYPH.unknown)[2] }) : t('{scope} scope, {kind}', { scope: a.scope, kind: (LG_IP_GLYPH[classifyIp(a.ip)] || LG_IP_GLYPH.unknown)[2] }))) + '</span>');
    push(tc('label', 'network'), a.asName
        ? _atkFlag({ cls: 'd-mw', ic: 'ph-bold ph-tree-structure', n: '', label: t('{asName} (AS{asNum})', { asName: a.asName, asNum: a.asNum }),
            go: _atkSpec({ asn: a.asNum }), tip: t('Filter the evidence to this network') })
        : none(t('not reported by the agent that raised this alert')));
    push(tc('label', 'country'), a.cc
        ? _flagEmoji(a.cc) + ' ' + _esc(_csCountryName(a.cc))
            + (a.cn ? '' : ` <span class="atk-none">${th('resolved by the host GeoIP database, the alert itself carries no country')}</span>`)
            + (a.lat != null ? ' <span class="atk-none">' + _esc(t('{lat}, {lon} - CrowdSec coordinates, often a country centroid rather than a city', { lat: a.lat, lon: a.lon })) + '</span>' : '')
        : none(t('geoip-enrich not installed on the reporting machine')));
    push(tc('label', 'scenario'), _atkFlag({ cls: 'd-warn', ic: 'ph-bold ph-lightning', n: '', label: a.scenario,
            go: _atkSpec({ scenario: a.scenario }), tip: t('Filter the evidence to this scenario') })
        + (a.version ? ' <span class="atk-none">v' + _esc(a.version) + '</span>' : ''));
    push(tc('label', 'bucket'), a.capacity > 0
        ? `${_esc(t('leaky, capacity {capacity}, leaks every {leakspeed}', { capacity: a.capacity, leakspeed: a.leakspeed }))} <span class="atk-none">${th('sustained pressure was needed to fire this')}</span>`
        : `${th('trigger {capacity_0_fires}', { capacity_0_fires: tmHtml(`<span class="atk-none">${th('capacity 0, fires on the first matching event, so capacity and leakspeed say nothing here')}</span>`) })}`);
    push(tc('label', 'events'), `${_sdNum(a.events)} <span class="atk-none">${th('events_count is the bucket counter and is normally larger than the sampled events array the LAPI returns')}</span>`);
    push(tc('label', 'window'), _esc(t('{atkStamp} to {atkStamp2}', { atkStamp: _atkStamp(a.start), atkStamp2: _atkStamp(a.stop) }))
        + ' <span class="atk-none">' + _esc(_lgSpanTxt(Math.max(0, a.stop - a.start))) + '</span>');
    if (a.routers.length) {
        const known = a.routers.map(rn => _atkKnownRoute(rn)).filter(Boolean);
        push(tc('label', 'router'), a.routers.map(rn => _atkFlag({ cls: 'd-blue', ic: 'ph-bold ph-arrows-split', n: '', label: String(rn).split('@')[0],
                go: _atkSpec({ router: rn }), tip: t('Filter the evidence to this router') })).join(' ')
            + known.map(rn => ` <button type="button" class="route-deep-chip" onclick="openRoute({name:${_jsArg(rn)},protocol:'http'})" title="${th('Open this route')}"><i class="ph-bold ph-arrow-square-out"></i>${thc('button', 'open')}</button>`).join(''));
    }
    if (a.hosts.length) {
        push(tc('label', 'host'), a.hosts.map(h => _atkFlag({ cls: 'd-off', ic: 'ph-bold ph-globe', n: '', label: h,
            go: _atkSpec({ host: h }), tip: t('Filter the evidence to this host') })).join(' '));
    }
    if (a.uris.length) {
        push(tc('label', 'paths'), a.uris.map(u => _atkFlag({ cls: 'd-blue', ic: 'ph-bold ph-file-dashed', n: '', label: u,
            go: _atkSpec({ uri: u }), tip: t('Filter the evidence to this path') })).join(' '));
        push(tc('label', 'verbs'), (a.verbs.length
                ? a.verbs.map(v => _atkFlag({ cls: 'd-off', ic: 'ph-bold ph-arrow-bend-right-up', n: '', label: v,
                    go: _atkSpec({ verb: v }), tip: t('Filter the evidence to this verb') })).join(' ')
                : none(t('no method in meta[]')))
            + (a.codes.length ? ' <span class="atk-none">' + th('status {codes}', { codes: a.codes.join(' ') }) + '</span>' : ''));
    } else if (a.users.length) {
        push(tc('label', 'accounts'), `${_esc(a.users.join(', '))} <span class="atk-none">${th('target_user, the SSH counterpart of target_uri')}</span>`);
    } else {
        push(tc('label', 'target'), none(t('this alert carries no meta[]. cscli and blocklist alerts never do')));
    }
    push(tc('label', 'agent'), a.uas.length
        ? _atkFlag({ cls: 'd-on', ic: 'ph-bold ph-robot', n: '', label: _uaShort(a.uas[0]),
            go: _atkSpec({ agent: _uaShort(a.uas[0]) }), tip: a.uas[0] })
            + ' <span class="atk-none">' + _esc(a.uas[0]) + '</span>'
        : none(t('no {field} in {meta}', { field: 'user_agent', meta: 'meta[]' })));
    const banAct = (!a.handled && a.ip)
        ? ' ' + _atkFlag({ cls: 'd-bad', ic: 'ph-bold ph-gavel', n: '', label: t('ban {ip}', { ip: a.ip }),
            go: _atkSpec({ ban: a.ip }), tip: t('Open the decision form with this address filled in. Type, duration and reason stay yours to pick') })
        : '';
    push(tc('label', 'outcome'), !a.known
        ? none(t('the decisions read failed, so the ban state of this source is not knowable right now')) + banAct
        : a.handled
        ? _atkFlag({ cls: 'd-off', ic: 'ph-bold ph-prohibit', n: '', label: t('active ban on {ip}', { ip: a.ip }),
            go: _atkSpec({ view: 'decisions', ip: a.ip }), tip: t('Jump to the decisions view filtered to this source') })
        : (a.simulated
            ? _atkFlag({ cls: 'd-warn', ic: 'ph-bold ph-eye-slash', n: '', label: t('simulated, nothing enforced'),
                go: _atkSpec({ outcome: 'sim' }), tip: t('Show every simulated alert') })
            : _atkFlag({ cls: 'd-warn', ic: 'ph-bold ph-lock-open', n: '', label: t('no active decision'),
                go: _atkSpec({ outcome: 'loose' }), tip: t('Show every alert whose source is currently unbanned') })) + banAct);
    push(t('reported by'), _esc(a.machine || t('unknown')) + ` <span class="atk-none">${thc('label', 'alert')} ` + _esc(a.uuid) + '</span>');
    return '<div class="atk-open">' + kv.join('') + '</div>';
}

function _atkDecisionRow(x) {
    return `<div class="sig-ep-row" role="button" tabindex="0"${x.own ? x.origin !== 'crowdsec' ? ' data-health="warn"' : '' : ' data-health="idle"'} data-atk="${_esc(_atkSpec({ ip: x.value }))}" title="${_esc((x.duration ? t('{target} - {type} from {origin}, {duration} remaining. The duration counts down live and is not the value originally requested', { target: x.value, type: x.type, origin: x.origin || t('unknown'), duration: x.duration })
                  : t('{target} - {type} from {origin}', { target: x.value, type: x.type, origin: x.origin || t('unknown') })))}"><span class="sig-ep-id"><span class="sig-ep-name">${_esc(x.value)}</span><span class="sig-idle-txt">${_esc(x.scope)}</span></span><span class="sig-ep-addr">${_esc(_atkClip(_scenShort(x.scenario), 34))}</span><span class="sig-ep-n sig-ep-n0">${_esc(x.duration || '-')}</span><span class="sig-ep-flags">${_atkFlag({ tag: 'span', cls: x.type === 'ban' ? 'd-bad' : (x.type === 'captcha' ? 'd-warn' : 'd-off'),
            ic: x.type === 'ban' ? 'ph-bold ph-prohibit' : (x.type === 'captcha' ? 'ph-bold ph-puzzle-piece' : 'ph-bold ph-check'),
            n: '', label: x.type, words: false, tip: t('{type} decision, origin {origin}', { type: x.type, origin: x.origin || t('unknown') }) })}${x.id ? `<button type="button" class="sig-flag d-off atk-unban" data-atk="${_esc(_atkSpec({ unban: x.id }))}" title="${th('Remove this decision. DELETE /v1/decisions needs the machine token, a bouncer key is refused')}"><i class="ph-bold ph-trash"></i></button>` : ''}</span><span class="sig-ep-sub">${_esc([t('{origin} origin', { origin: x.origin || t('unknown') }), x.scenario || t('no scenario')]
                .concat(x.duration ? [t('{duration} remaining', { duration: x.duration })] : [], x.scope !== 'Ip' ? [t('{scope} scope, one row covering many addresses', { scope: x.scope })] : []).join(' · '))}</span><span class="sig-ep-kind">${_esc((x.origin || t('unknown')) + ' ' + (x.duration || ''))}</span></div>`;
}

function _atkPager(page, pages, total, from, to, noun) {
    return `<div class="atk-page"><button type="button" class="atk-pg" data-atk="${_esc(_atkSpec({ page: Math.max(1, page - 1) }))}"${page <= 1 ? ' disabled' : ''}><i class="ph-bold ph-caret-left"></i>${thc('button', 'newer')}</button><span>${noun === 'decisions'
        ? thn('{from}-{to} of {total} decision', '{from}-{to} of {total} decisions', total, { from: _sdNum(from), to: _sdNum(to), total: _sdNum(total) })
        : thn('{from}-{to} of {total} alert', '{from}-{to} of {total} alerts', total, { from: _sdNum(from), to: _sdNum(to), total: _sdNum(total) })}</span><button type="button" class="atk-pg" data-atk="${_esc(_atkSpec({ page: Math.min(pages, page + 1) }))}"${page >= pages ? ' disabled' : ''}>${thc('button', 'older')}<i class="ph-bold ph-caret-right"></i></button><span class="lg-static" title="${th('Rendered a page at a time, so a busy instance never builds tens of thousands of rows at once')}">${th('page {page} of {pages}', { page: tmHtml(page), pages: tmHtml(_sdNum(pages)) })}</span></div>`;
}

function _atkFeed(d, sel) {
    const alertsN = sel.alerts.length;
    const decN = sel.decTotal === null ? 0 : sel.decTotal;
    const isAlerts = _atkView === 'alerts';
    const altBlind = !d.alertsOk;
    const decBlind = !d.lapiOk;
    const alertsTxt = altBlind ? '?' : _sdNum(alertsN);
    const decTxt = decBlind ? '?' : (sel.decTotal === null ? '...' : _sdNum(decN));
    const altTip = t('{altErr} Zero is not the same as none', { altErr: d.altErr || t('A bouncer API key cannot read alerts.') });
    const decTip = t('{decErr} Zero would be an invention, so this says nothing instead', { decErr: d.decErr || t('The decisions read failed.') });
    const headBlind = isAlerts ? altBlind : decBlind;
    const head = `<div class="sig-ep-head"><i class="${isAlerts ? 'ph-fill ph-crosshair' : 'ph-fill ph-shield-check'} sig-ep-headic"></i><span class="sc-sec-label">${isAlerts ? th('Attack evidence') : th('Bans in force')}</span><span class="d-n"${headBlind ? ' title="' + _esc(isAlerts ? altTip : decTip) + '"' : ''}>${isAlerts ? alertsTxt : decTxt}</span><span class="sc-sec-rule"></span>${isAlerts ? `<button type="button" class="atk-switch" data-atk="view=decisions" title="${_esc(decBlind ? decTip : t('The resulting bans. Secondary view: decisions are what CrowdSec did, alerts are what happened'))}"><i class="ph-bold ph-shield-check"></i>${th('bans in force {b}', { b: tmHtml(`<b>${decTxt}</b>`) })}<i class="ph-bold ph-arrow-right"></i></button>` : `<button type="button" class="atk-switch" data-atk="view=alerts" title="${_esc(altBlind ? altTip : t('Back to the alert stream, the primary view'))}"><i class="ph-bold ph-arrow-left"></i><i class="ph-bold ph-crosshair"></i>${th('attack evidence {b}', { b: tmHtml(`<b>${alertsTxt}</b>`) })}</button>`}</div>`;

    if (isAlerts && !d.alertsOk) {
        const body = `<div class="atk-empty"><i class="ph-fill ph-key"></i><div class="atk-empty-t">${th('Not permitted to read alerts')}</div><p class="lg-note">${th('The LAPI refused {v1_alerts}{value}. A bouncer API key reads decisions only, and CrowdSec refuses the machine token on the decisions endpoint in return, so a full picture needs both credentials. The scenario, path, network and tooling cards above are not empty, they are not readable.{value2}', { v1_alerts: tmHtml(`<code>/v1/alerts</code>`), value: tmHtml(d.altStatus ? ` ${th('with {http}', { http: tmHtml(`<b>HTTP ${_esc(d.altStatus)}</b>`) })}` : ''), value2: tmHtml(d.altErr ? '<br><br><code>' + _esc(d.altErr) + '</code>' : '') })}</p><div class="atk-empty-do">${_atkFlag({ cls: 'd-blue', ic: 'ph-bold ph-gear', n: '', label: t('add machine credentials'), go: ATK_NEEDS_MACHINE,
                tip: t('Set CROWDSEC_MACHINE_ID and CROWDSEC_MACHINE_PASSWORD') })}${_atkFlag({ cls: 'd-on', ic: 'ph-bold ph-shield-check', n: '', label: tn('see the {decN} ban that does work', 'see the {decN} bans that do work', decN, { decN: _sdNum(decN) }),
                go: 'view=decisions', tip: t('The decisions view runs on the bouncer key alone') })}</div></div>`;
        return '<section class="sig-ep atk-feed">' + head + body + '</section>';
    }

    if (!isAlerts && !d.lapiOk) {
        const body = `<div class="atk-empty"><i class="ph-fill ph-key"></i><div class="atk-empty-t">${th('Decisions were not read')}</div><p class="lg-note">${th('Nothing came back from {v1_decisions}, so this list is unknown rather than empty. CrowdSec accepts only a bouncer API key on that endpoint and refuses the machine token there.{value}', { v1_decisions: tmHtml(`<code>/v1/decisions</code>`), value: tmHtml(d.decErr ? '<br><br><code>' + _esc(d.decErr) + '</code>' : '') })}</p><div class="atk-empty-do">${_atkFlag({ cls: 'd-blue', ic: 'ph-bold ph-gear', n: '', label: t('check the LAPI url and key'), go: 'cfg=lapi',
                tip: t('Open Settings, System Monitoring, CrowdSec') })}${d.alertsOk ? _atkFlag({ cls: 'd-on', ic: 'ph-bold ph-crosshair', n: '', label: t('back to the alert stream'), go: 'view=alerts',
                tip: t('Alerts are readable with the machine login') }) : ''}</div></div>`;
        return '<section class="sig-ep atk-feed">' + head + body + '</section>';
    }

    if (!isAlerts && sel.decLoading) {
        const body = `<div class="atk-empty"><i class="ph-light ph-spinner-gap animate-spin"></i><div class="atk-empty-t">${th('Reading decisions')}</div><p class="lg-note">${th('The decisions view is paged on the server, so only the rows on screen travel to the browser.')}</p></div>`;
        return '<section class="sig-ep atk-feed">' + head + body + '</section>';
    }
    if (!isAlerts && sel.decError) {
        const body = `<div class="atk-empty"><i class="ph-fill ph-plugs"></i><div class="atk-empty-t">${th('Decisions could not be read')}</div><p class="lg-note"><code>${_esc(sel.decError)}</code></p><div class="atk-empty-do">${_atkFlag({ cls: 'd-blue', ic: 'ph-bold ph-arrows-clockwise', n: '', label: t('read again'), go: 'reload=1', tip: t('Refetch') })}</div></div>`;
        return '<section class="sig-ep atk-feed">' + head + body + '</section>';
    }
    const rows = isAlerts ? sel.alerts : sel.decisions;
    if (!rows.length) {
        const filtered = _atkActive().length || _atkQuery;
        const body = `<div class="atk-empty"><i class="${filtered ? 'ph-fill ph-funnel' : 'ph-fill ph-moon-stars'}"></i><div class="atk-empty-t">${filtered ? th('Nothing matches') : isAlerts ? th('No one has tripped a scenario') : th('Nothing is blocked')}</div><p class="lg-note">${filtered ? th('Every filter on the window row is applied together. Drop one and the rest stay.') : isAlerts ? th('No local scenario fired inside the retained window. Bans still standing all came from subscribed lists, which describe the internet rather than this host.') : th('No decision is active. Either nothing was ever banned, or every ban has expired.')}</p>${filtered ? '<div class="atk-empty-do">'
                    + _atkFlag({ cls: 'd-blue', ic: 'ph-bold ph-x', n: '', label: t('clear filters'), go: 'clear=all', tip: t('Remove every filter and the search box') })
                    + (isAlerts ? '' : _atkFlag({ cls: 'd-blue', ic: 'ph-bold ph-crosshair', n: '', label: t('back to alerts'), go: 'view=alerts', tip: t('The primary view') }))
                    + '</div>' : ''}</div>`;
        return '<section class="sig-ep atk-feed">' + head + body + '</section>';
    }
    const pages = isAlerts ? Math.max(1, Math.ceil(rows.length / ATK_FEED_PAGE)) : sel.decPages;
    const page = isAlerts ? Math.min(_atkPage, pages) : sel.decPage;
    const from = (page - 1) * (isAlerts ? ATK_FEED_PAGE : sel.decPer);
    const slice = isAlerts ? rows.slice(from, from + ATK_FEED_PAGE) : rows;
    const totalRows = isAlerts ? rows.length : sel.decTotal;
    const body = '<div class="sig-ep-rows' + (isAlerts ? '' : ' atk-decs') + '">'
        + slice.map(e => (isAlerts ? _atkAlertRow(e) : _atkDecisionRow(e))).join('') + '</div>'
        + _atkPager(page, pages, totalRows, from + 1, from + slice.length, isAlerts ? 'alerts' : 'decisions');
    return '<section class="sig-ep atk-feed">' + head + body + '</section>';
}

function _atkSelect() {
    const q = _atkQuery.toLowerCase();
    const alerts = _csAlerts.filter(a => _atkMatchAlert(a, q));
    const spec = _csDecSpec();
    const need = _csLapiOk && _csDecNeeded(spec);
    const page = (need && _csDecPage && _csDecPage.key === spec.key) ? _csDecPage : null;
    if (need && !page && _csDecKey !== spec.key) _csDecFetch(spec);
    const ips = new Set(alerts.map(a => a.ip));
    const bannedIps = new Set(alerts.filter(a => a.handled).map(a => a.ip));
    const facetHits = {};
    const live = _atkActive();
    if (live.length) {
        const saved = {};
        live.forEach(k => { saved[k] = _atkFacet[k]; });
        live.forEach(k => {
            if (ATK_DEC_ONLY[k]) { facetHits[k] = page ? (Number(page.facet_totals[k]) || 0) : 0; return; }
            live.forEach(o => { _atkFacet[o] = (o === k) ? saved[o] : ''; });
            facetHits[k] = _csAlerts.filter(a => _atkMatchAlert(a, q)).length;
        });
        live.forEach(k => { _atkFacet[k] = saved[k]; });
    }
    const sum = _csDecSum || _csEmptyDec();
    return {
        alerts: alerts,
        decisions: page ? page.rows : [],
        decTotal: page ? page.total : (need ? null : sum.total),
        decPage: page ? page.page : 1, decPages: page ? page.pages : 1, decPer: page ? page.per : ATK_FEED_PAGE,
        decLoading: need && !page,
        decError: page ? page.error : '',
        sources: ips.size, banned: bannedIps.size,
        sim: alerts.filter(a => a.simulated).length,
        subscribed: sum.subscribed,
        scenarios: new Set(alerts.map(a => a.scenario)).size,
        facetHits: facetHits,
    };
}

function _atkAnyFilter() {
    return _atkActive().length > 0 || !!_atkQuery
        || !!(document.getElementById('csSearch') || {}).value;
}

function clearCsFilters() {
    _atkClearFacets();
    _atkQuery = '';
    const box = document.getElementById('csSearch');
    if (box) box.value = '';
    _atkPage = 1; _atkOpen = '';
    _csRender();
}

function _atkPaintClear() {
    const wrap = document.getElementById('csClearWrap');
    if (wrap) wrap.style.display = _atkAnyFilter() ? '' : 'none';
}

function _csRender() {
    const el = document.getElementById('csStats');
    if (!el || !_csConfigured) return;
    const sel = _atkSelect();
    const d = {
        lapiOk: _csLapiOk, alertsOk: _csAlertsOk, altStatus: _csAltStatus, altErr: _csAltErr, decErr: _csDecErr,
        capped: _csAltCapped, limit: _csAltLimit,
        stale: _csDecStale,
        alerts: sel.alerts, decSum: _csDecSum || _csEmptyDec(), decTotal: sel.decTotal === null ? (_csDecSum ? _csDecSum.total : 0) : sel.decTotal,
        span: _csSpan, fetched: _csFetched,
        retained: _csAlerts.length,
        own: _csDecSum ? _csDecSum.own : 0,
        oldest: _csAlerts.length ? _csAlerts[_csAlerts.length - 1].start : 0,
        newest: _csAlerts.length ? _csAlerts[0].start : 0,
        enrich: _csAlerts.some(a => a.cn || a.asName),
        asnOn: _csAlerts.some(a => a.asName || a.asNum),
        httpOn: _csAlerts.some(a => a.uris.length),
        sshOn: _csAlerts.some(a => a.users.length),
        hostGeo: _csHostGeo,
    };
    const compact = (typeof tmPref === 'function' && tmPref('compactStatCards')) ? ' sig-compact' : '';
    let inner = _atkVerdict(d, sel) + _atkKeyRow(d, sel);
    let geo = { html: '', counts: {} };
    if (!d.lapiOk && !d.alertsOk) {
        inner += _atkRuntime(d) + _atkDownPanel(d);
    } else {
        const cards = [
            _atkCardSources(d), _atkCardNetworks(d), _atkCardScenarios(d),
            _atkCardTargets(d), _atkCardRoutes(d), _atkCardAgents(d), _atkCardBans(d),
        ].join('');
        geo = _atkGeoPanel(_csAlerts.filter(a => _atkMatchAlert(a, _atkQuery.toLowerCase(), { cc: 1 })));
        inner += '<div class="sig-grid" id="csGrid">' + cards + '</div>'
            + _atkRuntime(d) + geo.html + _atkFeed(d, sel);
    }
    el.innerHTML = '<div class="sig-wrap' + compact + '" id="csStatsPanel">' + inner + '</div>';
    _atkPaintClear();
    if (geo.html) {
        renderGeoMap(document.getElementById('csGeoMap'), geo.counts, csGeo_click, _atkFacet.cc);
    }
    _atkBind();
    _atkTickAge();
}

function openCsBanModal(prefill) {
    closeOtherPanels('csBanModal');
    _openedHere('ban');
    document.getElementById('csBanIp').value       = typeof prefill === 'string' ? prefill : '';
    document.getElementById('csBanReason').value   = '';
    document.getElementById('csBanDuration').value = '24h';
    const errEl = document.getElementById('csBanError');
    if (errEl) errEl.style.display = 'none';
    _setCsBanType('ban');
    _csRenderBanRecent();
    document.getElementById('csBanModal').classList.add('open');
    document.getElementById('csBanBackdrop').classList.add('open');
    if (!setDetailDockOpen(true)) document.body.style.overflow = 'hidden';
    setTimeout(() => document.getElementById('csBanIp')?.focus(), 50);
}

function closeCsBanModal() {
    setDetailDockOpen(false);
    document.getElementById('csBanModal').classList.remove('open');
    document.getElementById('csBanBackdrop').classList.remove('open');
    document.body.style.overflow = '';
}

function _csRenderBanRecent() {
    const el = document.getElementById('csBanRecent');
    if (!el) return;
    const countEl = document.getElementById('csBanRecentCount');
    if (!_csLapiOk) {
        if (countEl) countEl.textContent = '';
        el.innerHTML = `<div class="text-center py-6 text-xs" style="color:var(--muted)">${th('Decisions are not readable right now - {v1_decisions} needs a bouncer API key, so this list is unknown rather than empty', { v1_decisions: tmHtml(`<code>/v1/decisions</code>`) })}</div>`;
        return;
    }
    const mine = _csDecSum ? _csDecSum.rows : [];
    const more = _csDecSum ? (Number(_csDecSum.rows_more) || 0) : 0;
    if (countEl) countEl.textContent = mine.length ? _sdNum(mine.length + more) : '';
    if (!mine.length) {
        el.innerHTML = `<div class="text-center py-6 text-xs" style="color:var(--muted)">${th('No custom decisions yet - decisions you add appear here')}</div>`;
        return;
    }
    const colour = { ban: 'var(--red)', captcha: 'var(--yellow)', bypass: 'var(--green)' };
    el.innerHTML = mine.map(d => `<div class="flex items-center gap-2 py-1.5" style="border-bottom:1px solid var(--border)"><span class="font-mono text-xs truncate" style="color:var(--text);flex:1;min-width:0" title="${_esc(d.value || '-')}">${_esc(d.value || '-')}</span><span class="text-xs font-semibold flex-shrink-0" style="color:${colour[d.type] || 'var(--muted)'}">${_esc(d.type || '-')}</span><span class="text-xs truncate" style="color:var(--muted);max-width:150px" title="${_esc(d.scenario || '')}">${_esc(d.scenario || '')}</span><span class="text-xs flex-shrink-0 tabular-nums" style="color:var(--muted)" title="${th('Time left on this decision, counting down live')}">${_esc(d.duration || '-')}</span>${d.id ? `<button onclick="csUnban(${Number(d.id)})" class="btn-icon text-xs flex-shrink-0" title="${th('Unban, delete this decision')}" style="color:var(--red)"><i class="ph-bold ph-trash"></i></button>` : `<span class="text-xs flex-shrink-0" style="color:var(--muted);opacity:.6">${thc('label', 'syncing…')}</span>`}</div>`).join('')
        + (more ? `<div class="text-center py-2 text-xs" style="color:var(--muted)">${th('{more} more in the decisions view', { more: tmHtml(_sdNum(more)) })}</div>` : '');
}

function _setCsBanType(type, btn) {
    _csBanType = type;
    document.querySelectorAll('[id^="csBanType-"]').forEach(b => b.classList.remove('active-http'));
    const el = document.getElementById('csBanType-' + type);
    if (el) el.classList.add('active-http');
}

async function submitCsBan() {
    if (!_stillHere('ban')) return;
    const ip = (document.getElementById('csBanIp')?.value || '').trim();
    const errEl   = document.getElementById('csBanError');
    const errMsg  = document.getElementById('csBanErrorMsg');
    const submitBtn = document.querySelector('#csBanModal button[onclick="submitCsBan()"]');
    if (errEl) errEl.style.display = 'none';
    if (!ip) {
        if (errEl && errMsg) { errMsg.textContent = t('IP/Range is required'); errEl.style.display = 'flex'; }
        return;
    }
    const duration = document.getElementById('csBanDuration')?.value || '24h';
    const reason   = (document.getElementById('csBanReason')?.value || '').trim();
    if (submitBtn) { submitBtn.disabled = true; submitBtn.textContent = tc('button', 'Adding…'); }
    try {
        const res = await agentFetch('/api/crowdsec/decisions', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify({ value: ip, type: _csBanType, duration, reason }),
        });
        let data = {};
        try { data = await res.json() || {}; } catch (_) {}
        if (!res.ok) {
            const msg = data.error || data.message || (t('Failed to add decision (HTTP {status})', { status: res.status }));
            if (errEl && errMsg) { errMsg.textContent = msg; errEl.style.display = 'flex'; }
            return;
        }
        document.getElementById('csBanIp').value = '';
        closeCsBanModal();
        showToast(t('Decision added: {csBanType} {ip} for {duration}', { csBanType: _csBanType, ip, duration }), 'success');
        setTimeout(refreshCrowdSecTab, 800);
    } catch(e) {
        const msg = _netErrText(e, t('Failed to add decision'));
        if (errEl && errMsg) { errMsg.textContent = msg; errEl.style.display = 'flex'; }
    } finally {
        if (submitBtn) { submitBtn.disabled = false; submitBtn.textContent = t('Add Decision'); }
    }
}

async function csUnban(id) {
    if (!id || _csPaintedKey !== _tabCacheKey('crowdsec') && !_sameServer(null)) return;
    const server = _serverNow();
    const ok = (typeof _confirm === 'function')
        ? await _confirm(t('Delete decision {id}? The address is unbanned immediately.', { id }), t('Remove decision'), tc('button', 'Delete'))
        : true;
    if (!ok) return;
    try {
        if (!_sameServer(server)) return;
        const res = await agentFetch('/api/crowdsec/decisions/' + id, { method: 'DELETE' });
        let data = {};
        try { data = await res.json() || {}; } catch (_) {}
        if (res.ok && (data.ok || (data.ok === undefined && data.nbDeleted !== undefined))) { showToast(t('Decision {id} deleted', { id }), 'success'); refreshCrowdSecTab(); }
        else showToast(data.error || data.message || (t('Failed to delete decision {id} (HTTP {status})', { id, status: res.status })), 'error');
    } catch(e) { showToast(_netErrText(e, t('Failed to delete decision {id}', { id })), 'error'); }
}
