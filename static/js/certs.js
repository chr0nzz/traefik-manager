let _allCerts   = [];
let _certFileErrors = [];
let _certUsage  = { certs: [], unused_known: false, why: '', resolvers_known: false };

function _certKey(c) { return (c.source || '') + '|' + (c.resolver || '') + '|' + (c.main || ''); }

function _certVerdict(c) {
    return _certUsage.certs.find(u => _certKey(u) === _certKey(c)) || null;
}

let _certFilter = 'all';

function filterCertsBy(kind) {
    _certFilter = kind || 'all';
    ['all', 'unused', 'orphaned', 'expiring'].forEach(k => {
        document.getElementById('certf-' + k)?.classList.toggle('active-http', k === _certFilter);
    });
    renderCertCards();
}

function filterCerts() { renderCertCards(); }

function _certBaseDomain(name) {
    const parts = String(name || '').replace(/^\*\./, '').toLowerCase().split('.').filter(Boolean);
    return parts.length <= 2 ? parts.join('.') : parts.slice(-2).join('.');
}

function _certDomains(cert) {
    return [cert.main, ...(cert.sans || [])].filter(Boolean);
}

function _paintCertDomainFilter() {
    const sel = document.getElementById('certDomainFilter');
    if (!sel) return;
    const seen = new Map();
    _allCerts.forEach(c => _certDomains(c).forEach(d => {
        const base = _certBaseDomain(d);
        if (base) seen.set(base, (seen.get(base) || 0) + 1);
    }));
    const names = [...seen.keys()].sort();
    const keep  = names.includes(sel.value) ? sel.value : '';
    sel.innerHTML = `<option value="">${th('All domains')}</option>${names.map(n => `<option value="${_esc(n)}">${_esc(n)}</option>`).join('')}`;
    sel.value = keep;
    sel.style.display = names.length > 1 ? '' : 'none';
}

function _certMatchesFilter(cert) {
    const v = _certVerdict(cert) || {};
    if (_certFilter === 'unused')   return !!v.unused;
    if (_certFilter === 'orphaned') return !!v.orphaned;
    if (_certFilter === 'expiring') {
        if (!cert.not_after) return false;
        const exp = new Date(cert.not_after);
        if (isNaN(exp)) return false;
        return Math.ceil((exp - Date.now()) / 86400000) < 30;
    }
    return true;
}


function renderCertsVerdict() {
    if (!document.getElementById('certsVerdict')) return;
    if (!_allCerts.length) { _tvStrip('certsVerdict', null); return; }
    const now = Date.now();
    let critical = 0, expiring = 0, expired = 0, next = null;
    _allCerts.forEach(c => {
        if (!c.not_after) return;
        const exp = new Date(c.not_after);
        if (isNaN(exp)) return;
        const d = Math.ceil((exp - now) / 86400000);
        if (d < 0) { expired++; return; }
        if (d < 7) critical++;
        else if (d < 30) expiring++;
        if (next === null || d < next) next = d;
    });
    const resolvers = new Set(_allCerts.map(c => c.resolver).filter(Boolean)).size;
    const certsLabel = tn('{n} certificate', '{n} certificates', _allCerts.length, { n: _sdNum(_allCerts.length) });
    const flags = [{ cls: 'd-off', ic: 'ph-bold ph-shield-check', n: '', label: certsLabel, tip: certsLabel }];
    if (expired)  flags.push({ cls: 'd-bad', ic: 'ph-fill ph-x-circle', n: expired, label: tc('label', 'expired') });
    if (critical) flags.push({ cls: 'd-bad', ic: 'ph-fill ph-warning-octagon', n: critical, label: t('under 7d') });
    if (expiring) flags.push({ cls: 'd-warn', ic: 'ph-fill ph-hourglass-high', n: expiring, label: t('under 30d') });
    if (!expired && !critical && !expiring) flags.push({ cls: 'd-on', ic: 'ph-bold ph-check', n: '', label: t('none expiring soon') });
    if (resolvers > 1) {
        const resolversLabel = tn('{n} resolver', '{n} resolvers', resolvers, { n: _sdNum(resolvers) });
        flags.push({ cls: 'd-off', ic: 'ph-bold ph-certificate', n: '', label: resolversLabel, tip: resolversLabel });
    }
    const unused   = _certUsage.certs.filter(u => u.unused).length;
    const orphaned = _certUsage.certs.filter(u => u.orphaned).length;
    if (unused)   flags.push({ cls: 'd-warn', ic: 'ph-bold ph-plugs', n: unused, label: tc('label', 'unused') });
    if (orphaned) flags.push({ cls: 'd-warn', ic: 'ph-bold ph-link-break', n: orphaned, label: t('no resolver') });
    _tvStrip('certsVerdict', {
        health: (expired || critical) ? 'down' : expiring ? 'warn' : 'up',
        ic: (expired || critical) ? 'ph-fill ph-warning-octagon' : expiring ? 'ph-fill ph-hourglass-high' : 'ph-fill ph-check-circle',
        txt: expired  ? tn('{count} certificate has expired', '{count} certificates have expired', expired, { count: _sdNum(expired) })
           : critical ? tn('{n} certificate expiring within 7 days', '{n} certificates expiring within 7 days', critical, { n: _sdNum(critical) })
           : expiring ? tn('{n} certificate expiring within 30 days', '{n} certificates expiring within 30 days', expiring, { n: _sdNum(expiring) })
           : t('All certificates healthy'),
        flags,
        meta: [next !== null ? `${th('next expiry in {d}', { d: tmHtml(`<b>${_sdNum(next)}d</b>`) })}` : '',
               _certUsage.why ? _esc(_certUsage.why) : ''].filter(Boolean).join(' · '),
    });
}

function _certFlags(c) {
    const v = _certVerdict(c);
    if (!v) return [];
    const out = [];
    if (v.orphaned) out.push(t('no resolver'));
    if (v.unused)   out.push(tc('label', 'unused'));
    return out;
}

function _certFileNotice() {
    if (!_certFileErrors.length) return '';
    return `<div class="rounded-xl p-3 mb-3" style="border:1px solid var(--border)">${_configErrorRows(_certFileErrors)}</div>`;
}

function _certFlagClass(c) { return _certFlags(c).length ? ' tm-warn' : ''; }

function _certLeft(days) {
    if (days > 0) return t('{days}d left', { days });
    if (days === 0) return t('expires today');
    return days === -1 ? t('expired yesterday') : t('expired {abs}d ago', { abs: Math.abs(days) });
}

function _certDeleteRail(c, main, resolver, sans) {
    if (!_certCanDelete() || resolver === 'file') return '';
    if (_certBulk) {
        return `<span class="tm-rail" onclick="event.stopPropagation()">`
            + `<input type="checkbox" class="bulk-check" ${_certPicked.has(_certKey(c)) ? 'checked' : ''} `
            + `onchange="toggleCertPick(${_jsArg(_certKey(c))})" `
            + `style="width:15px;height:15px;accent-color:var(--accent);cursor:pointer"></span>`;
    }
    return `<span class="tm-rail" onclick="event.stopPropagation()"><button type="button" class="tm-btn" title="${th('Remove from acme.json')}" onclick="event.stopPropagation();removeCerts([{main:${_jsArg(main)},resolver:${_jsArg(resolver)},source:${_jsArg(c.source || '')}}],{server:${_jsArg(_certsFor)}})"><i class="ph-bold ph-trash"></i></button></span>`;
}

function _certFlagText(c) {
    const flags = _certFlags(c);
    if (!flags.length) return '';
    const v = _certVerdict(c) || {};
    const why = v.orphaned ? t('no certificate resolver by this name is configured any more')
                           : t('no router on this server serves a domain this certificate covers');
    return ` · <span title="${_esc(why)}">${_esc(flags.join(' · '))}</span>`;
}

let _certManage = { available: false, reason: '' };
let _certsFor = null;
let _certLoadSeq = 0;
let _certPickedFor = null;

function _certCanDelete() { return !!_certManage.available; }

let _certBulk = false;
const _certPicked = new Set();

function toggleCertBulkMode() {
    _certBulk = !_certBulk;
    if (!_certBulk) _certPicked.clear();
    document.getElementById('certBulkBtn')?.classList.toggle('active-http', _certBulk);
    _paintCertBulkBar();
    renderCertCards();
}

function _scopeCertPicks() {
    if (_certPickedFor !== _certsFor) {
        _certPicked.clear();
        _certPickedFor = _certsFor;
    }
}

function toggleCertPick(key) {
    _scopeCertPicks();
    if (_certPicked.has(key)) _certPicked.delete(key);
    else _certPicked.add(key);
    _paintCertBulkBar();
}

function selectUnusedCerts() {
    _scopeCertPicks();
    _allCerts.forEach(c => {
        const v = _certVerdict(c);
        if (v && v.unused && c.resolver && c.resolver !== 'file') _certPicked.add(_certKey(c));
    });
    _paintCertBulkBar();
    renderCertCards();
}

function _paintCertBulkBar() {
    const bar = document.getElementById('certBulkBar');
    if (bar) bar.style.display = _certBulk ? '' : 'none';
    const n = document.getElementById('certBulkCount');
    if (n) n.textContent = t('{size} selected', { size: _certPicked.size });
}

async function bulkRemoveCerts() {
    if (_certPickedFor !== _certsFor) {
        _certPicked.clear();
        _certPickedFor = null;
        _paintCertBulkBar();
        renderCertCards();
        return;
    }
    const rows = _allCerts.filter(c => _certPicked.has(_certKey(c)));
    if (!rows.length) return;
    const done = await removeCerts(rows, { server: _certsFor });
    if (done === false) return;
    _certPicked.clear();
    _certBulk = false;
    document.getElementById('certBulkBtn')?.classList.remove('active-http');
    _paintCertBulkBar();
    renderCertCards();
}

function _certServerChanged() {
    pqReadyReset();
    _certLoadSeq++;
    _allCerts = [];
    _certFileErrors = [];
    _certsFor = null;
    _certUsage = { certs: [], unused_known: false, why: '', resolvers_known: false };
    _certManage = { available: false, reason: '' };
    _certPicked.clear();
    _certPickedFor = null;
    _certBulk = false;
    document.getElementById('certBulkBtn')?.classList.remove('active-http');
    const wrap = document.getElementById('certBulkWrap');
    if (wrap) wrap.style.display = 'none';
    _paintCertBulkBar();
}

async function _loadCertManage(srv) {
    const server = srv === undefined ? _tlsSrv() : srv;
    let state = { available: false, reason: '' };
    try {
        const res = await fetch('/api/certs/manage' + (server ? '?server=' + encodeURIComponent(server) : ''));
        if (res.ok) state = await res.json();
    } catch (e) {}
    if (server === _tlsSrv()) _certManage = state;
    return state;
}

async function _certsForRoutes(apps) {
    const srv = _tlsSrv();
    const wanted = (apps || []).map(app => String(app.id));
    const pool = window._lastRenderedApps || (typeof APP_DATA !== 'undefined' ? APP_DATA : []) || [];
    const named = id => pool.filter(a => String(a.id) === id);
    if (wanted.some(id => named(id).length > wanted.filter(w => w === id).length)) return [];
    const hosts = new Set();
    (apps || []).forEach(app => {
        if (!(app.tls || app.tlsInherited)) return;
        [...String((app.liveRule || app.rule) || '').matchAll(/Host(?:SNI)?\(`([^`]+)`\)/g)].forEach(m => {
            const h = m[1].trim().toLowerCase();
            if (h && h !== '*') hosts.add(h);
        });
    });
    if (!hosts.size) return [];
    const manage = await _loadCertManage(srv);
    if (!manage.available || srv !== _tlsSrv()) return [];
    let usage = null;
    let certs = [];
    try {
        const qs = new URLSearchParams();
        if (srv) qs.set('server', srv);
        wanted.forEach(id => qs.append('exclude', id));
        const [usageRes, certRes] = await Promise.all([
            fetch('/api/certs/usage?' + qs.toString()),
            agentFetch('/api/traefik/certs'),
        ]);
        if (!usageRes.ok || !certRes.ok) return [];
        usage = await usageRes.json();
        certs = ((await certRes.json()) || {}).certs || [];
    } catch (e) { return []; }
    if (!usage || !usage.unused_known || srv !== _tlsSrv()) return [];
    const unused = new Set((usage.certs || []).filter(c => c.unused).map(_certKey));
    return certs
        .filter(c => c.resolver && c.resolver !== 'file' && unused.has(_certKey(c))
            && [c.main, ...(c.sans || [])].some(d => hosts.has(String(d).trim().toLowerCase())))
        .map(c => Object.assign({}, c, { server: srv }));
}

async function removeCerts(rows, opts) {
    const list = (rows || []).filter(c => c && c.main);
    if (!list.length) return;
    const server = opts && opts.server !== undefined ? String(opts.server || '')
                 : list[0].server !== undefined ? String(list[0].server || '')
                 : String(_certsFor || '');
    if (server !== _tlsSrv()) {
        showToast(t('The server changed, reload the list and select again'), 'error');
        _certPicked.clear();
        _certPickedFor = null;
        _paintCertBulkBar();
        refreshCertsTab();
        return false;
    }
    if (opts && opts.confirmed) return _sendCertRemoval(list, server);
    const names = list.map(c => c.main);
    const shown = names.length <= 6 ? names.join(', ')
                : t('{items} and {count} more', { items: names.slice(0, 6).join(', '), count: names.length - 6 });
    const inUse = list.filter(c => {
        const v = _certUsage.certs.find(u => _certKey(u) === _certKey(c));
        return v && !v.unused;
    }).length;

    const notes = [t('Traefik is restarted afterwards. It only reads acme.json at startup, so without that the change would be undone.')];
    if (inUse) {
        notes.push((inUse === 1
            ? t("One of these still serves a route, so Traefik requests a new certificate for it on startup. Let's Encrypt allows five identical certificates per week.")
            : t("{count} of these still serve routes, so Traefik requests new certificates for them on startup. Let's Encrypt allows five identical certificates per week.", { count: inUse })));
    }
    notes.push(t('A copy of acme.json is saved to your backups first, and can be restored from Settings, Backups, Certificates.'));

    const agent = server && typeof _activeAgent !== 'undefined' && _activeAgent ? _activeAgent.name : '';
    let message;
    if (agent) {
        message = list.length === 1
            ? t('Remove {shown} from acme.json on {agent}?', { shown, agent })
            : t('Remove {list_count} certificates from acme.json on {agent}: {shown}?', { list_count: list.length, agent, shown });
    } else {
        message = list.length === 1
            ? t('Remove {shown} from acme.json?', { shown })
            : t('Remove {list_count} certificates from acme.json: {shown}?', { list_count: list.length, shown });
    }
    const answer = await _confirmWith({
        message,
        title: list.length === 1 ? t('Remove Certificate') : t('Remove Certificates'),
        okLabel: tc('button', 'Remove'), typeWord: _confirmWordFor(names), notes,
    });
    if (!answer.ok) return false;
    return _sendCertRemoval(list, server);
}

async function _sendCertRemoval(list, server) {
    const canWait = typeof _showRestartOverlay === 'function'
                 && typeof _hideRestartOverlay === 'function'
                 && typeof _waitForReconnect === 'function';
    const back = (removed) => {
        const n = removed || list.length;
        showToast(tn('Removed {n} certificate', 'Removed {n} certificates', n));
        refreshCertsTab();
    };
    const stop = (msg) => {
        if (canWait) _hideRestartOverlay();
        showToast(msg, 'error');
    };
    if (canWait) _showRestartOverlay();
    try {
        const res = await fetch('/api/certs/delete', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify({ server: server || '', certs: list.map(c => ({ resolver: c.resolver, main: c.main })) }),
        });
        if (canWait && (res.status === 502 || res.status === 504)) {
            _waitForReconnect(true, () => back());
            return;
        }
        const body = await res.json().catch(() => ({}));
        if (!res.ok || !body.ok) {
            if (body.partial && body.restarted && canWait) {
                showToast(body.error || t('Certificate removal stopped partway'), 'error');
                _waitForReconnect(false, (failed) => {
                    if (failed) stop(t('Restart failed: {error}', { error: failed }));
                    refreshCertsTab();
                });
                return;
            }
            stop(body.error || body.message || t('Could not remove the certificate'));
            return;
        }
        if (!body.restarted) {
            const removed = body.removed || list.length;
            stop((body.restart_error
                ? tn('Removed {n} certificate, but Traefik did not restart: {error}. The change is undone until it does.', 'Removed {n} certificates, but Traefik did not restart: {error}. The change is undone until it does.', removed, { error: body.restart_error })
                : tn('Removed {n} certificate, but Traefik did not restart. The change is undone until it does.', 'Removed {n} certificates, but Traefik did not restart. The change is undone until it does.', removed)));
            refreshCertsTab();
            return;
        }
        if (canWait) {
            _waitForReconnect(false, (failed) => {
                if (!failed) { back(body.removed); return; }
                const removed = body.removed || list.length;
                stop(tn('Removed {n} certificate, but Traefik did not restart: {error}. The change is undone until it does.', 'Removed {n} certificates, but Traefik did not restart: {error}. The change is undone until it does.', removed, { error: failed }));
                refreshCertsTab();
            });
            return;
        }
        back(body.removed);
    } catch (e) {
        if (canWait) {
            _waitForReconnect(true, () => back());
            return;
        }
        showToast(_netErrText(e, t('Could not remove the certificate')), 'error');
    }
}

async function _loadCertUsage(srv) {
    const server = srv === undefined ? _tlsSrv() : srv;
    let usage = { certs: [], unused_known: false, why: '', resolvers_known: false };
    try {
        const res = await fetch('/api/certs/usage' + (server ? '?server=' + encodeURIComponent(server) : ''));
        if (res.ok) usage = await res.json();
    } catch (e) {}
    if (server === _tlsSrv()) _certUsage = usage;
    return usage;
}

function renderCertCards() {
    const q   = (document.getElementById('certsSearch')?.value || '').toLowerCase();
    const now = Date.now();
    const domain = document.getElementById('certDomainFilter')?.value || '';
    const items = _allCerts.filter(cert =>
        (!q || (cert.main||'').toLowerCase().includes(q) || (cert.sans||[]).some(d => d.toLowerCase().includes(q)))
        && (!domain || _certDomains(cert).some(d => _certBaseDomain(d) === domain))
        && _certMatchesFilter(cert)
    );
    if (items.length === 0) {
        const narrowed = _certFilter !== 'all' || domain || q;
        document.getElementById('certsContent').innerHTML =
            `${_certFileNotice()}<div class="text-center py-12 rounded-xl" style="color:var(--muted);border:1px solid var(--border)">${narrowed ? th('No certificates match these filters') : th('No certificates')}</div>`;
        return;
    }
    const cards = items.map(cert => {
        const main     = cert.main || t('Unknown');
        const sans     = cert.sans || [];
        const resolver = cert.resolver || '-';
        let daysLeft = null, expiryStr = '-';
        if (cert.not_after) {
            const expiry = new Date(cert.not_after);
            if (!isNaN(expiry)) {
                daysLeft  = Math.ceil((expiry - now) / 86400000);
                expiryStr = expiry.toLocaleDateString();
            }
        }
        const expiryColor = daysLeft === null ? 'var(--muted)' : daysLeft < 7 ? 'var(--red)' : daysLeft < 30 ? 'var(--yellow)' : 'var(--green)';
        const expiryBadge = daysLeft !== null
            ? `<span class="badge" style="background:${daysLeft<7 ? 'rgba(248,81,73,0.15)' : daysLeft<30 ? 'rgba(210,153,34,0.15)' : 'rgba(63,185,80,0.15)'};color:${expiryColor};border-color:${expiryColor}40">${th('{daysLeft}d left', { daysLeft: tmHtml(daysLeft) })}</span>`
            : '';
        const extra = sans.filter(d => d !== main);
        const vals = extra.slice(0, 2).map(d =>
            `<div class="tm-val tm-val-host"><i class="ph-bold ph-globe-simple"></i><span class="tm-v">${_esc(d)}</span>${_tmCopy(d)}</div>`).join('')
            + (extra.length > 2 ? `<div class="tm-val"><i class="ph-bold ph-dot" style="opacity:0"></i><span class="tm-more" title="${_esc(extra.join(', '))}">${th('+{count} more', { count: extra.length - 2 })}</span></div>` : '');
        return `<div class="tm-card tm-card-flat"${daysLeft !== null && daysLeft < 7 ? ' data-health="down"' : ''} style="--tm-accent:${expiryColor}">
            <div class="tm-head">
                <span class="tm-ic tm-ic-tile"><i class="ph-bold ph-shield-check"></i></span>
                <div class="tm-head-txt">
                    <div class="tm-title"><span class="tm-name">${_esc(main)}</span></div>
                    <div class="tm-sub">${_esc(resolver)}</div>
                </div>
                ${_certDeleteRail(cert, main, resolver, sans)}
            </div>
            ${vals ? `<div class="tm-vals">${vals}</div>` : ''}
            <div class="tm-foot"><span class="tm-meta${_certFlagClass(cert)}">${daysLeft !== null && daysLeft < 0 ? th('expired {date}', { date: expiryStr }) : th('expires {date}', { date: expiryStr })}${extra.length ? ' · ' + thn('{count} domain', '{count} domains', extra.length + 1, { count: extra.length + 1 }) : ''}${_certFlagText(cert)}</span>${daysLeft !== null ? `<span class="tm-cf" style="color:${expiryColor}">${_esc(_certLeft(daysLeft))}</span>` : ''}</div>
        </div>`;
    }).join('');
    document.getElementById('certsContent').innerHTML =
        `${_certFileNotice()}<div class="tm-card-grid">${cards}</div>`;
}

async function refreshCertsTab() {
    const seq = ++_certLoadSeq;
    const srv = _tlsSrv();
    const stale = () => seq !== _certLoadSeq || srv !== _tlsSrv();
    const settle = () => {
        if (_certsFor !== srv) {
            _certManage = { available: false, reason: '' };
            _certUsage = { certs: [], unused_known: false, why: '', resolvers_known: false };
        }
        _certsFor = srv;
    };
    const container = document.getElementById('certsContent');
    container.innerHTML = `<div class="text-center py-16" style="color:var(--muted)"><i class="ph-light ph-spinner-gap text-4xl block mb-3 animate-spin opacity-40"></i><p>${th('Loading certificates…')}</p></div>`;
    try {
        const certRes = await agentFetch('/api/traefik/certs');
        if (stale()) return;
        if (!certRes.ok) {
            const msg = await _errText(certRes, t('Could not load certificate data'));
            if (stale()) return;
            settle();
            _allCerts = [];
            renderCertsVerdict();
            container.innerHTML = `<div class="text-center py-16 rounded-xl" style="color:var(--muted);border:1px solid var(--border)"><i class="ph-light ph-cloud-slash text-5xl block mb-3 opacity-30"></i><p>${_esc(msg)}</p></div>`;
            return;
        }
        const res  = await certRes.json();
        if (stale()) return;
        const certs = Array.isArray(res.certs) ? res.certs : [];
        settle();
        _certFileErrors = Array.isArray(res.configErrors) ? res.configErrors : [];

        if (res.error && certs.length === 0) {
            _allCerts = [];
            renderCertsVerdict();
            container.innerHTML = _certFileNotice() + _emptyMountState({
                icon: 'ph-shield',
                title: th('acme.json not mounted'),
                description: `${th('Mount your Traefik {acme_json} into this container read-only to view and track your TLS certificates.', { acme_json: tmHtml(`<code class="font-mono" style="color:var(--accent)">acme.json</code>`) })}`,
                steps: [
                    { html: `${th('Add this volume to the {traefik_manager} service in your {docker_compose_yml}:', { traefik_manager: tmHtml(`<code class="font-mono">traefik-manager</code>`), docker_compose_yml: tmHtml(`<code class="font-mono">docker-compose.yml</code>`) })}`,
                      code: '- /path/to/traefik/acme.json:/app/acme.json:ro' },
                ],
                note: th('No Traefik restart needed - only traefik-manager needs to be updated.')
            });
            setTabCount('certs', '0');
            return;
        }

        if (certs.length === 0) {
            _allCerts = [];
            renderCertsVerdict();
            container.innerHTML = `${_certFileNotice()}<div class="text-center py-16 rounded-xl" style="color:var(--muted);border:1px solid var(--border)">
                <i class="ph-light ph-shield text-5xl block mb-3 opacity-30"></i>
                <p class="font-medium">${th('No certificates found')}</p>
                <p class="text-xs mt-1">${th('acme.json may be empty - certs are issued on first request.')}</p>
            </div>`;
            setTabCount('certs', '0');
            return;
        }

        _allCerts = certs;
        setTabCount('certs', certs.length);
        _paintCertDomainFilter();
        renderCertsVerdict();
        renderCertCards();
        await Promise.all([_loadCertUsage(srv), _loadCertManage(srv)]);
        if (stale()) return;
        const bulkWrap = document.getElementById('certBulkWrap');
        if (bulkWrap) bulkWrap.style.display = _certCanDelete() ? '' : 'none';
        renderCertsVerdict();
        renderCertCards();
    } catch(e) {
        if (stale()) return;
        container.innerHTML = `<div class="text-center py-16 rounded-xl" style="color:var(--muted);border:1px solid var(--border)"><i class="ph-light ph-cloud-slash text-5xl block mb-3 opacity-30"></i><p>${_esc(_netErrText(e, t('Could not load certificate data')))}</p></div>`;
    }
}

let _tlsOptions = [];

function _tlsSrv() {
    return (typeof _activeAgent !== 'undefined' && _activeAgent) ? _activeAgent.id : '';
}

async function refreshTlsOptionsTab() {
    pqReadyDraw();
    const el = document.getElementById('tlsOptsContent');
    if (!el) return;
    el.innerHTML = `<div class="text-center py-16" style="color:var(--muted)"><i class="ph-light ph-spinner-gap text-4xl block mb-3 animate-spin opacity-40"></i><p>${th('Loading TLS profiles…')}</p></div>`;
    const server = _tlsSrv();
    try {
        const res = await fetch('/api/tls-options' + (_tlsSrv() ? '?server=' + encodeURIComponent(_tlsSrv()) : ''));
        if (!res.ok) {
            const msg = await _errText(res, t('Failed to load TLS profiles'));
            el.innerHTML = `<div class="text-center py-16" style="color:var(--muted)"><i class="ph-bold ph-warning text-3xl block mb-2"></i><p>${_esc(msg)}</p></div>`;
            return;
        }
        const options = await res.json();
        if (server !== _tlsSrv()) return;
        _tlsOptions = options;
        renderTlsOptions(_tlsOptions);
        const shown = _tlsOptions;
        pqLoad().then(() => { if (shown === _tlsOptions) filterTlsOptions(); });
    } catch(e) {
        el.innerHTML = `<div class="text-center py-16" style="color:var(--muted)"><i class="ph-bold ph-warning text-3xl block mb-2"></i><p>${_esc(_netErrText(e, t('Failed to load TLS profiles')))}</p></div>`;
    }
}

function filterTlsOptions() {
    const q = (document.getElementById('tlsOptsSearch')?.value || '').toLowerCase();
    renderTlsOptions(_tlsOptions.filter(o => o.name.toLowerCase().includes(q)));
}

function _tlsVer(v) {
    return String(v).replace(/^VersionTLS(\d)(\d)$/, 'TLS $1.$2');
}

function _tlsCfChip(path) {
    if (!path) return '';
    const name = String(path).split('/').filter(Boolean).pop() || String(path);
    return `<span class="tm-cf" title="${_esc(path)}"><i class="ph-bold ph-file-code"></i>${_esc(name)}</span>`;
}

function _tmTlsOptCard(o, i) {
    const mtls = o.clientAuthType && o.clientAuthType !== 'NoClientCert';
    const sub = [
        o.minVersion ? _tlsVer(o.minVersion) + '+' : '',
        o.maxVersion ? t('max {version}', { version: _tlsVer(o.maxVersion) }) : '',
        o.sniStrict ? t('SNI strict') : '',
        mtls ? 'mTLS' : '',
    ].filter(Boolean).join(' \u00b7 ') || 'defaults';

    const val = (icon, text, title) => `<div class="tm-val"><i class="ph-bold ${icon}"></i><span class="tm-v" title="${_esc(title || text)}">${_esc(text)}</span></div>`;
    const vals = [
        o.cipherSuites?.length ? val('ph-list-numbers', tn('{n} cipher suite', '{n} cipher suites', o.cipherSuites.length), o.cipherSuites.join('\n')) : '',
        o.curvePreferences?.length ? val('ph-circle-notch', o.curvePreferences.join(', ')) : '',
        o.alpnProtocols?.length ? val('ph-swap', o.alpnProtocols.join(', ')) : '',
        mtls ? val('ph-identification-card', o.clientAuthType) : '',
    ].filter(Boolean).join('');

    const rail = `<span class="tm-rail" onclick="event.stopPropagation()"><button type="button" class="tm-btn" title="${thc('tooltip', 'Details')}" data-idx="${i}" onclick="event.stopPropagation();_tlsOptInfo(this)"><i class="ph-bold ph-info"></i></button><button type="button" class="tm-btn" title="${thc('tooltip', 'Edit')}" data-idx="${i}" onclick="event.stopPropagation();_tlsOptEdit(this)"><i class="ph-bold ph-pencil-simple"></i></button><button type="button" class="tm-btn" title="${thc('tooltip', 'Delete')}" onclick="event.stopPropagation();deleteTlsOption(${_jsArg(o.name)},${_jsArg(o.configFile || '')})"><i class="ph-bold ph-trash"></i></button></span>`;

    return `<div class="tm-card tls-opt-card" data-name="${_esc(o.name.toLowerCase())}" data-idx="${i}" style="--tm-accent:var(--green)" onclick="openTlsOptDetail(_tlsOptions[${i}])">
        <div class="tm-head">
            <span class="tm-ic tm-ic-tile"><i class="ph-bold ph-lock-key"></i></span>
            <div class="tm-head-txt">
                <div class="tm-title"><span class="tm-name">${_esc(o.name)}</span></div>
                <div class="tm-sub">${_esc(sub)}</div>
            </div>${rail}
        </div>
        ${vals ? `<div class="tm-vals">${vals}</div>` : ''}
        <div class="tm-pq-row">${pqBadge(pqClass(o.minVersion, o.curvePreferences), '', o.curvePreferences)}</div>
        <div class="tm-foot"><span class="tm-meta">${_esc(_tmTlsOptUsage(o))}</span>${_tlsCfChip(o.configFile || o.configFilePath)}</div>
    </div>`;
}

function _tlsOptProfileOf(r) {
    if (!r || !(r.tls || r.tlsInherited)) return '';
    return String(r.tlsOptionsProfile || r.tlsLiveOptions || 'default').split('@')[0];
}

function _tmTlsOptUsage(o) {
    const pool = window._lastRenderedApps || (typeof APP_DATA !== 'undefined' ? APP_DATA : []) || [];
    const n = pool.filter(r => _tlsOptProfileOf(r) === o.name).length;
    return n ? tn('used by {n} route', 'used by {n} routes', n) : t('unused');
}

function renderTlsOptions(opts) {
    const el = document.getElementById('tlsOptsContent');
    if (!el) return;
    if (!opts || opts.length === 0) {
        el.innerHTML = `<div class="text-center py-16" style="color:var(--muted)"><i class="ph-light ph-lock-key text-4xl block mb-3 opacity-30"></i><p class="text-sm">${th('No TLS profiles defined.')}</p><p class="text-xs mt-1">${th('Click {add_tls_profile} to create one.', { add_tls_profile: tmHtml(`<strong>${th('Add TLS Profile')}</strong>`) })}</p></div>`;
        return;
    }
    const cards = opts.map(o => {
        const i = _tlsOptions.indexOf(o);
        return _tmTlsOptCard(o, i);
    }).join('');
    el.innerHTML = `<div class="tm-card-grid">${cards}</div>`;
}

function _tlsOptEdit(btn) {
    const idx = parseInt(btn.getAttribute('data-idx'));
    openTlsOptionModal(_tlsOptions[idx]);
}

function _tlsOptInfo(btn) {
    const idx = parseInt(btn.getAttribute('data-idx'));
    openTlsOptDetail(_tlsOptions[idx]);
}

function openTlsOptDetail(o) {
    closeOtherPanels('tlsOptDetailPanel');
    document.getElementById('tlsOptDetailTitle').textContent = o.name;
    document.getElementById('tlsOptDetailEditBtn').onclick = () => { closeTlsOptDetail(); openTlsOptionModal(o); };
    const rows = [
        o.configFile && [t('Config File'), _dText(o.configFile, 'd-off'), true],
        o.minVersion && [t('Min Version'), _dText(o.minVersion), true],
        o.maxVersion && [t('Max Version'), _dText(o.maxVersion), true],
        [t('Key exchange'), pqBadge(pqClass(o.minVersion, o.curvePreferences), '', o.curvePreferences), true],
        o.sniStrict && [t('SNI Strict'), _dBool(true), true],
        o.cipherSuites?.length && [t('Cipher Suites'), _dList(o.cipherSuites, 'd-on'), true],
        o.curvePreferences?.length && [t('Curve Preferences'), _dList(o.curvePreferences, 'd-on'), true],
        o.alpnProtocols?.length && [t('ALPN Protocols'), _dList(o.alpnProtocols, 'd-on'), true],
        (o.clientAuthType && o.clientAuthType !== 'NoClientCert') && [t('Client Auth Type'), _dText(o.clientAuthType), true],
        o.clientAuthCAs?.length && [t('CA Files'), _dList(o.clientAuthCAs, 'd-on'), true],
    ].filter(Boolean);
    const allRoutes = window._lastRenderedApps || APP_DATA || [];
    const usedBy = allRoutes.filter(r => _tlsOptProfileOf(r) === o.name);
    const usedByHtml = renderDetailBlock(t('Used by'), 'ph-arrows-split',
        usedBy.length
            ? `<div class="flex flex-wrap gap-1.5">${usedBy.map(r =>
                `<button type="button" class="route-deep-chip" onclick="openRoute(${_jsArg(routeKey(r))})" title="${th('Open route')}"><i class="ph-bold ph-arrows-split"></i>${_esc(String(r.name).split('@')[0])}</button>`).join('')}</div>`
            : `<div class="text-xs" style="color:var(--muted)">${th('No routes using this profile.')}</div>`,
        _dCount(usedBy.length));
    const yamlHtml = o.yaml ? renderDetailBlock(t('Raw YAML'), 'ph-code',
        `<div class="rounded-lg p-3 overflow-x-auto" style="background:var(--input-bg);border:1px solid var(--border)"><pre class="text-xs font-mono leading-relaxed" style="color:var(--green);margin:0">${_esc(o.yaml)}</pre></div>`) : '';
    document.getElementById('tlsOptDetailContent').innerHTML =
        `${renderSection(tc('label', 'Profile'), 'ph-lock-laminated', rows)}${usedByHtml}${yamlHtml}`;
    document.getElementById('tlsOptDetailPanel').classList.add('open');
    setDetailDockOpen(true);
    document.getElementById('tlsOptDetailBackdrop').classList.add('open');
    document.body.style.overflow = 'hidden';
}

function closeTlsOptDetail() {
    setDetailDockOpen(false);
    document.getElementById('tlsOptDetailPanel').classList.remove('open');
    document.getElementById('tlsOptDetailBackdrop').classList.remove('open');
    document.body.style.overflow = '';
}

function onTlsOptConfigFileChange(sel) {
    const newInput = document.getElementById('tlsOptNewFileName');
    if (newInput) newInput.style.display = sel.value === '__new__' ? 'block' : 'none';
}

async function _offerNewTlsFile(sel) {
    const opt = sel && [...sel.options].find(o => o.value === '__new__');
    if (!opt) return;
    opt.hidden = opt.disabled = false;
    if (!_activeAgent) return;
    try {
        await _agentConfigFileNames();
        opt.hidden = opt.disabled = _agentConfigFiles.single;
    } catch(e) { console.error('Failed to load agent configs', e); }
}

function toggleTlsClientAuthCAs(val) {
    const row = document.getElementById('tlsClientAuthCAsRow');
    if (row) row.style.display = (val && val !== '' && val !== 'NoClientCert') ? 'block' : 'none';
}

function openTlsOptionModal(opt) {
    closeOtherPanels('tlsOptionsModal');
    _openedHere('tlsProfile');
    const modal = document.getElementById('tlsOptionsModal');
    const isEdit = !!opt;
    document.getElementById('tlsOptionsModalTitle').textContent = isEdit ? t('Edit TLS Profile') : t('Add TLS Profile');
    document.getElementById('tlsOptEditName').value    = isEdit ? (opt.name || '') : '';
    document.getElementById('tlsOptName').value        = isEdit ? (opt.name || '') : '';
    document.getElementById('tlsOptName').readOnly     = false;
    document.getElementById('tlsOptMinVersion').value  = isEdit ? (opt.minVersion || '') : '';
    document.getElementById('tlsOptMaxVersion').value  = isEdit ? (opt.maxVersion || '') : '';
    document.getElementById('tlsOptSniStrict').checked = isEdit ? !!opt.sniStrict : false;
    document.getElementById('tlsOptCiphers').value     = isEdit ? (opt.cipherSuites || []).join('\n') : '';
    document.getElementById('tlsOptCurves').value      = isEdit ? (opt.curvePreferences || []).join('\n') : '';
    document.getElementById('tlsOptAlpn').value        = isEdit ? (opt.alpnProtocols || []).join('\n') : '';
    const caType = isEdit ? (opt.clientAuthType || '') : '';
    document.getElementById('tlsOptClientAuthType').value = caType;
    document.getElementById('tlsOptClientAuthCAs').value  = isEdit ? (opt.clientAuthCAs || []).join('\n') : '';
    toggleTlsClientAuthCAs(caType);
    const cfSel = document.getElementById('tlsOptConfigFileSelect');
    if (cfSel) cfSel.value = isEdit ? (opt.configFile || '') : '';
    _offerNewTlsFile(cfSel);
    const newFileInput = document.getElementById('tlsOptNewFileName');
    if (newFileInput) { newFileInput.style.display = 'none'; newFileInput.value = ''; }
    document.getElementById('tlsOptConfigFile').value = isEdit ? (opt.configFile || '') : '';
    const pqBar = document.getElementById('tlsOptPqBar');
    if (pqBar) {
        pqBar.style.display = '';
        pqRefresh(pqBar);
        pqLoad();
    }
    modal.classList.add('open');
    document.getElementById('tlsOptionsBackdrop').classList.add('open');
    if (!setDetailDockOpen(true)) document.body.style.overflow = 'hidden';
}

function closeTlsOptionModal() {
    setDetailDockOpen(false);
    document.getElementById('tlsOptionsModal').classList.remove('open');
    document.getElementById('tlsOptionsBackdrop').classList.remove('open');
    document.body.style.overflow = '';
}

async function _tlsDefaultQuestion(res) {
    if (res.status !== 409) return null;
    const json = await res.clone().json().catch(() => null);
    return json && json.needsConfirm ? json.message : null;
}

async function saveTlsOption(force) {
    if (!_stillHere('tlsProfile')) return;
    const token = document.querySelector('meta[name="csrf-token"]')?.content || '';
    const name = document.getElementById('tlsOptName').value.trim();
    if (!name) { showToast(t('Profile name is required'), 'error'); return; }
    const cfSel = document.getElementById('tlsOptConfigFileSelect');
    let configFile = cfSel ? cfSel.value : (document.getElementById('tlsOptConfigFile').value || '');
    if (configFile === '__new__') {
        const newName = (document.getElementById('tlsOptNewFileName')?.value || '').trim();
        if (!newName) { showToast(t('Enter a filename for the new config file'), 'error'); return; }
        configFile = newName.endsWith('.yml') || newName.endsWith('.yaml') ? newName : newName + '.yml';
    }
    const toList = v => v.split('\n').map(s => s.trim()).filter(Boolean);
    const caType = document.getElementById('tlsOptClientAuthType').value;
    const body = {
        name,
        configFile,
        minVersion:        document.getElementById('tlsOptMinVersion').value,
        maxVersion:        document.getElementById('tlsOptMaxVersion').value,
        sniStrict:         document.getElementById('tlsOptSniStrict').checked,
        cipherSuites:      toList(document.getElementById('tlsOptCiphers').value),
        curvePreferences:  toList(document.getElementById('tlsOptCurves').value),
        alpnProtocols:     toList(document.getElementById('tlsOptAlpn').value),
        clientAuthType:    caType,
        clientAuthCAs:     toList(document.getElementById('tlsOptClientAuthCAs').value),
    };
    try {
        const original = (document.getElementById('tlsOptEditName')?.value || '').trim();
        const res = await fetch('/api/tls-options', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'fetch', 'X-CSRF-Token': token },
            body: JSON.stringify({ ...body, server: _tlsSrv(),
                               originalName: original, ...(force === true ? { force: true } : {}) }),
        });
        const question = force === true ? null : await _tlsDefaultQuestion(res);
        if (question) {
            if (!_stillHere('tlsProfile')) return;
            if (await _confirm(question, original, tc('button', 'Save'), original)) await saveTlsOption(true);
            return;
        }
        if (!res.ok) { showToast(await _errText(res, t('Save failed')), 'error'); return; }
        const json = await res.json();
        if (json.ok) {
            closeTlsOptionModal();
            showToast(t('TLS profile saved'));
            saveWarnings(json);
            refreshTlsOptionsTab();
            _dropTlsOptionsCache();
            _populateTlsOptionsSelect();
        } else {
            showToast(json.error || json.message || t('Save failed'), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Save failed')), 'error'); }
}

async function deleteTlsOption(name, configFile, force) {
    if (!force && !confirm(t('Delete TLS profile "{name}"?', { name }))) return;
    const token = document.querySelector('meta[name="csrf-token"]')?.content || '';
    const _sv = _tlsSrv();
    const params = '?' + new URLSearchParams({ ...(configFile ? { configFile } : {}), ...(_sv ? { server: _sv } : {}), ...(force ? { force: 'true' } : {}) }).toString();
    try {
        const res = await fetch(`/api/tls-options/${encodeURIComponent(name)}${params}`, {
            method: 'DELETE',
            headers: { 'X-Requested-With': 'fetch', 'X-CSRF-Token': token },
        });
        const question = force ? null : await _tlsDefaultQuestion(res);
        if (question) {
            if (!_sameServer(_sv)) return;
            if (await _confirm(`${question}. ${t('Delete it anyway?')}`, name, t('Delete anyway'), name) && _sameServer(_sv)) await deleteTlsOption(name, configFile, true);
            return;
        }
        if (!res.ok) { showToast(await _errText(res, t('Delete failed')), 'error'); return; }
        const json = await res.json();
        if (json.ok) {
            showToast(t('TLS profile deleted'));
            refreshTlsOptionsTab();
            _dropTlsOptionsCache();
            _populateTlsOptionsSelect();
        } else {
            showToast(json.error || json.message || t('Delete failed'), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Delete failed')), 'error'); }
}

const _pq = { seq: 0, card: null, error: '', said: null, step: '', draft: null, look: null, failed: null, before: [], end: 0, timer: null, proof: null, aside: false, title: '', turn: null, run: null, over: null, load: null };

function _pqWhere(server) {
    const id = server ?? _tlsSrv(), list = typeof _agentList !== 'undefined' && Array.isArray(_agentList) ? _agentList : [];
    return id ? String((list.find(a => String(a.id) === id) || {}).name || id) : tc('button', 'Host');
}

function _pqNamed(server, text) {
    return typeof _agentList !== 'undefined' && _agentList.length ? t('{name}: {text}', { name: _pqWhere(server), text }) : text;
}

function pqReadyReset() {
    _pq.seq++;
    const gone = _pq.server && typeof _agentList !== 'undefined' && !_agentList.some(a => String(a.id) === _pq.server);
    if (_pqHeld() && !gone) showToast(_pqNamed(_pq.server || '', _pq.step === 'answer' || _pq.run?.sent ? t('Post-quantum only is on and waits for your answer') : t('Not finished. The sites that accept older devices are ready, and nothing is post-quantum only yet.')), 'error');
    clearInterval(_pq.timer);
    Object.assign(_pq, { card: null, error: '', said: null, step: '', run: null, over: null, load: null });
    pqClose();
}

function pqReadyDraw() { return _pqLoad(); }

async function _pqAsk(more, body) {
    const query = { lang: window.TM_LOCALE || 'en', ...(body ? {} : { server: _tlsSrv(), hostname: location.hostname, port: location.port || '443' }), ...more };
    const res = await fetch('/api/post-quantum-only?' + new URLSearchParams(query), body ? { method: 'POST', headers: { 'Content-Type': 'application/json', ..._csrfHeaders() }, body: JSON.stringify({ server: _tlsSrv(), hostname: location.hostname, port: location.port || '443', ...body }) } : { cache: 'no-store' });
    const data = await res.json().catch(() => ({}));
    return res.ok && data.ok ? data : { ok: false, ...data, error: data.message || data.error || t('The server answered with an error') };
}

function _pqLoad() { return _pq.load = _pqFetch(); }

async function _pqFetch() {
    const seq = ++_pq.seq;
    _pq.server = String(_tlsSrv() || '');
    let data;
    try { data = await _pqAsk({}); } catch (e) { data = { ok: false, error: _netErrText(e, t('Could not load this part')) }; }
    if (seq !== _pq.seq) return _pq.load;
    _pq.card = data.ok && Array.isArray(data.rows) ? data : null;
    _pq.error = _pq.card ? '' : String(data.error || t('Could not load this part'));
    if (_pq.card) {
        localStorage.setItem('tmWayIdle', String(data.idle));
        clearInterval(_pq.timer);
        _pq.end = data.left ? Date.now() + data.left * 1000 : 0;
        if (data.left && !data.late) _pq.timer = setInterval(_pqTick, 1000);
    }
    _pqPaint();
    return _pq.card;
}

function _pqCounts(c) {
    const tm = c.tm.strict || c.tm.state === 'blocked' ? 'only' : c.tm.state === 'none' ? '' : 'older', only = { n: tmNumber(c.strict) }, older = { n: tmNumber(c.open) };
    return (tm === 'only' ? c.strict ? thn('{n} site and Traefik Manager are post-quantum only.', '{n} sites and Traefik Manager are post-quantum only.', c.strict, only) : th('Traefik Manager is post-quantum only.')
        : c.strict ? thn('{n} site is post-quantum only.', '{n} sites are post-quantum only.', c.strict, only) : th('No site is post-quantum only.')) + ' '
        + (tm === 'older' ? c.open ? thn('{n} site and Traefik Manager also accept older devices.', '{n} sites and Traefik Manager also accept older devices.', c.open, older) : th('Only Traefik Manager also accepts older devices.')
            : c.open ? thn('{n} site also accepts older devices.', '{n} sites also accept older devices.', c.open, older) : th('No site accepts older devices.'));
}

function _pqButton(act, label, kind) { return `<button type="button" class="${_esc(kind || 'btn-secondary')} text-xs" data-pq="${_esc(act)}">${_esc(label)}</button>`; }

function _pqHint(html, kind) { return `<p class="pqw-note${kind ? ' pqw-' + _esc(kind) : ''}">${html}</p>`; }

function _pqHead(pill, text, buttons, on) {
    return `<div class="pqw-card${on ? ' pqw-on' : ''}"><i class="ph-light ph-shield-check pqw-shield" aria-hidden="true"></i><div class="pqw-text"><h2>${th('Post-quantum only')}<span class="pqw-pill">${_esc(pill)}</span></h2>`
        + `<p>${text} <button type="button" class="pqw-link" data-pq="details">${th('Details')}</button></p></div><div class="pqw-btns">${buttons}</div></div>`;
}

function _pqCardHtml() {
    const c = _pq.card;
    if (_pq.aside && _pq.step !== 'answer') return _pqHead('…', _esc(_pq.title), _pqButton('show', tc('button', 'Open'), 'btn-primary'));
    if (_pq.error) return _pqHead('?', _esc(_pq.error), _pqButton('reload', t('Try again')));
    if (!c) return _pqHead('…', th('Checking…'), '');
    const on = c.state !== 'off', share = c.counted;
    let out;
    if (c.left > 0) out = _pqHead(tc('state', 'On'), '<b id="pqCardLeft" class="pqw-left" aria-hidden="true"></b> ' + th('{name} waits for your answer. Without one, Traefik Manager goes back by itself.', { name: _pqWhere() }), _pqButton('answer', t('Answer'), 'btn-primary'), true);
    else if (on && c.undo) out = _pqHead(tc('state', 'On'), th('Not finished. Without an answer, Traefik Manager goes back by itself.'), _pqButton('back', tc('button', 'Go back')) + (c.offer ? _pqButton('start', t('Go on'), 'btn-primary') : ''), true);
    else if (on) out = _pqHead(tc('state', 'On'), _pqCounts(c),
        (c.offer ? _pqButton('start', t('Change')) : '') + _pqButton('off', t('Turn off')), true);
    else if (c.wait && c.reopened) out = _pqHead(tc('state', 'Off'), th('Not finished. All sites accept older devices until you go on. Without an answer, Traefik Manager goes back by itself.'), _pqButton('back', tc('button', 'Go back')) + (c.offer ? _pqButton('start', t('Go on'), 'btn-primary') : ''));
    else if (c.wait) out = _pqHead(tc('state', 'Off'), th('Not finished. The sites that accept older devices are ready, and nothing is post-quantum only yet.'), _pqButton('drop', t('Leave it off')) + (c.offer ? _pqButton('start', t('Go on'), 'btn-primary') : ''));
    else out = _pqHead(tc('state', 'Off'), th('All sites also accept older devices.') + (share.known ? ' ' + th('{share} of the encrypted requests were post-quantum.', { share: pctText(share.requests - share.classic, share.requests) }) : ''), c.offer ? _pqButton('start', t('Set up'), 'btn-primary') : '');
    const reasons = c.offer ? '' : _pqHint(`<b>${th('It cannot be switched on here.')}</b> ${c.reasons.map(r => _esc(r.text) + '.').join(' ')}${_pqLabel(c.tm.label)}`);
    const went = c.late ? _pqHint(th('Nobody confirmed, but Traefik Manager could not go back yet. It tries again every few seconds.'), 'bad')
        : c.went === 'changed' ? _pqHint(th('It could not go back completely, because somebody changed the config files meanwhile. Look at the sites and press Change, or turn it off.'), 'bad')
            : c.went === 'auto' && !_pq.said ? _pqHint(c.tmStays ? th('Nobody confirmed, so the sites are as before. Traefik Manager now accepts older devices.') : th('Nobody confirmed, so Traefik Manager went back by itself. The same devices can connect as before.')) : '';
    const tip = on && !c.left && !_pq.said ? _pqTip(th('An app reports a certificate or connection error? Its device is probably too old. Press Change and let that site accept older devices.')) : '';
    return out + tip + reasons + went + (_pq.said ? _pqHint(_esc(_pq.said.text), _pq.said.kind) : '');
}

function _pqTip(text) { return `<p class="pqw-tip">${text}</p>`; }

function _pqLabel(label) { return label ? `<br>${_pq.card && _pq.card.defined === false ? th('First create a TLS profile named {name} with minimum version TLS 1.2 in TLS Options. Then add this label to the container:', { name: tmHtml(`<code>${_esc(_pq.card.profile)}</code>`) }) : th('Add this label to the container:')} <code dir="ltr">${_esc(label)}</code>` : ''; }

function _pqPlaces() {
    const tab = document.getElementById('tab-tls');
    if (!tab || document.getElementById('pqPanel')) return;
    const bar = tab.querySelector('.filter-bar');
    if (bar) bar.insertAdjacentHTML('afterend', '<div id="pqCard"></div>');
    else tab.insertAdjacentHTML('afterbegin', '<div id="pqCard"></div>');
    document.getElementById('tlsOptionsModal').insertAdjacentHTML('afterend', '<div class="detail-backdrop" id="pqPanelBackdrop" onclick="pqClose()"></div><div class="detail-panel detail-panel-form pqw" id="pqPanel" role="dialog" aria-modal="true" aria-labelledby="pqTitle"></div>');
    _initDetailPanelSizers();
}

function _pqPaint() {
    _pqPlaces();
    const box = document.getElementById('pqCard');
    if (!box) return;
    const held = box.contains(document.activeElement) ? document.activeElement.dataset?.pq : '';
    box.innerHTML = _pqCardHtml();
    if (held) (box.querySelector(`[data-pq="${held}"]`) || box.querySelector('.pqw-btns [data-pq]'))?.focus();
    _pqClock();
}

function _pqClock() {
    const left = Math.max(0, Math.ceil((_pq.end - Date.now()) / 1000));
    for (const id of ['pqLeft', 'pqCardLeft']) {
        const box = document.getElementById(id);
        if (box) box.textContent = left > 99 ? t('{n} min', { n: tmNumber(Math.ceil(left / 60)) }) : tmNumber(left);
    }
    return left;
}

function _pqTick() {
    const left = _pqClock(), said = document.getElementById('pqLeftSaid');
    if (said && [60, 30, 10].includes(left)) said.textContent = tn('{n} second left. Without an answer, Traefik Manager goes back by itself.', '{n} seconds left. Without an answer, Traefik Manager goes back by itself.', left, { n: tmNumber(left) });
    if (left) return;
    clearInterval(_pq.timer);
    _pqOver();
}

function _pqOut() {
    _pq.aside = false;
    closeOtherPanels('pqPanel');
    document.getElementById('pqPanel').classList.add('open');
    document.getElementById('pqPanelBackdrop').classList.add('open');
    setDetailDockOpen(true);
}

function _pqShow(step, title, body, foot, bars) {
    _pqPlaces();
    const panel = document.getElementById('pqPanel'), grip = panel.querySelector('.detail-panel-sizer'), at = document.activeElement;
    const open = panel.classList.contains('open'), mine = !open || !_detailDockActive() || !at || at === document.body || panel.contains(at);
    if (_pq.aside && step !== 'run') showToast(_pqNamed(_tlsSrv(), title), step === 'answer' ? 'success' : 'error');
    Object.assign(_pq, { step, title, turn: {} });
    panel.innerHTML = `<div class="pqw-top"><b>${th('Post-quantum only')} · ${_esc(_pqWhere())}</b>${_pqHeld() ? '' : `<button type="button" class="btn-icon" data-pq="close" aria-label="${_esc(tc('button', 'Close'))}"><i class="ph-bold ph-x text-base"></i></button>`}</div>`
        + (bars ? `<div class="pqw-steps" aria-hidden="true">${[1, 2, 3].map(i => `<i class="${i <= bars ? 'on' : ''}"></i>`).join('')}</div>` : '')
        + `<div class="pqw-body"><h2 id="pqTitle" tabindex="-1">${_esc(title)}</h2>${body}</div>${foot ? `<div class="pqw-foot">${foot}</div>` : ''}`;
    if (grip) panel.append(grip);
    if (_pq.aside) { _pqPaint(); return; }
    if (!open) _pqOut();
    if (mine) document.getElementById('pqTitle').focus({ preventScroll: true });
}

function _pqHeld() { return _pq.step === 'run' || _pq.step === 'answer'; }

function pqClose() {
    if (_pqHeld()) return;
    Object.assign(_pq, { step: '', aside: false, turn: null });
    const inside = _pqHide();
    _pqPaint();
    if (inside) document.querySelector('#pqCard .pqw-btns [data-pq]')?.focus();
}

function _pqHide() {
    const panel = document.getElementById('pqPanel');
    if (!panel?.classList.contains('open')) return false;
    const at = document.activeElement, inside = !at || at === document.body || panel.contains(at);
    panel.classList.remove('open');
    document.getElementById('pqPanelBackdrop').classList.remove('open');
    setDetailDockOpen(false);
    return inside;
}

function pqAside() {
    if (!_pqHeld()) { if (_pq.step && !_pq.aside) pqClose(); return; }
    if (_pq.aside) return;
    _pq.aside = true;
    _pqHide();
    _pqPaint();
}

function _pqBack() {
    _pqOut();
    _pqPaint();
    document.getElementById('pqTitle')?.focus({ preventScroll: true });
}

async function pqReadyOpen() {
    switchTab('tls');
    if (_pq.aside) { _pqBack(); return; }
    const c = await _pqLoad();
    if (c && c.left > 0) _pqAnswer();
    else if (c && c.offer) _pqStart();
    else if (c) _pqDetails();
}

function _pqStart() {
    _pq.said = null;
    _pq.draft = _pq.card.rows.filter(r => r.listed || r.keep).map(r => ({ ...r, added: false }));
    _pqFill();
    _pq.tmStrict = !!_pq.card.tm.strict;
    _pqOne();
}

async function _pqFill() {
    if (_pq.filling || !_pq.card?.counted.filling) return;
    const draft = _pq.draft;
    _pq.filling = true;
    while (_pq.step === 'one' || !_pq.step) {
        await new Promise(r => setTimeout(r, _pq.wait ?? 3000));
        if (_pq.step !== 'one' || _pq.draft !== draft) break;
        const c = await _pqLoad();
        if (_pq.step !== 'one' || _pq.draft !== draft) break;
        if (!c) continue;
        for (const r of c.rows) {
            const mine = draft.find(d => d.id === r.id);
            if (!mine && (r.listed || r.keep)) draft.push({ ...r, added: false });
            else if (mine) Object.assign(mine, r, { keep: mine.touched || mine.added ? mine.keep : r.keep });
        }
        const panel = document.getElementById('pqPanel'), body = panel.querySelector('.pqw-body'), at = body?.scrollTop || 0, held = document.activeElement?.dataset?.pqRow, open = !!panel.querySelector('details[open]');
        _pqOne();
        const now = panel.querySelector('.pqw-body');
        if (now) now.scrollTop = at;
        if (open) panel.querySelector('details')?.setAttribute('open', '');
        if (held !== undefined) document.querySelector(`[data-pq-row="${held}"]`)?.focus();
        if (!c.counted.filling) break;
    }
    _pq.filling = false;
}

function _pqAgo(days) { return days < 1 ? t('today') : tn('{n} day ago', '{n} days ago', days, { n: tmNumber(days) }); }

function _pqWhy(r) {
    const seen = r.seen.map(s => (s.home ? t('{device} on your network, {when}', { device: s.device, when: _pqAgo(s.ago) }) : t('{device} from the internet, {when}', { device: s.device, when: _pqAgo(s.ago) })));
    const refused = _pq.card.state !== 'off' && r.state === 'default' && seen.length ? t('refused now') : '';
    const text = [r.signIn ? t('Your sign-in page') : r.maySignIn ? t('May be your sign-in page') : '', r.added ? t('Added by you') : '', ...(seen.length ? seen : [r.added ? '' : t('No older device seen')]), refused].filter(Boolean).join(' · ');
    return _esc(text) + (r.can ? '' : `<br>${_esc(r.why)}.${_pqLabel(r.label)}`);
}

function _pqSwitch(i, open) { return `<button type="button" class="toggle-switch${open ? ' on' : ''}" role="switch" aria-checked="${!!open}" aria-labelledby="pqRow${i}" data-pq-row="${i}"><span class="toggle-knob"></span></button>`; }

function _pqTmText() {
    return _pq.tmStrict ? `<span class="pqw-warn">${th('Older devices can then not open Traefik Manager any more. The way back without it is the file on the server.')}</span>` : th('Accepts older devices, so you can always get back in');
}

function _pqRow(r, i) {
    const open = r.can ? r.keep : r.state === 'open', state = open ? t('Accepts older devices') : t('Post-quantum only');
    return `<li><div class="pqw-name"><b id="pqRow${i}">${_esc(r.name)}</b><span>${_pqWhy(r)}</span></div><span class="pqw-state" id="pqState${i}">${_esc(state)}</span>`
        + (r.can ? _pqSwitch(i, open) : '') + '</li>';
}

function _pqOne() {
    const c = _pq.card, n = c.counted, rest = c.rows.filter(r => r.can && !_pq.draft.some(d => d.id === r.id));
    const lock = c.tm.can && ['open', 'keep'].includes(c.tm.state);
    const tm = lock ? _pqTmText() : c.tm.state === 'blocked' ? `${th('Cannot accept older devices here.')} ${_esc(c.tm.why)}.${_pqLabel(c.tm.label)}` : c.tm.state === 'none' ? th('You do not use it through this Traefik, so that way stays') : _pqTmText() + (c.tm.no ? `<br>${_esc(c.tm.no)}.` : '');
    const counted = n.known ? `<p>${th('{n} encrypted requests in the last {days} days, {share} post-quantum.', { n: tmNumber(n.requests), days: tmNumber(n.days), share: pctText(n.requests - n.classic, n.requests) })}</p>` + (n.bots ? `<p>${thn('Left out: {n} request from bots and scanners.', 'Left out: {n} requests from bots and scanners.', n.bots, { n: tmNumber(n.bots) })}</p>` : '')
        : `<p>${n.filling ? th('The access log is still being read. Look again in a minute.') : th('Nothing could be counted.') + ' ' + _esc(n.reason)}</p>`;
    const names = n.known && !n.names ? `<p>${th('The log does not say which device it was. To see it, keep only this header in the static config of Traefik:')}</p><pre dir="ltr" tabindex="0">accessLog:\n  fields:\n    headers:\n      names:\n        User-Agent: keep</pre>` : '';
    _pqShow('one', t('Which sites must accept older devices?'), (n.filling ? `<p role="status"><i class="ph-light ph-spinner-gap animate-spin" aria-hidden="true"></i> ${th('The access log is still being read. Sites appear here by themselves.')}</p>` : '') + `<p>${n.known ? th('These sites were used by a device without post-quantum encryption, or accept older devices already. Switch a site off to make it post-quantum only.') : th('It is not known which sites an older device uses. Add those you use with one.')}</p>`
        + `<ul class="pqw-list">${_pq.draft.map(_pqRow).join('')}<li><div class="pqw-name"><b id="pqRowtm">Traefik Manager</b><span id="pqTm">${tm}</span></div><span class="pqw-state" id="pqStatetm">${c.tm.state === 'blocked' || _pq.tmStrict ? th('Post-quantum only') : th('Accepts older devices')}</span>${lock ? _pqSwitch('tm', !_pq.tmStrict) : ''}</li></ul>`
        + (rest.length ? `<select class="input-field" id="pqMore" aria-label="${_esc(t('Accept older devices on another site'))}"><option value="">${th('Accept older devices on another site…')}</option>${rest.map(r => `<option value="${_esc(r.id)}">${_esc(r.name)}${r.hosts.length ? ' (' + _esc(r.hosts[0]) + ')' : ''}</option>`).join('')}</select>` : '')
        + `<details><summary>${th('What was counted?')}</summary>${counted}${names}<p>${th('A device that was not used in these days is not in this list.')}</p></details>`,
        _pqButton('close', tc('button', 'Cancel')) + _pqButton('two', t('Next'), 'btn-primary'), 1);
}

function _pqOpen() { return _pq.draft.filter(r => r.can && r.keep).map(r => r.id); }

async function _pqTwo() {
    const c = _pq.card;
    _pqShow('wait', t('One moment…'), _pqSpin(t('Checking…')), '', 2);
    const turn = _pq.turn;
    let look;
    try { look = await _pqAsk({}, { do: 'look', open: _pqOpen(), tmStrict: _pq.tmStrict }); } catch (e) { look = { error: _netErrText(e, t('The change could not be loaded')) }; }
    if (turn !== _pq.turn) return;
    if (!look.ok) { _pqWrong(look.error); return; }
    _pq.look = look;
    const tm = ['blocked', 'none'].includes(c.tm.state) || _pq.tmStrict ? 0 : 1, short = list => list.slice(0, 30).join(', ') + (list.length > 30 ? ' (+' + tmNumber(list.length - 30) + ')' : ''), same = !look.merged.length && !look.opens.length && !look.closes.length && !look.changes.length && !look.next, names = [...(tm ? ['Traefik Manager'] : []), ...c.rows.filter(r => look.open.includes(r.id)).map(r => r.name)];
    const file = tmHtml(`<code dir="ltr">${_esc(look.file)}</code>`), folder = look.folder ? th('in the folder {folder}, as Traefik Manager sees it', { folder: tmHtml(`<code dir="ltr">${_esc(look.folder)}</code>`) }) : th('in the config folder of the agent');
    _pqShow('two', look.on ? t('Save the change?') : t('Ready to switch on?'), (same ? `<p>${th('Nothing changes. It is like this already.')}</p>` : `<p>${th('This is what changes on {name}.', { name: _pqWhere() })}</p>`)
        + (look.opens.length ? `<p class="pqw-opens"><b>${th('Will accept older devices:')}</b> ${_esc(short(look.opens))}</p>` : '')
        + (look.closes.length ? `<p class="pqw-closes"><b>${th('Becomes post-quantum only:')}</b> ${_esc(short(look.closes))}</p>` : '')
        + `<div class="pqw-two"><div><b>${_esc(tmNumber(look.strict))}</b><span>${thn('site is post-quantum only', 'sites are post-quantum only', look.strict)}</span></div><div><b>${_esc(tmNumber(names.length))}</b><span>${thn('also accepts older devices', 'also accept older devices', names.length)}</span></div></div>`
        + (names.length ? `<p>${th('Accept older devices: {names}', { names: short(names) })}</p>` : '')
        + (look.here ? _pqHint(th('This page may pause for {time} while your browser reconnects. Leave it open, it comes back by itself. If other sites use the same wildcard certificate, close their tabs first.', { time: _tmWayMinutes() })) : '')
        + (look.merged.length ? `<p>${th('These routes move from the TLS profile {old} to {name}: {names}', { old: tmHtml('<code>tm-compatible</code>'), name: tmHtml(`<code>${_esc(look.profile)}</code>`), names: short(look.merged) })}</p>` : '')
        + (look.instead && look.changes.length ? `<p>${_esc(look.instead)}. ${th('Traefik Manager uses {name} instead.', { name: tmHtml(`<code>${_esc(look.profile)}</code>`) })}</p>` : '')
        + (look.reopens ? _pqHint(th('To get there, all sites accept older devices until this page is back in contact.')) : '')
        + (_pq.tmStrict && look.next ? _pqHint(th('Afterwards older devices cannot open Traefik Manager. You have to confirm it with a browser that can do post-quantum encryption.'), 'bad') : '')
        + (look.changes.length ? `<p>${th('Devices on the sites that change can see an error until their old connection ends.')}</p>` : '')
        + (look.tick ? _pqHint(`<label class="pqw-tick"><input type="checkbox" id="pqTick"> <span>${th('Traefik Manager cannot accept older devices here. I know how to undo this on the server.')}</span></label>`, 'bad') : '')
        + (look.changes.length ? `<details><summary>${th('What is written?')}</summary>${_pqDiff(look.changes)}</details>` : `<p>${th('Nothing has to be written.')}</p>`)
        + (look.next ? `<details${look.tick ? ' open' : ''}><summary>${th('How do I undo this without Traefik Manager?')}</summary><p>${th('On the server, open {file} {folder}. Remove {one} and {two} from the profile {name} and save. Traefik takes that without a restart.', { file, folder: tmHtml(folder), one: tmHtml('<code>minVersion</code>'), two: tmHtml('<code>curvePreferences</code>'), name: tmHtml('<code>tls.options.default</code>') })}</p></details>` : ''),
        _pqButton('one', tc('button', 'Back')) + (same ? '' : _pqButton('run', look.on ? tc('button', 'Save') : t('Switch on'), 'btn-primary')), 2);
}

function _pqDiff(changes) {
    return changes.map(c => `<p class="pqw-file">${_esc(c.file)}</p><pre dir="ltr" tabindex="0" aria-label="${_esc(t('Change in {file}', { file: c.file }))}">${c.lines.map(l => l.kind === 'gap' ? '<span class="pqw-gap">...</span>'
        : `<span class="${l.kind === '+' ? 'pqw-add' : l.kind === '-' ? 'pqw-del' : ''}">${_esc((l.kind === ' ' ? '  ' : l.kind + ' ') + l.text)}</span>`).join('\n')}</pre>`).join('');
}

function _pqSpin(text) { return `<p role="status"><i class="ph-light ph-spinner-gap animate-spin" aria-hidden="true"></i> ${_esc(text)}</p>`; }

function _pqWrong(error) {
    _pqShow('wrong', t('That did not work'), `<p role="alert">${_esc(error)}</p>`, _pqButton('close', tc('button', 'Close')) + _pqButton('again', t('Look again'), 'btn-primary'), 2);
}

function _pqTodo(done) {
    const look = _pq.look, jobs = [t('Prepare the sites that accept older devices'), t('Wait for this page to reconnect'), ...(look.next ? [t('Test them like an older device'), t('Switch the other sites')] : [])];
    _pqShow('run', t('Working on it…'), `<p>${th('You do not have to do anything.')}</p><ul class="pqw-todo" role="status">${jobs.map((j, i) => `<li class="${i < done ? 'ok' : i === done ? 'run' : ''}">${_esc(j)}</li>`).join('')}</ul>`, '', 2);
}

async function _pqRun(anyway) {
    const look = _pq.look, run = {}, body = { server: _tlsSrv(), open: _pqOpen(), tmStrict: _pq.tmStrict, seen: look.seen, lockout: !!look.tick, anyway: !!anyway };
    if (look.tick && !anyway && !document.getElementById('pqTick')?.checked) { document.getElementById('pqTick')?.focus(); return; }
    _pq.run = run;
    const gone = () => _pq.run !== run;
    const over = error => { _pq.step = ''; _pqWrong(error); _pqLoad(); };
    const ask = async (what, again) => { try { const got = await _pqAsk({}, { do: what, ...body }); if (again || got.code !== 'changed_since') return got; await new Promise(r => setTimeout(r, _pq.wait ?? 2000)); return gone() ? got : await ask(what, true); } catch (e) { return { ok: false, error: _netErrText(e, t('No answer. Look again to see whether it was saved')) }; } };
    if (!anyway) {
        _pqTodo(0);
        const ready = await ask('prepare');
        if (gone()) return;
        if (!ready.ok) { over(ready.error); return; }
        if (typeof _dropTlsOptionsCache === 'function') _dropTlsOptionsCache();
        _pqTodo(1);
        await _pqAgain(4000);
        if (gone()) return;
        if (!ready.next) { _pqDone(t('Saved.')); return; }
    }
    _pqTodo(2);
    _pq.before = _pq.card ? _pq.card.errors : [];
    if (_pq.tmStrict && look.next) { await _pqBrowser(); body.mark = _pq.proof || ''; }
    run.sent = true;
    const on = await ask('on');
    if (gone()) return;
    if (on.code === 'test_failed') { _pqFailed(on.failed || []); return; }
    if (!on.ok) { over(on.error); return; }
    await _pqLoad();
    if (!gone()) _pqAnswer();
}

function _pqFailed(failed) {
    _pq.step = '';
    _pqShow('failed', t('The test did not work everywhere'), `<p>${th('Nothing is post-quantum only yet. These addresses did not pass the test with an older device:')}</p><ul class="pqw-list">${failed.map(f => `<li><div class="pqw-name"><b>${_esc(f.name)}</b><span><span dir="ltr">${_esc(f.host)}</span>: ${_esc(f.text)}.</span></div></li>`).join('')}</ul>`
        + `<p>${th('If you go on, older devices may not reach them. Traefik Manager still goes back by itself when you do not answer.')}</p>`, _pqButton('one', tc('button', 'Back')) + _pqButton('anyway', t('Go on anyway')), 2);
}

async function _pqDone(text, kind) {
    if (_activeTab !== 'tls') showToast(text, kind === undefined || kind === 'good' ? 'success' : 'error');
    _pq.step = '';
    _pq.said = { text, kind: kind || 'good' };
    pqClose();
    if (typeof _dropTlsOptionsCache === 'function') _dropTlsOptionsCache();
    if (typeof refreshRoutes === 'function') await refreshRoutes();
    await refreshTlsOptionsTab();
}

async function _pqAnswer() {
    const c = _pq.card;
    if (!c || !c.left) { _pq.step = ''; pqClose(); return; }
    _pqShow('answer', t('It is on. Does everything work?'), `<p>${th('Open a few of your sites, also on your phone or TV.')}</p>${_pqTip(th('An app reports a certificate or connection error? Its device is probably too old. Go back or press Change later, and let that site accept older devices.'))}<ul class="pqw-todo" id="pqChecks" role="status"></ul>`
        + `<div class="pqw-clock"><b id="pqLeft" aria-hidden="true"></b><span id="pqLeftSaid" class="sr-only" role="status"></span><span>${th('Without an answer, Traefik Manager goes back by itself. So you cannot lock yourself out.')}</span></div>`
        + (c.more ? '' : `<p><button type="button" class="pqw-link" data-pq="more">${th('I need more time (5 minutes)')}</button></p>`) + '<p id="pqSaid" role="alert"></p>',
        _pqButton('back', tc('button', 'Go back')) + _pqButton('keep', t('Keep it'), 'btn-primary'), 3);
    const turn = _pq.turn;
    _pqClock();
    const list = c.tm.state === 'none' ? [] : [[c.tm.state !== 'blocked', c.tm.strict ? t('Traefik Manager is post-quantum only too') : t('Traefik Manager accepts older devices'), t('Traefik Manager is post-quantum only too')]];
    _pqChecks(list);
    const [browser, after] = await Promise.all([_pqBrowser(), _pqAsk({ after: '1' }).catch(() => ({}))]);
    if (turn !== _pq.turn) return;
    const old = new Set(_pq.before.map(e => e.router + ' ' + e.error)), errors = ((after.after || {}).errors || []).filter(e => !old.has(e.router + ' ' + e.error));
    if (browser === 'pq') list.push([true, t('This browser can do post-quantum encryption')]);
    else if (browser === 'classic') list.push([false, '', t('This browser cannot do post-quantum encryption. It reaches only sites that accept older devices')]);
    if (after.after) list.push([!errors.length, t('No route has a new error'), t('New errors: {names}', { names: errors.slice(0, 5).map(e => e.router).join(', ') })]);
    _pqChecks(list);
}

function _pqChecks(list) {
    const box = document.getElementById('pqChecks');
    if (box) box.innerHTML = list.map(([ok, good, bad]) => `<li class="${ok ? 'ok' : 'no'}">${_esc(ok ? good : bad)}</li>`).join('');
}

async function _pqBrowser() {
    _pq.proof = null;
    try {
        const { mark } = await _pqAsk({ mark: 'new' });
        if (!/^[0-9a-f]{32}$/.test(mark || '') || !(await _pqAsk({ mark })).ok) return '';
        _pq.proof = mark;
        return String((await _pqAsk({ curve: mark })).browser || '');
    } catch (e) { return ''; }
}

async function _pqOver() {
    if (_pq.over) return;
    const turn = _pq.over = {}, box = document.getElementById('pqSaid');
    if (box) box.textContent = t('Going back…');
    while (_pq.over === turn) {
        await new Promise(r => setTimeout(r, _pq.wait ?? 2000));
        const c = await _pqLoad();
        if (_pq.over !== turn) return;
        if (c && (c.late || !c.left)) _pq.over = null;
        if (c && !c.left) { await _pqDone(c.went === 'auto' ? (c.tmStays ? t('Nobody confirmed, so the sites are as before. Traefik Manager now accepts older devices.') : t('Nobody confirmed, so Traefik Manager went back by itself. The same devices can connect as before.')) : t('This was answered already. The card shows how it is now'), c.went === 'auto' ? '' : 'good'); return; }
        if (c && c.late) { _pqDone(t('Traefik Manager could not go back yet. It tries again.'), 'bad'); return; }
    }
}

async function _pqAgain(ms) {
    await new Promise(r => setTimeout(r, _pq.wait ?? ms));
    try { await fetch('/api/way/' + '0'.repeat(32), { cache: 'no-store' }); } catch (e) {}
    await _tmWayAgain();
}

async function _pqSend(what, good) {
    const box = document.getElementById('pqSaid'), buttons = [...document.querySelectorAll('#pqPanel .pqw-foot button')];
    buttons.forEach(b => { b.disabled = true; });
    let got;
    try {
        if (what === 'confirm' && _pq.card.prove) await _pqBrowser();
        got = await _pqAsk({}, { do: what, mark: _pq.proof || '', force: what === 'off' && !['on', 'off'].includes(_pq.card.state) || what === 'unkeep' && !!_pq.sure });
    } catch (e) { got = { error: _netErrText(e, t('No answer. Look again to see whether it was saved')) }; }
    if (got.ok) {
        _pq.stays = !!got.tmStays;
        _pq.lost = got.lostText || '';
        clearInterval(_pq.timer);
        _pq.over = null;
        if (what === 'back' && box) box.textContent = t('Going back…');
        if (what === 'back' && got.moved) await _pqAgain(3000);
    }
    if (got.ok) return true;
    buttons.forEach(b => { b.disabled = false; });
    if (got.code === 'needs_confirm') _pq.sure = true;
    if (got.code === 'too_late') await _pqOver();
    else if (box) box.textContent = got.error;
    return false;
}

function _pqOff() {
    const other = !['on', 'off'].includes(_pq.card.state);
    _pqShow('off', t('Turn it off?'), `<p>${th('All sites accept older devices again. Your open pages keep working.')}</p><p>${th('Traefik Manager remembers which sites accept older devices.')}</p>`
        + (other ? _pqHint(th('The profile {name} is not as Traefik Manager wrote it. Turning it off removes {one} and {two} from it, everything else stays.', { name: tmHtml('<code>default</code>'), one: tmHtml('<code>minVersion</code>'), two: tmHtml('<code>curvePreferences</code>') }), 'bad') : '') + '<p id="pqSaid" role="alert"></p>',
        _pqButton('close', tc('button', 'Cancel')) + _pqButton('offnow', t('Turn off'), 'btn-primary'));
}

async function _pqDetails() {
    const c = _pq.card;
    _pq.sure = false;
    _pqShow('details', t('Details'), _pqSpin(t('Checking…')), _pqButton('close', tc('button', 'Close')));
    const turn = _pq.turn;
    let html;
    try {
        const res = await fetch('/api/readiness?' + new URLSearchParams({ lang: window.TM_LOCALE || 'en', ...(_tlsSrv() ? { server: _tlsSrv() } : {}) }));
        const data = res.ok ? await res.json() : null;
        html = data && data.ok && Array.isArray(data.reasons) ? _pqrHtml(data) : `<p role="alert">${_esc(res.ok ? t('The check failed') : await _errText(res, t('The check failed')))}</p>`;
    } catch (e) { html = `<p role="alert">${_esc(_netErrText(e, t('The check failed')))}</p>`; }
    if (turn !== _pq.turn) return;
    const clean = c && c.state === 'off' && c.profiles ? `<h3>${th('Clean up')}</h3><p>${th('The sites you chose still have the TLS profile {name}. It does no harm.', { name: tmHtml(`<code>${_esc(c.profile)}</code>`) })}</p><p>${_pqButton('unkeep', t('Remove the profiles'))}</p><p id="pqSaid" role="alert"></p>` : '';
    document.querySelector('#pqPanel .pqw-body').innerHTML = `<h2 id="pqTitle" tabindex="-1">${th('Details')}</h2>${c && c.link ? _pqHint(th('Traefik Manager reaches this agent through the same Traefik, at {host}. It could lose the agent when that address becomes post-quantum only.', { host: c.link }), 'bad') : ''}${html}${clean}`;
}

const _pqActs = {
    reload: () => { _pq.error = ''; _pq.card = null; _pqPaint(); _pqLoad(); }, start: _pqStart, answer: _pqAnswer, details: _pqDetails, show: _pqBack, close: pqClose, off: _pqOff, one: _pqOne, two: _pqTwo,
    run: () => _pqRun(false), anyway: () => _pqRun(true),
    again: async () => { _pqShow('wait', t('One moment…'), _pqSpin(t('Checking…')), '', 1); const c = await _pqLoad(); if (c && c.offer && !c.left) _pqStart(); else { _pq.step = ''; pqClose(); } },
    drop: async () => { if (await _pqSend('off')) { _pq.said = null; await refreshTlsOptionsTab(); } },
    offnow: async () => { if (await _pqSend('off')) await _pqDone(_pq.lost || t('Turned off. All sites accept older devices again.'), _pq.lost ? 'bad' : 'good'); },
    keep: async () => { if (await _pqSend('confirm')) await _pqDone(t('Saved. If a device has trouble later, press Change and let its site accept older devices.')); },
    back: async () => { if (await _pqSend('back')) await _pqDone(_pq.stays ? t('Went back. The sites are as before, and Traefik Manager now accepts older devices.') : t('Went back. The same devices can connect as before.')); },
    more: async () => { if (await _pqSend('more')) { await _pqLoad(); await _pqAnswer(); } },
    unkeep: async () => { if (await _pqSend('unkeep')) { await _pqAgain(3000); await _pqDone(_pq.lost || t('The profiles were removed.'), _pq.lost ? 'bad' : 'good'); } },
};

document.addEventListener('click', e => {
    const act = e.target.closest?.('[data-pq]'), row = e.target.closest?.('[data-pq-row]'), tm = row?.dataset.pqRow === 'tm';
    if (act && _pqHeld() && act.closest('#pqCard')) { _pqBack(); return; }
    if (act && !act.disabled) { _pqActs[act.dataset.pq]?.(); return; }
    if (!row) return;
    const r = tm ? { keep: !_pq.tmStrict } : _pq.draft[Number(row.dataset.pqRow)];
    r.keep = !r.keep;
    r.touched = true;
    if (tm) { _pq.tmStrict = !r.keep; document.getElementById('pqTm').innerHTML = _pqTmText(); }
    row.classList.toggle('on', r.keep);
    row.setAttribute('aria-checked', String(r.keep));
    document.getElementById('pqState' + row.dataset.pqRow).textContent = r.keep ? t('Accepts older devices') : t('Post-quantum only');
});

document.addEventListener('change', e => {
    if (e.target.id !== 'pqMore' || !e.target.value) return;
    const r = _pq.card.rows.find(x => x.id === e.target.value);
    _pq.draft.push({ ...r, added: true, keep: true });
    _pqOne();
    document.querySelector(`[data-pq-row="${_pq.draft.length - 1}"]`)?.focus();
});

document.addEventListener('keydown', e => {
    const panel = document.getElementById('pqPanel');
    if (e.key !== 'Tab' || !panel?.classList.contains('open') || _detailDockActive() || document.getElementById('tmWayLost')) return;
    const all = [...panel.querySelectorAll('button:not([disabled]), select, input, summary, pre[tabindex]')].filter(x => x.offsetParent), at = document.activeElement;
    if (!all.length) { e.preventDefault(); return; }
    if (!panel.contains(at) || e.shiftKey && (at === all[0] || at.id === 'pqTitle')) { e.preventDefault(); all[e.shiftKey ? all.length - 1 : 0].focus(); } else if (!e.shiftKey && at === all[all.length - 1]) { e.preventDefault(); all[0].focus(); }
});

function _pqrDate(value) {
    const day = /^\d{4}-\d\d-\d\d$/.test(value || '');
    return tmDate(day ? value + 'T12:00:00' : value, day ? { dateStyle: 'medium' } : { dateStyle: 'medium', timeStyle: 'short' });
}

function _pqrNames(names) {
    const list = names && Array.isArray(names.list) ? names.list : [], more = (names ? Number(names.all) || 0 : 0) - list.length;
    return list.map(n => `<code>${_esc(n)}</code>`).join(' ') + (more > 0 ? ' ' + thn('and {n} more', 'and {n} more', more, { n: tmNumber(more) }) : '');
}

function _pqrPart(title, count, html) {
    return `<details class="pqr-part"><summary>${_esc(title)}${count === '' ? '' : ` <span class="d-n">${_esc(tmNumber(count))}</span>`}</summary><div class="pqr-in">${html}</div></details>`;
}

function _pqrList(rows) {
    return `<ul class="pqr-list">${rows.map(r => `<li>${r}</li>`).join('')}</ul>`;
}

function _pqrTraefik(v) {
    const version = String(v.version || '');
    if (!v.known) return [th('The version of Traefik is not known')];
    return [
        v.strict.length ? th('Traefik {version} can require post-quantum encryption.', { version }) : th('Traefik {version} cannot require post-quantum encryption.', { version }),
        v.default ? th('It already offers it to every client by default.') : th('It does not offer it to clients.'),
        v.logsCurve ? th('It writes the key exchange to the access log.') : th('It does not write the key exchange to the access log.'),
    ];
}

function _pqrState(state) {
    const label = { strict: t('Post-quantum only'), preferred: t('Post-quantum preferred'), classic: t('Classic only'), default: t('Traefik default'), refused: t('Not accepted') }[state] || t('Not in the config files');
    return `<span class="tm-pq tm-pq-${_esc(state === 'unknown' ? 'default' : state)}">${_esc(label)}</span>`;
}

function _pqrHtml(d) {
    const p = d.period || {}, hidden = d.hidden || {}, all = names => (names ? Number(names.all) || 0 : 0);
    const [icon, title, lead] = {
        unused_routes: ['ph-circle-dashed', t('Nothing speaks against it, except:'), ''],
        ready: ['ph-check-circle', t('Ready'), tn('Every encrypted request to a route used post-quantum encryption, on {n} day with traffic.', 'Every encrypted request to a route used post-quantum encryption, on {n} different days.', Number(p.days) || 0, { n: tmNumber(p.days) })],
        not_ready: ['ph-x-circle', t('Not ready'), t('Something has to change first:')],
    }[d.result] || ['ph-question', t('Cannot tell'), t('Nobody can say yet who would be locked out:')];
    const kind = ['ready', 'not_ready', 'unused_routes'].includes(d.result) ? d.result : 'cannot_tell', stray = d.stray || {};
    const share = p.requests && p.from ? `<p class="pqr-text">${th('Counted: {n} encrypted requests since {date}, {share} of them post-quantum.', { n: tmNumber(p.requests), date: _pqrDate(p.from), share: pctText(Number(p.pq) || 0, Number(p.requests)) })}</p>` : '';
    const notes = (d.notes || []).map(n => `<p class="pqr-text pqr-note"><i class="ph-bold ph-info" aria-hidden="true"></i> ${_esc(n.text)}${n.since ? ' (' + _esc(t('since {date}', { date: _pqrDate(n.since) })) + ')' : ''}</p>`).join('')
        + (Number(stray.requests) ? `<p class="pqr-text pqr-note"><i class="ph-bold ph-info" aria-hidden="true"></i> ${thn('{n} request matched no route, {classic} of them without post-quantum encryption. Probably bots, so they do not decide.', '{n} requests matched no route, {classic} of them without post-quantum encryption. Probably bots, so they do not decide.', Number(stray.requests), { n: tmNumber(stray.requests), classic: tmNumber(stray.classic) })}</p>` : '');
    const open = d.reasons.filter(r => !r.stops);
    const why = list => (list.length ? `<ul class="pqr-reasons">${list.map(r => `<li>${_esc(r.text)}${r.routers && all(r.routers) ? ': ' + _pqrNames(r.routers) : ''}${r.code === 'quiet' ? '. ' + th('Open them once with every device you use there.') : ''}</li>`).join('')}</ul>` : '');
    const parts = [_pqrPart('Traefik', '', _pqrList(_pqrTraefik(d.version)))];
    if (d.classic.length) {
        parts.push(_pqrPart(t('Routes with clients that would be locked out'), d.classic.length, _pqrList(d.classic.map(r => `<code>${_esc(r.router)}</code> ${thn('{classic} of {n} request without post-quantum encryption', '{classic} of {n} requests without post-quantum encryption', Number(r.requests) || 0, { classic: tmNumber(r.classic), n: tmNumber(r.requests) })}`
            + (r.lastClassic ? ' · ' + th('Last seen {date}.', { date: _pqrDate(r.lastClassic) }) : '')))));
    }
    if (d.conflicts.length) {
        parts.push(_pqrPart(t('Hosts with two TLS profiles'), d.conflicts.length, _pqrList(d.conflicts.map(c => `<code>${_esc(c.host)}</code> ` + c.routes.map(r => `<code>${_esc(r.router)}</code> ${_esc(r.profile)}`).join(' · ')))
            + `<p class="pqr-text">${th('Traefik then uses the profile {name} for all of them.', { name: tmHtml('<code>default</code>') })}</p>`));
    }
    parts.push(_pqrPart(t('TLS profiles and their routes'), d.profiles.length, _pqrList(d.profiles.map(o => `<code>${_esc(o.name)}</code> ${_pqrState(o.state)} ` + (all(o.routes) ? _pqrNames(o.routes) : th('used by no route'))
        + (o.clientCerts ? ' ' + th('Asks for client certificates.') : '')))));
    const unseen = [[d.quiet, tn('Fewer than {n} request in the log', 'Fewer than {n} requests in the log', d.limits.perRoute, { n: tmNumber(d.limits.perRoute) })], [hidden.tcp, t('TCP routes, never in the access log')], [hidden.unlogged, t('Not written to the access log')],
        [hidden.passthrough, t('Traefik passes the encryption through, the app behind it decides. Nothing changes for them')]].filter(([names]) => all(names));
    if (unseen.length) parts.push(_pqrPart(t('Routes the check cannot see'), unseen.reduce((n, [names]) => n + all(names), 0), _pqrList(unseen.map(([names, why]) => `${_esc(why)}: ${_pqrNames(names)}`))));
    if (d.backends.length) {
        parts.push(_pqrPart(t('Connections to your backends'), d.backends.length, `<p class="pqr-text">${th('Only visitors are checked here. The connections from Traefik to your apps have settings of their own and stay as they are.')}</p>`
            + _pqrList(d.backends.map(b => (b.name ? `<code>${_esc(b.name)}</code>` : th('Static Config')) + ` ${_esc(String(b.kind).toUpperCase())} ${_pqrState(b.state)}`))));
    }
    parts.push(_pqrPart(t('Which apps and devices can do it'), '', `<p class="pqr-text">${th('Checked on {date}. This list is not complete.', { date: tmDate(d.clients.checked + 'T12:00:00Z', { dateStyle: 'medium' }) })}</p>`
        + `<dl class="pqr-clients">${d.clients.list.map(c => `<dt>${_esc(c.name)}</dt><dd>${_esc(c.since)}${c.source ? `<small>${_esc(c.source)}</small>` : ''}</dd>`).join('')}</dl>`));
    return `<div class="pqr-result pqr-${_esc(kind)}"><p class="pqr-verdict"><i class="ph-fill ${icon}" aria-hidden="true"></i> <b>${_esc(title)}</b> ${_esc(lead)}</p>`
        + why(d.reasons.filter(r => r.stops || kind !== 'not_ready')) + (kind === 'not_ready' && open.length ? `<p class="pqr-text">${th('Not known yet either:')}</p>` + why(open) : '') + share + notes
        + `<p class="pqr-text"><b>${th('What this does not prove:')}</b> ${th('a client that was refused is not in the log, and neither is a device that connects rarely. A TV, an old phone or a monitoring service can still be locked out.')}</p></div>`
        + parts.join('');
}
