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

const _pqr = { seq: 0, servers: new Map() };

function _pqrServers() {
    const agents = typeof _agentList !== 'undefined' && Array.isArray(_agentList) ? _agentList : [];
    return [{ id: '', name: tc('button', 'Host') }, ...agents.map(a => ({ id: String(a.id), name: String(a.name) }))];
}

function _pqrBox() {
    let box = document.getElementById('pqReady');
    const tab = document.getElementById('tab-tls');
    if (!box && tab) {
        box = document.createElement('section');
        box.id = 'pqReady';
        box.className = 'pqr';
        box.setAttribute('aria-labelledby', 'pqReadyTitle');
        tab.appendChild(box);
        box.addEventListener('click', e => {
            const btn = e.target.closest('[data-pqr]');
            if (btn) { pqReadyCheck(btn.dataset.pqr); return; }
            const act = e.target.closest('[data-pqs]');
            if (act && act.getAttribute('aria-disabled') !== 'true') _pqsAct(act.closest('[data-pqs-body]').dataset.pqsBody, act.dataset.pqs);
        });
        box.addEventListener('change', e => {
            const field = e.target.closest('[data-pqs-set]');
            if (field) _pqsSet(field.closest('[data-pqs-body]').dataset.pqsBody, field.dataset.pqsSet, field.type === 'checkbox' ? field.checked : field.value);
        });
    }
    return box;
}

function pqReadyReset() {
    _pqr.seq++;
    _pqr.servers.clear();
    _pqs.clear();
    pqReadyDraw();
}

function pqReadyDraw() {
    const box = _pqrBox();
    if (!box) return;
    const held = document.activeElement?.closest?.('#pqReady [data-pqr]')?.dataset.pqr;
    box.innerHTML = `<h2 class="pqr-title" id="pqReadyTitle"><i class="ph-bold ph-shield-check" aria-hidden="true"></i> ${th('Post-quantum only: who would be locked out?')}</h2>`
        + `<p class="pqr-text">${th('Checks who would be locked out if a server accepted only post-quantum encryption. The check changes nothing.')}</p>`
        + _pqrServers().map((s, i) => `<div class="pqr-server" role="group" aria-labelledby="pqrName${i}"><div class="pqr-head"><h3 id="pqrName${i}">${_esc(s.name)}</h3>`
            + `<button type="button" class="btn-secondary text-xs" data-pqr="${_esc(s.id)}" aria-describedby="pqrName${i}"></button></div><div class="pqr-body" role="status" aria-live="polite" data-pqr-body="${_esc(s.id)}"></div><div class="pqs" data-pqs-body="${_esc(s.id)}"></div></div>`).join('');
    _pqrServers().forEach(s => _pqrPaint(s.id));
    if (held !== undefined) _pqrFind('data-pqr', held)?.focus({ preventScroll: true });
}

function _pqrFind(attribute, id) {
    return [...(_pqrBox()?.querySelectorAll(`[${attribute}]`) || [])].find(e => e.getAttribute(attribute) === id) || null;
}

function _pqrPaint(id) {
    const now = _pqr.servers.get(id) || {}, body = _pqrFind('data-pqr-body', id), btn = _pqrFind('data-pqr', id);
    if (btn) {
        btn.setAttribute('aria-disabled', String(!!now.busy));
        btn.textContent = now.data || now.error ? t('Check again') : t('Check');
    }
    if (!body) return;
    body.innerHTML = now.busy ? `<p class="pqr-text"><i class="ph-light ph-spinner-gap animate-spin" aria-hidden="true"></i> ${th('Checking…')}</p>`
        : now.error ? `<p class="pqr-text pqr-bad"><i class="ph-bold ph-warning" aria-hidden="true"></i> ${_esc(now.error)}</p>`
        : now.data ? _pqrHtml(now.data) : '';
    _pqsPaint(id);
}

async function pqReadyCheck(id) {
    if ((_pqr.servers.get(id) || {}).busy) return;
    const seq = _pqr.seq, done = now => { if (seq === _pqr.seq) { _pqr.servers.set(id, now); _pqrPaint(id); } };
    done({ busy: true });
    try {
        const res = await fetch('/api/readiness?' + new URLSearchParams({ lang: window.TM_LOCALE || 'en', ...(id ? { server: id } : {}) }));
        if (!res.ok) { done({ error: await _errText(res, t('The check failed')) }); return; }
        const data = await res.json();
        done(data && data.ok && Array.isArray(data.reasons) ? { data } : { error: t('The check failed') });
    } catch (e) {
        done({ error: _netErrText(e, t('The check failed')) });
    }
}

function pqReadyOpen() {
    switchTab('tls');
    const id = _tlsSrv();
    pqReadyDraw();
    _pqrBox()?.scrollIntoView({ block: 'start' });
    pqReadyCheck(id);
}

function _pqrDate(value) {
    return tmDate(value, { dateStyle: 'medium', timeStyle: 'short' });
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

const _pqs = new Map();

function _pqsName(id) {
    return (_pqrServers().find(s => s.id === id) || {}).name || id;
}

function _pqsPaint(id, focus) {
    const body = _pqrFind('data-pqs-body', id), ready = _pqr.servers.get(id) || {}, now = _pqs.get(id) || {};
    if (!body) return;
    const at = document.activeElement, open = [...body.querySelectorAll('details')].map(d => d.open);
    if (!focus && at && at !== body && body.contains(at)) focus = at.dataset.pqs ? `[data-pqs="${at.dataset.pqs}"]` : at.dataset.pqsSet ? `[data-pqs-set="${at.dataset.pqsSet}"]` : at.classList.contains('pqs-after') ? '.pqs-after' : '.pqs-title';
    body.innerHTML = ready.data && !ready.busy ? _pqsHtml(id, now) : '';
    const parts = [...body.querySelectorAll('details')];
    if (parts.length === open.length) parts.forEach((d, i) => { d.open = open[i]; });
    if (focus) (body.querySelector(focus) || body.querySelector('.pqs-title'))?.focus();
}

function _pqsPut(id, more, focus) {
    _pqs.set(id, { ...(_pqs.get(id) || {}), ...more });
    _pqsPaint(id, focus);
}

function _pqsSet(id, key, value) {
    const now = _pqs.get(id) || {};
    if (key === 'file') { _pqsLook(id, { file: value }, '[data-pqs-set="file"]'); return; }
    _pqsPut(id, { ticks: { ...now.ticks, [key]: value } }, `[data-pqs-set="${key}"]`);
}

function _pqsAct(id, what) {
    const now = _pqs.get(id) || {};
    if (what === 'look') _pqsLook(id, {}, '.pqs-title');
    else if (what === 'close') { _pqs.delete(id); _pqsPaint(id, '[data-pqs=look]'); }
    else if (what === 'copy') _writeClipboard(now.plan.yaml).then(() => showToast(tc('label', 'Copied'), 'success')).catch(_copyFailed);
    else if (what === 'test') _pqsLook(id, {}, '[data-pqs="test"]');
    else _pqsSave(id, what);
}

function _pqsAsk(id, more) {
    return '/api/post-quantum-only?' + new URLSearchParams({ lang: window.TM_LOCALE || 'en', hostname: location.hostname, port: location.port || '443', ...(id ? { server: id } : {}), ...more });
}

async function _pqsLook(id, more, focus, again) {
    const seq = _pqr.seq, was = _pqs.get(id) || {}, choice = { file: '', ...was.choice, ...more };
    _pqsPut(id, { choice, busy: true, error: '', again: false });
    let next;
    try {
        const res = await fetch(_pqsAsk(id, choice.file ? { file: choice.file } : {}));
        const data = res.ok ? await res.json() : null;
        next = data && data.ok && data.own ? { plan: data, ticks: was.ticks || {} } : { error: res.ok ? t('The change could not be loaded') : await _errText(res, t('The change could not be loaded')) };
    } catch (e) {
        next = { error: _netErrText(e, t('The change could not be loaded')) };
    }
    if (seq !== _pqr.seq || !_pqs.has(id)) return;
    if (next.plan) localStorage.setItem('tmWayIdle', String(next.plan.idle));
    _pqsPut(id, { ...next, busy: false }, focus);
    if (next.plan) await _pqsTest(id, again);
}

async function _pqsTest(id, again) {
    const seq = _pqr.seq, p = (_pqs.get(id) || {}).plan;
    if (!p) return;
    const still = () => seq === _pqr.seq && _pqs.has(id) && _pqs.get(id).plan === p;
    if (p.own.state === 'open') {
        if (still()) _pqsPut(id, { way: null, testing: true });
        let way = [];
        for (let i = 0; i < (_pqsFresh(_pqs.get(id)) ? 3 : 1); i++) {
            if (i) await new Promise(r => setTimeout(r, _pqs.wait ?? 3000));
            await _tmWayAgain();
            try { way = (await (await fetch(_pqsAsk(id, { test: '1' }))).json()).way || []; } catch (e) {}
            if (!still()) return;
            if (_pqsWaySure({ plan: p, way })) break;
        }
        _pqsPut(id, { way, testing: false });
        if (!way.length && !again) {
            await _tmWayAgain();
            if (still()) await _pqsLook(id, {}, undefined, true);
            return;
        }
    }
    const browser = p.here ? await _pqsBrowser(id) : { browser: '', reason: '' };
    if (still()) _pqsPut(id, { browser });
}

function _pqsFresh(now) {
    return !!now.after && now.after.what === 'keep' && now.after.state === 'done';
}

function _pqsClosed(way) {
    return Array.isArray(way) && way.some(w => w.result === 'misdirected' || w.result === 'refused');
}

async function _pqsBrowser(id) {
    const unknown = { browser: 'unknown', reason: 'not_seen' };
    try {
        const { mark } = await (await fetch(_pqsAsk(id, { mark: 'new' }))).json();
        if (!/^[0-9a-f]{32}$/.test(mark || '')) return unknown;
        if (!(await fetch('/api/post-quantum-only?' + new URLSearchParams({ mark }), { cache: 'no-store' })).ok) return unknown;
        let last = unknown;
        for (let i = 0; i < 4; i++) {
            await new Promise(r => setTimeout(r, _pqs.wait ?? 700));
            last = await (await fetch(_pqsAsk(id, { curve: mark }))).json();
            if (last.browser !== 'unknown' || last.reason !== 'not_in_log') break;
        }
        return { browser: String(last.browser || 'unknown'), reason: String(last.reason || '') };
    } catch (e) {
        return unknown;
    }
}

function _pqsWaySure(now) {
    const own = now.plan.own.state;
    return own === 'none' || own === 'open' && Array.isArray(now.way) && now.way.length > 0 && now.way.every(w => w.result === 'ok' || w.result === 'front');
}

function _pqsReady(now, what) {
    const p = now.plan, ticks = now.ticks || {};
    if (!p) return false;
    if (what === 'on') return p.on.offer && (p.result === 'ready' || !!ticks.accept) && (_pqsWaySure(now) || !!ticks.lockout);
    if (what === 'off') return p.off.offer && (p.state === 'on' || p.undone || !!ticks.force);
    if (what === 'unkeep') return p.unkeep.offer && (!p.unkeep.unsure || !!ticks.unsure) && (p.state === 'off' || !!ticks.lockout);
    return what === 'keep' && p.keep.offer;
}

async function _pqsSave(id, what) {
    const now = _pqs.get(id) || {}, p = now.plan, seq = _pqr.seq, ticks = now.ticks || {};
    if (now.busy || !_pqsReady(now, what)) return;
    _pqsPut(id, { busy: true, error: '', again: false, after: null });
    const body = { server: id, hostname: location.hostname, port: location.port || '443', do: what, seen: p[what].seen, accept: p.result, lockout: !!ticks.lockout, force: !!(ticks.force || ticks.unsure), file: now.choice.file || '' };
    let failed = '';
    try {
        const token = document.querySelector('meta[name="csrf-token"]')?.content || '';
        const res = await fetch('/api/post-quantum-only?' + new URLSearchParams({ lang: window.TM_LOCALE || 'en' }), { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'fetch', 'X-CSRF-Token': token }, body: JSON.stringify(body) });
        if (!res.ok) failed = await _errText(res, t('Nothing was changed'));
    } catch (e) {
        failed = _netErrText(e, t('No answer. Look at the change again to see whether it was saved'));
    }
    if (seq !== _pqr.seq) return;
    if (failed) { _pqsPut(id, { busy: false, error: failed, again: true }, '.pqs-error'); return; }
    if (typeof _dropTlsOptionsCache === 'function') _dropTlsOptionsCache();
    _pqsPut(id, { after: { what, state: 'waiting' }, ticks: {} });
    if (what === 'keep' || what === 'unkeep') {
        await new Promise(r => setTimeout(r, _pqs.wait ?? 4000));
        try { await fetch('/api/way/' + '0'.repeat(32), { cache: 'no-store' }); } catch (e) {}
        await _tmWayAgain();
        if (seq !== _pqr.seq) return;
        _pqsPut(id, { after: { what, state: 'done' } });
    } else {
        const after = await _pqsAfter(id, what, p, seq);
        if (seq !== _pqr.seq) return;
        _pqsPut(id, { after });
        if (after.state === 'lost') { _pqsPut(id, { busy: false }, '.pqs-after'); return; }
    }
    await _pqsLook(id, {});
    if (id === _tlsSrv()) await refreshTlsOptionsTab();
    if (seq === _pqr.seq) _pqsPaint(id, '.pqs-after');
}

async function _pqsAfter(id, what, plan, seq) {
    const before = new Set(plan.errors.map(e => e.router + ' ' + e.error)), out = { what, file: plan.file, folder: plan.folder, errors: [] }, on = what === 'on';
    let lost = 0, seen = null;
    for (let i = 0; i < 6 && seq === _pqr.seq; i++) {
        await new Promise(r => setTimeout(r, _pqs.wait ?? 2500));
        try {
            const res = await fetch('/api/post-quantum-only?' + new URLSearchParams({ after: '1', ...(id ? { server: id } : {}) }), { cache: 'no-store' });
            if (!res.ok) continue;
            seen = (await res.json()).after || null;
            lost = 0;
            if (!seen) continue;
        } catch (e) {
            if (++lost === 3) return { ...out, state: 'lost' };
            continue;
        }
        out.errors = seen.errors.filter(e => !before.has(e.router + ' ' + e.error));
        if (!seen.known || out.errors.length || seen.pq === 'refused') continue;
        if (seen.classic === (on ? 'refused' : 'accepted')) return { ...out, state: 'taken' };
    }
    if (!seen || !seen.known) return { ...out, state: 'unknown' };
    if (out.errors.length || seen.pq === 'refused') return { ...out, state: 'broken' };
    if (seen.classic === (on ? 'accepted' : 'refused')) return { ...out, state: 'not_taken' };
    return { ...out, state: 'unknown' };
}

function _pqsDiff(changes) {
    return changes.map(c => `<p class="pqs-file">${_esc(c.file)}</p><pre class="pqs-diff" dir="ltr" tabindex="0" aria-label="${_esc(t('Change in {file}', { file: c.file }))}">${c.lines.map(l => l.kind === 'gap' ? '<span class="pqs-gap">...</span>'
        : `<span class="${l.kind === '+' ? 'pqs-add' : l.kind === '-' ? 'pqs-del' : ''}">${_esc((l.kind === ' ' ? '  ' : l.kind + ' ') + l.text)}</span>`).join('\n')}</pre>`).join('');
}

function _pqsLines(changes) {
    return changes.length ? `<details class="pqr-part"><summary>${th('What is written')}</summary><div class="pqr-in">${_pqsDiff(changes)}</div></details>` : '';
}

function _pqsTick(key, on, label) {
    return `<label class="pqs-tick"><input type="checkbox" data-pqs-set="${key}"${on ? ' checked' : ''}> <span>${label}</span></label>`;
}

function _pqsWarn(html) {
    return `<p class="pqs-warn"><i class="ph-bold ph-warning" aria-hidden="true"></i> <span>${html}</span></p>`;
}

function _pqsButton(what, label, kind, off) {
    return `<button type="button" class="${_esc(kind)} text-xs" data-pqs="${_esc(what)}" aria-disabled="${!!off}">${_esc(label)}</button>`;
}

function _pqsStep(title, html) {
    return `<section class="pqs-step"><h5>${_esc(title)}</h5>${html}</section>`;
}

function _pqsText(html) {
    return `<p class="pqr-text">${html}</p>`;
}

function _pqsPause(p) {
    return p.here ? _pqsText(th('Pages of Traefik Manager that are open now may lose contact for {time}, also in other tabs. They come back by themselves. Your other sites are not affected.', { time: _tmWayMinutes() }))
        + _pqsWarn(th('Do other sites behind this Traefik use the same wildcard certificate? Then close their tabs first, or the whole browser afterwards. Otherwise they can keep the old connection busy, and this page stays without contact.')) : '';
}

function _pqsOwn(id, p, now) {
    const own = p.own, names = list => _pqrNames({ list, all: list.length }), hosts = own.hosts.join(', ');
    const more = p.also.filter(o => o.state === 'keep'), closed = p.also.filter(o => o.state === 'blocked');
    let out = '';
    if (own.state === 'keep') {
        const all = [...new Set([...own.routes, ...more.flatMap(o => o.routes)])];
        out += _pqsText(thn('Older phones, TVs and browsers would no longer reach {hosts}. To prevent that, {routes} gets a TLS profile of its own with the settings of today.', 'Older phones, TVs and browsers would no longer reach {hosts}. To prevent that, {routes} get a TLS profile of their own with the settings of today.', all.length, { hosts, routes: tmHtml(names(all)) })) + _pqsPause(p) + _pqsLines(p.keep.changes)
            + (p.keep.offer ? `<div class="pqs-row">${_pqsButton('keep', t('Keep Traefik Manager reachable (recommended)'), 'btn-primary', now.busy)}</div>` : _pqsReasons(p.keep));
    } else if (own.state === 'open') {
        out += (!_pqsWaySure(now) ? '' : _pqsText(`<i class="ph-fill ph-check-circle pqs-good" aria-hidden="true"></i> ${thn('{routes} has a TLS profile of its own. {hosts} stays open for every device.', '{routes} have a TLS profile of their own. {hosts} stays open for every device.', own.routes.length, { routes: tmHtml(names(own.routes)), hosts })}`)) + _pqsWay(p, now);
        const rest = [...new Set(more.flatMap(o => o.routes))];
        if (more.length) out += _pqsWarn(thn('{routes} leads to Traefik Manager too and has no such profile yet.', '{routes} lead to Traefik Manager too and have no such profile yet.', rest.length, { routes: tmHtml(names(rest)) })) + _pqsPause(p) + (p.keep.offer ? `<div class="pqs-row">${_pqsButton('keep', t('Keep these reachable too'), 'btn-secondary', now.busy)}</div>` : '');
    } else if (own.state === 'blocked') {
        out += _pqsWarn(`${th('The way to Traefik Manager cannot be kept open here.')} ${_esc(own.why)}.`)
            + (own.label ? _pqsText(`${th('To keep it open, first add a TLS profile named {name}, then this label to the container:', { name: tmHtml('<code>tm-compatible</code>') })} <code dir="ltr">${_esc(own.label)}</code>`) : '')
            + (_pqsFresh(now) ? _pqsBack(p, now) : '');
    } else {
        out += _pqsText(th('This Traefik has no route to {host}, the address you use now, so this way stays. If you also open Traefik Manager through this Traefik under another name, that way takes only post-quantum encryption afterwards.', { host: location.hostname }));
    }
    closed.forEach(o => { out += _pqsWarn(`${thn('{routes} leads to Traefik Manager too and cannot be kept open:', '{routes} lead to Traefik Manager too and cannot be kept open:', o.routes.length, { routes: tmHtml(names(o.routes)) })} ${_esc(o.why)}.`); });
    if ((p.silent || []).length) out += _pqsText(th('These addresses did not answer in time, so Traefik Manager does not know whether they lead here too: {hosts}', { hosts: p.silent.slice(0, 10).join(', ') + (p.silent.length > 10 ? ' (+' + tmNumber(p.silent.length - 10) + ')' : '') }));
    if (own.state !== 'none') out += _pqsText(th('Do you sign in through another app first, for example Authentik or Authelia? That app is not kept open. Older devices can no longer sign in there if it is behind this Traefik.'));
    if (p.signIn) out += _pqsWarn(th('You can sign in through {host}, which is behind this Traefik too and takes only post-quantum encryption afterwards. Make sure that you can also sign in with the password.', { host: p.signIn }));
    if (p.link) {
        out += _pqsWarn(p.link.pq === 'accepted' ? th('Traefik Manager reaches this agent through the same Traefik, at {host}. Its own connection can do post-quantum encryption. Another Traefik Manager that uses this agent, for example version 1.17, may no longer reach it.', { host: p.link.host })
            : th('Traefik Manager reaches this agent through the same Traefik, at {host}, and could not show that its own connection can do post-quantum encryption. It may lose this agent, and with it the way back from this page.', { host: p.link.host }));
    }
    return out;
}

function _pqsKept(now) {
    if (now.after.state !== 'done' || now.after.what !== 'keep') return now.after;
    const own = now.plan ? now.plan.own.state : '', state = own && _pqsWaySure(now) ? 'done' : now.busy || own === 'open' && !Array.isArray(now.way) ? 'testing' : own === 'open' && !_pqsClosed(now.way) ? 'untested' : 'closed';
    return { ...now.after, state };
}

function _pqsBack(p, now) {
    const back = _pqsFresh(now) && p.state === 'off' && p.unkeep.offer && !p.unkeep.unsure, failed = p.own.state !== 'open' || _pqsClosed(now.way);
    return (back && failed ? _pqsWarn(th('Step 1 did not work here. Take it back, then everything is as before.')) : '')
        + `<div class="pqs-row">${back ? _pqsButton('unkeep', t('Take step 1 back'), failed ? 'btn-primary' : 'btn-secondary', now.busy) : ''}${_pqsButton('test', t('Test again'), 'btn-secondary', now.busy)}</div>`;
}

function _pqsWay(p, now) {
    if (now.testing || !Array.isArray(now.way)) return _pqsText(`<i class="ph-light ph-spinner-gap animate-spin" aria-hidden="true"></i> ${th('Testing the way like an older device would…')}`);
    const row = w => ({ ok: th('{host}: an older device reaches Traefik Manager.', { host: w.host }), front: th('{host}: an older device gets through. Something in front of Traefik Manager answered, for example a sign-in page.', { host: w.host }),
        certificate: th('{host}: cannot be tested, because Traefik asks for a client certificate.', { host: w.host }),
        misdirected: th('{host}: Traefik refuses the request (421). The way is closed.', { host: w.host }), refused: th('{host}: an older device is refused. The way is closed.', { host: w.host }) }[w.result] || (w.status ? th('{host}: could not be tested, the answer was HTTP {status}.', { host: w.host, status: w.status }) : th('{host}: could not be tested, Traefik Manager got no connection to this address.', { host: w.host })));
    const bad = _pqsClosed(now.way);
    const list = now.way.length ? `<ul class="pqr-list">${now.way.map(w => `<li>${row(w)}</li>`).join('')}</ul>` : _pqsWarn(th('The way to Traefik Manager could not be tested. There was no result.'));
    return (bad ? `<div class="pqs-bad">${list}</div>` : list) + (_pqsWaySure(now) ? '' : _pqsBack(p, now));
}

function _pqsMine(p, now, switched) {
    const b = now.browser;
    if (!p.here || !b || !b.browser) return '';
    if (b.browser === 'pq') return _pqsText(`<i class="ph-fill ph-check-circle pqs-good" aria-hidden="true"></i> ${th('This browser can do post-quantum encryption.')}`);
    if (b.browser === 'classic') {
        return p.own.state === 'open' ? _pqsText(th('This browser cannot do post-quantum encryption. It still reaches Traefik Manager, but not the routes that change.'))
            : _pqsWarn(`<b>${switched ? th('This browser cannot do post-quantum encryption. It works only until you close it. Then you are locked out. Go back now, or be sure that another device gets in.') : th('This browser cannot do post-quantum encryption. After the switch it no longer reaches Traefik Manager.')}</b>`);
    }
    const reason = { proxy: t('There is a proxy in front of Traefik, for example Cloudflare. Traefik only sees the proxy, not your browser.'), not_json: t('The access log is not JSON.'), no_field: t('The access log does not contain the key exchange.'), no_log: t('The access log cannot be read.') }[b.reason] || t('The request of this browser is not in the access log.');
    const unknown = `${th('Whether this browser can do post-quantum encryption is not known.')} ${_esc(reason)}`;
    return switched && p.own.state !== 'open' ? _pqsWarn(unknown) : _pqsText(unknown);
}

function _pqsByHand(p) {
    const file = tmHtml(`<code dir="ltr">${_esc(p.file)}</code>`), folder = p.folder ? th('in the folder {folder}, as Traefik Manager sees it', { folder: tmHtml(`<code dir="ltr">${_esc(p.folder)}</code>`) }) : th('in the config folder of the agent');
    return _pqsText(`<b>${th('The way back without this page:')}</b> ${th('On the server, open {file} {folder}. Remove {one} and {two} from the profile {name} and save. Traefik takes that without a restart.', { file, folder: tmHtml(folder), one: tmHtml('<code>minVersion</code>'), two: tmHtml('<code>curvePreferences</code>'), name: tmHtml('<code>tls.options.default</code>') })}`);
}

function _pqsAfterHtml(a) {
    if (!a) return '';
    if (a.state === 'waiting') return _pqsText(`<i class="ph-light ph-spinner-gap animate-spin" aria-hidden="true"></i> ${th('Saved. Looking whether Traefik takes the change…')}`);
    const on = a.what === 'on', text = { testing: th('Saved. Testing the way like an older device would…'), untested: th('Saved, but the way to Traefik Manager could not be tested.'), closed: th('Saved, but the way to Traefik Manager is not open for every device.'),
        done: a.what === 'keep' ? th('Saved. The way to Traefik Manager has a profile of its own now.') : th('Saved. The way to Traefik Manager uses the profile default again.'),
        taken: on ? th('Traefik took the change. It now takes only post-quantum encryption.') : th('Traefik took the change. Every client can connect again.'),
        not_taken: th('Traefik did not take the change. Check whether it reads this file and watches it for changes.'),
        broken: on ? th('Something is wrong since the change. Allow all devices again.') : th('Something is wrong since the change. Look at the routes below.'),
        lost: th('This page no longer reaches Traefik Manager. Your browser may be refused now. Use a newer browser, or go back on the server:'),
        unknown: th('Saved, but not checked. Open one of your sites to test it.') }[a.state];
    const errors = (a.errors || []).map(e => `<li><code>${_esc(e.router)}</code> ${_esc(e.error)}</li>`).join('');
    return `<div class="pqs-after pqs-${_esc(a.state)}" tabindex="-1" role="status"><p class="pqr-text"><b>${text}</b></p>${errors ? `<ul class="pqr-list">${errors}</ul>` : ''}${a.state === 'lost' ? _pqsByHand(a) : ''}</div>`;
}

function _pqsRoutes(title, names) {
    const all = names ? Number(names.all) || 0 : 0;
    return all ? `<li>${_esc(title)} (${_esc(tmNumber(all))}): ${_pqrNames(names)}</li>` : '';
}

function _pqsHtml(id, now) {
    const after = _pqsAfterHtml(now.after && _pqsKept(now));
    if (now.after && now.after.state === 'lost') return after;
    const error = now.error ? `<p class="pqr-text pqr-bad pqs-error" role="alert" tabindex="-1"><i class="ph-bold ph-warning" aria-hidden="true"></i> ${_esc(now.error)}</p>${now.again ? `<div class="pqs-row">${_pqsButton('look', t('Look again'), 'btn-secondary')}</div>` : ''}` : '';
    if (now.busy && !now.plan) return _pqsText(`<i class="ph-light ph-spinner-gap animate-spin" aria-hidden="true"></i> ${th('Checking…')}`);
    const p = now.plan;
    if (!p) return `${after}${error}${_pqsButton('look', t('Show what post-quantum only would change'), 'btn-secondary')}`;
    const ticks = now.ticks || {}, name = _pqsName(id);
    const close = `<div class="pqs-row">${_pqsButton('close', tc('button', 'Close'), 'btn-secondary', now.busy)}</div>`, head = text => `<h4 class="pqs-title" tabindex="-1">${_esc(text)}</h4>`;
    const clean = p.unkeep.changes.length || p.unkeep.reasons.length ? _pqsStep(t('Clean up'), _pqsText(th('The profile {name} is no longer needed when no server takes only post-quantum encryption. It does no harm if it stays.', { name: tmHtml('<code>tm-compatible</code>') })) + _pqsPause(p) + _pqsLines(p.unkeep.changes)
        + (p.unkeep.unsure ? _pqsTick('unsure', ticks.unsure, th('Traefik Manager has no note that it made all of this. I have looked at it.')) : '')
        + `<div class="pqs-row">${_pqsButton('unkeep', t('Remove the profile again'), 'btn-secondary', now.busy || !_pqsReady(now, 'unkeep'))}</div>`) : '';
    const undone = p.undone ? _pqsWarn(th('Traefik Manager has a note that this server takes only post-quantum encryption, but the file says otherwise. You took the change back by hand, or it never arrived.')) + `<div class="pqs-row">${_pqsButton('off', t('Remove the note'), 'btn-secondary', now.busy)}</div>` : '';
    if (p.state !== 'off') {
        const words = { on: t('Older devices are refused.'), changed: t('Somebody changed the profile default after Traefik Manager wrote it.'), by_hand: t('The profile default is post-quantum only already. Traefik Manager did not write it.') }[p.state];
        return after + head(t('{name}: post-quantum only is on', { name })) + _pqsText(_esc(words)) + _pqsMine(p, now, true)
            + (p.off.offer ? (p.state === 'on' ? '' : _pqsDiff(p.off.changes) + _pqsTick('force', ticks.force, th('I have looked at the change.'))) + error + `<div class="pqs-row">${_pqsButton('off', t('Allow all devices again'), 'btn-primary', now.busy || !_pqsReady(now, 'off'))}</div>` + (p.state === 'on' ? _pqsLines(p.off.changes) : '') : _pqsReasons(p.off) + error)
            + _pqsStep(t('The way to Traefik Manager'), _pqsOwn(id, p, now)) + close;
    }
    if (!p.on.offer) return after + head(t('{name}: post-quantum only cannot be switched on here', { name })) + _pqsReasons(p.on) + _pqsManual(p) + undone + error + clean + close;
    const conflicts = p.conflicts.map(c => c.host), verdict = { unused_routes: t('Some routes were not used yet'), not_ready: t('Not ready') }[p.result] || t('Cannot tell');
    return after + head(t('Switch {name} to post-quantum only', { name })) + _pqsText(th('Every client that cannot do it is refused. It sees a connection error, not a page.')) + undone
        + _pqsStep(t('Step 1: Keep Traefik Manager reachable'), _pqsOwn(id, p, now))
        + _pqsStep(t('Step 2: Switch'), (p.made && p.files.length > 1 ? `<label class="pqr-text">${th('Write to')} <select class="form-input pqs-select" data-pqs-set="file">${p.files.map(f => `<option${f === p.file ? ' selected' : ''}>${_esc(f)}</option>`).join('')}</select></label>` : '')
            + `<ul class="pqr-list">${_pqsRoutes(t('These routes will refuse older devices'), p.covered)}${_pqsRoutes(t('Not affected, they have a profile of their own'), p.apart)}${_pqsRoutes(t('Not affected, encrypted by the app itself'), p.passthrough)}`
            + (conflicts.length ? `<li>${th('Routes with different profiles on one host use the profile default, so they are affected too: {hosts}', { hosts: conflicts.join(', ') })}</li>` : '')
            + (p.classic ? `<li>${thn('{n} request came without post-quantum encryption', '{n} requests came without post-quantum encryption', p.classic, { n: tmNumber(p.classic) })}${p.period.from ? ' (' + th('since {date}', { date: _pqrDate(p.period.from) }) + ')' : ''}</li>` : '') + '</ul>'
            + _pqsLines(p.on.changes) + _pqsMine(p, now, false) + _pqsByHand(p)
            + (p.result === 'ready' ? '' : _pqsTick('accept', ticks.accept, th('The check says: {result}. I have read what it found and switch anyway.', { result: verdict })))
            + (_pqsWaySure(now) ? '' : _pqsTick('lockout', ticks.lockout, p.own.state === 'keep' ? th('Skip step 1. I know how to undo this on the server.') : th('I know how to undo this on the server.'))) + error
            + `<div class="pqs-row">${_pqsButton('on', t('Switch to post-quantum only'), 'btn-primary btn-red', now.busy || !_pqsReady(now, 'on'))}</div>`) + clean + close;
}

function _pqsReasons(step) {
    return step.reasons.length ? `<ul class="pqr-list">${step.reasons.map(r => `<li>${_esc(r.text)}</li>`).join('')}</ul>` : '';
}

function _pqsManual(p) {
    return p.names.length ? _pqsText(th('To do it by hand, add these lines to the profile default Traefik already uses. Make a new one only if there is none anywhere, two of them can stop every route:')) + `<pre class="pqs-diff" dir="ltr" tabindex="0">${_esc(p.yaml)}</pre><div class="pqs-row"><button type="button" class="btn-secondary text-xs" data-pqs="copy">${thc('button', 'Copy')}</button></div>` : '';
}
