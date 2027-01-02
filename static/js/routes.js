let currentProtoFilter = 'all';
let _routeWasComposite = false;
let _routeCardEls = [];

let _apiStatusFilter = '';
let _routeEpFilter = '';

function filterApiStatus(v) {
    _apiStatusFilter = _apiStatusFilter === v ? '' : v;
    filterRoutes();
}

function filterRouteEntryPoint(name) {
    _routeEpFilter = _routeEpFilter === name ? '' : name;
    filterRoutes();
}

function clearRouteApiFilters() {
    _apiStatusFilter = '';
    _routeEpFilter = '';
}

function filterProto(proto) {
    clearRouteApiFilters();
    currentProtoFilter = proto;
    ['all','HTTP','TCP','UDP'].forEach(p => {
        const btn = document.getElementById('filter' + (p === 'all' ? 'All' : p));
        if (btn) btn.className = 'proto-btn text-xs px-3 py-1.5';
    });
    const activeClass = proto === 'all' ? 'active-http' : proto === 'http' ? 'active-http' : proto === 'tcp' ? 'active-tcp' : 'active-udp';
    const btnId = proto === 'all' ? 'filterAll' : 'filter' + proto.toUpperCase();
    document.getElementById(btnId).className = `proto-btn ${activeClass} text-xs px-3 py-1.5`;
    filterRoutes();
}

let currentRouteDomainFilter = '';
let currentRouteStatusFilter = 'all';

function filterRouteStatus(status) {
    clearRouteApiFilters();
    currentRouteStatusFilter = status;
    ['all','active','inactive'].forEach(s => {
        const btn = document.getElementById('filterStatus-' + s);
        if (btn) btn.className = 'proto-btn text-xs px-3 py-1.5';
    });
    const cls = status === 'active' ? 'active-http' : status === 'inactive' ? 'active-muted' : 'active-http';
    const btn = document.getElementById('filterStatus-' + status);
    if (btn) btn.className = `proto-btn ${cls} text-xs px-3 py-1.5`;
    filterRoutes();
}

function pickRouteDomain(val, label) {
    clearRouteApiFilters();
    currentRouteDomainFilter = val;
    document.getElementById('dd-route-domain-label').textContent = label;
    const btn = document.getElementById('dd-route-domain-btn');
    if (btn) btn.classList.toggle('active', !!val);
    document.querySelectorAll('#dd-route-domain-menu .live-dd-item').forEach(el => {
        el.classList.toggle('active', el.textContent.trim() === label);
    });
    toggleLiveDd('dd-route-domain');
    filterRoutes();
}

function clearRouteDeepFilters() {
    clearRouteApiFilters();
    filterRoutes();
}

function _renderRouteDeepFilters() {
    const bar = document.getElementById('routeDeepFilters');
    if (!bar) return;
    const chips = [];
    if (_routeEpFilter) {
        chips.push(['ph-door-open', t('entry point'), _routeEpFilter, 'filterRouteEntryPoint', _routeEpFilter]);
    }
    if (_apiStatusFilter) {
        chips.push(['ph-pulse', 'status', _apiStatusFilter, 'filterApiStatus', _apiStatusFilter]);
    }
    if (!chips.length) { bar.style.display = 'none'; bar.innerHTML = ''; return; }
    bar.innerHTML = chips.map(([icon, label, value, clear, arg]) =>
        '<button type="button" class="route-deep-chip" onclick="' + clear + '(' + _jsArg(arg) + ');filterRoutes()">'
        + '<i class="ph-bold ' + icon + '"></i>'
        + '<span class="route-deep-label">' + _esc(label) + '</span>'
        + '<span class="route-deep-value">' + _esc(value) + '</span>'
        + '<i class="ph-bold ph-x"></i></button>').join('');
    bar.style.display = 'flex';
}

function filterRoutes() {
    const q = document.getElementById('searchRoutes').value.toLowerCase();
    _renderRouteDeepFilters();
    let visible = 0;
    for (const card of _routeCardEls) {
        const name    = card.dataset.name || '';
        const proto   = card.dataset.protocol || '';
        const domains = (card.dataset.domains || '').split('|').filter(Boolean);
        const enabled = card.dataset.enabled !== 'false';
        const eps = (card.dataset.eps || '').split('|').filter(Boolean);
        const show =
            (!q || name.includes(q)) &&
            (currentProtoFilter === 'all' || proto === currentProtoFilter) &&
            (!currentRouteDomainFilter || domains.some(d => d === currentRouteDomainFilter || d.endsWith('.' + currentRouteDomainFilter))) &&
            (currentRouteStatusFilter === 'all' || (currentRouteStatusFilter === 'active' && enabled) || (currentRouteStatusFilter === 'inactive' && !enabled)) &&
            (!_apiStatusFilter || card.dataset.apistatus === _apiStatusFilter || card.dataset.apibound === _apiStatusFilter || card.dataset.health === _apiStatusFilter) &&
            (!_routeEpFilter || eps.includes(_routeEpFilter));
        card.style.display = show ? '' : 'none';
        if (show) visible++;
    }
    const emptyEl = document.getElementById('routeEmpty');
    if (emptyEl && _routeCardEls.length > 0) {
        if (visible === 0) {
            const emptyText = document.getElementById('routeEmptyText');
            const sub = document.getElementById('routeEmptySub');
            const cta = document.getElementById('routeEmptyCta');
            if (emptyText) emptyText.textContent = t('No routes match your filters');
            if (sub) {
                if (_routeEpFilter) {
                    sub.textContent = t('No route binds the entry point {routeEpFilter}.', { routeEpFilter: _routeEpFilter });
                    sub.style.display = '';
                } else if (_apiStatusFilter) {
                    sub.textContent = t('No route currently reports status {apiStatusFilter}.', { apiStatusFilter: _apiStatusFilter });
                    sub.style.display = '';
                } else {
                    sub.style.display = 'none';
                }
            }
            if (cta) {
                if (_routeEpFilter || _apiStatusFilter) {
                    cta.style.display = 'inline-flex';
                    cta.setAttribute('onclick', 'clearRouteDeepFilters()');
                    cta.innerHTML = `<i class="ph-bold ph-x"></i> ${th('Clear filter')}`;
                } else {
                    cta.style.display = 'none';
                }
            }
            emptyEl.style.display = '';
        } else {
            emptyEl.style.display = 'none';
        }
    }
}

let currentProto = 'http';

const _svcRefMode = { http: false, tcp: false, udp: false };
const _svcDetach = { http: false, tcp: false, udp: false };
const _SVC_LIVE_HOST_RE = /^(?:[A-Za-z0-9_.-]{1,253}|\[[0-9A-Fa-f:.]{2,45}\])$/;
const _SVC_LIVE_MAX = 20;
const _SVC_MANUAL_IDS = {
    http: ['httpBackendsHead', 'httpTargetGrid', 'httpBackendRows', 'httpBackendsHint', 'httpLbAdvanced', 'httpSkipVerifyRow', 'httpServerNameRow', 'httpBackendTimeoutsRow', 'httpBackend38Row'],
    tcp:  ['tcpTargetGrid', 'tcpBackendRows', 'tcpBackendsFoot', 'tcpPriorityRow', 'tcpTransportBlock'],
    udp:  ['udpTargetGrid', 'udpBackendRows', 'udpBackendsFoot'],
};

function _svcRefSelect(proto) {
    return document.getElementById('serviceRef' + proto.charAt(0).toUpperCase() + proto.slice(1));
}

function setServiceRefMode(proto, on, opts) {
    _svcRefMode[proto] = !!on;
    const activeCls = { http: 'active-http', tcp: 'active-tcp', udp: 'active-udp' }[proto];
    const mBtn = document.getElementById(proto + 'SvcModeManualBtn');
    const rBtn = document.getElementById(proto + 'SvcModeRefBtn');
    if (mBtn) { mBtn.classList.toggle(activeCls, !on); mBtn.disabled = !!(opts && opts.lockManual); mBtn.style.opacity = (opts && opts.lockManual) ? '0.5' : ''; }
    if (rBtn) rBtn.classList.toggle(activeCls, !!on);
    const refEl = document.getElementById(proto + 'RefBackend');
    if (refEl) refEl.style.display = on ? '' : 'none';
    _svcDetach[proto] = false;
    const hint = document.getElementById(proto + 'PortShortcutHint');
    if (hint) hint.style.display = 'none';
    _SVC_MANUAL_IDS[proto].forEach(id => {
        const el = document.getElementById(id);
        if (el) el.style.display = on ? 'none' : '';
    });
    if (typeof currentProto !== 'undefined' && currentProto === proto) setProtocol(proto);
}

let _inflightServicesList = null;

async function _ensureServicesList() {
    const have = window._tmServices;
    if (have && have.liveLoaded) return have;
    if (_inflightServicesList) return _inflightServicesList;
    const server = _activeAgent ? _activeAgent.id : '';
    _inflightServicesList = (async () => {
        const out = Object.assign({ http: [], tcp: [], udp: [], live: { http: [], tcp: [], udp: [] }, liveLoaded: false },
                                  window._tmServices || {});
        const jobs = [agentFetch('/api/traefik/services').then(r => r.json()).then(live => {
            ['http', 'tcp', 'udp'].forEach(pr => {
                out.live[pr] = (live[pr] || []).map(sv => ({
                    name: String(sv.name || ''),
                    provider: sv.provider || String(sv.name || '').split('@')[1] || '',
                    servers: _liveServersOf(pr, sv)
                })).filter(sv => sv.name && sv.provider && sv.provider !== 'file');
            });
            out.liveLoaded = true;
        }).catch(() => {})];
        if (!window._tmServices) {
            const url = _activeAgent ? '/api/agents/' + _activeAgent.id + '/routes' : '/api/routes';
            jobs.push(fetch(url, { headers: { 'X-Requested-With': 'fetch' } }).then(r => r.json()).then(data => {
                const own = data.services || {};
                ['http', 'tcp', 'udp'].forEach(pr => { out[pr] = own[pr] || []; });
            }).catch(() => {}));
        }
        await Promise.all(jobs);
        if ((_activeAgent ? _activeAgent.id : '') === server) window._tmServices = out;
        return out;
    })();
    _inflightServicesList.catch(() => {}).then(() => { _inflightServicesList = null; });
    return _inflightServicesList;
}

async function _populateServiceRefSelect(proto, selected) {
    const sel = _svcRefSelect(proto);
    if (!sel) return;
    const data = await _ensureServicesList();
    const own  = data[proto] || [];
    const live = ((data.live || {})[proto] || []);
    const groups = {};
    live.forEach(sv => { (groups[sv.provider] = groups[sv.provider] || []).push(sv.name); });
    if (proto === 'http' && !(groups.internal || []).includes('noop@internal')) {
        groups.internal = (groups.internal || []).concat('noop@internal');
    }
    const opt = n => `<option value="${_esc(n)}">${_esc(n)}</option>`;
    let html = own.length ? `<optgroup label="${th('This config')}">${own.map(opt).join('')}</optgroup>` : '';
    Object.keys(groups).sort().forEach(pr => {
        const names = [...new Set(groups[pr])].sort();
        html += `<optgroup label="${th('{provider} (read only)', { provider: pr })}">${names.map(opt).join('')}</optgroup>`;
    });
    sel.innerHTML = html;
    const known = own.concat(live.map(sv => sv.name)).concat(groups.internal || []);
    if (selected && !known.includes(selected)) {
        sel.insertAdjacentHTML('afterbegin', opt(selected));
    }
    if (selected) sel.value = selected;
    _updateRefTarget(proto);
}

function _updateRefTarget(proto) {
    const el = document.getElementById(proto + 'RefTarget');
    const sel = _svcRefSelect(proto);
    if (!el || !sel) return;
    const bare = (sel.value || '').split('@')[0];
    const pool = window._lastRenderedApps || (typeof APP_DATA !== 'undefined' ? APP_DATA : []) || [];
    const owner = pool.find(a => a.protocol === proto && ((a.service_name || '').split('@')[0]) === bare
        && a.target && a.target !== 'N/A');
    if (_renderRefLive(proto)) {
        el.style.display = 'none';
    } else if (owner) {
        el.textContent = '\u2192 ' + owner.target + ((owner.servers || []).length > 1 ? ' ' + t('(+{count} more)', { count: owner.servers.length - 1 }) : '');
        el.style.display = '';
    } else {
        el.style.display = 'none';
    }
}

function _svcLivePort(raw) {
    const s = String(raw == null ? '' : raw);
    if (!/^\d{1,5}$/.test(s)) return '';
    const n = Number(s);
    return n >= 1 && n <= 65535 ? String(n) : '';
}

function _liveServerOf(proto, raw) {
    if (!raw || typeof raw !== 'object') return null;
    if (proto === 'http') {
        const url = typeof raw.url === 'string' ? raw.url.trim() : '';
        if (!url || url.length > 300) return null;
        let u;
        try { u = new URL(url); } catch (e) { return null; }
        const scheme = u.protocol === 'http:' ? 'http' : u.protocol === 'https:' ? 'https' : '';
        if (!scheme || u.username || u.password || u.search || u.hash || (u.pathname && u.pathname !== '/')) return null;
        const port = u.port ? _svcLivePort(u.port) : (scheme === 'https' ? '443' : '80');
        if (!port || !_SVC_LIVE_HOST_RE.test(u.hostname)) return null;
        return { scheme, host: u.hostname, port };
    }
    const addr = typeof raw.address === 'string' ? raw.address.trim() : '';
    if (!addr || addr.length > 300) return null;
    const i = addr.lastIndexOf(':');
    if (i < 1) return null;
    const host = addr.slice(0, i);
    const port = _svcLivePort(addr.slice(i + 1));
    if (!port || !_SVC_LIVE_HOST_RE.test(host)) return null;
    return { host, port };
}

function _liveServersOf(proto, sv) {
    const lb = sv && sv.loadBalancer && typeof sv.loadBalancer === 'object' ? sv.loadBalancer : {};
    const list = Array.isArray(lb.servers) ? lb.servers.slice(0, _SVC_LIVE_MAX) : [];
    return list.map(s => _liveServerOf(proto, s)).filter(Boolean);
}

function _liveServerText(s) {
    return (s.scheme ? s.scheme + '://' : '') + s.host + ':' + s.port;
}

function _refLiveService(proto) {
    const sel = _svcRefSelect(proto);
    const name = sel ? (sel.value || '') : '';
    if (!name) return null;
    const live = (((window._tmServices || {}).live || {})[proto] || []);
    const sv = live.find(s => s.name === name);
    return sv && sv.provider !== 'file' && sv.provider !== 'internal' && (sv.servers || []).length ? sv : null;
}

function _renderRefLive(proto) {
    const box = document.getElementById(proto + 'RefLive');
    const txt = document.getElementById(proto + 'RefLiveText');
    if (!box || !txt) return false;
    const sv = _refLiveService(proto);
    if (!sv) {
        box.style.display = 'none';
        txt.textContent = '';
        return false;
    }
    const n = sv.servers.length;
    txt.textContent = t('Traefik sends traffic to {address}', { address: _liveServerText(sv.servers[0]) })
        + (n > 1 ? ' ' + t('(+{count} more)', { count: n - 1 }) : '');
    box.style.display = '';
    return true;
}

function _useAnotherPort(proto) {
    const sv = _refLiveService(proto);
    if (!sv) return;
    const servers = sv.servers.slice(0, _SVC_LIVE_MAX);
    setServiceRefMode(proto, false);
    _clearBackendRows(proto);
    if (proto === 'http') _resetBackendKinds();
    const ids = proto === 'http' ? ['targetIp', 'targetPort'] :
                proto === 'tcp'  ? ['targetIpTcp', 'targetPortTcp'] : ['targetIpUdp', 'targetPortUdp'];
    const hostEl = document.getElementById(ids[0]);
    const portEl = document.getElementById(ids[1]);
    const first = servers[0];
    if (hostEl) hostEl.value = first.host;
    if (portEl) portEl.value = first.port;
    if (proto === 'http') {
        const sc = document.getElementById('scheme');
        if (sc) sc.value = first.scheme;
    }
    servers.slice(1).forEach(s => addBackendRow(proto, { scheme: s.scheme, host: s.host, port: s.port }));
    _svcDetach[proto] = true;
    const label = document.getElementById(proto + 'PortShortcutLabel');
    if (label) label.textContent = 'traefik.' + proto + '.services.' + sv.name.split('@')[0] + '.loadbalancer.server.port';
    const hint = document.getElementById(proto + 'PortShortcutHint');
    if (hint) hint.style.display = '';
    if (portEl) {
        portEl.focus();
        if (typeof portEl.select === 'function') portEl.select();
    }
}

function _detectServiceRef(app, proto, svcList) {
    const raw = app.service_name || '';
    const bare = raw.split('@')[0];
    if (!raw || bare === app.name + '-service') return { refMode: false, raw: '' };
    const pool = window._lastRenderedApps || (typeof APP_DATA !== 'undefined' ? APP_DATA : []) || [];
    const refs = pool.filter(a => a.protocol === proto && ((a.service_name || '').split('@')[0]) === bare).length;
    const savedService = app.enabled === false && (app.servers || []).length > 0;
    return { refMode: (!svcList.includes(bare) && !savedService) || refs > 1, raw };
}

function setProtocol(proto) {
    currentProto = proto;
    document.getElementById('protocolHidden').value = proto;

    
    ['http','tcp','udp'].forEach(p => {
        document.getElementById('proto' + p.toUpperCase()).className = 'proto-btn';
    });
    const cls = { http: 'active-http', tcp: 'active-tcp', udp: 'active-udp' };
    document.getElementById('proto' + proto.toUpperCase()).className = `proto-btn ${cls[proto]}`;

    
    document.querySelectorAll('.protocol-section').forEach(s => s.classList.remove('active'));
    document.getElementById(proto + 'Section').classList.add('active');

    
    document.getElementById('targetIp').required = proto === 'http' && !_svcRefMode.http;
    document.getElementById('targetPort').required = proto === 'http' && !_svcRefMode.http;
    if (document.getElementById('targetIpTcp')) {
        document.getElementById('targetIpTcp').required = proto === 'tcp' && !_svcRefMode.tcp;
        document.getElementById('targetPortTcp').required = proto === 'tcp' && !_svcRefMode.tcp;
    }
    if (document.getElementById('targetIpUdp')) {
        document.getElementById('targetIpUdp').required = proto === 'udp' && !_svcRefMode.udp;
        document.getElementById('targetPortUdp').required = proto === 'udp' && !_svcRefMode.udp;
    }
}

let _httpRuleFitsSimple = true;
let _httpRuleAdvTouched = false;

function _fitHttpRule(el) {
    if (!el || !el.offsetParent) return;
    el.style.height = 'auto';
    el.style.height = (el.scrollHeight + el.offsetHeight - el.clientHeight) + 'px';
}

function _onHttpRuleInput(el) {
    _httpRuleAdvTouched = true;
    if (/[\r\n]/.test(el.value)) {
        const pos = el.selectionStart;
        el.value = el.value.replace(/\s*[\r\n]+\s*/g, ' ');
        el.setSelectionRange(Math.min(pos, el.value.length), Math.min(pos, el.value.length));
    }
    _fitHttpRule(el);
}

function _onHttpRuleKey(event) {
    if (event.key !== 'Enter' || event.isComposing) return;
    event.preventDefault();
    event.target.form?.requestSubmit();
}

function setHttpRuleMode(mode) {
    const isAdv = mode === 'advanced';
    const simpleBtn = document.getElementById('httpModeSimpleBtn');
    const advBtn    = document.getElementById('httpModeAdvancedBtn');
    const simpleFields = document.getElementById('httpSimpleFields');
    const advFields    = document.getElementById('httpAdvancedFields');
    if (simpleBtn) { simpleBtn.classList.toggle('active-http', !isAdv); simpleBtn.classList.toggle('active-http', !isAdv); }
    if (advBtn)    { advBtn.classList.toggle('active-http', isAdv); }
    if (simpleFields) simpleFields.style.display = isAdv ? 'none' : '';
    if (advFields)    advFields.style.display    = isAdv ? '' : 'none';
    const note = document.getElementById('httpSimpleLossNote');
    if (note) note.style.display = !isAdv && !_httpRuleFitsSimple ? '' : 'none';
    const ruleEl = document.getElementById('httpRule');
    if (!ruleEl) return;
    ruleEl.disabled = !isAdv;
    if (isAdv && _httpRuleFitsSimple && !_httpRuleAdvTouched) ruleEl.value = _currentSimpleHttpRule() || ruleEl.value;
    if (isAdv) requestAnimationFrame(() => _fitHttpRule(ruleEl));
}

function _applyServiceTypeNotice(svcType, owned) {
    const editable = !svcType || svcType === 'loadBalancer' || !!owned;
    const notice = document.getElementById('svcTypeNotice');
    if (notice) notice.style.display = editable ? 'none' : 'flex';
    if (!editable) {
        const text = document.getElementById('svcTypeNoticeText');
        if (text) text.textContent = t("This route points at a {svcType} service, which can't be edited here. The target field is ignored on save - edit the service on the Services tab.", { svcType });
    }
    ['targetIp', 'targetPort', 'targetIpTcp', 'targetPortTcp', 'targetIpUdp', 'targetPortUdp'].forEach(id => {
        const el = document.getElementById(id);
        if (el) el.disabled = !editable;
    });
}

const HP_FEATURES = ['geolocation','camera','microphone','fullscreen','autoplay','payment','usb','display-capture','accelerometer','gyroscope','magnetometer'];
const HP_SELF_DEFAULT = ['geolocation','camera','microphone','fullscreen','autoplay'];

function _hpDefaults() {
    const perms = {};
    HP_FEATURES.forEach(f => perms[f] = HP_SELF_DEFAULT.includes(f) ? 'self' : 'block');
    return { perms, hsts: true, nosniff: true, frameDeny: true, referrer: 'strict-origin-when-cross-origin' };
}

function _buildHeadersPresetPerms() {
    const host = document.getElementById('hpPerms');
    if (!host || host.dataset.built) return;
    host.dataset.built = '1';
    HP_FEATURES.forEach(f => {
        const wrap = document.createElement('div');
        wrap.className = 'flex items-center justify-between gap-2';
        wrap.innerHTML = `<span class="text-sm" style="color:var(--text)">${f}</span><select id="hp_perm_${f}" name="hp_perm_${f}" onchange="_hpUserEdited()" class="input-field" style="max-width:9rem"><option value="self">${thc('option', 'self')}</option><option value="all">${thc('option', 'all')}</option><option value="block">${thc('option', 'block')}</option></select>`;
        host.appendChild(wrap);
    });
}

function _applyHeadersPresetToggles(t) {
    HP_FEATURES.forEach(f => {
        const sel = document.getElementById('hp_perm_' + f);
        if (sel) sel.value = (t.perms && t.perms[f]) || 'block';
    });
    document.getElementById('hp_hsts').checked = !!t.hsts;
    document.getElementById('hp_nosniff').checked = !!t.nosniff;
    document.getElementById('hp_frameDeny').checked = !!t.frameDeny;
    document.getElementById('hp_referrer').value = t.referrer || '';
}

function _renderHeadersPresetState(on, custom) {
    document.getElementById('hpBody').style.display = (on && !custom) ? '' : 'none';
    const notice = document.getElementById('hpCustomNotice');
    notice.style.display = (on && custom) ? '' : 'none';
    if (on && custom) {
        const el = document.getElementById('hpCustomName');
        if (el) el.textContent = document.getElementById('serviceName').value + '-headers';
    }
}

function _hpUserEdited() {
    document.getElementById('headersPresetCustom').value = 'false';
    _renderHeadersPresetState(document.getElementById('hpEnabled').checked, false);
}

function _onHeadersPresetToggle(on) {
    document.getElementById('headersPresetEnabled').value = on ? 'true' : 'false';
    document.getElementById('headersPresetCustom').value = 'false';
    _renderHeadersPresetState(on, false);
}

function _resetHeadersPreset() {
    const section = document.getElementById('headersPresetSection');
    if (!section) return;
    _buildHeadersPresetPerms();
    section.style.display = '';
    document.getElementById('hpEnabled').checked = false;
    _applyHeadersPresetToggles(_hpDefaults());
    document.getElementById('headersPresetPresent').value = 'true';
    document.getElementById('headersPresetEnabled').value = 'false';
    document.getElementById('headersPresetCustom').value = 'false';
    _renderHeadersPresetState(false, false);
}

function _applyHeadersPreset(hp) {
    const section = document.getElementById('headersPresetSection');
    if (!section) return;
    _buildHeadersPresetPerms();
    if (!hp) {
        section.style.display = 'none';
        document.getElementById('hpEnabled').checked = false;
        _applyHeadersPresetToggles(_hpDefaults());
        document.getElementById('headersPresetPresent').value = '';
        document.getElementById('headersPresetEnabled').value = 'false';
        document.getElementById('headersPresetCustom').value = 'false';
        _renderHeadersPresetState(false, false);
        return;
    }
    section.style.display = '';
    let state = hp.state;
    if (state === 'custom' && document.getElementById('isEdit').value === 'false') state = 'off';
    const on = state === 'toggles' || state === 'custom';
    const custom = state === 'custom';
    document.getElementById('hpEnabled').checked = on;
    _applyHeadersPresetToggles(hp.toggles || _hpDefaults());
    document.getElementById('headersPresetPresent').value = 'true';
    document.getElementById('headersPresetEnabled').value = on ? 'true' : 'false';
    document.getElementById('headersPresetCustom').value = custom ? 'true' : 'false';
    _renderHeadersPresetState(on, custom);
}

function _streamingBufWarn() {
    const el = document.getElementById('streamingBufWarn');
    if (!el) return;
    const mws = (document.getElementById('middlewares').value || '').split(',').map(s => s.trim());
    el.style.display = mws.some(m => /(?:^|[-_.])(?:buffering|compress)(?:[-_.]|$)/i.test(m)) ? '' : 'none';
}

function _clearStreamingForce() {
    const ph = document.getElementById('passHostHeader');
    if (ph) { ph.disabled = false; delete ph.dataset.streamPrev; }
}

function _renderStreamingState(on) {
    document.getElementById('streamingNote').style.display = on ? '' : 'none';
    const ph = document.getElementById('passHostHeader');
    if (ph) {
        if (on) {
            if (ph.dataset.streamPrev === undefined) ph.dataset.streamPrev = ph.checked ? 'true' : 'false';
            ph.checked = true;
            ph.disabled = true;
        } else {
            ph.disabled = false;
            if (ph.dataset.streamPrev !== undefined) {
                ph.checked = ph.dataset.streamPrev === 'true';
                delete ph.dataset.streamPrev;
            }
        }
    }
    if (on) {
        const el = document.getElementById('streamingTpName');
        if (el) el.textContent = document.getElementById('serviceName').value + '-transport';
        _streamingBufWarn();
    }
}

function _onStreamingToggle(on) {
    document.getElementById('streamingPresetEnabled').value = on ? 'true' : 'false';
    _renderStreamingState(on);
}

function _resetStreamingPreset() {
    const section = document.getElementById('streamingPresetSection');
    if (!section) return;
    _clearStreamingForce();
    section.style.display = '';
    document.getElementById('streamingEnabled').checked = false;
    document.getElementById('streamingPresetPresent').value = 'true';
    document.getElementById('streamingPresetEnabled').value = 'false';
    _renderStreamingState(false);
}

const _ROUTE_38 = {
    httpRouterTimeouts38: ['routerReadTimeout', 'routerWriteTimeout'],
    httpBackend38: ['backendReadTimeout', 'backendWriteTimeout', 'peerCertSans'],
};
const _ROUTE_38_TWIN = { httpBackend38: 'httpBackendSans38' };
let _route38Seq = 0;
const _ROUTE_TP_TLS = ['stMinVersion', 'stMaxVersion', 'stCipherSuites', 'stCurvePreferences'];
let _routeTpTlsFull = false;

function _routeTpTlsWarn() {
    const warn = document.getElementById('stTlsWarn');
    if (!warn) return;
    const min = document.getElementById('stMinVersion');
    const curves = document.getElementById('stCurvePreferences');
    const on = !!min && !min.disabled && _tpTlsStrict(min.value, curves && !curves.disabled ? curves.value : '');
    warn.style.display = on ? '' : 'none';
}

function _gateRouteTpTls(parts) {
    _routeTpTlsFull = _hasTransportTls(parts);
    _gate38(document.getElementById('httpBackendTls'), _atLeast37(parts));
    _gate38(document.getElementById('httpBackendCurves'), _routeTpTlsFull);
    _routeTpTlsWarn();
    if (typeof pqRefreshAll === 'function') pqRefreshAll();
}

function _fillRouteTpTls(values) {
    _ROUTE_TP_TLS.forEach(id => {
        const el = document.getElementById(id);
        if (!el) return;
        const value = Array.isArray(values[id]) ? values[id].join('\n') : String(values[id] || '');
        if (el.tagName === 'SELECT') {
            [...el.options].filter(o => o.dataset.tpExtra).forEach(o => o.remove());
            if (value && ![...el.options].some(o => o.value === value)) {
                const opt = document.createElement('option');
                opt.value = value;
                opt.textContent = value;
                opt.dataset.tpExtra = '1';
                el.appendChild(opt);
            }
        }
        el.value = value;
        if (!el.dataset.tpBound) {
            el.dataset.tpBound = '1';
            el.addEventListener(el.tagName === 'SELECT' ? 'change' : 'input', _routeTpTlsWarn);
        }
    });
}

function _routeTpTlsProblem() {
    if (currentProto !== 'http' || _routeTpTlsFull) return '';
    const min = document.getElementById('stMinVersion');
    const max = document.getElementById('stMaxVersion');
    if (min && !min.disabled && min.value && max && !max.value) return t('This Traefik version needs a maximum TLS version too');
    return '';
}

async function _applyRoute38(app) {
    const seq = ++_route38Seq;
    const values = app || {};
    const gate = supported => Object.entries(_ROUTE_38).forEach(([box, ids]) => {
        const used = ids.some(id => { const v = values[id]; return Array.isArray(v) ? v.length : v; });
        _gate38(document.getElementById(box), supported || used);
        _gate38(document.getElementById(_ROUTE_38_TWIN[box]), supported || used);
    });
    Object.values(_ROUTE_38).flat().forEach(id => {
        const el = document.getElementById(id);
        if (el) el.value = Array.isArray(values[id]) ? values[id].join('\n') : (values[id] || '');
    });
    _fillRouteTpTls(values);
    const tcpTp = typeof _fillTcpTransport === 'function';
    if (tcpTp) _fillTcpTransport(values);
    gate(false);
    _gateRouteTpTls(null);
    if (tcpTp) _gateTcpTransport(null, values);
    if (typeof pqLoad === 'function') pqLoad();
    const parts = await _traefikVersionParts();
    if (seq === _route38Seq) {
        gate(_atLeast38(parts));
        _gateRouteTpTls(parts);
        if (tcpTp) _gateTcpTransport(parts, values);
    }
}

function _routerTimeoutRows(app, liveRouter) {
    const live = (liveRouter && typeof liveRouter.respondingTimeouts === 'object' && liveRouter.respondingTimeouts) || {};
    const read = String((app && app.routerReadTimeout) || live.readTimeout || '');
    const write = String((app && app.routerWriteTimeout) || live.writeTimeout || '');
    if (!read && !write) return [];
    return [[t('Router timeouts'), t('read {read}, write {write}', { read: read || '-', write: write || '-' }), false]];
}

function _applyStreamingPreset(on) {
    const section = document.getElementById('streamingPresetSection');
    if (!section) return;
    _clearStreamingForce();
    if (on == null) {
        section.style.display = 'none';
        document.getElementById('streamingEnabled').checked = false;
        document.getElementById('streamingPresetPresent').value = '';
        document.getElementById('streamingPresetEnabled').value = 'false';
        _renderStreamingState(false);
        return;
    }
    section.style.display = '';
    document.getElementById('streamingEnabled').checked = !!on;
    document.getElementById('streamingPresetPresent').value = 'true';
    document.getElementById('streamingPresetEnabled').value = on ? 'true' : 'false';
    _renderStreamingState(!!on);
}

const _ROUTE_TABS = [
    { tab: 'routeTabTls', panels: ['routePanelTls'],
      fields: ['insecureSkipVerify', 'backendServerName', 'peerCertSans', 'stMinVersion', 'stMaxVersion', 'stCipherSuites', 'stCurvePreferences'] },
    { tab: 'routeTabTimeouts', panels: ['routePanelTimeouts'],
      fields: ['routerReadTimeout', 'routerWriteTimeout', 'backendReadTimeout', 'backendWriteTimeout', 'streamingEnabled'] },
    { tab: 'routeTabHeaders', panels: ['routePanelHeaders'], fields: ['hpEnabled'] },
    { tab: 'routeTabCert', panels: ['routePanelCert'], fields: ['wildcardCheckbox', 'certResolver', 'tlsOptionsProfileSelect'] },
    { tab: 'tcpTabTls', panels: ['tcpPanelTls'], fields: ['tcpBackendTlsOn'] },
    { tab: 'tcpTabTimeouts', panels: ['tcpPanelTimeouts'], fields: ['tcpDialTimeout', 'tcpDialKeepAlive', 'tcpTerminationDelay'] },
    { tab: 'tcpTabProxy', panels: ['tcpPanelProxy'], fields: ['tcpProxyProtocol'] },
];

const _TCP_TP_TEXT = ['tcpBackendServerName', 'tcpDialTimeout', 'tcpDialKeepAlive', 'tcpTerminationDelay',
    'tcpProxyProtocol', 'tcpPeerCertSans', 'tcpStMinVersion', 'tcpStMaxVersion', 'tcpStCipherSuites', 'tcpStCurvePreferences'];
let _tcpPassthrough = false;

function _tcpBackendTlsPaint() {
    const on = !!document.getElementById('tcpBackendTlsOn')?.checked && !_tcpPassthrough;
    const hidden = document.getElementById('tcpBackendTls');
    if (hidden) hidden.value = on ? 'true' : 'false';
    const fields = document.getElementById('tcpBackendTlsFields');
    if (fields) fields.style.display = on ? '' : 'none';
    const wrap = document.getElementById('tcpBackendTlsWrap');
    if (wrap) wrap.style.display = _tcpPassthrough ? 'none' : '';
}

function _tcpBackendTlsToggle(on, fromUser) {
    const box = document.getElementById('tcpBackendTlsOn');
    if (box) box.checked = !!on;
    _tcpBackendTlsPaint();
    const tab = document.getElementById('tcpTabTls');
    if (fromUser && on && tab && _routeTabOpen === 'tcpTabTls' && typeof _routeTabKeepInView === 'function') _routeTabKeepInView(tab);
}

function _fillTcpTransport(app) {
    const values = app || {};
    _TCP_TP_TEXT.forEach(id => {
        const el = document.getElementById(id);
        if (!el) return;
        const v = values[id];
        const value = Array.isArray(v) ? v.join('\n') : String(v == null ? '' : v);
        if (el.tagName === 'SELECT' && value && ![...el.options].some(o => o.value === value)) {
            const opt = document.createElement('option');
            opt.value = value;
            opt.textContent = value;
            opt.dataset.tpExtra = '1';
            el.appendChild(opt);
        }
        el.value = value;
    });
    const skip = document.getElementById('tcpInsecureSkipVerify');
    if (skip) skip.checked = !!values.tcpInsecureSkipVerify;
    const note = document.getElementById('tcpTransportFilesNote');
    if (note) note.style.display = values.tcpTransportFiles ? '' : 'none';
    _tcpBackendTlsToggle(!!values.tcpBackendTls);
}

function _gateTcpTransport(parts, values) {
    const v = values || {};
    const used = id => { const x = v[id]; return Array.isArray(x) ? x.length > 0 : !!x; };
    _gate38(document.getElementById('tcpBackendSans38'), _atLeast38(parts) || used('tcpPeerCertSans'));
    _gate38(document.getElementById('tcpBackendTlsVersions'),
        _atLeast37(parts) || ['tcpStMinVersion', 'tcpStMaxVersion', 'tcpStCipherSuites', 'tcpStCurvePreferences'].some(used));
    _gate38(document.getElementById('tcpBackendCurves'), _hasTransportTls(parts) || used('tcpStCurvePreferences'));
    if (typeof pqRefreshAll === 'function') pqRefreshAll();
}
let _routeTabOpen = '';
let _routeTabSeq = 0;
let _routeTabPicked = false;
let _routeTabWired = false;

function _routeTabShown(el, stop) {
    for (let node = el; node && node !== stop; node = node.parentElement) {
        if (node.hidden || (node.style && node.style.display === 'none')) return false;
    }
    return true;
}

function _routeTabFieldSet(el) {
    if (!el || el.disabled) return false;
    if (el.type === 'checkbox') return !!el.checked;
    if (el.id === 'certResolver') return el.value !== ((!_activeAgent && availableCertResolvers.length > 0) ? availableCertResolvers[0] : '__disabled__');
    return String(el.value || '').trim() !== '';
}

function _routeTabMinGate(gates) {
    const key = v => String(v).split('.').map(n => parseInt(n, 10) || 0);
    return gates.slice().sort((a, b) => {
        const x = key(a), y = key(b);
        for (let i = 0; i < 3; i++) if ((x[i] || 0) !== (y[i] || 0)) return (x[i] || 0) - (y[i] || 0);
        return 0;
    })[0] || '';
}

function _routeTabState(def) {
    let visible = false;
    const gates = [];
    def.panels.map(id => document.getElementById(id)).filter(Boolean).forEach(panel => {
        panel.querySelectorAll('input, select, textarea').forEach(el => {
            if (el.type !== 'hidden' && _routeTabShown(el, panel)) visible = true;
        });
        panel.querySelectorAll('[data-gate]').forEach(el => {
            if (el.style.display === 'none' && _routeTabShown(el.parentElement, panel)) gates.push(el.dataset.gate);
        });
    });
    return { visible, gate: visible ? '' : _routeTabMinGate(gates), set: def.fields.some(id => _routeTabFieldSet(document.getElementById(id))) };
}

function _routeTabUsable(tab) {
    return !!tab && tab.style.display !== 'none' && tab.getAttribute('aria-disabled') !== 'true';
}

function _routeTabsPaint() {
    const tabs = _ROUTE_TABS.map(def => document.getElementById(def.tab)).filter(Boolean);
    const focusTab = tabs.find(tab => tab.id === _routeTabOpen) || tabs.find(_routeTabUsable) || tabs[0];
    _ROUTE_TABS.forEach(def => {
        const tab = document.getElementById(def.tab);
        if (!tab) return;
        const open = def.tab === _routeTabOpen;
        tab.classList.toggle('active-http', open);
        tab.setAttribute('aria-selected', open ? 'true' : 'false');
        tab.setAttribute('aria-expanded', open ? 'true' : 'false');
        tab.tabIndex = tab === focusTab ? 0 : -1;
        def.panels.forEach(id => {
            const panel = document.getElementById(id);
            if (panel) panel.classList.toggle('route-tab-off', !open);
        });
    });
}

function _routeTabsRefresh() {
    _ROUTE_TABS.forEach(def => {
        const tab = document.getElementById(def.tab);
        if (!tab) return;
        const state = _routeTabState(def);
        tab.style.display = (state.visible || state.gate) ? '' : 'none';
        tab.setAttribute('aria-disabled', state.visible ? 'false' : 'true');
        tab.classList.toggle('has-values', state.set);
        const hint = tab.querySelector('.route-tab-hint');
        if (hint) hint.textContent = state.gate ? t('Traefik {version}+', { version: state.gate }) : '';
        if (!state.visible && _routeTabOpen === def.tab) _routeTabOpen = '';
    });
    _routeTabsPaint();
}

function _routeTabReveal(el) {
    const def = el && _ROUTE_TABS.find(d => d.panels.some(id => {
        const panel = document.getElementById(id);
        return panel && panel.contains(el);
    }));
    if (!def || _routeTabOpen === def.tab) return;
    _routeTabOpen = def.tab;
    _routeTabsPaint();
}

function _routeTabKeepInView(tab) {
    const def = _ROUTE_TABS.find(d => d.tab === tab.id);
    const panel = def && document.getElementById(def.panels[0]);
    if (!panel || typeof getComputedStyle !== 'function') return;
    let box = panel.parentElement;
    while (box && box !== document.body) {
        const overflow = getComputedStyle(box).overflowY;
        if ((overflow === 'auto' || overflow === 'scroll') && box.scrollHeight > box.clientHeight) break;
        box = box.parentElement;
    }
    if (!box || box === document.body || typeof box.scrollBy !== 'function') return;
    const view = box.getBoundingClientRect();
    const over = panel.getBoundingClientRect().bottom - view.bottom;
    if (over <= 0) return;
    const room = tab.parentElement.getBoundingClientRect().top - view.top;
    box.scrollBy({ top: Math.min(over, Math.max(0, room)), behavior: 'smooth' });
}

function _routeTabClick(btn) {
    if (!_routeTabUsable(btn)) return;
    _routeTabPicked = true;
    _routeTabOpen = _routeTabOpen === btn.id ? '' : btn.id;
    _routeTabsPaint();
    if (_routeTabOpen) _routeTabKeepInView(btn);
}

function _routeTabKey(event) {
    const rtl = document.documentElement.dir === 'rtl';
    const step = { ArrowRight: rtl ? -1 : 1, ArrowLeft: rtl ? 1 : -1 }[event.key];
    if (!step && event.key !== 'Home' && event.key !== 'End') return;
    const strip = event.currentTarget && event.currentTarget.parentElement;
    const tabs = _ROUTE_TABS.map(def => document.getElementById(def.tab))
        .filter(tab => tab && tab.style.display !== 'none' && (!strip || tab.parentElement === strip));
    if (!tabs.length) return;
    event.preventDefault();
    const at = tabs.indexOf(event.currentTarget);
    const next = event.key === 'Home' ? tabs[0] : event.key === 'End' ? tabs[tabs.length - 1]
        : tabs[((at < 0 ? 0 : at) + step + tabs.length) % tabs.length];
    tabs.forEach(tab => { tab.tabIndex = tab === next ? 0 : -1; });
    next.focus();
}

function _routeTabsWire() {
    if (_routeTabWired) return;
    _routeTabWired = true;
    const refresh = () => _routeTabsRefresh();
    const observer = typeof MutationObserver === 'function' ? new MutationObserver(refresh) : null;
    _ROUTE_TABS.forEach(def => def.panels.forEach(id => {
        const panel = document.getElementById(id);
        if (!panel) return;
        panel.addEventListener('input', refresh);
        panel.addEventListener('change', refresh);
        panel.addEventListener('invalid', event => _routeTabReveal(event.target), true);
        if (observer) observer.observe(panel, { subtree: true, attributes: true, attributeFilter: ['style', 'disabled', 'hidden'] });
    }));
}

function _routeTabsReset() {
    _routeTabsWire();
    _routeTabOpen = '';
    _routeTabPicked = false;
    _routeTabsRefresh();
    return ++_routeTabSeq;
}

function _routeTabsLoaded(seq, autoOpen) {
    if (seq !== _routeTabSeq) return;
    _routeTabsRefresh();
    if (!autoOpen || _routeTabPicked || _routeTabOpen) return;
    const first = _ROUTE_TABS.map(def => document.getElementById(def.tab))
        .find(tab => _routeTabUsable(tab) && tab.classList.contains('has-values'));
    if (!first) return;
    _routeTabOpen = first.id;
    _routeTabsPaint();
}

function _resetRouteForm() {
    closeOtherPanels('appModal');
    document.getElementById('isEdit').value = 'false';
    document.getElementById('modalTitle').innerText = t('Add Route');
    _applyServiceTypeNotice('loadBalancer');
    _resetLbAdvanced();
    document.getElementById('originalId').value = '';
    _applyRoute38(null);
    document.getElementById('cloneOf').value = '';
    document.getElementById('cloneOfFile').value = '';
    ['serviceName','subdomain','targetIp','targetPort','middlewares','tcpRule','httpRule','backendServerName'].forEach(id => {
        const el = document.getElementById(id);
        if (el) el.value = '';
    });
    _httpRuleFitsSimple = true;
    _httpRuleAdvTouched = false;
    setHttpRuleMode('simple');
    setTcpTlsMode('none', document.getElementById('tcpTlsNone'));
    const crHttp = document.getElementById('certResolver');
    if (crHttp) { crHttp.value = (!_activeAgent && availableCertResolvers.length > 0) ? availableCertResolvers[0] : '__disabled__'; toggleWildcardSection(crHttp.value); }
    _setTcpResolver(_defaultResolver());
    const wcChk = document.getElementById('wildcardCheckbox'); if (wcChk) wcChk.checked = false;
    const mainEl = document.getElementById('tlsWildcardMain'); if (mainEl) mainEl.value = '';
    const sansEl = document.getElementById('tlsWildcardSans'); if (sansEl) sansEl.value = '';
    _wildcardAuto = null;
    _showWildcardFields(false);
    ['http', 'tcp', 'udp'].forEach(pr => setServiceRefMode(pr, false));
    setProtocol('http');
    _resetHeadersPreset();
    _resetStreamingPreset();
    const tlsOptSel = document.getElementById('tlsOptionsProfileSelect');
    if (tlsOptSel) tlsOptSel.value = '';
    _updateRouteModalForAgent();
    _initDomainChips([]);
}

let _routeFillToken = 0;

async function _fillRouteSelects(app, proto, opts) {
    const token = ++_routeFillToken;
    const fresh = () => token === _routeFillToken;
    const lock  = !!(opts && opts.lock);
    const ownedHdr = (app && app.headersPreset && app.headersPreset.owned) ? app.name + '-headers' : null;
    const mwsFor = pr => (app && pr === proto) ? (app.middlewares || []).filter(m => m !== ownedHdr) : [];
    const epsFor = pr => (app && pr === proto) ? (app.entryPoints || []) : [];
    const step = fn => Promise.resolve().then(fn).catch(e => console.error('Route form load failed:', e));
    await Promise.all([
        step(async () => {
            const data = await _ensureServicesList();
            if (!fresh()) return;
            const ref = app ? _detectServiceRef(app, proto, data[proto] || []) : { refMode: false, raw: '' };
            await Promise.all(['http', 'tcp', 'udp'].map(pr => _populateServiceRefSelect(pr, (pr === proto && ref.refMode) ? ref.raw : '')));
            if (!fresh()) return;
            ['http', 'tcp', 'udp'].forEach(pr => { if (pr !== proto) setServiceRefMode(pr, false); });
            if (app) setServiceRefMode(proto, ref.refMode, lock ? { lockManual: ref.refMode } : undefined);
        }),
        step(async () => {
            await _initMiddlewareChips(mwsFor('http'));
            if (fresh() && app && proto === 'http') _applyHeadersPreset(app.headersPreset);
        }),
        step(() => _initMiddlewareChips(mwsFor('tcp'), 'tcp')),
        step(() => _initEntrypointChips('http', epsFor('http'))),
        step(() => _initEntrypointChips('tcp', epsFor('tcp'))),
        step(() => _initEntrypointChips('udp', epsFor('udp'))),
        step(() => {
            _startTlsOptionsSelect(app ? (app.tlsOptionsProfile || '') : '');
            return _populateTlsOptionsSelect();
        }),
        step(async () => {
            await _populateConfigFileSelect('route');
            if (!fresh() || !app || !app.configFile) return;
            const cfSel = document.getElementById('configFileSelect');
            if (cfSel) cfSel.value = app.configFile;
            document.getElementById('configFile').value = app.configFile;
        }),
        step(() => _loadAgentResolversIntoSelects()),
    ]);
}

async function openModal() {
    _routeWasComposite = false;
    _resetRouteForm();
    const tabSeq = _routeTabsReset();
    _openRoutePanel();
    await _fillRouteSelects(null, 'http');
    _routeTabsLoaded(tabSeq, false);
}

function _openRoutePanel() {
    _openedHere('route');
    document.getElementById('appModal').classList.add('open');
    document.getElementById('appModalBackdrop').classList.add('open');
    if (!setDetailDockOpen(true)) document.body.style.overflow = 'hidden';
}

function closeModal() {
    setDetailDockOpen(false);
    document.getElementById('appModal').classList.remove('open');
    document.getElementById('appModalBackdrop').classList.remove('open');
    document.body.style.overflow = '';
}

function _updateRouteModalForAgent(rebuildBody) {
    const domainCol  = document.getElementById('routeDomainCol');
    const domLabel   = document.getElementById('agentDomainLabel');
    const domBody    = document.getElementById('routeDomainBody');
    const subLabel   = document.getElementById('routeSubdomainLabel');
    const subInput   = document.getElementById('subdomain');
    const list = _domainsForForm();
    if (_activeAgent && list.length === 0) {
        if (domainCol) domainCol.style.display = 'none';
        if (subLabel) subLabel.textContent = tc('label', 'Hostname');
        if (subInput) subInput.placeholder = 'app.example.com';
    } else {
        if (domainCol) domainCol.style.display = '';
        if (subLabel) subLabel.textContent = tc('label', 'Subdomain');
        if (subInput) subInput.placeholder = tc('placeholder', 'app');
        if (domLabel) domLabel.textContent = list.length > 1 ? tc('label', 'Domains') : tc('label', 'Domain');
        if (rebuildBody !== false && domBody) {
            if (list.length >= 1) {
                if (!document.getElementById('domainChips')) {
                    domBody.innerHTML = `<div id="domainChips" class="flex flex-wrap gap-1.5 p-2 rounded-lg" style="background:var(--input-bg);border:1px solid var(--border);min-height:38px"></div><div id="domainHiddenInputs"></div>`;
                }
            } else {
                domBody.innerHTML = '';
            }
        }
    }
}

function onRouteConfigFileChange(sel) {
    const newInput = document.getElementById('newRouteFileName');
    const cfHid    = document.getElementById('configFile');
    if (sel.value === '__new__') {
        if (newInput) newInput.style.display = '';
        const svcName = (document.getElementById('serviceName')?.value || '').trim().toLowerCase().replace(/[^a-z0-9-]/g, '-');
        if (newInput && !newInput.value && svcName) newInput.value = `app-${svcName}.yml`;
        if (cfHid) cfHid.value = newInput?.value || '';
    } else {
        if (newInput) { newInput.style.display = 'none'; newInput.value = ''; }
        if (cfHid) cfHid.value = sel.value;
    }
}

function _httpRouteMissingDomain() {
    if (currentProto !== 'http') return false;
    const ruleEl = document.getElementById('httpRule');
    if (!ruleEl || !ruleEl.disabled) return false;
    if (!document.getElementById('domainChips') || !window._domainChipSelected) return false;
    if (window._domainChipSelected.size) return false;
    return !(document.getElementById('subdomain')?.value || '').trim().includes('.');
}

async function saveRouteAjax(event) {
    event.preventDefault();
    if (!_stillHere('route')) return;
    const form = event.target;
    const fn = document.getElementById('newRouteFileName');
    if (fn && fn.style.display !== 'none' && fn.value && !/\.ya?ml$/.test(fn.value)) {
        fn.value += '.yml';
        document.getElementById('configFile').value = fn.value;
    }
    const cfWrap = document.getElementById('configFileSelectWrap');
    const cfSel  = document.getElementById('configFileSelect');
    if (cfWrap && cfWrap.style.display !== 'none' && cfSel && !cfSel.value
            && !document.getElementById('configFile').value) {
        showToast(t('Select a config file for this route'), 'error');
        return;
    }
    if (_httpRouteMissingDomain()) {
        showToast(t('Select at least one domain for this route'), 'error');
        document.getElementById('domainChips')?.scrollIntoView({ block: 'center', behavior: 'smooth' });
        return;
    }
    const tpTlsProblem = _routeTpTlsProblem();
    if (tpTlsProblem) {
        showToast(tpTlsProblem, 'error');
        _routeTabReveal(document.getElementById('stMaxVersion'));
        document.getElementById('stMaxVersion')?.scrollIntoView({ block: 'center', behavior: 'smooth' });
        return;
    }
    const btn = form.querySelector('button[type=submit]');
    btn.disabled = true;
    try {
        _writeBackendsJson();
        const fd = new FormData(form);
        if (_svcRefMode[currentProto]) {
            const _refSel = _svcRefSelect(currentProto);
            fd.append('serviceRef', _refSel ? _refSel.value : '');
        } else if (_svcDetach[currentProto] && document.getElementById('isEdit').value === 'true') {
            fd.append('detachServiceRef', 'true');
        }
        if (_editedProtocol && document.getElementById('isEdit').value === 'true') fd.append('originalProtocol', _editedProtocol);
        if (_editedFile && document.getElementById('isEdit').value === 'true') fd.append('originalConfigFile', _editedFile);
        if (_activeAgent) fd.append('agent_id', _activeAgent.id);
        const res = await fetch(form.action, { method:'POST', headers:{'X-Requested-With':'fetch'}, body: fd });
        if (!res.ok) { showToast(await _errText(res, t('Error saving route')), 'error'); return; }
        const json = await res.json();
        showToast(json.message || json.error || t('Error saving route'), json.ok ? 'success' : 'error');
        if (json.ok) { saveWarnings(json); closeModal(); refreshRoutes(); fetchNotifications(); if (typeof window.rmInvalidateData === 'function') window.rmInvalidateData(); setTimeout(fetchNotifications, 8000); }
    } catch(e) {
        showToast(_netErrText(e, t('Error saving route')), 'error');
    } finally {
        btn.disabled = false;
    }
}

async function _routeCertOption(apps) {
    if (typeof _certsForRoutes !== 'function') return null;
    try {
        const certs = await _certsForRoutes(apps);
        if (!certs.length) return null;
        const names = certs.map(c => c.main);
        return { certs, label: names.length === 1
                 ? t('Also remove its certificate for {name}, and restart Traefik so the change sticks', { name: names[0] })
                 : tn('Also remove their {n} certificate, and restart Traefik so the change sticks',
                      'Also remove their {n} certificates, and restart Traefik so the change sticks', names.length) };
    } catch (e) { return null; }
}

async function deleteRoute(id, configFile, protocol, enabled) {
    const shown = String(id).includes('::') ? String(id).split('::').slice(1).join('::') : String(id);
    const server = _serverNow();
    const pending = _routeCertOption(findRoutes({ id, protocol, configFile, enabled }));
    const answer = await _confirmWith({
        message: configFile
            ? t('Delete route "{shown}" from {file}? This removes it from the config file and stops serving it.', { shown, file: configFile })
            : t('Delete route "{shown}"? This removes it from the config file and stops serving it.', { shown }),
        title: t('Delete Route'), okLabel: tc('button', 'Delete'), typeWord: _confirmWordFor(shown),
        checkboxAsync: pending.then(c => c ? { label: c.label, checked: false } : null),
    });
    if (!answer.ok) return;
    const certOpt   = await pending;
    const alsoCerts = answer.checked && certOpt ? certOpt.certs : null;
    if (!_sameServer(server)) return;
    const data = new FormData();
    data.append('csrf_token', document.querySelector('meta[name="csrf-token"]')?.content || '');
    if (configFile) data.append('configFile', configFile);
    if (protocol) data.append('protocol', protocol);
    data.append('enabled', enabled ? 'true' : 'false');
    if (_activeAgent) data.append('agent_id', _activeAgent.id);
    try {
        const res = await fetch('/delete/' + encodeURIComponent(id), { method:'POST', headers:{'X-Requested-With':'fetch'}, body: data });
        if (!res.ok) { showToast(await _errText(res, t('Error deleting route')), 'error'); return; }
        const json = await res.json();
        showToast(json.message || json.error || t('Error deleting route'), json.ok ? 'success' : 'error');
        if (json.ok) {
            refreshRoutes(); fetchNotifications();
            if (typeof window.rmInvalidateData === 'function') window.rmInvalidateData();
            if (alsoCerts && typeof removeCerts === 'function') await removeCerts(alsoCerts, { confirmed: true });
        }
    } catch(e) { showToast(_netErrText(e, t('Error deleting route')), 'error'); }
}

async function toggleRoute(id, currentlyEnabled, silent = false, protocol = '', configFile = '') {
    const data = new FormData();
    data.append('csrf_token', document.querySelector('meta[name="csrf-token"]')?.content || '');
    try {
        const res = await fetch('/api/routes/' + encodeURIComponent(id) + '/toggle', {
            method: 'POST',
            headers: { 'X-Requested-With': 'fetch', 'X-CSRF-Token': document.querySelector('meta[name="csrf-token"]')?.content || '', 'Content-Type': 'application/json' },
            body: JSON.stringify({ enable: !currentlyEnabled, protocol, configFile, agent_id: _activeAgent ? _activeAgent.id : '', csrf_token: document.querySelector('meta[name="csrf-token"]')?.content || '' })
        });
        if (!res.ok) {
            const err = await _errText(res, t('Failed to toggle route'));
            if (!silent) showToast(err, 'error');
            return { ok: false, error: err };
        }
        const json = await res.json();
        if (json.ok) {
            saveWarnings(json);
            if (!silent) { showToast(currentlyEnabled ? t('Route disabled.') : t('Route enabled.'), 'success'); refreshRoutes(); }
            if (typeof window.rmInvalidateData === 'function') window.rmInvalidateData();
            return { ok: true };
        }
        const err = json.message || json.error || t('Failed to toggle route.');
        if (!silent) showToast(err, 'error');
        return { ok: false, error: err };
    } catch(e) {
        const err = _netErrText(e, t('Error toggling route'));
        if (!silent) showToast(err, 'error');
        return { ok: false, error: err };
    }
}

function _clearRouteViews(message) {
    window._tmServices = null;
    try { renderRouteGrid([]); } catch (e) {}
    try { renderMwGrid([]); } catch (e) {}
    try { loadOverviewStats(); } catch (e) {}
    const where = (typeof _activeAgent !== 'undefined' && _activeAgent)
        ? _activeAgent.name : t('this server');
    _renderConfigErrorBanner([
        { file: '', error: t('Showing nothing for {where}: {message}. Nothing below is from another server.', { where, message: String(message || '').replace(/\.$/, '') }) },
    ]);
    if (message && !_serverRefused()) showToast(message, 'error');
}

function _paintRoutes(data) {
    if (data.services) {
        const prev = window._tmServices || {};
        window._tmServices = Object.assign({ live: prev.live || { http: [], tcp: [], udp: [] }, liveLoaded: !!prev.liveLoaded },
                                           data.services);
    }
    renderRouteGrid(data.apps || []);
    renderMwGrid(data.middlewares || []);
    loadOverviewStats();
    _renderConfigErrorBanner(data.configErrors || []);
}

async function refreshRoutes() {
    if (typeof _dropConfigFilesCache === 'function') _dropConfigFilesCache();
    const server = _serverNow();
    tabCacheHydrate('routes', _paintRoutes);
    try {
        let res;
        if (_activeAgent) {
            res = await fetch('/api/agents/' + _activeAgent.id + '/routes', { headers: {'X-Requested-With': 'fetch'} });
        } else {
            res = await fetch('/api/routes');
        }
        if (!res.ok) {
            const why = await _errText(res, t('Could not load routes'));
            if (server === _serverNow()) _clearRouteViews(why);
            return;
        }
        const data = await res.json();
        if (server !== _serverNow()) return;
        _paintRoutes(data);
        if (typeof refreshMwLiveUsage === 'function') refreshMwLiveUsage();
        tabCachePut('routes', { apps: data.apps || [], middlewares: data.middlewares || [],
                                services: data.services || null, configErrors: data.configErrors || [] });
    } catch(e) {
        if (server !== _serverNow()) return;
        console.error('refreshRoutes failed:', e);
        _clearRouteViews(_netErrText(e, t('Could not load routes')));
    }
}

function _configErrorRows(errors) {
    return errors.map(e =>
        `<div class="flex items-start gap-2 mb-1 last:mb-0">
            <i class="ph-bold ph-warning-circle flex-shrink-0 mt-0.5" style="color:var(--yellow)"></i>
            <div class="text-xs">${e.file ? `<span class="font-semibold me-2" style="color:var(--text)">${_esc(e.file)}</span>` : ''}<span style="color:var(--muted)">${_esc(e.error)}</span></div>
        </div>`
    ).join('');
}

function _renderConfigErrorBanner(errors) {
    const el = document.getElementById('configErrorBanner');
    if (!el) return;
    if (!errors.length) { el.style.display = 'none'; el.innerHTML = ''; return; }
    el.style.display = 'block';
    el.innerHTML = _configErrorRows(errors);
}

function _setAgentBanner(_show) {}

async function pingAllRoutes() {
    const cards = Array.from(document.querySelectorAll('.route-card')).filter(c => c.dataset.protocol === 'http');
    const pingable = cards.filter(c => {
        if (c.dataset.enabled === 'false') return false;
        const d = (c.dataset.domains || '').split('|').find(d => d && !d.includes('{') && !d.includes('*'));
        return !!d;
    });
    if (!pingable.length) { showToast(t('No pingable HTTP routes found'), 'info'); return; }
    showToast(tn('Pinging {n} HTTP route\u2026', 'Pinging {n} HTTP routes\u2026', pingable.length), 'success');
    let online = 0, degraded = 0, offline = 0;
    const offlineRoutes = [], degradedRoutes = [];
    for (const card of pingable) {
        const domain   = (card.dataset.domains || '').split('|').find(d => d && !d.includes('{') && !d.includes('*'));
        const target   = card.dataset.target || '';
        const servers  = (card.dataset.servers || '').split('|').filter(Boolean);
        const scheme   = card.dataset.tls === '1' ? 'https' : 'http';
        const rid      = card.dataset.key;
        const statusEl = card.querySelector('.status-dot');
        if (statusEl) { statusEl.className = 'status-dot status-checking'; statusEl.title = tc('tooltip', 'Pinging…'); }
        try {
            const params = `/api/ping?url=${encodeURIComponent(scheme + '://' + domain)}`
                + (target ? '&fallback=' + encodeURIComponent(target) : '')
                + servers.map(sv => '&servers=' + encodeURIComponent(sv)).join('');
            const data = await fetch(params).then(r => r.json());
            if (typeof window._rhRemember === 'function') window._rhRemember(rid, data);
            if (statusEl && typeof window._rhDot === 'function') {
                const dot = window._rhDot(window._rhOf(rid));
                statusEl.className = 'status-dot ' + dot.cls;
                statusEl.title = dot.title;
            }
            if (data.state === 'degraded') { degraded++; degradedRoutes.push(domain); }
            else if (data.ok) { online++; }
            else { offline++; offlineRoutes.push(domain); }
        } catch(e) {
            if (statusEl) { statusEl.className = 'status-dot status-unknown'; statusEl.title = t('Ping failed'); }
            offline++; offlineRoutes.push(domain);
        }
    }
    if (typeof _sdApplyRouteCards === 'function') _sdApplyRouteCards();
    const total = online + degraded + offline;
    const bits  = [];
    if (offlineRoutes.length)  bits.push(t('unreachable: {routes}', { routes: offlineRoutes.join(', ') }));
    if (degradedRoutes.length) bits.push(t('degraded: {routes}', { routes: degradedRoutes.join(', ') }));
    const type = bits.length ? 'warning' : 'info';
    const msg  = bits.length
        ? t('Ping all: {online}/{total} fully online - {bits}', { online, total, bits: bits.join(' - ') })
        : tn('Ping all: all {n} route online', 'Ping all: all {n} routes online', total);
    const csrf = document.querySelector('meta[name="csrf-token"]')?.content || '';
    fetch('/api/notifications/add', { method:'POST', headers:{'Content-Type':'application/json','X-CSRF-Token':csrf}, body: JSON.stringify({type, message: msg, category: 'traefik'}) })
        .then(() => fetchNotifications());
}

function _routeIconSlug(app) {
    let s = (app.service_name || app.name || '').split('@')[0];
    s = s.replace(/:\d+$/, '').replace(/[-_](?:service|svc|router|app|container|pod)s?$/i, '');
    return s.toLowerCase().replace(/[^a-z0-9-]/g, '');
}

function _routeIconUrl(app) {
    const cfg = (typeof _rmConfig !== 'undefined' && _rmConfig) ? _rmConfig : {};
    const ov  = (cfg.route_overrides || {})[app.id] || {};
    if (ov.icon_type === 'url'  && ov.icon_url)  return ov.icon_url;
    if (ov.icon_type === 'slug' && ov.icon_slug) return tmIconUrl(ov.icon_slug);
    const tmName = (cfg.tm_route_name || 'traefik-manager').toLowerCase();
    if ((app.name || '').toLowerCase() === tmName) return tmUrl('/static/icons/icon.png');
    return tmIconUrl(_routeIconSlug(app));
}

async function _ensureRouteIconConfig() {
    if (window._routeIconCfgLoaded) return;
    window._routeIconCfgLoaded = true;
    if (typeof _rmDataLoaded !== 'undefined' && _rmDataLoaded) return;
    try {
        const keepConfig = rmConfigReader(), srv = _rmServerId();
        const r = await fetch('/api/dashboard/config' + (srv ? '?server=' + encodeURIComponent(srv) : ''));
        const c = await r.json();
        if (c && typeof c === 'object') keepConfig(c);
    } catch (_) {}
}

function _routeIconHtml(app) {
    if (!window._showRouteIcons) return '';
    const url = _routeIconUrl(app);
    if (!url) return '';
    const slug = _routeIconSlug(app);
    return `<img src="${_esc(url)}" data-slug="${_esc(slug)}" onerror="window.rmIconFallback(this)" alt="" class="route-app-icon" style="width:18px;height:18px;border-radius:4px;object-fit:contain;flex-shrink:0">`;
}

function _tmFolderMode(apps) {
    const d = new Set((apps || []).filter(a => !a.provider || a.provider === 'file')
                                  .map(a => a.configFile).filter(Boolean));
    return d.size > 1;
}

function _tmCopy(val) {
    return `<button type="button" class="tm-copy" title="${thc('tooltip', 'Copy')}" onclick="event.stopPropagation();_copyToClipboard(${_jsArg(val)})"><i class="ph-bold ph-copy"></i></button>`;
}

function _tmCf(name) {
    if (!name) return '';
    const short = String(name).replace(/\.(ya?ml)$/i, '');
    return `<span class="tm-cf" title="${_esc(name)}"><i class="ph-bold ph-file-code"></i>${_esc(short)}</span>`;
}

function _rmServedRule(app) {
    return (app && (app.liveRule || app.rule)) || '';
}

function _tmRouteCard(app, i, opts) {
    const proto      = (app.protocol || 'http').toLowerCase();
    const enabled    = app.enabled !== false;
    const isFile     = !app.provider || app.provider === 'file';
    const appJson    = _esc(JSON.stringify(app));
    const servedRule = _rmServedRule(app);
    const simpleHost = /^Host\(`[^`]+`\)(\s*\|\|\s*Host\(`[^`]+`\))*$/.test(servedRule.trim());
    const allDomains = [...servedRule.matchAll(/Host\(`([^`]+)`\)/g)].map(m => m[1]);
    const domain0    = allDomains[0] || '';
    const openUrl    = (proto === 'http' && simpleHost && domain0 && !domain0.includes('{') && !domain0.includes('*') && !domain0.includes('HostRegexp')) ? 'https://' + domain0 : '';
    const bulkSel    = _bulkMode && _bulkSelected.has(routeKey(app));

    const glyphs = [
        app.provider && app.provider !== 'file'
            ? `<i class="ph-bold ph-cube tm-glyph" style="color:var(--muted)" title="${th('Managed by {provider} - read only', { provider: app.provider })}"></i>` : '',
        !enabled ? `<i class="ph-bold ph-pause tm-glyph" style="color:var(--muted)" title="${thc('tooltip', 'Disabled')}"></i>` : '',
        app.insecureSkipVerify
            ? `<i class="ph-bold ph-shield-warning tm-glyph" style="color:var(--orange)" title="${th('insecureSkipVerify - backend certificate not verified')}"></i>` : '',
        proto === 'udp' ? '' : (_routeTlsOn(app)
            ? `<i class="ph-bold ph-lock-simple tm-glyph" style="color:var(--muted)" title="${_routeTlsTitle(app)}"></i>`
            : `<i class="ph-bold ph-lock-simple-open tm-glyph" style="color:var(--yellow)" title="${th('No TLS')}"></i>`),
    ].join('');

    const iconUrl = (typeof _routeIconUrl === 'function' && window._showRouteIcons) ? _routeIconUrl(app) : '';
    const head = iconUrl
        ? `<span class="tm-ic tm-ic-tile" data-mono="${_esc(_tmMono(app.name))}"><img src="${_esc(iconUrl)}" data-slug="${_esc(_routeIconSlug(app))}" onerror="window.rmIconFallback(this)" alt="" class="route-app-icon"><span class="status-dot status-checking" title="${thc('tooltip', 'Checking…')}"></span></span>`
        : `<span class="tm-ic-bare"><span class="status-dot status-checking" title="${thc('tooltip', 'Checking…')}"></span></span>`;

    let valRows;
    if (proto === 'http' && simpleHost && allDomains.length) {
        valRows = allDomains.slice(0, 2).map((d, n) =>
            `<div class="tm-val tm-val-host"><i class="ph-bold ph-globe-simple" ${n ? 'style="opacity:0"' : ''}></i><span class="tm-v">${_esc(d)}</span>` +
            (allDomains.length > 2 && n === 1 ? `<span class="tm-more" title="${_esc(allDomains.join(', '))}">+${tmDigits(allDomains.length - 2)}</span>` : '') +
            _tmCopy(d) + '</div>').join('');
    } else if (servedRule) {
        valRows = `<div class="tm-val tm-val-rule"><i class="ph-bold ph-brackets-curly"></i><span class="tm-v" title="${_esc(servedRule)}">${_esc(servedRule)}</span>${_tmCopy(servedRule)}</div>`;
    } else {
        valRows = '';
    }
    const nBackends = (app.servers || []).length;
    valRows += `<div class="tm-val tm-val-target"><i class="ph-bold ph-arrow-elbow-down-right"></i><span class="tm-v">${_esc(app.target)}</span>` +
        (nBackends > 1 ? `<span class="tm-more" title="${thn('{n} backend, load balanced', '{n} backends, load balanced', nBackends)}">+${tmDigits(nBackends - 1)}</span>` : '') +
        _tmCopy(app.target) + '</div>';

    const eps = (app.entryPoints || []).join(' \u00b7 ');
    const mws = [
        ...(app.middlewares || []).map(m => _esc(m)),
        ...(app.entrypointMiddlewares || []).map(m => `<span title="${th('Applied via entrypoint')}">${th('{m} ep', { m })}</span>`),
    ].join(' \u00b7 ');
    const meta = [
        eps ? `<span>${_esc(eps)}</span>` : '',
        mws ? `<span class="tm-mw">${mws}</span>` : '',
        app.service_name ? `<span class="tm-svcname">${_esc(app.service_name)}</span>` : '',
    ].filter(Boolean).join('<span class="tm-sep"> \u00b7 </span>');

    const rail = `<span class="tm-rail" onclick="event.stopPropagation()">${openUrl ? '<i class="ph-bold ph-arrow-up-right tm-hint"></i>' : ''}<button type="button" class="tm-btn" title="${thc('tooltip', 'More')}" data-app='${appJson}' data-openurl="${_esc(openUrl)}" onclick="event.stopPropagation();_openRouteMenu(event,this)"><i class="ph-bold ph-dots-three"></i></button><button type="button" class="tm-btn" title="${thc('tooltip', 'Edit')}" data-app='${appJson}' onclick="event.stopPropagation();handleEdit(this)"><i class="ph-bold ph-pencil-simple"></i></button>${isFile ? `<span role="switch" tabindex="0" aria-checked="${enabled}" class="toggle-switch toggle-sm${enabled ? ' on' : ''}" title="${enabled ? th('Disable route') : th('Enable route')}" onclick="event.stopPropagation();toggleRoute(${_jsArg(app.id)},${enabled},false,${_jsArg(proto)},${_jsArg(app.configFile || '')})" onkeydown="if(event.key===' '||event.key==='Enter'){event.preventDefault();event.stopPropagation();toggleRoute(${_jsArg(app.id)},${enabled},false,${_jsArg(proto)},${_jsArg(app.configFile || '')});}"><span class="toggle-knob"></span></span>` : ''}</span>`;

    const bulkCheckbox = _bulkMode
        ? `<input type="checkbox" class="bulk-check" onclick="event.stopPropagation()" ${bulkSel ? 'checked' : ''} onchange="toggleBulkSelect(${_jsArg(routeKey(app))})" style="width:15px;height:15px;accent-color:var(--accent);cursor:pointer;flex-shrink:0;margin-top:6px">`
        : '';

    const dataAttrs = `data-protocol="${_esc(proto)}" data-name="${_esc(app.name.toLowerCase())}" data-routekey="${_esc(app.name)}" data-idx="${i}" data-rid="${_esc(app.id)}" data-key="${_esc(routeKey(app))}" data-enabled="${enabled}" data-domains="${allDomains.map(d => _esc(d)).join('|')}" data-target="${_esc(app.target)}" data-configfile="${_esc(app.configFile || '')}" data-eps="${(app.entryPoints || []).map(e => _esc(e)).join('|')}" data-servers="${(app.servers || []).map(sv => _esc(sv)).join('|')}" data-tls="${_routeTlsOn(app) ? '1' : ''}"`;

    return `<div class="tm-card route-card${bulkSel ? ' tm-sel' : ''}" ${dataAttrs} style="--tm-accent:var(--blue)" onclick="openRouteDetailFromCard(this)">
        <div class="tm-head">${bulkCheckbox}${head}
            <div class="tm-head-txt">
                <div class="tm-title">${proto !== 'http' ? `<span class="tm-proto tm-proto-${_esc(proto)}">${_esc(proto.toUpperCase())}</span>` : ''}<span class="tm-name">${_esc(app.name)}</span>${glyphs}</div>
            </div>${rail}
        </div>
        <div class="tm-vals">${valRows}</div>
        <div class="tm-foot"><span class="tm-meta">${meta}</span>${opts.showCf ? _tmCf(app.configFile) : ''}</div>
    </div>`;
}

function renderRouteGrid(apps) {
    window._lastRenderedApps = tagRoutes(apps);
    if (window._showRouteIcons && !window._routeIconCfgLoaded) {
        _ensureRouteIconConfig().then(() => {
            renderRouteGrid(window._lastRenderedApps || apps);
            if (typeof filterRoutes === 'function') filterRoutes();
        });
    }
    if (_activeAgent) apps = apps.filter(a => !a.provider || a.provider === 'file');
    setTabCount('services', apps.filter(a => (!a.provider || a.provider === 'file') && a.enabled !== false).length);
    const grid = document.getElementById('routeGrid');
    if (!grid) return;
    const emptyEl = document.getElementById('routeEmpty');
    if (apps.length === 0) {
        grid.className = 'grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4';
        grid.innerHTML = '';
        _routeCardEls = [];
        if (emptyEl) {
            const emptyText = document.getElementById('routeEmptyText');
            const sub = document.getElementById('routeEmptySub');
            const cta = document.getElementById('routeEmptyCta');
            if (emptyText) emptyText.textContent = _activeAgent ? t('No routes on this server yet') : t('No routes yet');
            if (sub) {
                sub.textContent = t('Create your first route to start managing your Traefik proxy.');
                sub.style.display = '';
            }
            if (cta) {
                cta.setAttribute('onclick', 'openModal()');
                cta.innerHTML = `<i class="ph-bold ph-plus"></i> ${th('Add Route')}`;
                cta.style.display = 'inline-flex';
            }
            emptyEl.style.display = '';
        }
        return;
    }
    if (emptyEl) emptyEl.style.display = 'none';
    const _allAppsForRender = apps;
    const _tmOn = _routeViewMode !== 'list';
    const _tmCfShow = _tmOn ? _tmFolderMode(apps) : false;
    const _rowsHtml = apps.map((app, i) => {
        if (_tmOn) return _tmRouteCard(app, i, { showCf: _tmCfShow });
        const proto = app.protocol || 'http';
        const servedRule = _rmServedRule(app);
        const allDomains = [...servedRule.matchAll(/Host\(`([^`]+)`\)/g)].map(m => m[1]);
        const domain     = allDomains[0] || '';
        const isSimpleHostRule = /^(Host\(`[^`]+`\)(\s*\|\|\s*Host\(`[^`]+`\))*)$/.test(servedRule.trim());
        const isComplexRule = !isSimpleHostRule && !!servedRule;
        const ruleLabel  = isComplexRule ? 'Rule' : 'Domain';
        const badgeClass = proto === 'http' ? 'badge-http' : (proto === 'tcp' ? 'badge-tcp' : 'badge-udp');
        const tlsBadge = _routeTlsOn(app) ? `<span class="badge badge-green" style="font-size:9px" title="${_routeTlsTitle(app)}"><i class="ph-bold ph-lock"></i> TLS${app.tlsOptionsProfile ? ' ' + _esc(app.tlsOptionsProfile) : ''}</span>` : '';
        const insecureBadge = app.insecureSkipVerify ? `<span class="badge" style="font-size:9px;background:rgba(240,180,0,0.12);color:#d4a017;border:1px solid rgba(240,180,0,0.3)" title="${th('insecureSkipVerify enabled')}"><i class="ph-bold ph-warning"></i> ${th('TLS skip')}</span>` : '';
        const tlsProfileBadge = '';
        const openLink = (proto === 'http' && domain && !domain.includes('{') && !domain.includes('*') && !domain.includes('HostRegexp'))
            ? `<a href="https://${_esc(domain)}" target="_blank" class="pill-btn pill-btn-blue" title="${th('Open site')}"><i class="ph-bold ph-arrow-square-out text-sm"></i></a>` : '';
        const openUrl  = (proto === 'http' && domain && !domain.includes('{') && !domain.includes('*') && !domain.includes('HostRegexp')) ? 'https://' + domain : '';
        const epBadges = (app.entryPoints || []).map(ep => '<span class="badge badge-muted" style="font-size:9px">' + _esc(ep) + '</span>').join('');
        const mwBadges   = (app.middlewares || []).map(mw => `<span class="badge" style="background:rgba(163,113,247,0.1);color:var(--purple);border:1px solid rgba(163,113,247,0.25)">${_esc(mw)}</span>`).join('');
        const epMwBadges = (app.entrypointMiddlewares || []).map(mw => `<span class="badge badge-muted" title="${th('Applied via entrypoint')}">${_esc(mw)} <span style="font-size:9px;opacity:0.6">${thc('status', 'ep')}</span></span>`).join('');
        const enabled = app.enabled !== false;
        const isFileRoute = !app.provider || app.provider === 'file';
        const appJson = _esc(JSON.stringify(app));
        const iconHtml = _routeIconHtml(app);
        const toggleIcon = enabled ? 'ph-toggle-right' : 'ph-toggle-left';
        const toggleTitle = enabled ? th('Disable route') : th('Enable route');
        const toggleBtn = isFileRoute ? `<button type="button" onclick="toggleRoute(${_jsArg(app.id)},${enabled},false,${_jsArg(proto)},${_jsArg(app.configFile || '')})" class="pill-btn ${enabled ? 'pill-btn-green' : 'pill-btn-muted'}" title="${toggleTitle}"><i class="ph-bold ${toggleIcon} text-sm"></i></button>` : '';
        const _copyBtn = (val, col) => `<button onclick="event.stopPropagation();_copyToClipboard(${_jsArg(val)})" title="${thc('tooltip', 'Copy')}" style="background:none;border:none;cursor:pointer;padding:2px;color:var(--muted);flex-shrink:0;line-height:1;border-radius:3px" onmouseover="this.style.color='var(--${col})'" onmouseout="this.style.color='var(--muted)'"><svg xmlns="http://www.w3.org/2000/svg" width="11" height="11" viewBox="0 0 256 256" fill="currentColor"><path d="M216,32H88a8,8,0,0,0-8,8V80H40a8,8,0,0,0-8,8V216a8,8,0,0,0,8,8H168a8,8,0,0,0,8-8V176h40a8,8,0,0,0,8-8V40A8,8,0,0,0,216,32Zm-56,176H48V96H160Zm48-48H176V88a8,8,0,0,0-8-8H96V48H208Z"/></svg></button>`;
        const domainDisplay = allDomains.length > 1
            ? `<div style="display:flex;flex-direction:column;gap:2px">${allDomains.map(d => `<div style="display:flex;align-items:center;gap:4px"><div class="text-xs font-mono truncate" style="color:var(--accent)">${_esc(d)}</div>${_copyBtn(d,'blue')}</div>`).join('')}</div>`
            : isComplexRule
                ? `<div style="display:flex;align-items:center;gap:4px"><div class="text-xs font-mono" style="color:var(--accent);word-break:break-all" title="${_esc(servedRule)}">${_esc(servedRule)}</div>${_copyBtn(servedRule,'blue')}</div>`
                : `<div style="display:flex;align-items:center;gap:4px"><div class="text-xs font-mono truncate" style="color:var(--accent)">${_esc(domain || servedRule)}</div>${_copyBtn(domain || servedRule,'blue')}</div>`;
        const httpBody = `<div class="rounded-md p-2.5" style="background:var(--input-bg);border:1px solid var(--border)"><div class="text-xs font-semibold uppercase tracking-wider mb-1" style="color:var(--muted)">${ruleLabel}</div>${domainDisplay}</div><div class="rounded-md p-2.5" style="background:var(--input-bg);border:1px solid var(--border)"><div class="text-xs font-semibold uppercase tracking-wider mb-1" style="color:var(--muted)">${thc('label', 'Target')}</div><div style="display:flex;align-items:center;gap:4px"><div class="text-xs font-mono truncate" style="color:var(--green)">${_esc(app.target)}</div>${(app.servers||[]).length>1 ? `<span class="badge badge-muted" style="font-size:9px" title="${thn('{n} backend', '{n} backends', (app.servers||[]).length)}">+${(app.servers||[]).length-1}</span>` : ''}<button onclick="event.stopPropagation();_copyToClipboard(${_jsArg(app.target)})" title="${thc('tooltip', 'Copy')}" style="background:none;border:none;cursor:pointer;padding:2px;color:var(--muted);flex-shrink:0;line-height:1;border-radius:3px" onmouseover="this.style.color='var(--green)'" onmouseout="this.style.color='var(--muted)'"><svg xmlns="http://www.w3.org/2000/svg" width="11" height="11" viewBox="0 0 256 256" fill="currentColor"><path d="M216,32H88a8,8,0,0,0-8,8V80H40a8,8,0,0,0-8,8V216a8,8,0,0,0,8,8H168a8,8,0,0,0,8-8V176h40a8,8,0,0,0,8-8V40A8,8,0,0,0,216,32Zm-56,176H48V96H160Zm48-48H176V88a8,8,0,0,0-8-8H96V48H208Z"/></svg></button></div></div>`; const tcpBody = `${app.rule ? `<div class="rounded-md p-2.5" style="background:var(--input-bg);border:1px solid var(--border)"><div class="text-xs font-semibold uppercase tracking-wider mb-1" style="color:var(--muted)">${thc('label', 'Rule')}</div><div class="text-xs font-mono truncate" style="color:var(--accent)">${_esc(app.rule)}</div></div>` : ''}<div class="rounded-md p-2.5" style="background:var(--input-bg);border:1px solid var(--border)"><div class="text-xs font-semibold uppercase tracking-wider mb-1" style="color:var(--muted)">${thc('label', 'Target')}</div><div style="display:flex;align-items:center;gap:4px"><div class="text-xs font-mono truncate" style="color:var(--green)">${_esc(app.target)}</div>${(app.servers||[]).length>1 ? `<span class="badge badge-muted" style="font-size:9px" title="${thn('{n} backend', '{n} backends', (app.servers||[]).length)}">+${(app.servers||[]).length-1}</span>` : ''}<button onclick="event.stopPropagation();_copyToClipboard(${_jsArg(app.target)})" title="${thc('tooltip', 'Copy')}" style="background:none;border:none;cursor:pointer;padding:2px;color:var(--muted);flex-shrink:0;line-height:1;border-radius:3px" onmouseover="this.style.color='var(--green)'" onmouseout="this.style.color='var(--muted)'"><svg xmlns="http://www.w3.org/2000/svg" width="11" height="11" viewBox="0 0 256 256" fill="currentColor"><path d="M216,32H88a8,8,0,0,0-8,8V80H40a8,8,0,0,0-8,8V216a8,8,0,0,0,8,8H168a8,8,0,0,0,8-8V176h40a8,8,0,0,0,8-8V40A8,8,0,0,0,216,32Zm-56,176H48V96H160Zm48-48H176V88a8,8,0,0,0-8-8H96V48H208Z"/></svg></button></div></div>`;
        const cfArg = `,${_jsArg(app.configFile || '')}`;
        const cfBadge = (epBadges || mwBadges || epMwBadges || app.configFile) ? `<div class="flex flex-wrap items-center gap-1 mt-2">${epBadges}${mwBadges}${epMwBadges}${app.configFile ? `<span class="badge badge-muted" style="font-size:9px;margin-inline-start:auto">${_esc(app.configFile)}</span>` : ''}</div>` : '';
        const dataAttrs = `data-protocol="${_esc(proto)}" data-name="${_esc(app.name.toLowerCase())}" data-routekey="${_esc(app.name)}" data-idx="${i}" data-rid="${_esc(app.id)}" data-key="${_esc(routeKey(app))}" data-enabled="${enabled}" data-domains="${allDomains.map(d => _esc(d)).join('|')}" data-target="${_esc(app.target)}" data-configfile="${_esc(app.configFile||'')}" data-eps="${(app.entryPoints||[]).map(e => _esc(e)).join('|')}" data-servers="${(app.servers || []).map(sv => _esc(sv)).join('|')}" data-tls="${_routeTlsOn(app) ? '1' : ''}"`;
        const isBulkSelected = _bulkMode && _bulkSelected.has(routeKey(app));
        const bulkOutline = isBulkSelected ? 'outline:2px solid var(--accent);outline-offset:-2px;' : '';
        const bulkCheckbox = _bulkMode ? `<input type="checkbox" class="bulk-check" onclick="event.stopPropagation()" ${isBulkSelected ? 'checked' : ''} onchange="toggleBulkSelect(${_jsArg(routeKey(app))})" style="width:15px;height:15px;accent-color:var(--accent);cursor:pointer;flex-shrink:0;border-radius:3px;margin-inline-end:2px">` : '';
        const listDomainDisplay = allDomains.length > 1
            ? `<div style="display:flex;flex-direction:column;gap:1px">${allDomains.map(d => `<div style="display:flex;align-items:center;gap:4px"><span class="text-xs font-mono truncate" style="color:var(--accent)">${_esc(d)}</span>${_copyBtn(d,'blue')}</div>`).join('')}</div>`
            : isComplexRule
                ? `<div style="display:flex;align-items:center;gap:4px"><span class="text-xs font-mono" style="color:var(--accent);word-break:break-all" title="${_esc(servedRule)}">${_esc(servedRule)}</span>${_copyBtn(servedRule,'blue')}</div>`
                : `<div style="display:flex;align-items:center;gap:4px"><span class="text-xs font-mono truncate" style="color:var(--accent)">${_esc(domain || servedRule)}</span>${_copyBtn(domain || servedRule,'blue')}</div>`;
        if (_routeViewMode === 'list') {
            const epCompact = _dList((app.entryPoints || []).slice(0, 2));
            const mwCompact = _dList((app.middlewares || []).map(mw => mw.split('@')[0]), 'd-mw');
            const listGlyphs = (proto === 'udp' ? '' : (_routeTlsOn(app)
                ? `<i class="ph-bold ph-lock-simple d-glyph" style="color:var(--muted)" title="${_routeTlsTitle(app)}"></i>`
                : `<i class="ph-bold ph-lock-simple-open d-glyph" style="color:var(--yellow)" title="${th('No TLS')}"></i>`))
                + (app.insecureSkipVerify ? `<i class="ph-bold ph-shield-warning d-glyph" style="color:var(--orange)" title="${th('insecureSkipVerify - backend certificate not verified')}"></i>` : '');
            return `<div class="svc-list-row route-list-grid route-card${enabled ? '' : ' opacity-50'}" style="${bulkOutline}" ${dataAttrs}><div class="svc-list-col-status" style="display:flex;align-items:center;gap:6px">${bulkCheckbox}<span class="svc-status-dot" style="background:${enabled ? 'var(--green)' : 'var(--muted)'}"></span><span class="d-flat ${enabled ? 'd-on' : 'd-off'} rl-state">${enabled ? thc('status', 'Active') : thc('status', 'Paused')}</span></div><div style="display:flex;align-items:center;gap:5px"><span class="d-flat d-proto d-proto-${_esc(proto)}">${_esc(proto.toUpperCase())}</span>${listGlyphs}</div><div class="svc-list-col-name"><div style="display:flex;align-items:center;gap:5px">${iconHtml}<span class="truncate">${_esc(app.name)}</span></div></div><div class="rl-svc"><span class="d-flat d-off truncate" title="${_esc(app.service_name)}">${_esc(app.service_name)}</span></div><div style="display:flex;flex-wrap:wrap;gap:2px;align-items:center">${listDomainDisplay}</div><div style="display:flex;align-items:center;gap:4px"><div class="text-xs font-mono truncate" style="color:var(--green)">${_esc(app.target)}</div>${(app.servers||[]).length>1 ? `<span class="d-flat d-off" title="${thn('{n} backend', '{n} backends', (app.servers||[]).length)}">+${(app.servers||[]).length-1}</span>` : ''}<button onclick="event.stopPropagation();_copyToClipboard(${_jsArg(app.target)})" title="${thc('tooltip', 'Copy')}" style="background:none;border:none;cursor:pointer;padding:2px;color:var(--muted);flex-shrink:0;line-height:1;border-radius:3px" onmouseover="this.style.color='var(--green)'" onmouseout="this.style.color='var(--muted)'"><svg xmlns="http://www.w3.org/2000/svg" width="11" height="11" viewBox="0 0 256 256" fill="currentColor"><path d="M216,32H88a8,8,0,0,0-8,8V80H40a8,8,0,0,0-8,8V216a8,8,0,0,0,8,8H168a8,8,0,0,0,8-8V176h40a8,8,0,0,0,8-8V40A8,8,0,0,0,216,32Zm-56,176H48V96H160Zm48-48H176V88a8,8,0,0,0-8-8H96V48H208Z"/></svg></button></div><div style="display:flex;flex-wrap:wrap;align-items:center;gap:3px">${epCompact}</div><div style="display:flex;flex-wrap:wrap;align-items:center;gap:3px">${mwCompact}</div><div class="flex items-center gap-1 flex-shrink-0" onclick="event.stopPropagation()"><button type="button" data-app='${appJson}' data-openurl="${_esc(openUrl)}" onclick="event.stopPropagation();_openRouteMenu(event,this)" class="pill-btn pill-btn-blue" title="${thc('tooltip', 'More')}"><i class="ph-bold ph-dots-three text-sm"></i></button><button type="button" data-app='${appJson}' onclick="handleEdit(this)" class="pill-btn pill-btn-blue" title="${thc('tooltip', 'Edit')}"><i class="ph-bold ph-pencil-simple text-sm"></i></button>${toggleBtn}</div></div>`;
        }
        return `<div class="card route-card${enabled ? '' : ' opacity-50'}" style="${bulkOutline}" ${dataAttrs}><div class="route-card-inner p-4 pb-2"><div class="flex justify-between items-start mb-3"><div class="flex-1 min-w-0"><div class="flex items-center gap-2 mb-0.5">${bulkCheckbox}<span class="badge ${badgeClass}">${_esc(proto.toUpperCase())}</span>${tlsBadge}${insecureBadge}${tlsProfileBadge}<span class="status-dot status-checking" title="${thc('tooltip', 'Checking…')}"></span></div><div class="flex items-center gap-1.5 mt-1.5">${iconHtml}<h3 class="font-bold text-sm truncate transition-colors" style="color:var(--text)">${_esc(app.name)}</h3></div><div class="text-xs font-mono truncate" style="color:var(--muted)">${_esc(app.service_name)}</div></div><div class="flex items-center gap-1.5 ms-2 flex-shrink-0" onclick="event.stopPropagation()"><button type="button" data-app='${appJson}' data-openurl="${_esc(openUrl)}" onclick="event.stopPropagation();_openRouteMenu(event,this)" class="pill-btn pill-btn-blue" title="${thc('tooltip', 'More')}"><i class="ph-bold ph-dots-three text-sm"></i></button><button type="button" data-app='${appJson}' onclick="handleEdit(this)" class="pill-btn pill-btn-blue" title="${thc('tooltip', 'Edit')}"><i class="ph-bold ph-pencil-simple text-sm"></i></button>${toggleBtn}</div></div><div class="space-y-2">${proto === 'http' ? httpBody : tcpBody}</div>${cfBadge}</div></div>`;
    }).join('');

    if (_routeViewMode === 'list') {
        const header = `<div class="svc-list-header route-list-grid"><div>${thc('label', 'Status')}</div><div>${thc('label', 'Protocol')}</div><div>${thc('label', 'Name')}</div><div>${thc('label', 'Service')}</div><div>${th('Domain / Rule')}</div><div>${thc('label', 'Target')}</div><div>${th('Entry Points')}</div><div>${thc('label', 'Middlewares')}</div><div class="rl-actions-head">${thc('label', 'Actions')}</div></div>`;
        grid.className = '';
        grid.innerHTML = `<div class="svc-list">${header}${_rowsHtml}</div>`;
    } else if (_tmOn) {
        grid.className = 'tm-card-grid';
        grid.innerHTML = _rowsHtml;
    } else {
        grid.className = 'grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4';
        grid.innerHTML = _rowsHtml;
    }
    _routeCardEls = Array.from(grid.querySelectorAll('.route-card'));
    if (typeof _sdApplyRouteCards === 'function') _sdApplyRouteCards();
    if (document.getElementById('searchRoutes')) filterRoutes();
}


function _ensureResolverOption(sel, value) {
    if (!sel || !value) return;
    if (![...sel.options].some(o => o.value === value)) {
        const opt = document.createElement('option');
        opt.value = value;
        opt.textContent = value;
        const noneOpt = [...sel.options].find(o => o.value === '__none__');
        sel.insertBefore(opt, noneOpt || null);
    }
    sel.value = value;
}

function _defaultResolver() {
    return (!_activeAgent && availableCertResolvers.length > 0) ? availableCertResolvers[0] : '';
}

function _setTcpResolver(value) {
    const none = !value || value === '__disabled__' || value === 'none';
    _ensureResolverOption(document.getElementById('certResolverTcp'), none ? '__none__' : value);
}

let _cachedEntrypoints = null;
let _cachedCertResolvers = null;
let _inflightEntrypoints = null;
let _inflightCertResolvers = null;
let _inflightMiddlewares = null;

async function _fetchEntrypointsCached() {
    if (_cachedEntrypoints) return _cachedEntrypoints;
    if (!_inflightEntrypoints) {
        _inflightEntrypoints = (async () => {
            const res = await agentFetch('/api/traefik/entrypoints');
            if (!res.ok) throw new Error('entrypoints ' + res.status);
            const data = await res.json();
            _cachedEntrypoints = Array.isArray(data) ? data : [];
            return _cachedEntrypoints;
        })();
        _inflightEntrypoints.catch(() => {}).then(() => { _inflightEntrypoints = null; });
    }
    return _inflightEntrypoints;
}

async function _fetchMiddlewaresCached() {
    if (_cachedMiddlewares) return _cachedMiddlewares;
    if (!_inflightMiddlewares) {
        _inflightMiddlewares = (async () => {
            const res = await agentFetch('/api/traefik/middlewares');
            if (!res.ok) throw new Error('middlewares ' + res.status);
            const data = await res.json();
            const clean = arr => (arr || []).map(m => m.name || m).filter(m => m && (!m.includes('@') || m.endsWith('@file')));
            _cachedMiddlewares = { http: clean(data.http), tcp: clean(data.tcp) };
            return _cachedMiddlewares;
        })();
        _inflightMiddlewares.catch(() => {}).then(() => { _inflightMiddlewares = null; });
    }
    return _inflightMiddlewares;
}

function _fillResolverSelects(list) {
    ['certResolver', 'certResolverTcp'].forEach(id => {
        const sel = document.getElementById(id);
        if (!sel) return;
        const cur = sel.value;
        sel.innerHTML = '';
        if (id === 'certResolver') sel.add(new Option(t('No TLS'), '__disabled__'));
        (list || []).forEach(r => sel.add(new Option(r, r)));
        sel.add(new Option(t('None (external / custom cert)'), '__none__'));
        if (cur) _ensureResolverOption(sel, cur);
        else sel.value = id === 'certResolver' ? '__disabled__' : '__none__';
    });
    const crHttp = document.getElementById('certResolver');
    if (crHttp) toggleWildcardSection(crHttp.value);
}

async function _loadAgentResolversIntoSelects() {
    if (!_activeAgent) { _fillResolverSelects(availableCertResolvers); return; }
    if (_cachedCertResolvers === null && !_inflightCertResolvers) {
        _inflightCertResolvers = (async () => {
            const res = await fetch('/api/agents/' + _activeAgent.id + '/cert-resolvers');
            if (!res.ok) throw new Error('cert-resolvers ' + res.status);
            _cachedCertResolvers = (await res.json()).resolvers || [];
            return _cachedCertResolvers;
        })();
        _inflightCertResolvers.catch(() => {}).then(() => { _inflightCertResolvers = null; });
    }
    let list = _cachedCertResolvers;
    if (list === null) {
        try { list = await _inflightCertResolvers; } catch (e) { list = []; }
    }
    _fillResolverSelects(list);
}

function _copyToClipboard(text) {
    _writeClipboard(text).then(() => {
        const el = document.getElementById('_copyToast');
        if (!el) return;
        el.textContent = tc('label', 'Copied!');
        el.style.opacity = '1';
        clearTimeout(el._t);
        el._t = setTimeout(() => { el.style.opacity = '0'; }, 1500);
    }).catch(_copyFailed);
}

let _customDomains = [];

function _derivedDomainOwners() {
    const apps = window._lastRenderedApps || (typeof APP_DATA !== 'undefined' ? APP_DATA : []) || [];
    const out = new Map();
    apps.forEach(a => {
        [...((a.liveRule || a.rule) || '').matchAll(/Host(?:SNI)?\(`([^`]+)`\)/g)].forEach(m => {
            const h = m[1].toLowerCase().trim();
            if (!h || h.includes('*') || h.includes('{')) return;
            const parts = h.split('.').filter(Boolean);
            let d = '';
            if (parts.length >= 3) d = parts.slice(1).join('.');
            else if (parts.length === 2) d = h;
            if (!d) return;
            if (!out.has(d)) out.set(d, []);
            const name = a.name || a.id || '';
            if (name && !out.get(d).includes(name)) out.get(d).push(name);
        });
    });
    return out;
}

function _derivedDomains() {
    return [..._derivedDomainOwners().keys()];
}

function _configuredDomains() {
    return _activeAgent ? (_activeAgent.domains || []) : availableDomains;
}

function _domainsForForm() {
    const merged = [..._configuredDomains()];
    [..._derivedDomains(), ..._customDomains].forEach(d => { if (!merged.includes(d)) merged.push(d); });
    return merged;
}

function _domainChipLock(domain, owners) {
    const conf = _configuredDomains();
    const inSettings = conf.includes(domain);
    const custom = _customDomains.includes(domain);
    const routes = owners.get(domain) || [];
    if (inSettings && _activeAgent) return t("{domain} comes from this agent's Domains setting. Remove it there.", { domain });
    if (inSettings && conf.length === 1 && !custom) return t('{domain} is the only domain in Settings, Connection, Domains. Add another one there before removing it.', { domain });
    if (!inSettings && !custom && routes.length) {
        return tn('{domain} is used by route {routes}, so it stays in the list until that route stops using it.',
                  '{domain} is used by routes {routes}, so it stays in the list until those routes stop using it.',
                  routes.length, { domain, routes: tmList(routes) });
    }
    return '';
}

function _domainChipRemoveTitle(domain) {
    return _configuredDomains().includes(domain)
        ? t('Remove {domain} from Settings, Connection, Domains', { domain })
        : t('Remove {domain}', { domain });
}

function _initDomainChips(selectedDomains) {
    const container = document.getElementById('domainChips');
    const hiddenContainer = document.getElementById('domainHiddenInputs');
    if (!container || !hiddenContainer) return;
    const conf = _configuredDomains();
    const initialList = _domainsForForm();
    let selected = new Set(selectedDomains && selectedDomains.length ? selectedDomains : (conf.length === 1 ? [conf[0]] : (initialList.length === 1 ? [initialList[0]] : [])));
    function render() {
        const list = _domainsForForm();
        [...selected].forEach(d => { if (!list.includes(d)) selected.delete(d); });
        const owners = _derivedDomainOwners();
        const hint = list.length > 1 ? `<div class="dom-chip-hint">${th('Click a domain to switch to it. Ctrl or Shift click to select more than one.')}</div>` : '';
        hiddenContainer.innerHTML = [...selected].map(d => `<input type="hidden" name="domains" value="${_esc(d)}">`).join('') + hint;
        container.innerHTML = `${list.map(d => {
            const on = selected.has(d);
            const lock = _domainChipLock(d, owners);
            const x = lock
                ? `<button type="button" class="dom-chip-x locked" aria-disabled="true" onclick="_removeDomainChip(event,${_jsArg(d)})" title="${_esc(lock)}" aria-label="${_esc(lock)}"><i class="ph-bold ph-lock-simple"></i></button>`
                : `<button type="button" class="dom-chip-x" onclick="_removeDomainChip(event,${_jsArg(d)})" title="${_esc(_domainChipRemoveTitle(d))}" aria-label="${_esc(_domainChipRemoveTitle(d))}"><i class="ph-bold ph-x"></i></button>`;
            return `<span class="dom-chip${on ? ' on' : ''}" data-domain="${_esc(d)}"><button type="button" class="dom-chip-l" onclick="_toggleDomainChip(event,${_jsArg(d)})" aria-pressed="${on}" title="${_esc(d)}">${_esc(d)}</button>${x}</span>`;
        }).join('')}<button type="button" onclick="_customDomainPrompt(this)" class="dom-chip-add" title="${th('Add another domain')}"><i class="ph-bold ph-plus" style="font-size:10px"></i></button>`;
    }
    render();
    window._domainChipSelected = selected;
    window._domainChipRender = render;
}

function _toggleDomainChip(event, domain) {
    const selected = window._domainChipSelected;
    if (!selected) return;
    const multi = !!(event && (event.ctrlKey || event.metaKey || event.shiftKey));
    if (selected.has(domain)) selected.delete(domain);
    else if (!multi && selected.size === 1) { selected.clear(); selected.add(domain); }
    else selected.add(domain);
    window._domainChipRender();
    _refreshWildcardFromDomain();
}

async function _removeDomainChip(event, domain) {
    if (event) { event.preventDefault(); event.stopPropagation(); }
    const owners = _derivedDomainOwners();
    const lock = _domainChipLock(domain, owners);
    if (lock) { showToast(lock, 'info', false); return; }
    const inSettings = _configuredDomains().includes(domain);
    if (inSettings) {
        if (typeof saveSettingsDomains !== 'function') return;
        const ok = await saveSettingsDomains(availableDomains.filter(d => d !== domain));
        if (!ok) return;
    }
    _customDomains = _customDomains.filter(d => d !== domain);
    if (window._domainChipSelected) window._domainChipSelected.delete(domain);
    if (window._domainChipRender) window._domainChipRender();
    _refreshWildcardFromDomain();
    const routes = owners.get(domain) || [];
    if (routes.length) {
        showToast(tn('Removed {domain} from Settings. It stays in the list while route {routes} uses it.',
                     'Removed {domain} from Settings. It stays in the list while routes {routes} use it.',
                     routes.length, { domain, routes: tmList(routes) }), 'info', false);
    } else if (inSettings) {
        showToast(t('Removed {domain} from Settings, Connection, Domains', { domain }), 'success');
    }
}

function _customDomainPrompt(btn) {
    const input = document.createElement('input');
    input.type = 'text';
    input.placeholder = 'other.com';
    input.className = 'dom-chip-input';
    btn.replaceWith(input);
    input.focus();
    const commit = () => {
        const v = input.value.trim().toLowerCase();
        if (v && /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$/.test(v)) {
            if (!_customDomains.includes(v)) _customDomains.push(v);
            if (window._domainChipSelected) window._domainChipSelected.add(v);
        }
        if (window._domainChipRender) window._domainChipRender();
        _refreshWildcardFromDomain();
    };
    input.addEventListener('keydown', e => {
        if (e.key === 'Enter') { e.preventDefault(); commit(); }
        else if (e.key === 'Escape' && input.value) { e.stopPropagation(); input.value = ''; if (window._domainChipRender) window._domainChipRender(); }
    });
    input.addEventListener('blur', () => { if (input.isConnected) commit(); });
}

function _initAgentDomainChips(domains, selectedDomains) {
    _initDomainChips(selectedDomains);
}

async function _initEntrypointChips(proto, selectedEntrypoints) {
    const containerId = proto === 'http' ? 'httpEntrypointChips' : proto === 'tcp' ? 'tcpEntrypointChips' : 'udpEntrypointChips';
    const hiddenId    = proto === 'http' ? 'entryPoints' : proto === 'tcp' ? 'entryPointsTcp' : 'entryPointsUdp';
    const container   = document.getElementById(containerId);
    const hidden      = document.getElementById(hiddenId);
    if (!container || !hidden) return;

    let epList = [];
    try { epList = await _fetchEntrypointsCached(); } catch(e) {}
    const eps = (epList || []).map(e => e.name || e).filter(Boolean);
    const isSingle = proto === 'udp';
    if (!eps.length) {
        container.innerHTML = `<input type="text" id="${hiddenId}_fallback" class="input-field" placeholder="${proto === 'http' ? 'https' : proto}" style="flex:1" oninput="document.getElementById(${_jsArg(hiddenId)}).value=this.value${proto === 'http' ? ';_updateTlsEpNote()' : ''}">`;
        hidden.value = selectedEntrypoints ? (isSingle ? (selectedEntrypoints[0] || '') : selectedEntrypoints.join(', ')) : (proto === 'http' ? 'https' : '');
        if (proto === 'http') _updateTlsEpNote();
        return;
    }

    const defaults = proto === 'http' ? ['websecure','https'] : [];
    let selected = new Set(selectedEntrypoints && selectedEntrypoints.length ? selectedEntrypoints : eps.filter(e => defaults.includes(e)));
    if (proto === 'http' && selected.size === 0 && eps.length > 0) selected.add(eps.find(e => defaults.includes(e)) || eps[0]);

    function render() {
        hidden.value = isSingle ? ([...selected][0] || '') : [...selected].join(', ');
        const orphans = [...selected].filter(ep => !eps.includes(ep));
        const allEps = [...eps, ...orphans];
        container.innerHTML = allEps.map(ep => {
            const on = selected.has(ep);
            const isOrphan = !eps.includes(ep);
            const borderColor = on ? (isOrphan ? 'var(--yellow,#eab308)' : 'var(--green)') : 'var(--border)';
            const bgColor = on ? (isOrphan ? 'rgba(234,179,8,0.12)' : 'rgba(34,197,94,0.12)') : 'transparent';
            const textColor = on ? (isOrphan ? 'var(--yellow,#eab308)' : 'var(--green)') : 'var(--muted)';
            const titleAttr = isOrphan ? th('{ep} (not found in Traefik entrypoints - click to remove)', { ep }) : _esc(ep);
            return `<button type="button" onclick="_toggleEpChip(this,${_jsArg(ep)},${_jsArg(proto)})" style="padding:3px 10px;border-radius:6px;border:1px solid ${borderColor};background:${bgColor};color:${textColor};font-size:12px;font-family:monospace;cursor:pointer" title="${titleAttr}">${_esc(ep)}</button>`;
        }).join('');
        if (proto === 'http') _updateTlsEpNote();
    }
    render();
    if (!window._epChipState) window._epChipState = {};
    window._epChipState[proto] = { selected, render, hiddenId, isSingle };
}

function _toggleEpChip(btn, ep, proto) {
    const state = window._epChipState?.[proto];
    if (!state) return;
    if (state.isSingle) {
        state.selected.clear();
        state.selected.add(ep);
    } else {
        if (state.selected.has(ep)) state.selected.delete(ep);
        else state.selected.add(ep);
    }
    state.render();
}

let _cachedMiddlewares = null;

async function _initMiddlewareChips(selectedMiddlewares, proto) {
    proto = proto === 'tcp' ? 'tcp' : 'http';
    const containerId = proto === 'tcp' ? 'tcpMiddlewareChips' : 'middlewareChips';
    const hiddenId    = proto === 'tcp' ? 'middlewaresTcp' : 'middlewares';
    const container = document.getElementById(containerId);
    const hidden    = document.getElementById(hiddenId);
    if (!container || !hidden) return;

    let mwData = null;
    try { mwData = await _fetchMiddlewaresCached(); } catch(e) {}
    const liveMws = (mwData || {})[proto] || [];
    const configMws = (typeof _allMiddlewares !== 'undefined' ? _allMiddlewares : [])
        .filter(m => (m.type || 'http').toLowerCase() === proto && m.name)
        .map(m => m.name);
    const byBase = new Map();
    [...liveMws, ...configMws].forEach(full => {
        const base = full.split('@')[0];
        if (!byBase.has(base)) byBase.set(base, full);
    });
    const mws = [...byBase.values()];
    if (!mws.length) {
        container.innerHTML = `<input type="text" class="input-field" style="flex:1" placeholder="${proto === 'tcp' ? 'tcp-lan-only@file' : 'auth@file, redirect-https'}" oninput="document.getElementById(${_jsArg(hiddenId)}).value=this.value">`;
        hidden.value = selectedMiddlewares ? selectedMiddlewares.join(', ') : '';
        return;
    }

    const routeBases = new Set((selectedMiddlewares || []).map(m => m.trim().split('@')[0]).filter(Boolean));
    const baseToFull = Object.fromEntries(mws.map(mw => [mw.split('@')[0], mw]));
    let selected = new Set([...routeBases].map(b => baseToFull[b]).filter(Boolean));

    const filterId = containerId + 'Filter';
    function render() {
        hidden.value = [...selected].join(', ');
        const q = (document.getElementById(filterId)?.value || '').trim().toLowerCase();
        const sel   = [...selected];
        const all   = mws.filter(mw => !selected.has(mw));
        const unsel = q ? all.filter(mw => mw.toLowerCase().includes(q)) : all;
        const hiddenCount = all.length - unsel.length;
        const chip = (mw, i, on) => {
            const label = mw.split('@')[0];
            return `<button type="button" onclick="_toggleMwChip(${_jsArg(mw)},${_jsArg(proto)})" class="mw-chip${on ? ' on' : ''}" title="${_esc(mw)}">${on ? (i + 1) + '. ' : ''}${_esc(label)}</button>`;
        };
        const divider = sel.length > 0 && unsel.length > 0
            ? `<span style="align-self:center;width:1px;height:18px;background:var(--border);margin:0 2px;flex-shrink:0"></span>`
            : '';
        const note = hiddenCount
            ? `<span class="d-n" style="align-self:center">${th('{hiddenCount} hidden', { hiddenCount: tmHtml(hiddenCount) })}</span>`
            : (q && !unsel.length && !sel.length ? `<span class="d-n" style="align-self:center">${th('no matches')}</span>` : '');
        container.innerHTML = sel.map((mw, i) => chip(mw, i, true)).join('')
            + divider
            + unsel.map(mw => chip(mw, 0, false)).join('')
            + note;
        if (proto !== 'tcp') _streamingBufWarn();
    }

    function paintFilter() {
        const wrap = document.getElementById(filterId + 'Wrap');
        if (!wrap) return;
        wrap.style.display = mws.length >= 12 ? '' : 'none';
    }
    window['_mwChipFilter_' + proto] = render;
    const fwrap = document.getElementById(containerId + 'FilterWrap');
    if (fwrap) {
        fwrap.style.display = mws.length >= 12 ? '' : 'none';
        const fin = document.getElementById(containerId + 'Filter');
        if (fin) fin.value = '';
    }
    render();
    if (!window._mwChipState || typeof window._mwChipState.render === 'function') window._mwChipState = {};
    window._mwChipState[proto] = { selected, render };
}

function _toggleMwChip(mw, proto) {
    const state = window._mwChipState && window._mwChipState[proto === 'tcp' ? 'tcp' : 'http'];
    if (!state) return;
    if (state.selected.has(mw)) state.selected.delete(mw);
    else state.selected.add(mw);
    state.render();
}


function setTcpTlsMode(mode, btn) {
    document.querySelectorAll('#tcpTlsNone,#tcpTlsTls,#tcpTlsPassthrough').forEach(b => b.classList.remove('active-http'));
    if (btn) btn.classList.add('active-http');
    const row = document.getElementById('tcpCertResolverRow');
    const useTlsInput = document.getElementById('useTls');
    const passthroughInput = document.getElementById('tlsPassthrough');
    if (row) row.style.display = mode === 'tls' ? '' : 'none';
    if (useTlsInput) useTlsInput.value = mode === 'tls' ? 'true' : '';
    if (passthroughInput) passthroughInput.value = mode === 'passthrough' ? 'true' : '';
    _tcpPassthrough = mode === 'passthrough';
    _tcpBackendTlsPaint();
}

function toggleTcpCertResolver(checked) {
    setTcpTlsMode(checked ? 'tls' : 'none', document.getElementById(checked ? 'tcpTlsTls' : 'tcpTlsNone'));
}

function toggleLbAdvanced(proto) {
    const body = document.getElementById(proto + 'LbAdvBody');
    const chev = document.getElementById(proto + 'LbAdvChevron');
    if (!body) return;
    const open = body.style.display !== 'none';
    body.style.display = open ? 'none' : '';
    if (chev) chev.className = 'ph-bold ph-caret-' + (open ? 'right' : 'down') + ' text-xs';
}

function _lbSyncToggles() {
    const st = document.getElementById('lbStickyEnabled');
    const sb = document.getElementById('lbStickyBody');
    if (st && sb) sb.style.display = st.checked ? '' : 'none';
    const hc = document.getElementById('lbHealthEnabled');
    const hb = document.getElementById('lbHealthBody');
    if (hc && hb) hb.style.display = hc.checked ? '' : 'none';
}

function removeBackendRow(btn) {
    const row = btn.closest('.tm-backend-row');
    if (row) row.remove();
}

function _bkRows() {
    const zero = document.getElementById('httpTargetGrid');
    const rest = Array.from(document.querySelectorAll('#httpBackendRows .tm-backend-row'));
    return zero ? [zero, ...rest] : rest;
}

function _bkKindOf(row) {
    return row.querySelector('.bk-kind')?.value === 'service' ? 'service' : 'manual';
}

function _bkAnyServiceRow() {
    return _bkRows().some(r => _bkKindOf(r) === 'service' && (r.querySelector('.bk-svc')?.value || ''));
}

function _bkKindChanged(select) {
    if (!select) return;
    const row = select.closest('.tm-backend-row');
    if (!row) return;
    const isSvc = select.value === 'service';
    if (isSvc) {
        const picker = row.querySelector('.bk-svc');
        if (picker && !picker.options.length) {
            _bkFillServiceSelect(row).then(() => _bkSyncWeights());
        }
    }
    const show = (sel, on) => {
        const el = row.querySelector(sel);
        if (el) { el.style.display = on ? '' : 'none'; el.style.gridColumn = ''; }
    };
    show('.bk-scheme', !isSvc);
    show('.bk-host', !isSvc);
    show('.bk-port', !isSvc);
    show('.bk-svc', isSvc);
    const removable = !!row.querySelector('.bk-remove');
    row.style.gridTemplateColumns = (isSvc ? '104px 1fr 74px' : '104px 96px 1fr 1fr 74px')
        + (removable ? ' 32px' : '');
    _bkSyncWeights();
}

function _bkSyncWeights() {
    const rows = _bkRows();
    const on = _bkAnyServiceRow() && rows.length > 1;
    rows.forEach(r => {
        const w = r.querySelector('.bk-weight');
        if (w) w.style.display = on ? '' : 'none';
    });
    const cRow = document.getElementById('httpCompositeRow');
    if (cRow) cRow.style.display = on ? '' : 'none';
    _bkCompositeChanged();
}

function _bkCompositeChanged() {
    const kind = document.getElementById('httpCompositeType')?.value || 'weighted';
    const hint = document.getElementById('httpCompositeHint');
    if (hint) {
        hint.textContent = kind === 'weighted' ? t('Traffic is split by weight.')
            : kind === 'mirroring' ? t('The first backend serves; the rest receive a copy by percentage.')
            : t('The first backend serves; the second takes over if it fails.');
    }
    _bkRows().forEach(r => {
        const w = r.querySelector('.bk-weight');
        if (w) w.title = kind === 'mirroring' ? tc('tooltip', 'Percent') : tc('tooltip', 'Weight');
    });
}

async function _bkFillServiceSelect(row, selected) {
    const sel = row.querySelector('.bk-svc');
    if (!sel) return;
    const svcs = (await _ensureServicesList()).http || [];
    sel.innerHTML = svcs.length
        ? svcs.map(n => `<option value="${_esc(n)}">${_esc(n)}</option>`).join('')
        : `<option value="">${th('No other services to reference yet')}</option>`;
    if (selected && !svcs.includes(selected)) {
        sel.insertAdjacentHTML('afterbegin', `<option value="${_esc(selected)}">${_esc(selected)}</option>`);
    }
    if (selected) sel.value = selected;
}

function _collectBackendChildren() {
    const kind = document.getElementById('httpCompositeType')?.value || 'weighted';
    const out = [];
    _bkRows().forEach(r => {
        const weight = parseInt(r.querySelector('.bk-weight')?.value, 10);
        const share = isNaN(weight) ? (kind === 'mirroring' ? 0 : 1) : weight;
        if (_bkKindOf(r) === 'service') {
            const name = (r.querySelector('.bk-svc')?.value || '').trim();
            if (name) out.push({ kind: 'service', name, weight: share, percent: share });
            return;
        }
        const host = (r.querySelector('.bk-host')?.value || '').trim();
        if (!host) return;
        const port = (r.querySelector('.bk-port')?.value || '').trim();
        const scheme = r === document.getElementById('httpTargetGrid')
            ? (document.getElementById('scheme')?.value || 'http')
            : (r.querySelector('.bk-scheme')?.value || 'http');
        out.push({ kind: 'manual', address: port ? host + ':' + port : host,
                   scheme, weight: share, percent: share });
    });
    return out;
}

function addBackendRow(proto, data) {
    const wrap = document.getElementById(proto + 'BackendRows');
    if (!wrap) return;
    const kind = document.getElementById('httpCompositeType')?.value || 'weighted';
    if (proto === 'http' && kind === 'failover' && !data
            && wrap.querySelectorAll('.tm-backend-row').length >= 2) {
        showToast(t('Failover takes two backends: the one that serves and the one that takes over'),
                  'error');
        return;
    }
    const d = data || {};
    const row = document.createElement('div');
    row.className = 'tm-backend-row grid gap-3 mt-2';
    row.style.gridTemplateColumns = proto === 'http' ? '110px 1fr 1fr 32px' : '1fr 1fr 32px';
    const schemeCell = proto === 'http'
        ? `<select class="input-field bk-scheme"><option value="http">HTTP</option><option value="https">HTTPS</option><option value="h2c">h2c</option></select>`
        : '';
    const kindCell = proto === 'http'
        ? `<select class="input-field bk-kind text-sm" onchange="_bkKindChanged(this)"><option value="manual">${th('IP : Port')}</option><option value="service">${thc('option', 'Service')}</option></select>`
        : '';
    row.innerHTML = `${kindCell + schemeCell}<input type="text" class="input-field bk-host" placeholder="10.0.0.11"><input type="text" class="input-field bk-port" placeholder="8080">${proto === 'http' ? `<select class="input-field bk-svc text-sm" style="display:none"></select>` : ''}${proto === 'http' ? `<input type="number" class="input-field bk-weight text-sm" value="1" min="0" title="${thc('tooltip', 'Weight')}" style="display:none">` : ''}<button type="button" onclick="removeBackendRow(this)" class="btn-secondary bk-remove" title="${th('Remove backend')}" style="padding:0;width:32px;display:flex;align-items:center;justify-content:center"><i class="ph-bold ph-trash text-xs" style="color:var(--red)"></i></button>`;
    if (proto === 'http') row.style.gridTemplateColumns = '104px 96px 1fr 1fr 74px 32px';
    wrap.appendChild(row);
    if (proto === 'http' && d.scheme) row.querySelector('.bk-scheme').value = d.scheme;
    if (d.host) row.querySelector('.bk-host').value = d.host;
    if (d.port) row.querySelector('.bk-port').value = d.port;
    if (proto === 'http') {
        if (d.kind === 'service') {
            const sel = row.querySelector('.bk-kind');
            if (sel) sel.value = 'service';
        }
        if (d.weight != null) {
            const w = row.querySelector('.bk-weight');
            if (w) w.value = d.weight;
        }
        _bkFillServiceSelect(row, d.name);
        _bkKindChanged(row.querySelector('.bk-kind'));
    }
}

function _clearBackendRows(proto) {
    const wrap = document.getElementById(proto + 'BackendRows');
    if (wrap) wrap.innerHTML = '';
}

const _SCHEME_RE = /^(https?|h2c):\/\//i;

function _schemeOf(url) {
    const m = String(url || '').match(_SCHEME_RE);
    return m ? m[1].toLowerCase() : 'http';
}

function _stripScheme(url) {
    return String(url || '').replace(_SCHEME_RE, '');
}

function _splitServer(value, proto) {
    let v = String(value || '').trim();
    if (!v) return null;
    if (proto === 'http') {
        const scheme = _schemeOf(v);
        v = v.replace(_SCHEME_RE, '');
        const i = v.lastIndexOf(':');
        return (i > -1 && !v.slice(i + 1).includes('/'))
            ? { scheme, host: v.slice(0, i), port: v.slice(i + 1) }
            : { scheme, host: v, port: '' };
    }
    const i = v.lastIndexOf(':');
    return i > -1 ? { host: v.slice(0, i), port: v.slice(i + 1) } : { host: v, port: '' };
}

function _populateBackends(proto, servers) {
    _clearBackendRows(proto);
    const list = (servers || []).map(s => _splitServer(s, proto)).filter(Boolean);
    const ids = proto === 'http' ? ['targetIp', 'targetPort'] :
                proto === 'tcp'  ? ['targetIpTcp', 'targetPortTcp'] : ['targetIpUdp', 'targetPortUdp'];
    if (list.length) {
        const first = list[0];
        const hostEl = document.getElementById(ids[0]);
        const portEl = document.getElementById(ids[1]);
        if (hostEl) hostEl.value = first.host || '';
        if (portEl) portEl.value = first.port || '';
        if (proto === 'http') {
            const sc = document.getElementById('scheme');
            if (sc && first.scheme) sc.value = first.scheme;
        }
        list.slice(1).forEach(s => addBackendRow(proto, s));
    }
}

function _loadCompositeRows(app) {
    _routeWasComposite = false;
    const rows = (app && app.compositeChildren) || [];
    const kindSel = document.getElementById('httpCompositeType');
    if (kindSel) {
        kindSel.value = ['weighted', 'mirroring', 'failover'].includes(app.serviceType)
            ? app.serviceType : 'weighted';
    }
    if (!rows.length) return false;
    _routeWasComposite = true;
    _clearBackendRows('http');
    const owned = new Set(app.ownedChildren || []);
    const asRow = (c) => {
        const isOwned = owned.has(c.name) || !!c.url;
        const share = kindSel && kindSel.value === 'mirroring' ? c.percent : c.weight;
        if (!isOwned) return { kind: 'service', name: c.name, weight: share };
        const parts = _splitServer(c.url, 'http') || {};
        return { kind: 'manual', host: parts.host || '', port: parts.port || '',
                 scheme: parts.scheme || 'http', weight: share };
    };
    const first = asRow(rows[0]);
    const zeroKind = document.querySelector('#httpTargetGrid .bk-kind');
    if (zeroKind) zeroKind.value = first.kind;
    const setVal = (id, v) => { const el = document.getElementById(id); if (el) el.value = v || ''; };
    setVal('targetIp', first.host);
    setVal('targetPort', first.port);
    if (first.scheme) setVal('scheme', first.scheme);
    const zeroWeight = document.querySelector('#httpTargetGrid .bk-weight');
    if (zeroWeight) zeroWeight.value = first.weight == null ? 1 : first.weight;
    if (first.kind === 'service') {
        const zeroGrid = document.getElementById('httpTargetGrid');
        if (zeroGrid) _bkFillServiceSelect(zeroGrid, first.name);
    }
    if (zeroKind) _bkKindChanged(zeroKind);
    rows.slice(1).forEach(c => addBackendRow('http', asRow(c)));
    _bkSyncWeights();
    return true;
}

function _serializeBackends(proto) {
    const ids = proto === 'http' ? ['targetIp', 'targetPort'] :
                proto === 'tcp'  ? ['targetIpTcp', 'targetPortTcp'] : ['targetIpUdp', 'targetPortUdp'];
    const servers = [];
    const host0 = (document.getElementById(ids[0])?.value || '').trim();
    if (host0) {
        const row = { host: host0, port: (document.getElementById(ids[1])?.value || '').trim() };
        if (proto === 'http') row.scheme = document.getElementById('scheme')?.value || 'http';
        servers.push(row);
    }
    document.querySelectorAll('#' + proto + 'BackendRows .tm-backend-row').forEach(r => {
        const host = (r.querySelector('.bk-host')?.value || '').trim();
        if (!host) return;
        const row = { host, port: (r.querySelector('.bk-port')?.value || '').trim() };
        if (proto === 'http') row.scheme = r.querySelector('.bk-scheme')?.value || 'http';
        servers.push(row);
    });
    const children = proto === 'http' ? _collectBackendChildren() : [];
    if (!servers.length && !children.length) return null;
    const payload = { servers };
    if (proto === 'http' && (_bkAnyServiceRow() || _routeWasComposite)) {
        payload.children = children;
        payload.compositeType = document.getElementById('httpCompositeType')?.value || 'weighted';
    }
    if (proto === 'http') {
        payload.sticky = {
            enabled: !!document.getElementById('lbStickyEnabled')?.checked,
            cookieName: (document.getElementById('lbStickyCookie')?.value || '').trim(),
            secure: !!document.getElementById('lbStickySecure')?.checked,
            httpOnly: !!document.getElementById('lbStickyHttpOnly')?.checked,
        };
        payload.healthCheck = {
            enabled: !!document.getElementById('lbHealthEnabled')?.checked,
            path: (document.getElementById('lbHealthPath')?.value || '').trim(),
            interval: (document.getElementById('lbHealthInterval')?.value || '').trim(),
            timeout: (document.getElementById('lbHealthTimeout')?.value || '').trim(),
        };
        payload.priority = (document.getElementById('lbPriority')?.value || '').trim();
    } else if (proto === 'tcp') {
        payload.priority = (document.getElementById('lbPriorityTcp')?.value || '').trim();
    }
    return JSON.stringify(payload);
}

function _writeBackendsJson() {
    ['http', 'tcp', 'udp'].forEach(proto => {
        const el = document.getElementById('backendsJson' + proto.charAt(0).toUpperCase() + proto.slice(1));
        if (el) el.value = _serializeBackends(proto) || '';
    });
}

function _resetLbAdvanced() {
    ['http', 'tcp', 'udp'].forEach(_clearBackendRows);
    const set = (id, v) => { const el = document.getElementById(id); if (el) el.value = v; };
    const chk = (id, v) => { const el = document.getElementById(id); if (el) el.checked = v; };
    chk('lbStickyEnabled', false); chk('lbStickySecure', false); chk('lbStickyHttpOnly', false);
    chk('lbHealthEnabled', false);
    set('lbStickyCookie', ''); set('lbHealthPath', ''); set('lbHealthInterval', ''); set('lbHealthTimeout', '');
    set('lbPriority', ''); set('lbPriorityTcp', '');
    set('backendsJsonHttp', ''); set('backendsJsonTcp', ''); set('backendsJsonUdp', '');
    _lbSyncToggles();
    _resetBackendKinds();
    const body = document.getElementById('httpLbAdvBody');
    if (body) body.style.display = 'none';
    const chev = document.getElementById('httpLbAdvChevron');
    if (chev) chev.className = 'ph-bold ph-caret-right text-xs';
}

function _resetBackendKinds() {
    const zeroKind = document.querySelector('#httpTargetGrid .bk-kind');
    if (zeroKind) zeroKind.value = 'manual';
    const zeroWeight = document.querySelector('#httpTargetGrid .bk-weight');
    if (zeroWeight) zeroWeight.value = '1';
    const type = document.getElementById('httpCompositeType');
    if (type) type.value = 'weighted';
    if (zeroKind) _bkKindChanged(zeroKind);
    else _bkSyncWeights();
}

function _applyLbAdvanced(app) {
    const set = (id, v) => { const el = document.getElementById(id); if (el) el.value = v; };
    const chk = (id, v) => { const el = document.getElementById(id); if (el) el.checked = v; };
    const sticky = app.sticky || {};
    const hc     = app.healthCheck || {};
    chk('lbStickyEnabled', !!app.stickyEnabled);
    set('lbStickyCookie', sticky.name || '');
    chk('lbStickySecure', !!sticky.secure);
    chk('lbStickyHttpOnly', !!sticky.httpOnly);
    chk('lbHealthEnabled', !!(hc && hc.path));
    set('lbHealthPath', hc.path || '');
    set('lbHealthInterval', hc.interval || '');
    set('lbHealthTimeout', hc.timeout || '');
    set('lbPriority', app.priority || '');
    set('lbPriorityTcp', app.priority || '');
    _lbSyncToggles();
    if (app.stickyEnabled || (hc && hc.path) || app.priority) {
        const body = document.getElementById('httpLbAdvBody');
        const chev = document.getElementById('httpLbAdvChevron');
        if (body) body.style.display = '';
        if (chev) chev.className = 'ph-bold ph-caret-down text-xs';
    }
}

function toggleWildcardSection(resolverVal) {
    const show = resolverVal && resolverVal !== '__disabled__';
    ['wildcardCheckboxRow', 'wildcardSection'].forEach(id => {
        const el = document.getElementById(id);
        if (el) el.style.display = show ? '' : 'none';
    });
    if (!show) {
        const chk = document.getElementById('wildcardCheckbox');
        if (chk) chk.checked = false;
        _onWildcardToggle(false);
    }
    _updateTlsEpNote();
}

function _isPlainHttpEp(name, list) {
    const ep = (list || []).find(e => (e.name || e) === name);
    const http = (ep && ep.http) || {};
    if (http.tls || http.redirections) return false;
    const port = String((ep && ep.address) || '').split(':').pop();
    return port === '80' || ['web', 'http'].includes(name);
}

function _updateTlsEpNote() {
    const note = document.getElementById('tlsPlainEpNote');
    if (!note) return;
    const cr = document.getElementById('certResolver');
    const tlsOn = !!cr && cr.value !== '__disabled__';
    const hidden = document.getElementById('entryPoints');
    const eps = ((hidden && hidden.value) || '').split(',').map(s => s.trim()).filter(Boolean);
    const plain = tlsOn ? eps.filter(ep => _isPlainHttpEp(ep, _cachedEntrypoints)) : [];
    note.style.display = plain.length ? '' : 'none';
    note.innerHTML = plain.length
        ? '<i class="ph-bold ph-warning"></i> ' + th('With TLS on, this route only answers HTTPS, so plain http on {eps} returns 404 page not found. Choose No TLS for an http-only route.', { eps: tmList(plain) })
        : '';
}

function _showWildcardFields(on) {
    const box = document.getElementById('wildcardFields');
    if (box) box.style.display = on ? '' : 'none';
}

let _wildcardAuto = null;

function _wildcardBaseDomain() {
    if (window._domainChipSelected && window._domainChipSelected.size && document.getElementById('domainChips')) {
        return [...window._domainChipSelected][0];
    }
    const domSel = document.getElementById('domainSelect');
    if (domSel && domSel.value) return domSel.value;
    return (document.getElementById('singleDomain')?.textContent || '').trim();
}

function _fillWildcardFromDomain(mainEl, sansEl) {
    const base = _wildcardBaseDomain();
    if (!base) return;
    mainEl.value = base;
    sansEl.value = '*.' + base;
    _wildcardAuto = { main: mainEl.value, sans: sansEl.value };
}

function _seedWildcardAuto() {
    const mainEl = document.getElementById('tlsWildcardMain');
    const sansEl = document.getElementById('tlsWildcardSans');
    const base = _wildcardBaseDomain();
    _wildcardAuto = null;
    if (!mainEl || !sansEl || !base) return;
    if (mainEl.value.trim() === base && sansEl.value.trim() === '*.' + base) _wildcardAuto = { main: base, sans: '*.' + base };
}

function _refreshWildcardFromDomain() {
    const chk = document.getElementById('wildcardCheckbox');
    const mainEl = document.getElementById('tlsWildcardMain');
    const sansEl = document.getElementById('tlsWildcardSans');
    if (!chk || !chk.checked || !mainEl || !sansEl) return;
    const main = mainEl.value.trim();
    const sans = sansEl.value.trim();
    const empty = !main && !sans;
    const auto = _wildcardAuto && main === _wildcardAuto.main && sans === _wildcardAuto.sans;
    if (!empty && !auto) return;
    _fillWildcardFromDomain(mainEl, sansEl);
}

function _onWildcardToggle(checked) {
    const mainEl = document.getElementById('tlsWildcardMain');
    const sansEl = document.getElementById('tlsWildcardSans');
    _showWildcardFields(checked);
    if (!mainEl || !sansEl) return;
    if (!checked) { mainEl.value = ''; sansEl.value = ''; _wildcardAuto = null; return; }
    if (mainEl.value.trim() || sansEl.value.trim()) return;
    _fillWildcardFromDomain(mainEl, sansEl);
}

function _simpleHttpRule(subdomain, domains) {
    const sub = (subdomain || '').trim();
    if (sub && sub.includes('.')) return 'Host(`' + sub + '`)';
    return domains.map(d => 'Host(`' + (sub ? sub + '.' + d : d) + '`)').join(' || ');
}

function _splitHostRule(rule, knownDomains) {
    const text = (rule || '').trim();
    if (!/^Host\(`[^`]+`\)(\s*\|\|\s*Host\(`[^`]+`\))*$/.test(text)) return null;
    const hosts = [...text.matchAll(/Host\(`([^`]+)`\)/g)].map(m => m[1]);
    const candidates = [];
    const domains = [];
    const subs = new Set();
    for (const host of hosts) {
        const base = knownDomains
            .filter(d => host === d || host.endsWith('.' + d))
            .sort((a, b) => b.length - a.length)[0];
        if (!base) {
            if (hosts.length !== 1) return null;
            candidates.push({ subdomain: host, domains: [] });
            break;
        }
        subs.add(host === base ? '' : host.slice(0, -(base.length + 1)));
        if (!domains.includes(base)) domains.push(base);
    }
    if (!candidates.length) {
        if (subs.size !== 1) return null;
        candidates.push({ subdomain: [...subs][0], domains });
    }
    const split = candidates[0];
    return _simpleHttpRule(split.subdomain, split.domains) === text ? split : null;
}

function _applyHttpRuleToForm(rule) {
    const text = (rule || '').trim();
    const split = text ? _splitHostRule(text, _domainsForForm()) : { subdomain: '', domains: [] };
    _httpRuleFitsSimple = !!split;
    _httpRuleAdvTouched = false;
    document.getElementById('httpRule').value = text;
    setHttpRuleMode(split ? 'simple' : 'advanced');
    _updateRouteModalForAgent();
    const subdomain = split ? split.subdomain : '';
    const matchedDomains = split ? split.domains : [];
    document.getElementById('subdomain').value = subdomain;
    if (document.getElementById('domainChips')) {
        _initDomainChips(matchedDomains.length ? matchedDomains : []);
    } else {
        const sel = document.getElementById('domainSelect');
        if (sel && matchedDomains.length > 0) sel.value = matchedDomains[0];
    }
}

function _currentSimpleHttpRule() {
    const sub = document.getElementById('subdomain')?.value || '';
    let domains = [];
    if (document.getElementById('domainChips') && window._domainChipSelected) {
        domains = [...window._domainChipSelected];
    } else {
        const sel = document.getElementById('domainSelect');
        const single = (document.getElementById('singleDomain')?.textContent || '').trim();
        if (sel && sel.value) domains = [sel.value];
        else if (single) domains = [single];
    }
    if (!sub.trim() && !domains.length) return '';
    return _simpleHttpRule(sub, domains);
}

async function cloneRoute(btn) {
    const app = JSON.parse(btn.getAttribute('data-app'));
    _routeWasComposite = false;
    _resetRouteForm();
    document.getElementById('modalTitle').innerText = t('Clone Route');
    document.getElementById('cloneOf').value = app.id;
    document.getElementById('cloneOfFile').value = app.configFile || '';
    document.getElementById('serviceName').value = (app.name || '') + '-copy';
    _populateBackends(app.protocol || 'http', app.servers);
    _applyLbAdvanced(app);
    if (app.configFile) document.getElementById('configFile').value = app.configFile;
    const proto = app.protocol || 'http';
    setProtocol(proto);
    if (proto === 'http') {
        _applyHttpRuleToForm(app.rule || '');
        const _cloneComposite = !!app.serviceType && app.serviceType !== 'loadBalancer';
        const targetScheme = _schemeOf(app.target);
        let target = _cloneComposite ? '' : _stripScheme(app.target);
        const parts = target.split(':');
        document.getElementById('targetIp').value = parts[0] || '';
        document.getElementById('targetPort').value = _cloneComposite ? '' : (parts[1] || '80');
        document.getElementById('scheme').value = targetScheme;
        document.getElementById('passHostHeader').checked = app.passHostHeader !== false;
        _applyStreamingPreset(app.streaming);
        const crHttp = document.getElementById('certResolver');
        if (crHttp) {
            if (!app.tls) crHttp.value = '__disabled__';
            else if (app.certResolver) _ensureResolverOption(crHttp, app.certResolver);
            else crHttp.value = '__none__';
            toggleWildcardSection(crHttp.value);
        }
        const insecureChk = document.getElementById('insecureSkipVerify');
        if (insecureChk) insecureChk.checked = !!app.insecureSkipVerify;
        const sniEl = document.getElementById('backendServerName');
        if (sniEl) sniEl.value = app.serverName || '';
        _applyRoute38(app);
        const tlsDomains = app.tlsDomains || [];
        const chk = document.getElementById('wildcardCheckbox');
        if (tlsDomains.length && chk) {
            const first = tlsDomains[0];
            chk.checked = true;
            const mainEl = document.getElementById('tlsWildcardMain');
            const sansEl = document.getElementById('tlsWildcardSans');
            if (mainEl) mainEl.value = first.main || '';
            if (sansEl) sansEl.value = (first.sans || []).join('\n');
            _seedWildcardAuto();
            _showWildcardFields(true);
        } else if (chk) {
            chk.checked = false;
            _showWildcardFields(false);
        }
    } else if (proto === 'tcp') {
        document.getElementById('tcpRule').value = app.rule || '';
        const target = (app.target || '').split(':');
        document.getElementById('targetIpTcp').value = target[0] || '';
        document.getElementById('targetPortTcp').value = target[1] || '';
        const tlsMode = app.tls ? (app.tls.passthrough ? 'passthrough' : 'tls') : 'none';
        setTcpTlsMode(tlsMode, document.getElementById(tlsMode === 'passthrough' ? 'tcpTlsPassthrough' : tlsMode === 'tls' ? 'tcpTlsTls' : 'tcpTlsNone'));
        _setTcpResolver(app.tls ? app.certResolver : _defaultResolver());
    } else if (proto === 'udp') {
        const target = (app.target || '').split(':');
        document.getElementById('targetIpUdp').value = target[0] || '';
        document.getElementById('targetPortUdp').value = target[1] || '';
    }
    const tabSeq = _routeTabsReset();
    _openRoutePanel();
    await _fillRouteSelects(app, proto, { lock: false });
    _routeTabsLoaded(tabSeq, true);
}

let _routeMenuCard = null;

function _openRouteMenu(event, btn) {
    event.stopPropagation();
    _routeMenuCard = btn.closest('.route-card');
    const app      = JSON.parse(btn.getAttribute('data-app'));
    const openUrl  = tmWebUrl(btn.getAttribute('data-openurl')) || '';
    const id       = app.id;
    const cf       = _jsArg(app.configFile || '');
    const appJsonStr = _esc(JSON.stringify(app));
    const menu = document.getElementById('routeActionsMenu');
    if (!menu) return;

    let items = `<button class="route-ctx-item" onclick="_closeRouteMenu();openRouteDetailFromCard(_routeMenuCard)"><i class="ph-bold ph-info"></i> ${th('View Details')}</button>`;
    if (openUrl) items += `<a class="route-ctx-item" href="${_esc(openUrl)}" target="_blank" rel="noopener" onclick="_closeRouteMenu()"><i class="ph-bold ph-arrow-square-out"></i> ${thc('button', 'Open')}</a>`;
    items += `<button class="route-ctx-item" data-app='${appJsonStr}' onclick="_closeRouteMenu();cloneRoute(this)"><i class="ph-bold ph-copy"></i> ${thc('button', 'Clone')}</button>`;
    items += `<button class="route-ctx-item" onclick="_closeRouteMenu();openRouteYamlEditor(${_jsArg(id)},${_jsArg(app.protocol || '')},${_jsArg(app.configFile || '')})"><i class="ph-bold ph-code"></i> ${th('Raw YAML')}</button>`;
    items += `<div style="height:1px;background:var(--border);margin:3px 6px"></div>`;
    items += `<button class="route-ctx-item route-ctx-danger" onclick="_closeRouteMenu();deleteRoute(${_jsArg(id)},${cf},${_jsArg(app.protocol || '')},${app.enabled !== false})"><i class="ph-bold ph-trash"></i> ${thc('button', 'Delete')}</button>`;
    menu.innerHTML = items;
    menu.style.display = 'block';

    const rect = btn.getBoundingClientRect();
    const menuW = 170;
    let left = rect.right - menuW;
    if (left < 8) left = 8;
    let top = rect.bottom + 6;
    if (top + 210 > window.innerHeight) top = rect.top - 210;
    menu.style.left = left + 'px';
    menu.style.top  = top  + 'px';
}

function _closeRouteMenu() {
    const menu = document.getElementById('routeActionsMenu');
    if (menu) menu.style.display = 'none';
}

let _editedProtocol = '';
let _editedFile = '';

async function handleEdit(btn) {
    const app = JSON.parse(btn.getAttribute('data-app'));
    document.getElementById('isEdit').value = 'true';
    document.getElementById('originalId').value = app.id;
    _editedProtocol = app.protocol || '';
    _editedFile = app.configFile || '';
    _applyRoute38(null);
    document.getElementById('cloneOf').value = '';
    document.getElementById('cloneOfFile').value = '';
    document.getElementById('modalTitle').innerText = t('Edit {name}', { name: app.name });
    document.getElementById('serviceName').value = app.name;
    document.getElementById('configFile').value = app.configFile || '';
    const newRouteInput = document.getElementById('newRouteFileName');
    if (newRouteInput) { newRouteInput.style.display = 'none'; newRouteInput.value = ''; }

    const proto = app.protocol || 'http';
    setProtocol(proto);
    _applyServiceTypeNotice(app.serviceType, app.serviceOwned);
    _resetLbAdvanced();
    if (!(proto === 'http' && _loadCompositeRows(app))) {
        _populateBackends(proto, app.servers);
    }
    _applyLbAdvanced(app);

    if (proto === 'http') {
        _applyHttpRuleToForm(app.rule || '');
        const targetScheme = _schemeOf(app.target);
        let target = _stripScheme(app.target);
        const parts = target.split(':');
        document.getElementById('targetIp').value = parts[0];
        document.getElementById('targetPort').value = parts[1] || '80';
        document.getElementById('scheme').value = targetScheme;
        document.getElementById('passHostHeader').checked = app.passHostHeader !== false;
        _applyStreamingPreset(app.streaming);
        const crHttp = document.getElementById('certResolver');
        if (crHttp) {
            if (!app.tls) crHttp.value = '__disabled__';
            else if (app.certResolver) _ensureResolverOption(crHttp, app.certResolver);
            else crHttp.value = '__none__';
            toggleWildcardSection(crHttp.value);
        }
        const insecureChk = document.getElementById('insecureSkipVerify');
        if (insecureChk) insecureChk.checked = !!app.insecureSkipVerify;
        const sniEl = document.getElementById('backendServerName');
        if (sniEl) sniEl.value = app.serverName || '';
        _applyRoute38(app);
        const tlsDomains = app.tlsDomains || [];
        const wChk = document.getElementById('wildcardCheckbox');
        if (tlsDomains.length && wChk) {
            const first = tlsDomains[0];
            wChk.checked = true;
            const mainEl = document.getElementById('tlsWildcardMain');
            const sansEl = document.getElementById('tlsWildcardSans');
            if (mainEl) mainEl.value = first.main || '';
            if (sansEl) sansEl.value = (first.sans || []).join('\n');
            _seedWildcardAuto();
            _showWildcardFields(true);
        } else if (wChk) {
            wChk.checked = false;
            _onWildcardToggle(false);
        }
    } else if (proto === 'tcp') {
        document.getElementById('tcpRule').value = app.rule || '';
        const target = (app.target || '').split(':');
        document.getElementById('targetIpTcp').value = target[0] || '';
        document.getElementById('targetPortTcp').value = target[1] || '';
        const tlsMode2 = app.tls ? (app.tls.passthrough ? 'passthrough' : 'tls') : 'none';
        setTcpTlsMode(tlsMode2, document.getElementById(tlsMode2 === 'passthrough' ? 'tcpTlsPassthrough' : tlsMode2 === 'tls' ? 'tcpTlsTls' : 'tcpTlsNone'));
        _setTcpResolver(app.tls ? app.certResolver : _defaultResolver());
    } else if (proto === 'udp') {
        const target = (app.target || '').split(':');
        document.getElementById('targetIpUdp').value = target[0] || '';
        document.getElementById('targetPortUdp').value = target[1] || '';
    }
    const tabSeq = _routeTabsReset();
    _openRoutePanel();
    await _fillRouteSelects(app, proto, { lock: true });
    _routeTabsLoaded(tabSeq, true);
}

let _routeViewMode = tmPref('routeViewMode');
let _bulkMode = false;
let _bulkSelected = new Map();

function toggleBulkMode() {
    _bulkMode = !_bulkMode;
    if (!_bulkMode) _bulkSelected.clear();
    const btn = document.getElementById('bulkModeBtn');
    if (btn) btn.classList.toggle('active-http', _bulkMode);
    updateBulkBar();
    const apps = window._lastRenderedApps || [];
    if (apps.length) { renderRouteGrid(apps); loadOverviewStats(); }
}

function toggleBulkSelect(key) {
    const app = findRoute(key);
    if (!app) return;
    if (_bulkSelected.has(key)) _bulkSelected.delete(key);
    else _bulkSelected.set(key, app);
    updateBulkBar();
    const card = document.querySelector(`.route-card[data-key="${CSS.escape(key)}"]`);
    const on   = _bulkSelected.has(key);
    if (card) {
        const cb = card.querySelector('.bulk-check');
        if (cb) cb.checked = on;
        card.style.outline = on ? '2px solid var(--accent)' : '';
        card.style.outlineOffset = on ? '-2px' : '';
        card.classList.toggle('tm-sel', on);
    }
}

function updateBulkBar() {
    const bar   = document.getElementById('bulkBar');
    const count = document.getElementById('bulkCount');
    if (!bar) return;
    bar.style.display = (_bulkMode && _bulkSelected.size > 0) ? '' : 'none';
    if (count) count.textContent = t('{size} selected', { size: _bulkSelected.size });
}

function _bulkPicked() {
    const other = [..._bulkSelected.keys()].find(key => decodeURIComponent(key.split(',')[0]) !== _serverNow());
    if (other === undefined) return [..._bulkSelected.values()];
    _bulkSelected.clear();
    updateBulkBar();
    _sameServer(decodeURIComponent(other.split(',')[0]));
    return [];
}

async function _bulkSetEnabled(enable) {
    const server = _serverNow();
    const picked = _bulkPicked();
    if (!picked.length) return;
    let changed = 0, skipped = 0, failed = 0, firstErr = '';
    for (const app of picked) {
        if (!_sameServer(server)) return;
        if (app.provider && app.provider !== 'file') { skipped++; continue; }
        if ((app.enabled !== false) === enable) continue;
        const result = await toggleRoute(app.id, !enable, true, _protoOf(app), app.configFile || '');
        if (result && result.ok) changed++;
        else { failed++; if (!firstErr && result) firstErr = result.error || ''; }
    }
    if (!_sameServer(server)) return;
    if (failed) {
        showToast((enable
            ? tn('{failed} of {n} route could not be enabled.', '{failed} of {n} routes could not be enabled.', picked.length, { failed })
            : tn('{failed} of {n} route could not be disabled.', '{failed} of {n} routes could not be disabled.', picked.length, { failed }))
            + (firstErr ? ' ' + firstErr : ''), 'error');
    } else if (changed) {
        showToast(enable ? tn('Enabled {n} route.', 'Enabled {n} routes.', changed) : tn('Disabled {n} route.', 'Disabled {n} routes.', changed), 'success');
    } else if (!skipped) {
        showToast(enable ? t('The selected routes are already enabled.') : t('The selected routes are already disabled.'), 'info', false);
    }
    if (skipped) {
        showToast(tn('Skipped {n} route that is not defined in a config file.', 'Skipped {n} routes that are not defined in a config file.', skipped), 'info', false);
    }
    _bulkSelected.clear(); updateBulkBar(); refreshRoutes();
    if (changed) fetchNotifications();
}

async function bulkEnable() {
    await _bulkSetEnabled(true);
}

async function bulkDisable() {
    await _bulkSetEnabled(false);
}

function _routeNameList(apps, limit = 6) {
    const names = apps.map(app => app.name || app.id);
    if (names.length <= limit) return names.join(', ');
    return t('{items} and {count} more', { items: names.slice(0, limit).join(', '), count: names.length - limit });
}

async function bulkDelete() {
    const server = _serverNow();
    const picked = _bulkPicked();
    const ids    = picked.map(p => p.id);
    if (!ids.length) return;
    const pending = _routeCertOption(picked);
    const answer  = await _confirmWith({
        message: tn('Delete {n} route: {names}? This removes them from the config files and stops serving them.',
                    'Delete {n} routes: {names}? This removes them from the config files and stops serving them.',
                    ids.length, { names: _routeNameList(picked) }),
        title: t('Bulk Delete'), okLabel: tc('button', 'Delete'),
        typeWord: _confirmWordFor(ids.map(i => String(i).includes('::') ? String(i).split('::').slice(1).join('::') : String(i))),
        checkboxAsync: pending.then(c => c ? { label: c.label, checked: false } : null),
    });
    if (!answer.ok) return;
    const certOpt   = await pending;
    const alsoCerts = answer.checked && certOpt ? certOpt.certs : null;
    const csrf = document.querySelector('meta[name="csrf-token"]')?.content || '';
    let failed = 0, firstErr = '';
    for (const app of picked) {
        if (!_sameServer(server)) return;
        const data = new FormData();
        data.append('csrf_token', csrf);
        if (app.configFile) data.append('configFile', app.configFile);
        data.append('protocol', _protoOf(app));
        data.append('enabled', app.enabled === false ? 'false' : 'true');
        if (_activeAgent) data.append('agent_id', _activeAgent.id);
        try {
            const res  = await fetch('/delete/' + encodeURIComponent(app.id), { method:'POST', headers:{'X-Requested-With':'fetch'}, body: data });
            if (!res.ok) {
                failed++;
                if (!firstErr) firstErr = await _errText(res, t('Route could not be deleted'));
                continue;
            }
            const json = await res.json();
            if (!json.ok) {
                failed++;
                if (!firstErr) firstErr = json.message || json.error || '';
            }
        } catch(e) { failed++; if (!firstErr) firstErr = _netErrText(e, t('Route could not be deleted')); }
    }
    if (!_sameServer(server)) return;
    if (failed) showToast(tn('{failed} of {n} route could not be deleted.', '{failed} of {n} routes could not be deleted.', ids.length, { failed }) + (firstErr ? ' ' + firstErr : ''), 'error');
    else showToast(tn('Deleted {n} route.', 'Deleted {n} routes.', ids.length), 'success');
    _bulkSelected.clear(); updateBulkBar(); refreshRoutes(); fetchNotifications();
    if (typeof window.rmInvalidateData === 'function') window.rmInvalidateData();
    if (alsoCerts && typeof removeCerts === 'function') await removeCerts(alsoCerts, { confirmed: true });
}

function toggleRouteView() {
    _routeViewMode = _routeViewMode === 'grid' ? 'list' : 'grid';
    tmSetPref('routeViewMode', _routeViewMode);
    const icon = document.getElementById('routeViewIcon');
    if (icon) icon.className = _routeViewMode === 'grid' ? 'ph-bold ph-list' : 'ph-bold ph-squares-four';
    if (window._lastRenderedApps) renderRouteGrid(window._lastRenderedApps);
    else refreshRoutes();
}


function openRouteDetailFromCard(card) {
    openRoute(card.getAttribute('data-key') || '');
}

let _liveRoutersCache = null;
let _liveServicesCache = null;
let _liveEntrypointsCache = null;
let _currentDetailApp = null;

function _conflictedRouter(app, routers) {
    const own = String(app.liveName || app.name || ''), name = own.includes('@') ? own : own + '@' + (app.provider || 'file');
    return (routers || []).find(r => (r.entryPoints || []).some(ep => r.name === ep + '-conflicted-' + name)) || null;
}

function _routeSeenPlain(app, protocol, liveRouter, found) {
    const tls = (liveRouter && liveRouter.tls) || (app.tls && typeof app.tls === 'object' ? app.tls : null);
    if (app.enabled === false) return t('Switched off, so Traefik does not serve it.');
    if (protocol === 'udp') return t('UDP has no TLS.');
    if (protocol === 'tcp' && tls && tls.passthrough) return t('Traefik passes the encryption through. The app behind it decides.');
    if (protocol === 'tcp') return tls || app.tls ? t('TCP routes are not in the access log.') : t('No TLS on this route.');
    const c = found ? found.counts : null;
    return tls || _routeTlsOn(app) || (c && c.pq + c.classic + c.other + c.without) ? '' : t('No TLS on this route.');
}

function _routeSeenHtml(app, protocol, liveRouter, d, done) {
    const found = d ? pqOfRoute(d, app) : null;
    const note = text => `<p class="pq-seen-note">${_esc(text)}</p>`;
    const plain = _routeSeenPlain(app, protocol, liveRouter, found);
    if (plain) return note(plain);
    if (!d) return note(done ? t('The count could not be loaded.') : t('Counting the access log…'));
    const seen = pqSeen(d, found);
    const lines = seen.state === 'unknown'
        ? (seen.long ? note(seen.long) : d.known ? note(t('No TLS request for this route in this period.')) : `<p class="pq-seen-note">${pqReason(d)}</p>`) + note(pqPeriod(d))
        : note(pqSeenCount(d, seen));
    const conflict = seen.conflicted ? `<p class="pq-seen-note pq-seen-warn"><i class="ph-bold ph-warning" aria-hidden="true"></i> ${_esc(tn('{n} request in a TLS profile conflict', '{n} requests in a TLS profile conflict', seen.conflicted, { n: tmNumber(seen.conflicted) }))}</p>`
        + note(t('Another router on the same host uses another TLS profile, so Traefik uses the default profile for both.')) : '';
    return pqSeenBadge(seen) + `<div title="${_esc(pqPeriodTip(d))}">${lines}</div>` + seen.notes.map(note).join('') + conflict;
}

function _routeSeenLoad(app, protocol, liveRouter) {
    const paint = (d, done) => {
        const el = document.getElementById('detailPqSeen');
        if (el && _currentDetailApp === app) el.innerHTML = _routeSeenHtml(app, protocol, liveRouter, d, done);
    };
    if (_routeSeenPlain(app, protocol, liveRouter, null) && protocol !== 'http' || app.enabled === false) return;
    pqLogLoad(0).then(d => paint(d, true));
}

function _routeTlsOn(app) {
    return !!(app && (app.tls || app.tlsInherited));
}

function _routeTlsTitle(app) {
    const profile = String(app.tlsOptionsProfile || app.tlsLiveOptions || 'default').split('@')[0];
    return app.tls ? 'TLS ' + _esc(profile) : th('TLS {profile}, set on the entry point', { profile });
}

async function openRouteDetail(name, protocol, appData) {
    closeOtherPanels('detailPanel');
    _currentDetailApp = appData;
    const panel = document.getElementById('detailPanel');
    const backdrop = document.getElementById('detailBackdrop');
    const badge = document.getElementById('detailProtoBadge');
    const title = document.getElementById('detailTitle');
    const content = document.getElementById('detailContent');
    const editBtn = document.getElementById('detailEditBtn');

    
    badge.className = 'd-flat d-proto' + (protocol === 'tcp' ? ' d-on' : protocol === 'udp' ? ' d-warn' : '');
    badge.textContent = protocol.toUpperCase();
    title.textContent = name;

    
    const isFileRoute = !appData.provider || appData.provider === 'file';
    editBtn.style.display = isFileRoute ? '' : 'none';
    if (isFileRoute) {
        editBtn.onclick = () => {
            closeRouteDetail();
            const fakeBtn = document.createElement('button');
            fakeBtn.setAttribute('data-app', JSON.stringify(appData));
            handleEdit(fakeBtn);
        };
    }

    
    panel.classList.add('open');
    backdrop.classList.add('open');
    if (!setDetailDockOpen(true)) document.body.style.overflow = 'hidden';

    content.innerHTML = `<div class="text-center py-12" style="color:var(--muted)">
        <i class="ph-light ph-spinner-gap text-3xl animate-spin block mb-2 opacity-50"></i>
        <p class="text-sm">${th('Fetching live data…')}</p>
    </div>`;

    try {
        
        const [routersRes, servicesRes, entrypointsRes] = await Promise.allSettled([
            agentFetch('/api/traefik/routers').then(r => r.json()),
            agentFetch('/api/traefik/services').then(r => r.json()),
            agentFetch('/api/traefik/entrypoints').then(r => r.json()),
        ]);
        if (_currentDetailApp !== appData) return;

        let liveRouter = null, liveService = null, entrypoints = [];
        const apiState = { reachable: false, fileRouters: 0 };

        if (routersRes.status === 'fulfilled' && routersRes.value
                && !routersRes.value.error && routersRes.value.reachable !== false) {
            apiState.reachable = true;
            const allRouters = [
                ...(routersRes.value.http || []),
                ...(routersRes.value.tcp  || []),
                ...(routersRes.value.udp  || []),
            ];
            apiState.fileRouters = allRouters.filter(r => (r.provider || '') === 'file' || String(r.name || '').endsWith('@file')).length;
            liveRouter = findItems({ name: appData.liveName || name, provider: appData.liveName ? '' : appData.provider || 'file' }, routersRes.value[protocol])[0]
                || _conflictedRouter(appData, routersRes.value[protocol]);
        }

        if (servicesRes.status === 'fulfilled') {
            const svcName = appData.service_name || (name + '-service');
            liveService = findItems({ name: svcName, provider: appData.liveName ? appData.liveName.split('@')[1] : appData.provider || 'file' }, servicesRes.value[protocol])[0] || null;
        }

        if (entrypointsRes.status === 'fulfilled') {
            entrypoints = entrypointsRes.value || [];
        }

        content.innerHTML = renderDetailPanel(appData, protocol, liveRouter, liveService, entrypoints, apiState);
        _routeSeenLoad(appData, protocol, liveRouter);

    } catch(e) {
        content.innerHTML = renderDetailPanel(appData, protocol, null, null, [], { reachable: false, fileRouters: 0 });
        _routeSeenLoad(appData, protocol, null);
    }
}

function closeRouteDetail() {
    setDetailDockOpen(false);
    document.getElementById('detailPanel').classList.remove('open');
    document.getElementById('detailBackdrop').classList.remove('open');
    document.getElementById('detailEditBtn').style.display = '';

    document.getElementById('detailTitle').nextElementSibling?.classList.contains('badge') &&
        document.getElementById('detailTitle').nextElementSibling.remove();
    document.body.style.overflow = '';
}

function renderDetailPanel(app, protocol, liveRouter, liveService, entrypoints, apiState) {
    const status = liveRouter ? liveRouter.status : null;
    const _rawErr = liveRouter ? liveRouter.error : null;
    const routerError = !_rawErr ? null
        : (Array.isArray(_rawErr) ? _rawErr : [_rawErr])
            .map(x => (typeof x === 'string' ? x : (x && x.message) || JSON.stringify(x)))
            .map(x => String(x).trim()).filter(Boolean).join(' - ') || null;
    const isDisabled = app.enabled === false;
    const statusBadge = isDisabled
        ? _dState('disabled')
        : _dState(status);
    const errorBanner = routerError
        ? `<div class="mt-4 p-3 rounded-lg text-xs font-mono leading-relaxed" style="color:var(--red);background:rgba(248,81,73,0.08);border:1px solid rgba(248,81,73,0.25);word-break:break-word"><i class="ph-bold ph-warning-circle" style="margin-inline-end:6px"></i>${_esc(routerError)}</div>`
        : '';

    const isFileRoute = !app.provider || app.provider === 'file';
    const _warnNote = html => `<div class="text-xs mb-5 p-2.5 rounded" style="color:var(--yellow);background:rgba(210,153,34,0.08);border:1px solid rgba(210,153,34,0.2);line-height:1.6"><i class="ph-bold ph-warning text-sm" style="margin-inline-end:5px"></i>${html}</div>`;
    const apiNote = liveRouter
        ? `<div class="flex items-center gap-1.5 text-xs mb-5" style="color:var(--muted)"><div style="width:5px;height:5px;border-radius:50%;background:var(--green);display:inline-block"></div> ${th('Live data from Traefik API')}</div>`
        : isDisabled
        ? `<div class="flex items-center gap-1.5 text-xs mb-5 p-2 rounded" style="color:var(--muted);background:var(--input-bg);border:1px solid var(--border)"><i class="ph-bold ph-pause-circle text-sm"></i> ${th('Not served by Traefik while disabled - showing your saved configuration')}</div>`
        : !(apiState && apiState.reachable)
        ? _warnNote(th('{title} - showing your saved configuration. Check the API URL under Settings > Connection, and that Traefik has {api} enabled.', { title: tmHtml(`<b>${th('Traefik API unreachable')}</b>`), api: tmHtml(`<span class="font-mono">api: {}</span>`) }))
        : isFileRoute && apiState.fileRouters === 0
        ? _warnNote(th('{title}, so this route is not being served. Traefik is most likely not watching the file Traefik Manager writes to - check that both containers mount the same config path and that {providers_file} points at it with {watch_true}. Showing your saved configuration.', { title: tmHtml(`<b>${th('Traefik is running but has loaded nothing from the file provider')}</b>`), providers_file: tmHtml(`<span class="font-mono">providers.file</span>`), watch_true: tmHtml(`<span class="font-mono">watch: true</span>`) }))
        : isFileRoute
        ? _warnNote(app.configFile
            ? th('{title}, although other file-provider routes are live. If you saved it seconds ago, close and reopen. Otherwise check the Traefik logs for a config error, and that {span} is inside the watched path. Showing your saved configuration.', { title: tmHtml(`<b>${th('Traefik has not loaded this route')}</b>`), span: tmHtml(`<span class="font-mono">${_esc(app.configFile)}</span>`) })
            : th('{title}, although other file-provider routes are live. If you saved it seconds ago, close and reopen. Otherwise check the Traefik logs for a config error. Showing your saved configuration.', { title: tmHtml(`<b>${th('Traefik has not loaded this route')}</b>`) }))
        : _warnNote(th('{title} - showing your saved configuration.', { title: tmHtml(`<b>${th('Traefik does not report this route')}</b>`) }));

    
    const routerEPs = (liveRouter ? liveRouter.entryPoints : app.entryPoints) || [];
    const matchedEPs = entrypoints.filter(ep => routerEPs.includes(ep.name));

    const epBoxes = routerEPs.map(epName => {
        const ep = matchedEPs.find(e => e.name === epName);
        const addr = ep ? ep.address : '';
        const port = addr.split(':').pop();
        const isHttps = ['443','8443'].includes(port);
        return `<div class="flow-box text-center">
            <div class="text-xs font-bold uppercase tracking-wider mb-1" style="color:var(--muted)">${th('Entry Point')}</div>
            <div class="font-bold text-sm" style="color:var(--text)">${_esc(epName).toUpperCase()}</div>
            ${addr ? `<div class="font-mono text-xs mt-1" style="color:var(--muted)">${_esc(addr)}</div>` : ''}
            ${isHttps ? '<div class="mt-1 d-flat d-on">TLS</div>' : ''}
        </div>`;
    }).join('') || `<div class="flow-box text-center"><div class="text-xs font-bold uppercase tracking-wider mb-1" style="color:var(--muted)">${th('Entry Point')}</div><div class="text-sm" style="color:var(--muted)">-</div></div>`;

    const hasTls = liveRouter ? !!(liveRouter.tls) : !!app.tls;
    const tlsInfo = hasTls ? '<div class="mt-1.5 d-flat d-on"><i class="ph-bold ph-shield-check"></i> TLS</div>' : '';

    const serversList = liveService ? (liveService.loadBalancer?.servers || []) : [];
    const serversHtml = serversList.length > 0
        ? serversList.map(s => `<div class="font-mono text-xs break-all mt-1 px-2 py-1 rounded" style="color:var(--green);background:var(--input-bg);word-break:break-all">${_esc(s.url || s.address || '-')}</div>`).join('')
        : `<div class="font-mono text-xs break-all mt-1 px-2 py-1 rounded" style="color:var(--green);background:var(--input-bg);word-break:break-all">${_esc(app.target)}</div>`;

    const flowHtml = renderDetailBlock(t('Traffic Flow'), 'ph-flow-arrow', `
        <div class="flex items-stretch gap-2 flow-diagram-row">
            <div class="flex flex-col gap-2 flex-1">${epBoxes}</div>
            <div class="flow-arrow">→</div>
            <div class="flow-box active-box text-center flex-1">
                <div class="text-xs font-bold uppercase tracking-wider mb-1" style="color:var(--accent)">${thc('label', 'Router')}</div>
                <div class="font-bold text-sm" style="color:var(--text)">${_esc(app.name)}</div>
                ${tlsInfo}
                <div class="mt-1.5">${statusBadge}</div>
            </div>
            <div class="flow-arrow">→</div>
            <div class="flow-box text-center flex-1">
                <div class="text-xs font-bold uppercase tracking-wider mb-1" style="color:var(--muted)">${thc('label', 'Service')}</div>
                <div class="font-bold text-sm truncate" style="color:var(--text)">${_esc(app.service_name)}</div>
                <div class="mt-2">${serversHtml}</div>
            </div>
        </div>`);

    
    const rule = liveRouter ? liveRouter.rule : app.rule;
    const provider = liveRouter ? (liveRouter.provider || 'file') : 'file';
    const priority = liveRouter ? (liveRouter.priority ?? '-') : '-';

    const routerRows = [
        [tc('label', 'Status'), statusBadge, true],
        [tc('label', 'Provider'), _dText(provider, 'd-off'), true],
        [tc('label', 'Rule'), rule || '-', false],
        [tc('label', 'Name'), (liveRouter ? liveRouter.name : app.name) || '-', false],
        [t('Entry Points'), _dList(routerEPs), true],
        [tc('label', 'Service'), app.service_name || '-', false],
        [tc('label', 'Priority'), String(priority), false],
        ...(protocol === 'http' ? _routerTimeoutRows(app, liveRouter) : []),
    ];

    
    const savedTls = app.tls && typeof app.tls === 'object' ? app.tls : { options: app.tlsOptionsProfile };
    const tlsData = liveRouter ? liveRouter.tls : (hasTls ? { ...savedTls, certResolver: app.certResolver } : null);
    let tlsSection = '';
    if (protocol === 'http' || protocol === 'tcp') {
        const tlsRows = [
            [tc('label', 'TLS'), _dBool(!!tlsData, tc('status', 'Enabled'), tc('status', 'Disabled')), true],
            [t('Certificate Resolver'), tlsData ? (tlsData.certResolver || '-') : '-', false],
            [tc('label', 'Options'), tlsData ? (tlsData.options || 'default') : '-', false],
            [tc('label', 'Passthrough'), _dBool(protocol === 'tcp' && tlsData && !!tlsData.passthrough), true],
        ];
        tlsSection = renderSection(tc('label', 'TLS'), 'ph-shield', tlsRows);
    }

    const seenSection = renderDetailBlock(t('Key exchange'), 'ph-pulse',
        `<div id="detailPqSeen" class="pq-seen-box" aria-live="polite">${_routeSeenHtml(app, protocol, liveRouter, pqLogged(0), false)}</div>`);

    const mws = (liveRouter ? liveRouter.middlewares : app.middlewares) || [];
    let mwSection = '';
    if (protocol !== 'udp') {
        const mwBody = mws.length > 0
            ? `<div class="flex flex-wrap gap-1.5">${mws.map(m =>
                `<button type="button" class="route-deep-chip" onclick="_openMwByName(${_jsArg(String(m))},${_jsArg(protocol)})" title="${th('Open middleware')}"><i class="ph-bold ph-plugs-connected"></i>${_esc(String(m).split('@')[0])}</button>`).join('')}</div>`
            : `<div class="text-center py-3" style="color:var(--muted)">
                    <i class="ph-light ph-stack text-2xl block mb-1 opacity-30"></i>
                    <p class="text-xs">${th('No middlewares configured')}</p>
                </div>`;
        mwSection = renderDetailBlock(tc('label', 'Middlewares'), 'ph-plugs-connected', mwBody,
            mws.length > 0 ? _dCount(mws.length) : '');
    }

    
    const svcLoadBalancer = liveService ? liveService.loadBalancer : null;
    const svcServers = svcLoadBalancer ? (svcLoadBalancer.servers || []) : [{ url: app.target }];
    const svcPassHostHeader = svcLoadBalancer ? (svcLoadBalancer.passHostHeader !== false ? 'true' : 'false') : '-';
    const svcStatus = liveService ? (liveService.status || '-') : '-';
    const svcServerStatus = (liveService && liveService.serverStatus && typeof liveService.serverStatus === 'object') ? liveService.serverStatus : null;
    const svcChecked = !!(svcServerStatus && Object.keys(svcServerStatus).length && svcLoadBalancer && svcLoadBalancer.healthCheck);
    const svcUp = svcServerStatus ? Object.values(svcServerStatus).filter(v => String(v).toUpperCase() === 'UP').length : 0;
    const svcTotal = svcServerStatus ? Object.keys(svcServerStatus).length : 0;

    const tmCheck = svcChecked || typeof window._rhOf !== 'function' ? null
        : window._rhOf(app);
    const tmChecked = !!(tmCheck && ['up', 'down', 'degraded'].includes(tmCheck.state) && !tmCheck.self);
    const tmServerUp = url => {
        if (!tmChecked) return undefined;
        if (tmCheck.source === 'servers') return !(tmCheck.down_servers || []).includes(url);
        if (svcServers.length === 1) return tmCheck.state === 'up';
        return undefined;
    };
    const svcServerRows = svcServers.map((s, i) => {
        const url = s.url || s.address || '-';
        const up = svcChecked
            ? (svcServerStatus[url] === undefined ? undefined : String(svcServerStatus[url]).toUpperCase() === 'UP')
            : tmServerUp(url);
        if (up === undefined) return [tc('label', 'Server {n}', { n: i + 1 }), url, false];
        return [tc('label', 'Server {n}', { n: i + 1 }),
            `<span class="d-state d-flat ${up ? 'd-on' : 'd-bad'}"><span class="status-dot ${up ? 'status-online' : 'status-offline'}"></span>${up ? thc('status', 'UP') : thc('status', 'DOWN')}</span> <span class="font-mono">${_esc(url)}</span>`,
            true];
    });
    const tmSv = (tmCheck && tmCheck.servers) || {};
    const svcHealthTxt = svcChecked
        ? (svcUp === svcTotal ? `<span class="text-xs ms-2" style="color:var(--muted)">${thn('{svcUp} of {n} server up', '{svcUp} of {n} servers up', svcTotal, { svcUp: tmHtml(svcUp) })}</span>`
            : `<span class="text-xs ms-2 font-semibold" style="color:${svcUp === 0 ? 'var(--red)' : 'var(--yellow)'}">${(svcUp === 0 ? thn('all {n} server down', 'all {n} servers down', svcTotal) : thn('{down} of {n} server down', '{down} of {n} servers down', svcTotal, { down: svcTotal - svcUp }))}</span>`)
        : !tmChecked ? ''
        : tmCheck.state === 'up' ? `<span class="text-xs ms-2" style="color:var(--muted)">${th('backend reachable')}</span>`
        : tmCheck.state === 'degraded' ? `<span class="text-xs ms-2 font-semibold" style="color:var(--yellow)">${thn('{down} of {n} server down', '{down} of {n} servers down', tmSv.total, { down: tmSv.total - tmSv.up })}</span>`
        : `<span class="text-xs ms-2 font-semibold" style="color:var(--red)">${tmCheck.error ? th('backend unreachable, {error}', { error: tmCheck.error }) : th('backend unreachable')}</span>`;

    const svcRows = [
        [tc('label', 'Status'), svcStatus !== '-' ? _dState(svcStatus) + svcHealthTxt : '-', svcStatus !== '-'],
        [tc('label', 'Type'), app.serviceType && app.serviceType !== 'loadBalancer' ? app.serviceType : t('Load Balancer'), false],
        [t('Pass Host Header'), svcPassHostHeader, false],
        ...(app.insecureSkipVerify ? [[t('Skip TLS Verification'), _dBool(true), true]] : []),
        ...(app.serverName ? [[t('Backend server name (SNI)'), app.serverName, false]] : []),
        ...(app.backendReadTimeout || app.backendWriteTimeout ? [[t('Backend timeouts'), t('read {read}, write {write}', { read: app.backendReadTimeout || '-', write: app.backendWriteTimeout || '-' }), false]] : []),
        ...((app.peerCertSans || []).length ? [[t('Backend certificate names'), app.peerCertSans.join(', '), false]] : []),
        ...(app.stMinVersion || app.stMaxVersion ? [[t('Backend TLS versions'), _esc(t('min {min}, max {max}', { min: app.stMinVersion || '-', max: app.stMaxVersion || '-' })), true]] : []),
        ...((app.stCipherSuites || []).length ? [[t('Backend cipher suites'), _dList(app.stCipherSuites, 'd-on'), true]] : []),
        ...((app.stCurvePreferences || []).length ? [[t('Backend curve preferences'), _dList(app.stCurvePreferences, 'd-on'), true]] : []),
        ...(app.containerAddr ? [[tc('label', 'Container'), app.containerAddr, false]] : []),
        ...svcServerRows,
    ];

    
    let labelsSection = '';
    if (app.dockerLabels && typeof app.dockerLabels === 'object') {
        const labelEntries = Object.entries(app.dockerLabels)
            .filter(([k]) => k.startsWith('traefik.'))
            .sort(([a], [b]) => a.localeCompare(b));
        if (labelEntries.length > 0) {
            const labelRows = labelEntries.map(([k, v]) =>
                `<div class="font-mono text-xs py-1.5 px-0" style="border-bottom:1px solid var(--border);display:grid;grid-template-columns:1fr auto;gap:8px;align-items:start">
                    <span style="color:var(--muted);word-break:break-all">${_esc(k)}</span>
                    <span style="color:var(--text);text-align:end;word-break:break-all">${_esc(v)}</span>
                </div>`
            ).join('');
            labelsSection = renderDetailBlock(t('Docker Labels'), 'ph-tag', labelRows,
                _dCount(labelEntries.length));
        }
    }

    return `
    ${apiNote}
    ${errorBanner}
    ${flowHtml}
    ${renderSection(t('Router Details'), 'ph-info', routerRows)}
    ${tlsSection}
    ${seenSection}
    ${mwSection}
    ${renderSection(tc('label', 'Service'), 'ph-lightning', svcRows)}
    ${labelsSection}
    `;
}


