function _showSelfRouteEpWarning(badEp, fixEp) {
    if (document.getElementById('selfRouteEpWarning')) return;
    const el = document.createElement('div');
    el.id = 'selfRouteEpWarning';
    el.className = 'toast-item error';
    el.style.cssText = 'animation:none;cursor:default;align-items:flex-start;gap:10px';
    el.innerHTML = `<i class="ph-fill ph-warning-circle text-red-400 text-lg" style="margin-top:2px;flex-shrink:0"></i><span style="flex:1;line-height:1.5">${th('Self-route entrypoint {b} does not exist in Traefik.{line_break}', { b: tmHtml(`<b style="font-family:monospace">${_esc(badEp)}</b>`), line_break: tmHtml(`<br>`) })}<span style="font-size:12px;opacity:0.8">${th('Your TM domain may not be accessible. Use {b} instead?', { b: tmHtml(`<b style="font-family:monospace">${_esc(fixEp)}</b>`) })}</span></span><div style="display:flex;gap:6px;flex-shrink:0;margin-top:2px"><button onclick="_fixSelfRouteEp(${_jsArg(fixEp)})" style="padding:3px 10px;border-radius:5px;background:var(--red);color:#fff;font-size:12px;border:none;cursor:pointer">${thc('button', 'Fix')}</button><button onclick="document.getElementById('selfRouteEpWarning').remove()" style="padding:3px 8px;border-radius:5px;background:transparent;color:var(--muted);font-size:12px;border:1px solid var(--border);cursor:pointer">${thc('button', 'Dismiss')}</button></div>`;
    document.getElementById('toastContainer').appendChild(el);
}

async function _fixSelfRouteEp(fixEp) {
    const token = document.querySelector('meta[name="csrf-token"]')?.content || '';
    try {
        const srRes = await fetch('/api/settings/self-route');
        const sr = await srRes.json();
        if (!sr.domain) return;
        const res = await fetch('/api/settings/self-route', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'fetch', 'X-CSRF-Token': token },
            body: JSON.stringify({ domain: sr.domain, service_url: sr.service_url, router_name: sr.router_name || 'traefik-manager', entry_point: fixEp })
        });
        if (!res.ok) { showToast(await _errText(res, t('Failed to update self-route')), 'error'); return; }
        const json = await res.json();
        if (json.ok) {
            document.getElementById('selfRouteEpWarning')?.remove();
            showToast(t('Self-route entrypoint updated to {fixEp}', { fixEp }));
        } else {
            showToast(json.error || json.message || t('Failed to update self-route'), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Failed to update self-route')), 'error'); }
}

function loadTabTogglesIntoModal() {
    OPTIONAL_TABS.forEach(tab => {
        const sw = document.getElementById('toggle-' + tab);
        if (sw) sw.classList.toggle('on', !!_visibleTabsCache[tab]);
    });
}

async function toggleTabVisibility(tab) {
    const newVal = !_visibleTabsCache[tab];

    _visibleTabsCache[tab] = newVal;
    const sw = document.getElementById('toggle-' + tab);
    if (sw) sw.classList.toggle('on', newVal);
    if (!newVal && _activeTab === tab) switchTab('services');
    buildSideNav();

    if (_activeAgent) {
        const key = 'tm_tabs_agent_' + _activeAgent.id;
        const stored = JSON.parse(localStorage.getItem(key) || '{}');
        stored[tab] = newVal;
        localStorage.setItem(key, JSON.stringify(stored));
        const reg = _agentRegistry[_activeAgent.id];
        const merged = { ...((reg && reg.visible_tabs) || {}), [tab]: newVal };
        if (reg) reg.visible_tabs = merged;
        fetch('/api/agents/' + _activeAgent.id, { method: 'PUT', headers: { 'Content-Type': 'application/json', ..._csrfHeaders() }, body: JSON.stringify({ visible_tabs: merged }) }).then(_sayRefused).catch(() => {});
    } else {
        _localTabsCache[tab] = newVal;
        try {
            const res = await fetch('/api/settings/tabs', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': _csrfHeaders()['X-CSRF-Token'] },
                body: JSON.stringify({ [tab]: newVal })
            });
            await _sayRefused(res);
        } catch(e) {
            console.error('Failed to save tab visibility', e);
        }
    }
}

function showAddApiKeyForm() {
    document.getElementById('apikeyAddForm').classList.remove('hidden');
    document.getElementById('apikeyDeviceName').focus();
}

function hideAddApiKeyForm() {
    document.getElementById('apikeyAddForm').classList.add('hidden');
    document.getElementById('apikeyDeviceName').value = '';
}

function _renderApiKeyList(keys) {
    const list = document.getElementById('apikeyList');
    const addBtn = document.getElementById('btnAddApiKey');
    if (!list) return;
    if (!keys || keys.length === 0) {
        list.innerHTML = `<div class="text-xs" style="color:var(--muted);padding:8px 0;">${th('No active keys')}</div>`;
        if (addBtn) addBtn.style.display = '';
        return;
    }
    if (addBtn) addBtn.style.display = keys.length >= 10 ? 'none' : '';
    list.innerHTML = keys.map(k => `
        <div class="sc-set">
            <div class="sc-set-l">
                <div class="sc-set-n">${_esc(k.name)}</div>
                <div class="sc-set-d"><code class="font-mono" style="letter-spacing:.05em">${_esc(k.preview)}</code></div>
            </div>
            <div class="sc-set-v"><button onclick="revokeApiKey(${_jsArg(k.id || '')}, ${_jsArg(k.preview)})" class="nav-btn text-xs" style="color:var(--red);border-color:rgba(248,81,73,0.3);flex-shrink:0;"><i class="ph-bold ph-x"></i> ${thc('button', 'Revoke')}</button></div>
        </div>`).join('');
}

async function generateApiKey() {
    const deviceName = (document.getElementById('apikeyDeviceName')?.value || '').trim();
    if (!deviceName) { showToast(t('Enter a device name first.'), 'error'); return; }
    const token = document.querySelector('meta[name="csrf-token"]')?.content || '';
    try {
        const res = await tmConfirmedFetch('/api/auth/apikey/generate', {
            method: 'POST',
            headers: { 'X-Requested-With': 'fetch', 'X-CSRF-Token': token, 'Content-Type': 'application/json' },
            body: JSON.stringify({ device_name: deviceName })
        });
        if (!res) return;
        if (!res.ok) { showToast(await _errText(res, t('Failed to generate key.')), 'error'); return; }
        const json = await res.json();
        if (json.ok) {
            hideAddApiKeyForm();
            document.getElementById('apikeyValue').value = json.key;
            document.getElementById('apikeyDisplay').classList.remove('hidden');
            showToast(t('API key generated. Copy it now.'), 'success');
            loadApiKeyStatus();
        } else {
            showToast(json.error || json.message || t('Failed to generate key.'), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Failed to generate key.')), 'error'); }
}

async function revokeApiKey(id, preview) {
    if (!await _confirm(t('Revoke this API key?'), t('Revoke API Key'), tc('button', 'Revoke'))) return;
    const token = document.querySelector('meta[name="csrf-token"]')?.content || '';
    try {
        const res = await fetch('/api/auth/apikey/revoke', {
            method: 'POST',
            headers: { 'X-Requested-With': 'fetch', 'X-CSRF-Token': token, 'Content-Type': 'application/json' },
            body: JSON.stringify(id ? { id } : { preview })
        });
        if (!res.ok) { showToast(await _errText(res, t('Failed to revoke key.')), 'error'); return; }
        const json = await res.json();
        if (json.ok) {
            showToast(t('API key revoked.'), 'success');
            loadApiKeyStatus();
        } else {
            showToast(json.error || json.message || t('Failed to revoke key.'), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Failed to revoke key.')), 'error'); }
}

function copyApiKey() {
    const val = document.getElementById('apikeyValue')?.value || '';
    if (val) _writeClipboard(val).then(() => showToast(t('Key copied.'), 'success')).catch(_copyFailed);
}

async function loadApiKeyStatus() {
    try {
        const res = await fetch('/api/auth/apikey/status');
        const json = await res.json();
        _renderApiKeyList(json.keys || []);
    } catch(e) {}
}

let _selfRouteRouterName = 'traefik-manager';

async function loadSelfRoute() {
    try {
        const hostname = window.location.hostname;
        const res = await fetch('/api/settings/self-route?hostname=' + encodeURIComponent(hostname));
        const json = await res.json();
        const domainEl  = document.getElementById('selfRouteDomain');
        const serviceEl = document.getElementById('selfRouteService');
        const deleteBtn = document.getElementById('btnDeleteSelfRoute');
        _selfRouteRouterName = json.router_name || 'traefik-manager';
        if (domainEl)  domainEl.value  = json.domain      || hostname;
        if (serviceEl) serviceEl.value = json.service_url || 'http://traefik-manager:5000';
        const epEl = document.getElementById('selfRouteEntryPoint');
        if (epEl) epEl.value = json.entry_point || json.default_entry_point || 'websecure';
        if (deleteBtn) deleteBtn.classList.toggle('hidden', !json.domain && !json.found);
    } catch(e) {}
}

async function saveSelfRoute() {
    const domain      = (document.getElementById('selfRouteDomain')?.value     || '').trim();
    const serviceUrl  = (document.getElementById('selfRouteService')?.value    || '').trim() || 'http://traefik-manager:5000';
    const entryPoint  = (document.getElementById('selfRouteEntryPoint')?.value || '').trim() || 'websecure';
    const token = document.querySelector('meta[name="csrf-token"]')?.content || '';
    try {
        const res = await fetch('/api/settings/self-route', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'fetch', 'X-CSRF-Token': token },
            body: JSON.stringify({ domain, service_url: serviceUrl, router_name: _selfRouteRouterName, entry_point: entryPoint })
        });
        if (!res.ok) { showToast(await _errText(res, t('Could not save the self route.')), 'error'); return; }
        const json = await res.json();
        if (json.ok) {
            const notice    = document.getElementById('selfRouteSavedNotice');
            const deleteBtn = document.getElementById('btnDeleteSelfRoute');
            if (notice) { notice.classList.remove('hidden'); setTimeout(() => notice.classList.add('hidden'), 2500); }
            if (deleteBtn) deleteBtn.classList.toggle('hidden', !domain);
            showToast(domain ? t('Self route saved.') : t('Self route removed.'), 'success');
        } else {
            showToast(json.error || json.message || t('Could not save the self route.'), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Could not save the self route.')), 'error'); }
}

async function deleteSelfRoute() {
    if (!await _confirm(t('Remove the self route?'), t('Remove Self Route'), tc('button', 'Remove'))) return;
    document.getElementById('selfRouteDomain').value = '';
    await saveSelfRoute();
}

async function checkForUpdate(currentVersion) {
    try {
        const res = await fetch('/api/manager/version', { headers: { 'X-Requested-With': 'fetch' } });
        if (!res.ok) return;
        const data = await res.json();
        const latestTag = (data.traefik_latest || '').replace(/^v/, '');
        const current   = currentVersion.replace(/^v/, '');
        window._latestTraefikTag = latestTag;

        const curEl    = document.getElementById('updateCurrentVer');
        const latEl    = document.getElementById('updateLatestVer');
        const linkEl   = document.getElementById('updateReleaseLink');
        if (curEl) curEl.textContent = t('v{current}', { current });
        if (latEl) latEl.textContent = latestTag ? t('v{latestTag}', { latestTag }) : '-';
        if (linkEl && data.traefik_release_url) linkEl.href = tmWebUrl(data.traefik_release_url) || '#';

        if (latestTag && latestTag !== current && compareVersions(latestTag, current) > 0) {
            const badge = document.getElementById('versionBadge');
            if (badge) {
                badge.classList.add('update-available');
                badge.title = t('Update available: v{latestTag}', { latestTag });
                badge.onclick = () => openSettingsModal('about');
            }
            document.getElementById('versionText').innerHTML =
                `${th('v{current}', { current: current })} <i class="ph-bold ph-arrow-circle-up" style="font-size:11px"></i>`;
            const notice = document.getElementById('sm-traefik-update-notice');
            const text   = document.getElementById('sm-traefik-update-text');
            if (notice && text) { text.textContent = t('v{latestTag} available', { latestTag }); notice.classList.remove('hidden'); }
            if (!sessionStorage.getItem('tm-update-notified-' + latestTag)) {
                sessionStorage.setItem('tm-update-notified-' + latestTag, '1');
                fetch('/api/notifications/update', { method: 'POST', headers: { ..._csrfHeaders(), 'X-Requested-With': 'fetch', 'Content-Type': 'application/json' }, body: JSON.stringify({ version: latestTag, product: 'traefik' }) }).catch(() => {});
            }
        }
    } catch(e) {}
}

function compareVersions(a, b) {
    const split = v => {
        const at = v.indexOf('-');
        return (at < 0 ? [v] : [v.slice(0, at), v.slice(at + 1)]).map(part => part.split('.').map(n => Number(n) || 0));
    };
    const [pa, ea] = split(a), [pb, eb] = split(b);
    const compare = (x, y) => {
        for (let i = 0; i < Math.max(x.length, y.length); i++) {
            const diff = (x[i] || 0) - (y[i] || 0);
            if (diff !== 0) return diff;
        }
        return 0;
    };
    return compare(pa, pb) || (ea && eb ? compare(ea, eb) : (ea ? -1 : 0) + (eb ? 1 : 0));
}

let _managerVersion = null;

async function updateTmVersionBadge() {
    let v = _managerVersion;
    if (typeof _activeAgent !== 'undefined' && _activeAgent) {
        try {
            const d = await fetch('/api/agents/' + _activeAgent.id + '/health').then(r => r.json());
            v = (d.version || '').replace(/^v/, '') || v;
        } catch (e) {}
    }
    if (!v) return;
    const el  = document.getElementById('tmVersionText');
    const elM = document.getElementById('tmVersionTextMobile');
    const ft  = document.getElementById('footerManagerVer');
    if (el)  el.textContent  = t('v{v}', { v });
    if (elM) elM.textContent = t('v{v}', { v });
    if (ft)  { ft.textContent = t('v{v}', { v }); ft.title = t('Traefik Manager v{v}', { v }); }
}
async function checkManagerVersion() {
    try {
        const res = await fetch('/api/manager/version');
        if (!res.ok) return;
        const d = await res.json();

        const current  = (d.version || '').replace(/^v/, '');
        const footerEl = document.getElementById('footerManagerVer');

        if (current && footerEl) {
            _managerVersion = current;
            footerEl.textContent = t('v{current}', { current });
            footerEl.title = t('Traefik Manager v{current}', { current });
        }

        if (current) {
            updateTmVersionBadge();
            _applyTmBadgeVisibility();
        }

        const curEl = document.getElementById('mgrUpdateCurrentVer');
        if (curEl && current) curEl.textContent = t('v{current}', { current });

        if (d.static_config_configured === false && !localStorage.getItem('tm-static-setup-v1')) {
            const b = document.getElementById('staticSetupBanner');
            if (b) b.style.display = 'block';
        }

        const latestTag = (d.latest || '').replace(/^v/, '');

        const latEl  = document.getElementById('mgrUpdateLatestVer');
        const linkEl = document.getElementById('mgrUpdateReleaseLink');
        if (latEl) latEl.textContent = latestTag ? t('v{latestTag}', { latestTag }) : '-';
        if (linkEl && d.release_url) linkEl.href = tmWebUrl(d.release_url) || '#';

        const tfkEl = document.getElementById('traefikUpdateCurrentVer');
        const tfkLatEl = document.getElementById('traefikUpdateLatestVer');
        if (tfkEl && d.traefik_running) tfkEl.textContent = t('v{traefik_running}', { traefik_running: d.traefik_running });
        if (tfkLatEl) tfkLatEl.textContent = d.traefik_latest ? t('v{traefik_latest}', { traefik_latest: d.traefik_latest }) : '-';

        const notesEl = document.getElementById('sm-about-release-notes');
        if (notesEl) {
            if (d.release_notes) notesEl.innerHTML = renderReleaseNotes(d.release_notes);
            else notesEl.innerHTML = `<span style="color:var(--muted)">${_esc(d.release_error || t('Release notes are not available right now.'))}</span>`;
        }

        if (!latestTag) return;

        if (latestTag && current && compareVersions(latestTag, current) > 0) {
            if (footerEl) {
                footerEl.innerHTML   = `${th('v{current}', { current: current })} <i class="ph-bold ph-arrow-circle-up" style="color:var(--orange);font-size:11px"></i>`;
                footerEl.title       = t('Update available: v{latestTag}', { latestTag });
                footerEl.style.color = 'var(--orange)';
            }
            const notice = document.getElementById('sm-mgr-update-notice');
            const text   = document.getElementById('sm-mgr-update-text');
            if (notice && text) { text.textContent = t('v{latestTag} available', { latestTag }); notice.classList.remove('hidden'); }

            const badge  = document.getElementById('tmVersionBadge');
            if (badge) {
                badge.classList.add('update-available');
                badge.title   = t('Update available: v{latestTag}', { latestTag });
                badge.onclick = () => openSettingsModal('about');
            }
            document.getElementById('tmVersionText').innerHTML =
                `${th('v{current}', { current: current })} <i class="ph-bold ph-arrow-circle-up" style="font-size:11px"></i>`;

            if (localStorage.getItem('tmUpdateDismissed') !== latestTag) {
                const popup   = document.getElementById('tmUpdatePopup');
                const popupV  = document.getElementById('tmUpdatePopupVersion');
                const popupL  = document.getElementById('tmUpdatePopupLink');
                if (popup && popupV) {
                    popupV.textContent = t('v{latestTag} is available (current: v{current})', { latestTag, current });
                    if (popupL && d.release_url) popupL.href = tmWebUrl(d.release_url) || '#';
                    popup.classList.remove('hidden');
                }
            }
        }
    } catch(e) {}
}

function dismissTmUpdatePopup() {
    const popup = document.getElementById('tmUpdatePopup');
    if (popup) popup.classList.add('hidden');
    const vEl = document.getElementById('tmUpdatePopupVersion');
    const ver = (vEl?.textContent || '').match(/v([\d.]+)/)?.[1];
    if (ver) localStorage.setItem('tmUpdateDismissed', ver);
}

const TRAEFIK_ADVISORIES = [
    {
        id: 'CVE-2026-88007',
        severity: 'Critical',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-qqjf-53cj-pwvv',
        forwardAuthRelated: false,
        summary: t('HTTP/3 backend connection reuse leaks NTLM and Kerberos identity between clients'),
        fixedIn: 'v3.7.13 or v2.11.57',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj < 2) return true;
            if (maj === 2) return min === 11 && pat <= 56;
            if (maj === 3) return (min < 7) || (min === 7 && pat <= 12);
            return false;
        },
    },
    {
        id: 'CVE-2026-88009',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-f52w-8j3h-j724',
        forwardAuthRelated: true,
        summary: t('Rootless request target routes as / but is forwarded verbatim, bypassing path rules, forwardAuth and access logs'),
        fixedIn: 'v3.7.13 or v2.11.57',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj < 2) return true;
            if (maj === 2) return (min < 11) || (min === 11 && pat <= 56);
            if (maj === 3) return (min < 7) || (min === 7 && pat <= 12);
            return false;
        },
    },
    {
        id: 'CVE-2026-88008',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-w4v4-9rw7-5326',
        forwardAuthRelated: true,
        summary: t('h2c upgrade headers forwarded to the backend let a client tunnel past the whole middleware chain'),
        fixedIn: 'v3.7.13 or v2.11.57',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj === 2) return min === 11 && pat >= 26 && pat <= 56;
            if (maj === 3) return (min > 4 && min < 7) || (min === 4 && pat >= 2) || (min === 7 && pat <= 12);
            return false;
        },
    },
    {
        id: 'CVE-2026-88004',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-v67p-phpq-fc8x',
        forwardAuthRelated: true,
        summary: t('Header name sanitization (aliasHeadersStrategy, forwarded header stripping) bypassed via request trailers'),
        fixedIn: 'v3.7.13',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj === 3) return (min >= 2 && min < 7) || (min === 7 && pat <= 12);
            return false;
        },
    },
    {
        id: 'GHSA-qm9f-w54v-q2qh',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-qm9f-w54v-q2qh',
        forwardAuthRelated: false,
        summary: t('Preauthenticated Negotiate contaminates the shared backend connection pool'),
        fixedIn: 'v3.7.14 or v2.11.58',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj === 2) return min === 11 && pat <= 57;
            if (maj === 3) return (min < 7) || (min === 7 && pat <= 13);
            return false;
        },
    },
    {
        id: 'GHSA-cw35-4q88-3rmp',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-cw35-4q88-3rmp',
        forwardAuthRelated: false,
        summary: t('NTLM and Kerberos sticky connections are not keyed by service, so one service TLS client config applies to another'),
        fixedIn: 'v3.7.14 or v2.11.58',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj === 2) return min === 11 && pat <= 57;
            if (maj === 3) return (min < 7) || (min === 7 && pat <= 13);
            return false;
        },
    },
    {
        id: 'GHSA-53qr-784g-cj35',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-53qr-784g-cj35',
        forwardAuthRelated: false,
        summary: t('FastProxy backend connection pool leaks NTLM and Negotiate identity to unauthenticated clients'),
        fixedIn: 'v3.7.14',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj === 3) return (min >= 2 && min < 7) || (min === 7 && pat <= 13);
            return false;
        },
    },
    {
        id: 'CVE-2026-39858',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-5m6w-wvh7-57vm',
        forwardAuthRelated: true,
        summary: t('ForwardAuth authentication bypass via forwarded header aliases'),
        fixedIn: 'v3.6.14 or v2.11.43',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj < 2) return true;
            if (maj === 2) return (min < 11) || (min === 11 && pat < 43);
            if (maj === 3) return (min < 6) || (min === 6 && pat < 14);
            return false;
        },
    },
    {
        id: 'GHSA-rf44-j88r-hh8c',
        severity: 'Moderate',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-rf44-j88r-hh8c',
        forwardAuthRelated: true,
        summary: t('ForwardAuth identity spoofing via dot-form header aliases'),
        fixedIn: 'v3.7.12 or v2.11.56',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj < 2) return true;
            if (maj === 2) return (min < 11) || (min === 11 && pat <= 55);
            if (maj === 3) return (min < 7) || (min === 7 && pat <= 11);
            return false;
        },
    },
    {
        id: 'CVE-2026-88010',
        severity: 'Moderate',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-8fcf-v89g-xpg6',
        forwardAuthRelated: false,
        summary: t('BasicAuth request coalescing reintroduces a username enumeration timing oracle'),
        fixedIn: 'v3.7.13',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj === 3) return (min === 6 && pat >= 11) || (min === 7 && pat <= 12);
            return false;
        },
    },
    {
        id: 'GHSA-2272-4vv8-65ww',
        severity: 'Moderate',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-2272-4vv8-65ww',
        forwardAuthRelated: false,
        summary: t('Negated Host matcher causes a TLS option conflict that disables client certificate authentication on the excluded host'),
        fixedIn: 'v3.7.13 or v2.11.58',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj < 2) return true;
            if (maj === 2) return (min < 11) || (min === 11 && pat <= 57);
            if (maj === 3) return (min < 7) || (min === 7 && pat <= 12);
            return false;
        },
    },
    {
        id: 'GHSA-mhjw-hmjv-p99x',
        severity: 'Moderate',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-mhjw-hmjv-p99x',
        forwardAuthRelated: false,
        summary: t('Unsynchronized write to the sticky round tripper shared by concurrent HTTP/2 streams'),
        fixedIn: 'v3.7.14 or v2.11.58',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj === 2) return min === 11 && pat <= 57;
            if (maj === 3) return (min < 7) || (min === 7 && pat <= 13);
            return false;
        },
    },
    {
        id: 'GHSA-hrpp-p4fc-wwf8',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-hrpp-p4fc-wwf8',
        forwardAuthRelated: true,
        summary: t('ForwardAuth shares its auth server connections between clients, leaking NTLM and Negotiate identity'),
        fixedIn: 'v3.7.16 or v2.11.60',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj < 2) return true;
            if (maj === 2) return (min < 11) || (min === 11 && pat <= 59);
            if (maj === 3) return (min < 7) || (min === 7 && pat <= 15);
            return false;
        },
    },
    {
        id: 'GHSA-ww7c-q3mv-xx22',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-ww7c-q3mv-xx22',
        forwardAuthRelated: false,
        summary: t('FastProxy data race after an HTTP/1 upgrade lets an unauthenticated client crash Traefik'),
        fixedIn: 'v3.7.15',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj !== 3) return false;
            return (min >= 2 && min < 7) || (min === 7 && pat <= 14);
        },
    },
    {
        id: 'GHSA-xv5x-242w-7hf7',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-xv5x-242w-7hf7',
        forwardAuthRelated: false,
        summary: t('An NTLM or Negotiate Authorization header pins a backend transport that is never released, so unauthenticated clients can exhaust memory and connections'),
        fixedIn: 'v3.7.17 or v2.11.61',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj === 2) return min === 11 && pat >= 58 && pat <= 60;
            if (maj === 3) return min === 7 && pat >= 14 && pat <= 16;
            return false;
        },
    },
    {
        id: 'GHSA-fh26-gfpp-7xxx',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-fh26-gfpp-7xxx',
        forwardAuthRelated: false,
        summary: t('SNI check skipped for HTTP/2 requests sent as http over TLS, so a router requiring a client certificate can be reached without one (Traefik built with Go 1.27)'),
        fixedIn: 'v3.7.14 or v2.11.58',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj === 2) return (min < 11) || (min === 11 && pat <= 57);
            if (maj === 3) return (min < 7) || (min === 7 && pat <= 13);
            return false;
        },
    },
    {
        id: 'GHSA-3rh5-223h-cpwr',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-3rh5-223h-cpwr',
        forwardAuthRelated: false,
        summary: t('The Compress middleware holds megabytes of Brotli state per response in flight, so unauthenticated clients can exhaust memory'),
        fixedIn: 'v3.7.20 or v3.8.0',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj !== 3) return false;
            return (min < 7) || (min === 7 && pat <= 19);
        },
    },
    {
        id: 'GHSA-7vpc-68c2-vjw4',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-7vpc-68c2-vjw4',
        forwardAuthRelated: false,
        summary: t('TCP routers that terminate TLS have no handshake timeout, so unauthenticated clients can hold connections open'),
        fixedIn: 'v3.7.23, v3.8.3 or v2.11.67',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj === 2) return (min < 11) || (min === 11 && pat <= 66);
            if (maj === 3) return (min < 7) || (min === 7 && pat <= 22) || (min === 8 && pat <= 2);
            return false;
        },
    },
    {
        id: 'GHSA-jh7r-pf92-7jp8',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-jh7r-pf92-7jp8',
        forwardAuthRelated: false,
        summary: t('The Compress middleware reads Accept-Encoding without a limit, so unauthenticated clients can exhaust memory'),
        fixedIn: 'v3.7.23 or v3.8.3',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj !== 3) return false;
            return (min === 0 && pat >= 2) || (min >= 1 && min < 7) || (min === 7 && pat <= 22) || (min === 8 && pat <= 2);
        },
    },
    {
        id: 'GHSA-h7j7-gm2j-mq6j',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-h7j7-gm2j-mq6j',
        forwardAuthRelated: false,
        summary: t('Kubernetes Ingress NGINX provider: a forged X-Original-URL header bypasses auth-url external authentication'),
        fixedIn: 'v3.7.23 or v3.8.3',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj !== 3) return false;
            return (min >= 5 && min < 7) || (min === 7 && pat <= 22) || (min === 8 && pat <= 2);
        },
    },
    {
        id: 'GHSA-m3gr-xf9r-m4pm',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-m3gr-xf9r-m4pm',
        forwardAuthRelated: false,
        summary: t('The file provider turns off client certificate authentication when a CA file cannot be read'),
        fixedIn: 'v3.7.21, v3.8.1 or v2.11.65',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj === 2) return (min === 4 && pat >= 10) || (min > 4 && min < 11) || (min === 11 && pat <= 64);
            if (maj === 3) return (min < 7) || (min === 7 && pat <= 20) || (min === 8 && pat === 0);
            return false;
        },
    },
    {
        id: 'GHSA-mr26-95m4-7g93',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-mr26-95m4-7g93',
        forwardAuthRelated: false,
        summary: t('WASM plugin mounts follow symbolic links and give the plugin access to the host filesystem'),
        fixedIn: 'v3.7.21 or v3.8.1',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj !== 3) return false;
            return (min === 7 && pat <= 20) || (min === 8 && pat === 0);
        },
    },
    {
        id: 'GHSA-wggr-xpvg-397w',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-wggr-xpvg-397w',
        forwardAuthRelated: false,
        summary: t('Kubernetes providers: an empty crossProviderNamespaces list allows every cross-provider reference instead of none'),
        fixedIn: 'v3.7.21, v3.8.1 or v2.11.65',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj === 2) return min === 11 && pat >= 46 && pat <= 64;
            if (maj === 3) return (min === 7 && pat >= 1 && pat <= 20) || (min === 8 && pat === 0);
            return false;
        },
    },
    {
        id: 'GHSA-h422-c34x-hh7w',
        severity: 'High',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-h422-c34x-hh7w',
        forwardAuthRelated: false,
        summary: t('Entry point TLS options are shared between routers, so an option with the same name from another provider can replace an mTLS option'),
        fixedIn: 'v3.7.21, v3.8.1 or v2.11.65',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj === 2) return min === 11 && pat >= 50 && pat <= 64;
            if (maj === 3) return (min === 7 && pat >= 5 && pat <= 20) || (min === 8 && pat === 0);
            return false;
        },
    },
    {
        id: 'GHSA-9657-c2gv-wjpj',
        severity: 'Medium',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-9657-c2gv-wjpj',
        forwardAuthRelated: false,
        summary: t('A host written with a trailing dot evades TLS option conflict detection, so a router can bypass the client certificate check of another'),
        fixedIn: 'v3.7.20, v3.8.0 or v2.11.64',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj === 2) return (min < 11) || (min === 11 && pat <= 63);
            if (maj === 3) return (min < 7) || (min === 7 && pat <= 19);
            return false;
        },
    },
    {
        id: 'GHSA-42x2-976f-ph52',
        severity: 'Medium',
        url: 'https://github.com/traefik/traefik/security/advisories/GHSA-42x2-976f-ph52',
        forwardAuthRelated: false,
        summary: t('The Docker and Swarm password, the Knative token and the HTTP provider headers are not redacted from debug logs, support dumps and usage statistics'),
        fixedIn: 'v3.7.20 or v3.8.0',
        affected: (p) => {
            const [maj, min, pat] = p;
            if (maj !== 3) return false;
            return (min < 7) || (min === 7 && pat <= 19);
        },
    },
];

function _configHasForwardAuth() {
    try {
        return (typeof _allMiddlewares !== 'undefined' ? _allMiddlewares : [])
            .some(m => /forward[_-]?auth/i.test(m.yaml || '') || /forward[_-]?auth/i.test(m.name || ''));
    } catch (e) { return false; }
}

function checkTraefikAdvisories(version) {
    const p = _semverParts(version);
    if (!p) return;
    const hit = TRAEFIK_ADVISORIES.find(a => a.affected(p));
    if (!hit) return;
    const dismissKey = 'traefikAdvisoryDismissed_' + hit.id;
    if (localStorage.getItem(dismissKey) === version) return;
    const popup = document.getElementById('securityAdvisoryPopup');
    const txt   = document.getElementById('securityAdvisoryText');
    const link  = document.getElementById('securityAdvisoryLink');
    if (!popup || !txt) return;
    const fa = hit.forwardAuthRelated && _configHasForwardAuth();
    txt.innerHTML = `${th('Your Traefik {v} is affected by {b} ({severity}) - {summary}.{value}{fixedIn}', { v: tmHtml(`<b>v${_esc(version)}</b>`), b: tmHtml(`<b>${_esc(hit.id)}</b>`), severity: hit.severity, summary: hit.summary, value: tmHtml(fa ? ' ' + th('A forwardAuth middleware is in use, so this is high priority.') : ''), fixedIn: tmHtml(' ' + (hit.fixedIn ? th('Update Traefik to {version}.', { version: hit.fixedIn }) : th('Update Traefik to a patched version.'))) })}`;
    if (link) link.href = tmWebUrl(hit.url) || '#';
    popup.dataset.advisory = hit.id;
    popup.dataset.version = version;
    popup.classList.remove('hidden');
}

function dismissSecurityAdvisory() {
    const popup = document.getElementById('securityAdvisoryPopup');
    if (!popup) return;
    popup.classList.add('hidden');
    if (popup.dataset.advisory && popup.dataset.version) {
        localStorage.setItem('traefikAdvisoryDismissed_' + popup.dataset.advisory, popup.dataset.version);
    }
}
