let _rmEditingGroupIdx = -1;
let _rmShownGroups = [];

window.rmSyncGroupsList = function() {
    const names = (_rmConfig.custom_groups || []).map(g => g.name);
    if (JSON.stringify(names) === JSON.stringify(_rmShownGroups)) return;
    const typed = document.getElementById('rmGroupEditInput')?.value;
    rmRenderGroupsList();
    const input = document.getElementById('rmGroupEditInput');
    if (input && typed !== undefined) input.value = typed;
};

function rmRenderGroupsList() {
    const list = document.getElementById('rmGroupsList');
    if (!list) return;
    const groups = _rmConfig.custom_groups || [];
    const names = groups.map(g => g.name);
    if (_rmEditingGroupIdx >= 0) _rmEditingGroupIdx = names.indexOf(_rmShownGroups[_rmEditingGroupIdx]);
    _rmShownGroups = names;
    const gc = document.getElementById('rmGroupsCount');
    if (gc) gc.textContent = tmDigits(groups.length);
    if (!groups.length) {
        list.innerHTML = `<div class="text-xs py-3 text-center" style="color:var(--muted)">${th('No custom groups yet.')}</div>`;
        return;
    }
    list.innerHTML = groups.map((g, i) => {
        const color = RM_GROUP_COLORS[i % RM_GROUP_COLORS.length];
        if (_rmEditingGroupIdx === i) {
            return `<div class="flex items-center gap-2 py-2" style="border-bottom:1px solid var(--border)">
                <span style="width:8px;height:8px;border-radius:50%;background:${color};flex-shrink:0;display:inline-block"></span>
                <input type="text" id="rmGroupEditInput" class="input-field" style="flex:1;height:28px;font-size:12px" value="${_esc(g.name)}" onkeydown="if(event.key==='Enter')rmSaveGroupRename(${i});else if(event.key==='Escape')rmCancelGroupEdit()">
                <button onclick="rmSaveGroupRename(${i})" class="btn-icon" style="padding:3px 6px;flex-shrink:0"><i class="ph-bold ph-check text-xs" style="color:var(--green)"></i></button>
                <button onclick="rmCancelGroupEdit()" class="btn-icon" style="padding:3px 6px;flex-shrink:0"><i class="ph-bold ph-x text-xs" style="color:var(--muted)"></i></button>
            </div>`;
        }
        return `<div class="flex items-center gap-2 py-2" style="border-bottom:1px solid var(--border)">
            <span style="width:8px;height:8px;border-radius:50%;background:${color};flex-shrink:0;display:inline-block"></span>
            <span class="text-xs font-semibold" style="color:var(--text);flex:1">${_esc(g.name)}</span>
            <button onclick="rmStartGroupEdit(${i})" class="btn-icon" style="padding:3px 6px;flex-shrink:0"><i class="ph-bold ph-pencil-simple text-xs" style="color:var(--muted)"></i></button>
            <button onclick="rmDeleteCustomGroup(${i})" class="btn-icon" style="padding:3px 6px;flex-shrink:0"><i class="ph-bold ph-trash text-xs" style="color:var(--muted)"></i></button>
        </div>`;
    }).join('');
    if (_rmEditingGroupIdx >= 0) {
        const input = document.getElementById('rmGroupEditInput');
        if (input) { input.focus(); input.select(); }
    }
}

window.rmOpenGroupsModal = function() {
    closeOtherPanels('rmGroupsModal');
    _rmEditingGroupIdx = -1;
    rmRenderGroupsList();
    rmRenderHiddenList();
    window.dashDrawOptions();
    document.getElementById('rmGroupsModal').classList.add('open');
    document.getElementById('rmGroupsBackdrop').classList.add('open');
    if (!setDetailDockOpen(true)) document.body.style.overflow = 'hidden';
};

window.rmCloseGroupsModal = function() {
    _rmEditingGroupIdx = -1;
    setDetailDockOpen(false);
    document.getElementById('rmGroupsModal').classList.remove('open');
    document.getElementById('rmGroupsBackdrop').classList.remove('open');
    document.body.style.overflow = '';
};

function rmHiddenIds() {
    const ov = _rmConfig.route_overrides || {};
    return Object.keys(ov).filter(id => ov[id] && ov[id].hidden);
}

window.rmRenderHiddenList = function() {
    const el = document.getElementById('rmHiddenList');
    const cnt = document.getElementById('rmHiddenCount');
    if (!el) return;
    const ids = rmHiddenIds();
    if (cnt) cnt.textContent = tmDigits(ids.length);
    if (!ids.length) {
        el.innerHTML = `<div class="lg-note">${th('Nothing is hidden. Use the pencil on a card to hide it.')}</div>`;
        return;
    }
    const all = (typeof _rmAllRoutes !== 'undefined' ? _rmAllRoutes : []);
    const plain = v => String(v).includes('::') ? String(v).split('::').slice(1).join('::') : String(v);
    el.innerHTML = ids.map(id => {
        const r = all.find(x => x.id === id);
        const ov = (_rmConfig.route_overrides || {})[id] || {};
        const name = ov.display_name || (r && r.name) || plain(id);
        return `<div class="lg-row"><span class="lg-id"><span class="lg-name">${_esc(name)}</span></span><span class="lg-bad"></span><button type="button" class="sig-flag d-blue" data-dsk="act=unhide;id=${_esc(encodeURIComponent(id))}" title="${_esc(t('Show {name} on the dashboard again', { name }))}"><i class="ph-bold ph-eye"></i>${thc('button', 'show')}</button></div>`;
    }).join('');
};

window.rmUnhideRoute = async function(routeId) {
    await rmSaveConfig(config => {
        const ov = config.route_overrides[routeId];
        if (!ov) return false;
        delete ov.hidden;
        if (!Object.keys(ov).length) delete config.route_overrides[routeId];
    });
    rmRenderHiddenList();
    dashDrawOptions();
    if (window.rmInvalidateGroups) window.rmInvalidateGroups();
};

window.rmStartGroupEdit = function(i) {
    _rmEditingGroupIdx = i;
    rmRenderGroupsList();
};

window.rmCancelGroupEdit = function() {
    _rmEditingGroupIdx = -1;
    rmRenderGroupsList();
};

window.rmSaveGroupRename = async function(i) {
    const input = document.getElementById('rmGroupEditInput');
    if (!input) return;
    const newName = input.value.trim();
    if (!newName) return;
    const oldName = _rmShownGroups[i];
    if (oldName === undefined) return;
    _rmEditingGroupIdx = -1;
    if (oldName !== newName) await rmSaveConfig(config => {
        config.custom_groups.forEach(g => { if (g.name === oldName) g.name = newName; });
        Object.values(config.route_overrides).forEach(ov => { if (ov.group === oldName) ov.group = newName; });
        if (config.group_order) config.group_order = config.group_order.map(n => n === oldName ? newName : n);
    });
    rmRenderGroupsList();
    dashDrawOptions();
    if (window.rmInvalidateGroups) window.rmInvalidateGroups();
};

window.rmAddCustomGroup = async function() {
    const nameEl = document.getElementById('rmNewGroupName');
    const name   = nameEl.value.trim();
    if (!name) return;
    const ok = await rmSaveConfig(config => {
        if (config.custom_groups.some(g => g.name === name)) return false;
        config.custom_groups.push({ name });
    });
    rmRenderGroupsList();
    dashDrawOptions();
    if (ok) nameEl.value = '';
    if (window.rmInvalidateGroups) window.rmInvalidateGroups();
};

window.rmDeleteCustomGroup = async function(i) {
    const removed = _rmShownGroups[i];
    if (removed === undefined) return;
    await rmSaveConfig(config => {
        config.custom_groups = config.custom_groups.filter(g => g.name !== removed);
        Object.values(config.route_overrides).forEach(ov => { if (ov.group === removed) delete ov.group; });
    });
    rmRenderGroupsList();
    dashDrawOptions();
    if (window.rmInvalidateGroups) window.rmInvalidateGroups();
};

let _rmEditRouteId   = null;
let _rmEditIconType  = 'auto';

window.rmOpenEditModal = function(routeId) {
    closeOtherPanels('rmEditModal');
    _rmEditRouteId = routeId;
    const ov = (_rmConfig.route_overrides || {})[routeId] || {};

    const route = (typeof _rmAllRoutes !== 'undefined' ? _rmAllRoutes : [])
        .find(r => r.id === routeId);
    const title = document.getElementById('rmEditModalTitle');
    if (title) {
        const shown = ov.display_name || (route && route.name)
            || (String(routeId).includes('::') ? String(routeId).split('::').slice(1).join('::') : routeId);
        title.textContent = shown || t('Card settings');
        title.title = routeId;
    }

    document.getElementById('rmEditDisplayName').value = ov.display_name || '';
    document.getElementById('rmEditUrl').value = ov.url || '';
    document.getElementById('rmEditLinkDisabled').checked = !!ov.link_disabled;

    _rmEditIconType = ov.icon_type || 'auto';
    document.getElementById('rmEditIconSlug').value = ov.icon_slug || '';
    document.getElementById('rmEditIconUrl').value  = ov.icon_url  || '';
    rmEditSetIconType(_rmEditIconType);

    const sel = document.getElementById('rmEditGroup');
    sel.innerHTML = `<option value="">${thc('option', 'Auto-detect')}</option>`;
    const allGroups = [
        ...(_rmConfig.custom_groups || []).map(g => g.name),
        ...['Media','Monitoring','Infrastructure','Security','Home','Files & Data','Network','Dev','Servers','Other']
    ];
    allGroups.forEach(name => {
        const opt = document.createElement('option');
        opt.value = name;
        opt.textContent = _dskGroupLabel(name);
        opt.selected = (ov.group || '') === name;
        sel.appendChild(opt);
    });

    const hid = document.getElementById('rmEditHidden');
    if (hid) hid.checked = !!ov.hidden;

    const routeBtn = document.getElementById('rmEditRouteBtn');
    if (routeBtn) routeBtn.style.display = route && (!route.provider || route.provider === 'file') ? '' : 'none';

    document.getElementById('rmEditModal').classList.add('open');
    document.getElementById('rmEditBackdrop').classList.add('open');
    if (!setDetailDockOpen(true)) document.body.style.overflow = 'hidden';
};

window.rmEditOpenRoute = function() {
    const route = (typeof _rmAllRoutes !== 'undefined' ? _rmAllRoutes : []).find(r => r.id === _rmEditRouteId);
    if (!route) return;
    rmCloseEditModal();
    const btn = document.createElement('button');
    btn.setAttribute('data-app', JSON.stringify(route));
    handleEdit(btn);
};

window.rmCloseEditModal = function() {
    setDetailDockOpen(false);
    document.getElementById('rmEditModal').classList.remove('open');
    document.getElementById('rmEditBackdrop').classList.remove('open');
    document.body.style.overflow = '';
    _rmEditRouteId = null;
};

window.rmEditSetIconType = function(type) {
    _rmEditIconType = type;
    ['auto','slug','url'].forEach(t => {
        document.getElementById(`rmEditIconBtn${t.charAt(0).toUpperCase()+t.slice(1)}`).classList.toggle('active', t === type);
    });
    document.getElementById('rmEditIconSlugRow').style.display = type === 'slug' ? 'block' : 'none';
    document.getElementById('rmEditIconUrlRow').style.display  = type === 'url'  ? 'block' : 'none';
    rmEditPreviewIcon();
};

window.rmEditPreviewIcon = function() {
    const prev  = document.getElementById('rmEditIconPreview');
    const label = document.getElementById('rmEditIconPreviewLabel');
    let url = '', autoSlug = '';
    if (_rmEditIconType === 'slug') {
        const slug = document.getElementById('rmEditIconSlug').value.trim();
        url = tmIconUrl(slug);
    } else if (_rmEditIconType === 'url') {
        url = document.getElementById('rmEditIconUrl').value.trim();
    } else if (_rmEditRouteId) {
        const route = (typeof _rmAllRoutes !== 'undefined' ? _rmAllRoutes : [])
            .find(r => r.id === _rmEditRouteId);
        autoSlug = route
            ? window.rmIconSlug(route)
            : _rmEditRouteId.split('@')[0].replace(/:\d+$/, '')
                .replace(/[-_](?:service|svc|router|app|container|pod)s?$/i, '')
                .toLowerCase().replace(/[^a-z0-9-]/g, '');
        url = tmIconUrl(autoSlug);
    }
    if (url) {
        prev.dataset.slug = autoSlug;
        prev.src = url;
        prev.style.display = 'block';
        label.textContent  = _rmEditIconType === 'auto' ? tc('label', 'Auto-detected') : '';
        prev.onerror = () => {
            const before = prev.dataset.slug;
            if (autoSlug && before) {
                window.rmIconFallback(prev);
                if (prev.dataset.slug !== before && prev.style.display !== 'none') return;
            }
            prev.style.display = 'none';
            label.textContent = t('No icon found');
        };
    } else {
        prev.style.display = 'none';
        label.textContent  = '';
    }
};

window.rmSaveRouteEdit = async function() {
    if (!_rmEditRouteId) return;
    const routeId = _rmEditRouteId;
    const ov = {};
    const dn = document.getElementById('rmEditDisplayName').value.trim();
    if (dn) ov.display_name = dn;
    ov.icon_type = _rmEditIconType;
    if (_rmEditIconType === 'slug') ov.icon_slug = document.getElementById('rmEditIconSlug').value.trim();
    if (_rmEditIconType === 'url')  ov.icon_url  = document.getElementById('rmEditIconUrl').value.trim();
    const grp = document.getElementById('rmEditGroup').value;
    if (grp) ov.group = grp;
    const linkUrl = document.getElementById('rmEditUrl').value.trim();
    if (linkUrl) ov.url = linkUrl;
    if (document.getElementById('rmEditLinkDisabled').checked) ov.link_disabled = true;
    if (document.getElementById('rmEditHidden')?.checked) ov.hidden = true;
    if (!await rmSaveConfig(config => { config.route_overrides[routeId] = ov; })) return;
    rmCloseEditModal();
    if (window.rmInvalidateGroups) window.rmInvalidateGroups();
};

function _dskGroupLabel(name) {
    const labels = {
        'Media': tc('group', 'Media'),
        'Monitoring': tc('group', 'Monitoring'),
        'Infrastructure': tc('group', 'Infrastructure'),
        'Security': tc('group', 'Security'),
        'Home': tc('group', 'Home'),
        'Files & Data': tc('group', 'Files & Data'),
        'Network': tc('group', 'Network'),
        'Dev': tc('group', 'Dev'),
        'Servers': tc('group', 'Servers'),
        'Other': tc('group', 'Other'),
    };
    return Object.prototype.hasOwnProperty.call(labels, name) ? labels[name] : name;
}

(function() {

const POD_RULES = [
    { name: 'Media',          icon: 'ph-film-strip',          keywords: ['plex','jellyfin','emby','navidrome','kavita','komga','audiobookshelf','sonarr','radarr','lidarr','readarr','whisparr','prowlarr','qbittorrent','transmission','deluge','sabnzbd','nzbget','bazarr','tautulli','overseerr','requestrr','immich','photoprism','pigallery','damselfly'] },
    { name: 'Monitoring',     icon: 'ph-chart-line-up',       keywords: ['grafana','prometheus','alertmanager','loki','uptime','kuma','glances','netdata','zabbix','influx','telegraf','speedtest','myspeed','healthchecks','statping','gatus','scrutiny'] },
    { name: 'Infrastructure', icon: 'ph-wrench',              keywords: ['traefik','portainer','proxmox','cockpit','nginx','caddy','haproxy','watchtower','dozzle','komodo','flint','gitea','gitlab','forgejo','drone','jenkins','vault','consul','nomad','ansible','terraform','penpot','n8n','windmill'] },
    { name: 'Security',       icon: 'ph-shield-check',        keywords: ['authentik','authelia','vaultwarden','bitwarden','crowdsec','fail2ban','wireguard','vpn','keycloak','zitadel','casdoor','lldap','kanidm'] },
    { name: 'Home',           icon: 'ph-house',               keywords: ['homeassistant','home-assistant','nodered','node-red','esphome','zigbee2mqtt','z2m','frigate','scrypted','wyze','tuya','matter','openhabing'] },
    { name: 'Files & Data',   icon: 'ph-folder-open',         keywords: ['nextcloud','seafile','filebrowser','syncthing','paperless','mealie','tandoor','grocy','bookstack','wiki','notion','obsidian','miniflux','freshrss','wallabag','linkding','shlink'] },
    { name: 'Network',        icon: 'ph-network',             keywords: ['pihole','adguard','unifi','technitium','bind','nginx-proxy','ddclient','cloudflare','tailscale','zerotier','headscale','netbird'] },
    { name: 'Dev',            icon: 'ph-code',                keywords: ['gitea','gitlab','forgejo','github','gogs','drone','jenkins','argocd','harbor','registry','sonar','nexus','artifactory','semaphore','woodpecker','act','renovate','dependabot','code-server','coder','vscode','jupyter','jupyterlab','mlflow','airflow','prefect','dagster'] },
    { name: 'Servers',        icon: 'ph-desktop-tower',       keywords: ['proxmox','cockpit','idrac','ilo','ipmi','esxi','xcp','xen','hyperv','kvm','pve','unraid','truenas','freenas','opnsense','pfsense','mikrotik','synology','qnap','asustor'] },
];

const DASH_POD_LIMIT  = 6;
const DASH_ICON_LIMIT = 24;
const _dskColl = new Intl.Collator(undefined, { sensitivity: 'base' });

window.rmIconSlug = function(route) {
    let s = (route.service_name || route.name || '').split('@')[0];
    s = s.replace(/:\d+$/, '');
    s = s.replace(/[-_](?:service|svc|router|app|container|pod)s?$/i, '');
    return s.toLowerCase().replace(/[^a-z0-9-]/g, '');
};

function rmGetIconUrl(route) {
    const ov = (_rmConfig.route_overrides || {})[route.id] || {};
    if (ov.icon_type === 'url' && ov.icon_url)   return ov.icon_url;
    if (ov.icon_type === 'slug' && ov.icon_slug) return tmIconUrl(ov.icon_slug);
    const tmName = (_rmConfig.tm_route_name || 'traefik-manager').toLowerCase();
    if ((route.name || '').toLowerCase() === tmName) return tmUrl('/static/icons/icon.png');
    return tmIconUrl(window.rmIconSlug(route));
}

function rmGetPod(route) {
    const ov = (_rmConfig.route_overrides || {})[route.id] || {};
    if (ov.group) {
        const custom = window.rmGetCustomGroups();
        const ci = custom.findIndex(g => g.name === ov.group);
        if (ci >= 0) return { name: custom[ci].name, icon: 'ph-tag' };
        const bi = POD_RULES.find(p => p.name === ov.group);
        if (bi) return bi;
    }
    const n = (route.name || '').toLowerCase().replace(/[-_]/g,'');
    const s = (route.service_name || '').toLowerCase().replace(/[-_]/g,'');
    for (const pod of POD_RULES) {
        if (pod.keywords.some(k => n.includes(k.replace(/[-_]/g,'')) || s.includes(k.replace(/[-_]/g,'')))) {
            return pod;
        }
    }
    return { name: 'Other', icon: 'ph-squares-four' };
}

let _dashProto    = 'all';
let _dashProvider = 'all';
let _dashSearch   = '';
let _dashDrawn    = false;
let _dashFilterTimer = null;

const _dskOpen  = new Set();
const _dskPods  = new Map();
let   _dskBound = false;

function dashPodDensity() {
    return typeof tmPref === 'function' && tmPref('dashPodDensity') === 'icons' ? 'icons' : 'list';
}

function _dskSpec(o) {
    return Object.keys(o).map(k => k + '=' + encodeURIComponent(o[k])).join(';');
}

function _dskParse(s) {
    const out = {};
    String(s || '').split(';').forEach(kv => {
        const i = kv.indexOf('=');
        if (i < 0) return;
        const k = kv.slice(0, i);
        const v = kv.slice(i + 1);
        try { out[k] = decodeURIComponent(v); } catch(_) { out[k] = v; }
    });
    return out;
}

function _dskSlug(s) {
    return String(s || '').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'pod';
}

function _dskMono(name) {
    return _tmMono(name);
}

function _dskPlain(html) {
    return String(html || '')
        .replace(/<[^>]*>/g, '')
        .replace(/&lt;/g, '<').replace(/&gt;/g, '>')
        .replace(/&quot;/g, '"').replace(/&#39;/g, "'")
        .replace(/&amp;/g, '&');
}

function _dskTerse(msg) {
    const raw = String(msg || '').replace(/\s+/g, ' ').trim();
    if (!raw) return '';
    if (typeof _sdTerse === 'function') return _sdTerse(raw);
    return raw.length > 40 ? raw.slice(0, 39) + '...' : raw;
}

function _dskQualify(name, prov) {
    return String(name || '').includes('@') ? String(name) : String(name || '') + '@' + prov;
}

function _dskRouterState(r) {
    const proto = (r.protocol || 'http') + ':';
    const prov  = r.provider || 'file';
    return _rmRouterStatus[proto + _dskQualify(r.name, prov)]
        || _rmRouterStatus[proto + _dskQualify(r.id, prov)]
        || _rmRouterStatus[proto + (r.name || '')]
        || null;
}

function _dskSvcState(r) {
    const sn = r.service_name || '';
    if (!sn) return null;
    const proto = (r.protocol || 'http') + ':';
    const prov  = r.provider || 'file';
    return _rmSvcStatus[proto + _dskQualify(sn, prov)]
        || _rmSvcStatus[proto + sn]
        || null;
}

function _dskRuleBranches(rule) {
    const parts = [];
    let depth = 0, buf = '', tick = false;
    for (let i = 0; i < rule.length; i++) {
        const c = rule[i];
        if (c === '`') { tick = !tick; buf += c; continue; }
        if (!tick) {
            if (c === '(') depth++;
            else if (c === ')') depth--;
            else if (c === '|' && rule[i + 1] === '|' && depth === 0) {
                parts.push(buf); buf = ''; i++; continue;
            }
        }
        buf += c;
    }
    parts.push(buf);
    return parts;
}

function _dskWebUrl(u) {
    return /^https?:\/\/\S/i.test(String(u || '').trim()) ? String(u).trim() : null;
}

function _dashLaunchInfo(r, ov) {
    if (ov.link_disabled) return { url: null, why: th('link disabled for this route'), glyph: 'ph-bold ph-link-simple-break' };
    if (ov.url) {
        const safe = _dskWebUrl(ov.url);
        return safe
            ? { url: safe, hosts: 1 }
            : { url: null, why: `${th('the link override is not an http or https URL. {fix_it_in}', { fix_it_in: tmHtml(`<b>${th('Fix it in edit')}</b>`) })}`, glyph: 'ph-bold ph-link-break' };
    }
    if ((r.protocol || 'http') !== 'http') return { url: null, why: th('stream route, nothing to open'), glyph: 'ph-bold ph-terminal-window' };
    const rule = r.liveRule || r.rule || '';
    if (!rule) return { url: null, why: `${th('no rule, nothing to open. {set_a_link}', { set_a_link: tmHtml(`<b>${th('Set a link in edit')}</b>`) })}`, glyph: 'ph-bold ph-link-break' };
    let picked = null, hosts = 0, wild = false, tpl = false;
    _dskRuleBranches(rule).forEach(b => {
        const hostRe = /(!?)\s*Host\(`([^`]+)`\)/g;
        let m, host = null;
        while ((m = hostRe.exec(b))) { if (m[1] !== '!') { host = m[2]; break; } }
        if (!host) return;
        if (host.indexOf('*') >= 0) { wild = true; return; }
        if (host.indexOf('{') >= 0) { tpl = true; return; }
        hosts++;
        if (!picked) picked = { host: host, path: (b.match(/PathPrefix\(`([^`]+)`\)/) || [])[1] || '' };
    });
    if (!picked) {
        const why = tpl || /\{\{/.test(rule)
            ? `${th('no launch URL, the rule builds its host with a template Traefik has not resolved. {set_one_in}', { set_one_in: tmHtml(`<b>${th('Set one in edit')}</b>`) })}`
            : (wild
                ? `${th('no launch URL, wildcard host. {set_one_in}', { set_one_in: tmHtml(`<b>${th('Set one in edit')}</b>`) })}`
                : (/HostRegexp|HostSNI/.test(rule)
                    ? `${th('no launch URL, pattern rule. {set_one_in}', { set_one_in: tmHtml(`<b>${th('Set one in edit')}</b>`) })}`
                    : `${th('no launch URL, the rule has no host. {set_one_in}', { set_one_in: tmHtml(`<b>${th('Set one in edit')}</b>`) })}`));
        return { url: null, why: why, glyph: 'ph-bold ph-link-break' };
    }
    return { url: (r.tls || r.tlsInherited ? 'https' : 'http') + '://' + picked.host + picked.path, hosts: hosts };
}

function _dskState(r) {
    const ov  = (_rmConfig.route_overrides || {})[r.id] || {};
    const st  = _dskRouterState(r);
    const svc = _dskSvcState(r);
    const chk = (typeof window._rhGet === 'function') ? window._rhGet(r.id) : null;
    const lnk = _dashLaunchInfo(r, ov);
    const s = {
        ov: ov, url: lnk.url, hosts: lnk.hosts || 0,
        health: '', dot: '', dotTip: '', note: null, noteIc: '', noteCls: '',
    };

    if (r.enabled === false) {
        s.health  = 'idle';
        s.dot     = 'sig-cell-idle';
        s.dotTip  = t('Not served, the route is disabled');
        s.note    = th('disabled, not served by Traefik');
        s.noteIc  = 'ph-bold ph-power';
        s.noteCls = 'd-off';
    } else if (st && st.err) {
        s.health  = 'down';
        s.dot     = 'sig-cell-err';
        s.dotTip  = (st.msg ? t('Traefik rejected this router - {message}', { message: st.msg }) : t('Traefik rejected this router'));
        s.note    = `${th('router error, {b}', { b: tmHtml(`<b>${_esc(_dskTerse(st.msg) || t('see details'))}</b>`) })}`;
        s.noteIc  = 'ph-fill ph-x-circle';
        s.noteCls = 'd-bad';
    } else if (st && !st.up) {
        s.health  = 'idle';
        s.dot     = 'sig-cell-idle';
        s.dotTip  = t('Traefik reports this router as not enabled');
        s.note    = th('router loaded but not enabled');
        s.noteIc  = 'ph-bold ph-power';
        s.noteCls = 'd-off';
    } else if (svc && svc.total && svc.up === 0) {
        s.health  = 'down';
        s.dot     = 'sig-cell-err';
        s.dotTip  = tn('Backend unreachable - 0 of {n} server up', 'Backend unreachable - 0 of {n} servers up', svc.total);
        s.note    = `${th('backend unreachable {servers}', { servers: tmHtml(`<b>${thn('0/{n} server up', '0/{n} servers up', svc.total)}</b>`) })}`;
        s.noteIc  = 'ph-fill ph-warning-octagon';
        s.noteCls = 'd-bad';
    } else if (svc && svc.total && svc.up < svc.total) {
        s.health  = 'warn';
        s.dot     = 'sig-cell-warn';
        s.dotTip  = tn('Backend degraded - {up} of {n} server up', 'Backend degraded - {up} of {n} servers up', svc.total, { up: svc.up });
        s.note    = `${th('backend degraded {servers}', { servers: tmHtml(`<b>${thn('{up}/{n} server up', '{up}/{n} servers up', svc.total, { up: svc.up })}</b>`) })}`;
        s.noteIc  = 'ph-fill ph-warning';
        s.noteCls = 'd-warn';
    } else if (_rmStatusBlind) {
        s.dot    = 'sig-cell-idle';
        s.dotTip = t('Live status unavailable, the Traefik API did not answer');
    } else if (!st) {
        s.health  = 'unknown';
        s.dot     = 'sig-cell-idle dsk-dot-unk';
        s.dotTip  = t('Traefik has not reported this router');
        s.note    = th('declared here, not reported by Traefik');
        s.noteIc  = 'ph-bold ph-question';
        s.noteCls = 'd-off';
    } else if (svc && svc.total) {
        s.health = 'up';
        s.dot    = 'sig-cell-ok';
        s.dotTip = tn('Router loaded, {up} of {n} backend server up', 'Router loaded, {up} of {n} backend servers up', svc.total, { up: svc.up });
    } else if (chk && chk.state === 'down') {
        s.health  = 'down';
        s.dot     = 'sig-cell-err';
        s.dotTip  = (chk.source === 'traefik' || chk.source === 'servers')
            ? tn('Backend unreachable - 0 of {n} server up', 'Backend unreachable - 0 of {n} servers up', (chk.servers || {}).total || 0)
            : (chk.error ? t('Unreachable: {error} · {ago}', { error: chk.error, ago: _dskAgo(chk.at) }) : t('Unreachable · {ago}', { ago: _dskAgo(chk.at) }));
        s.note    = th('backend unreachable');
        s.noteIc  = 'ph-fill ph-warning-octagon';
        s.noteCls = 'd-bad';
    } else if (chk && chk.state === 'degraded') {
        const sv  = chk.servers || {};
        s.health  = 'warn';
        s.dot     = 'sig-cell-warn';
        s.dotTip  = ((chk.down_servers || []).length
            ? tn('Backend degraded - {up} of {n} server up ({servers} down) · {ago}', 'Backend degraded - {up} of {n} servers up ({servers} down) · {ago}', sv.total, { up: sv.up, servers: tmList(chk.down_servers), ago: _dskAgo(chk.at) })
            : tn('Backend degraded - {up} of {n} server up · {ago}', 'Backend degraded - {up} of {n} servers up · {ago}', sv.total, { up: sv.up, ago: _dskAgo(chk.at) }));
        s.note    = `${th('backend degraded {servers}', { servers: tmHtml(`<b>${thn('{up}/{n} server up', '{up}/{n} servers up', sv.total, { up: sv.up })}</b>`) })}`;
        s.noteIc  = 'ph-fill ph-warning';
        s.noteCls = 'd-warn';
    } else if (chk && chk.state === 'up') {
        s.health = 'up';
        s.dot    = 'sig-cell-ok';
        s.dotTip = (chk.self ? t('Online (self)')
            : chk.unverified ? (chk.note ? t('Proxy answered {status_code}, backend not verified. {note}', { status_code: chk.status_code, note: chk.note }) : t('Proxy answered {status_code}, backend not verified', { status_code: chk.status_code }))
            : chk.via_target ? t('Backend online · {latency_ms}ms', { latency_ms: chk.latency_ms })
            : t('Online · {latency_ms}ms ({status_code})', { latency_ms: chk.latency_ms, status_code: chk.status_code })) + ' \u00b7 ' + _dskAgo(chk.at);
    } else if (chk && chk.state === 'pending') {
        s.dotTip = (chk.error ? t('Router loaded, the last check failed: {error}, confirming on the next pass', { error: chk.error }) : t('Router loaded, the last check failed, confirming on the next pass'));
    } else if (!_dskChecksOn()) {
        s.dotTip = t('Router loaded, route checks are off in Settings');
    } else if (!lnk.url) {
        s.dotTip = t('Router loaded, no backend health from Traefik and the rule has no host to check. Set a link in edit and it will be checked');
    } else {
        s.dotTip = t('Router loaded and enabled, Traefik reports no backend health for this service and it has not been checked yet');
    }

    if (!s.note && !s.url && lnk.why) {
        s.note    = lnk.why;
        s.noteIc  = lnk.glyph;
        s.noteCls = 'd-off';
    }
    return s;
}

function _dskIdleRank(x) {
    return x.s.health === 'idle' ? 1 : 0;
}

function _dskLabel(x) {
    return String(x.s.ov.display_name || x.r.name || '');
}

function _dskHostText(s, r) {
    if (s.url) return /^https:\/\//i.test(s.url) ? s.url.replace(/^https:\/\//i, '') : s.url;
    const t = r.target || r.service_name || '';
    return (t && t !== 'N/A') ? t : '';
}

function _dskRowTitle(r, s, name) {
    const bits = [];
    if (name !== r.name) bits.push(r.name);
    if (s.url) bits.push(s.url + ' \u2192 ' + (r.target && r.target !== 'N/A' ? r.target : (r.service_name || t('unknown backend'))));
    else if (r.target && r.target !== 'N/A') bits.push(t('backend {target}', { target: r.target }));
    bits.push(t('provider {provider}', { provider: r.provider || 'file' }));
    const eps = r.entryPoints || [];
    if (eps.length) bits.push(tn('entry point {eps}', 'entry points {eps}', eps.length, { eps: tmList(eps) }));
    const nsrv = (r.servers || []).length;
    if (nsrv) bits.push(tn('{n} server', '{n} servers', nsrv));
    const mws = r.middlewares || [];
    if (mws.length) bits.push(tn('{n} middleware: {names}', '{n} middlewares: {names}', mws.length, { names: tmList(mws.map(m => String(m).split('@')[0])) }));
    if (r.certResolver) bits.push(t('cert resolver {certResolver}', { certResolver: r.certResolver }));
    if (r.healthCheck && Object.keys(r.healthCheck).length) bits.push(t('active health check'));
    if (s.hosts > 1) bits.push(tn('{n} host in the rule, the first is used', '{n} hosts in the rule, the first is used', s.hosts));
    if (r.configFile) bits.push(r.configFile);
    if (s.note) bits.push(_dskPlain(s.note));
    return bits.join(' \u00b7 ');
}

function _dskPlate(r, name, s) {
    return '<span class="dsk-ic" data-mono="' + _esc(_dskMono(name)) + '">'
        + '<img class="dsk-ic-img" src="' + _esc(rmGetIconUrl(r)) + '" data-slug="' + _esc(window.rmIconSlug(r)) + '"'
        + ' alt="" loading="lazy" decoding="async" onerror="window.rmIconFallback(this)">'
        + '<span class="sig-cell dsk-dot ' + s.dot + '" data-rid="' + _esc(r.id) + '" title="' + _esc(s.dotTip) + '"></span>'
        + '</span>';
}

function dashBuildRouteRow(r, s) {
    const name  = s.ov.display_name || r.name;
    const proto = (r.protocol || 'http').toUpperCase();
    const fields = tmPref('dashFields');
    const host  = fields.includes('domain') ? _dskHostText(s, r) : '';
    const note  = fields.includes('status') || s.health === 'down' || s.health === 'warn' ? s.note : '';
    const row   = document.createElement('div');

    row.className = 'dsk-row';
    if (s.health) row.dataset.health = s.health;
    if (s.health === 'down' || s.health === 'warn') row.tabIndex = -1;
    row.title = _dskRowTitle(r, s, name);

    row.innerHTML = `${_dskPlate(r, name, s)}<span class="dsk-id">${proto !== 'HTTP' ? '<span class="d-proto">' + _esc(proto) + '</span>' : ''}${s.url ? '<a class="dsk-name" href="' + _esc(tmWebUrl(s.url)) + '" target="_blank" rel="noopener noreferrer">' + _esc(name) + '</a>' : '<span class="dsk-name">' + _esc(name) + '</span>'}${host ? '<span class="dsk-host">' + _esc(host) + '</span>' : ''}</span>${note ? '<span class="dsk-note"><i class="' + s.noteIc + ' ' + s.noteCls + '"></i><span class="dsk-note-t">' + s.note + '</span></span>' : ''}<span class="dsk-rail"><button type="button" class="dsk-btn" data-dsk="${_esc(_dskSpec({ act: 'info', id: r.id }))}" title="${th('Route details')}" aria-label="${th('Details for {name}', { name })}"><i class="ph-bold ph-info"></i></button><button type="button" class="dsk-btn" data-dsk="${_esc(_dskSpec({ act: 'edit', id: r.id }))}" title="${th('Card settings')}" aria-label="${th('Card settings for {name}', { name })}"><i class="ph-bold ph-pencil-simple"></i></button></span>`;
    const meta = _dskMeta(r);
    if (meta) {
        const more = document.createElement('span');
        more.className = 'dsk-meta';
        more.textContent = meta;
        more.title = meta;
        row.appendChild(more);
    }
    return row;
}

function dashBuildIconTile(r, s) {
    const name = s.ov.display_name || r.name;
    const host = _dskHostText(s, r);
    const tile = document.createElement('div');

    tile.className = 'dsk-tile';
    if (s.health) tile.dataset.health = s.health;
    if (s.health === 'down' || s.health === 'warn') tile.tabIndex = -1;
    if (!s.url) tile.dataset.launch = 'off';

    const tipBits = [name];
    if (s.note) tipBits.push(_dskPlain(s.note));
    else if (host) tipBits.push(host);
    const tip = _esc(tipBits.join(' \u00b7 '));

    tile.innerHTML = `${_dskPlate(r, name, s)
        + (s.url
            ? '<a class="dsk-tile-lk dsk-tile-name" href="' + _esc(tmWebUrl(s.url)) + '" target="_blank" rel="noopener noreferrer" title="' + tip + '">' + _esc(name) + '</a>'
            : '<span class="dsk-tile-name" title="' + tip + '">' + _esc(name) + '</span>')}<button type="button" class="dsk-tile-btn dsk-tile-btn-l" data-dsk="${_esc(_dskSpec({ act: 'info', id: r.id }))}" title="${th('Route details')}" aria-label="${th('Details for {name}', { name })}"><i class="ph-bold ph-info"></i></button><button type="button" class="dsk-tile-btn" data-dsk="${_esc(_dskSpec({ act: 'edit', id: r.id }))}" title="${th('Card settings')}" aria-label="${th('Card settings for {name}', { name })}"><i class="ph-bold ph-pencil-simple"></i></button>`;
    return tile;
}

function _dskAlarm(meta, down, warn) {
    let html = '';
    if (down) {
        html += `<button type="button" class="sig-flag dsk-alarm" data-dsk="${_esc(_dskSpec({ act: 'alarm', pod: meta.name, sev: 'down' }))}" title="${thn('{n} route in {pod} needs attention', '{n} routes in {pod} need attention', down, { pod: _dskGroupLabel(meta.name) })}"><i class="ph-fill ph-warning-octagon"></i><b>${down}</b><span class="sig-fl">${thc('button', 'down')}</span></button>`;
    }
    if (warn) {
        html += `<button type="button" class="sig-flag dsk-alarm dsk-alarm-warn" data-dsk="${_esc(_dskSpec({ act: 'alarm', pod: meta.name, sev: 'warn' }))}" title="${thn('{n} route in {pod} has a backend server down', '{n} routes in {pod} have a backend server down', warn, { pod: _dskGroupLabel(meta.name) })}"><i class="ph-fill ph-warning"></i><b>${warn}</b><span class="sig-fl">${thc('button', 'degraded')}</span></button>`;
    }
    return html;
}

function _dskMoreLabel(icons, n, name, down, warn) {
    const p = { name, down, warn };
    if (icons) {
        if (down && warn) return tn('Show {n} more app in {name}, {down} of them down and {warn} degraded', 'Show {n} more apps in {name}, {down} of them down and {warn} degraded', n, p);
        if (down) return tn('Show {n} more app in {name}, {down} of them down', 'Show {n} more apps in {name}, {down} of them down', n, p);
        if (warn) return tn('Show {n} more app in {name}, {warn} of them degraded', 'Show {n} more apps in {name}, {warn} of them degraded', n, p);
        return tn('Show {n} more app in {name}', 'Show {n} more apps in {name}', n, p);
    }
    if (down && warn) return tn('Show {n} more route in {name}, {down} of them down and {warn} degraded', 'Show {n} more routes in {name}, {down} of them down and {warn} degraded', n, p);
    if (down) return tn('Show {n} more route in {name}, {down} of them down', 'Show {n} more routes in {name}, {down} of them down', n, p);
    if (warn) return tn('Show {n} more route in {name}, {warn} of them degraded', 'Show {n} more routes in {name}, {warn} of them degraded', n, p);
    return tn('Show {n} more route in {name}', 'Show {n} more routes in {name}', n, p);
}

function dashBuildPod(entry) {
    const meta  = entry.meta;
    const icons = entry.icons;
    const list  = entry.entries;
    const limit = icons ? DASH_ICON_LIMIT : DASH_POD_LIMIT;
    const open  = _dskOpen.has(meta.name);
    const bodyId = 'dskbody-' + _dskSlug(meta.name) + (icons ? '-i' : '-l');

    const down = list.filter(x => x.s.health === 'down').length;
    const warn = list.filter(x => x.s.health === 'warn').length;

    const pod = document.createElement('section');
    pod.className = 'dsk-pod' + (icons ? ' dsk-pod-icons' : '');
    pod.dataset.pod = meta.name;
    if (down) pod.dataset.health = 'down';
    else if (warn) pod.dataset.health = 'warn';

    pod.innerHTML = '<div class="sig-ep-head">'
        + '<i class="ph-fill ' + _esc(meta.icon) + ' sig-ep-headic"></i>'
        + '<span class="sc-sec-label">' + _esc(_dskGroupLabel(meta.name)) + '</span>'
        + '<span class="d-n">' + tmDigits(list.length) + '</span>'
        + '<span class="sc-sec-rule"></span>'
        + _dskAlarm(meta, down, warn)
        + '</div>'
        + '<div class="dsk-body' + (icons ? ' dsk-tiles' : '') + '" id="' + bodyId + '"></div>';

    const body = pod.querySelector('.dsk-body');

    if (!list.length) {
        body.remove();
        const note = document.createElement('p');
        note.className = 'lg-note';
        note.textContent = t('Custom group with no routes yet. Assign one with the pencil on any route.');
        pod.appendChild(note);
        return pod;
    }

    (open ? list : list.slice(0, limit)).forEach(x => {
        body.appendChild(icons ? dashBuildIconTile(x.r, x.s) : dashBuildRouteRow(x.r, x.s));
    });

    if (list.length > limit) {
        const hidden = list.slice(limit);
        const hDown  = hidden.filter(x => x.s.health === 'down').length;
        const hWarn  = hidden.filter(x => x.s.health === 'warn').length;
        const btn    = document.createElement('button');
        btn.type = 'button';
        btn.className = 'dsk-more' + (open ? '' : (hDown ? ' dsk-more-bad' : (hWarn ? ' dsk-more-warn' : '')));
        btn.dataset.dsk = _dskSpec({ act: 'more', pod: meta.name });
        btn.setAttribute('aria-expanded', open ? 'true' : 'false');
        btn.setAttribute('aria-controls', bodyId);
        btn.setAttribute('aria-label', open
            ? (icons ? tn('Show fewer apps in {name}, {count} shown', 'Show fewer apps in {name}, {count} shown', list.length, { name: _dskGroupLabel(meta.name), count: list.length })
                     : tn('Show fewer routes in {name}, {count} shown', 'Show fewer routes in {name}, {count} shown', list.length, { name: _dskGroupLabel(meta.name), count: list.length }))
            : _dskMoreLabel(icons, hidden.length, _dskGroupLabel(meta.name), hDown, hWarn));
        btn.innerHTML = open
            ? `<i class="ph-bold ph-caret-up"></i>${th('show less')}`
            : `<i class="ph-bold ph-caret-down"></i>${thn('{n} more', '{n} more', hidden.length, { n: tmHtml(`<b>${hidden.length}</b>`) })}`
              + (hDown ? ' <span class="dsk-more-n">\u00b7 ' + thn('{n} down', '{n} down', hDown) + '</span>' : '')
              + (hWarn ? ' <span class="dsk-more-w">\u00b7 ' + thn('{n} degraded', '{n} degraded', hWarn) + '</span>' : '');
        pod.appendChild(btn);
    }
    return pod;
}

function _dskPodRank(name) {
    const bi = POD_RULES.findIndex(p => p.name === name);
    if (bi >= 0) return bi;
    if (name === 'Other') return 100000;
    const ci = window.rmGetCustomGroups().findIndex(g => g.name === name);
    return 1000 + (ci >= 0 ? ci : 999);
}

function _dskOrdered(names) {
    const plain = [...names].sort((a, b) => (_dskPodRank(a) - _dskPodRank(b)) || _dskColl.compare(a, b));
    return navSorted(plain, _rmConfig.group_order);
}

function _dskSections(withHidden) {
    const all = window.rmGetCustomGroups().map(g => g.name);
    const overrides = _rmConfig.route_overrides || {};
    (_rmAllRoutes || []).forEach(r => { if (withHidden || !(overrides[r.id] || {}).hidden) all.push(rmGetPod(r).name); });
    return _dskOrdered([...new Set(all)]);
}

let _dashOrderSaved;

async function dashMoveSection(name, target) {
    const names = _dskSections(true);
    const to = names.indexOf(target);
    if (to < 0 || name === target || !names.includes(name)) return;
    names.splice(names.indexOf(name), 1);
    names.splice(to, 0, name);
    if (!rmSavesOpen()) _dashOrderSaved = _rmConfig.group_order;
    _rmConfig.group_order = names;
    dashDrawOptions();
    dashRender();
    if (await rmSaveConfig(config => { config.group_order = names; }) || rmSavesOpen()) return;
    if (_rmConfig.group_order === names) _rmConfig.group_order = _dashOrderSaved;
    dashDrawOptions();
    dashRender();
}

function dashSetField(field, on) {
    const fields = tmPref('dashFields').filter(f => f !== field);
    tmSetPref('dashFields', on ? [...fields, field] : fields);
    dashRender();
}

const DASH_FIELDS = [
    ['domain', tc('field', 'Domain')], ['service', tc('field', 'Service')], ['provider', tc('field', 'Provider')],
    ['entrypoints', t('Entry points')], ['middlewares', tc('field', 'Middlewares')], ['status', t('Status text')],
];
let _dashDragged = '';

function _dashSectionRow(name, i, names) {
    const row = document.createElement('div');
    row.className = 'nav-opt';
    row.dataset.tab = name;
    const grip = document.createElement('i');
    grip.className = 'ph-bold ph-dots-six-vertical';
    const text = document.createElement('span');
    text.textContent = _dskGroupLabel(name);
    const up = _navButton('ph-bold ph-caret-up', t('Move {tab} up', { tab: text.textContent }), () => dashMoveSection(name, names[i - 1]));
    const down = _navButton('ph-bold ph-caret-down', t('Move {tab} down', { tab: text.textContent }), () => dashMoveSection(name, names[i + 1]));
    up.disabled = i === 0;
    down.disabled = i === names.length - 1;
    row.append(grip, text, up, down);
    row.draggable = true;
    row.ondragstart = e => { _dashDragged = name; row.classList.add('nav-opt-drag'); e.dataTransfer.effectAllowed = 'move'; };
    row.ondragend = () => { _dashDragged = ''; dashDrawOptions(); };
    row.ondragover = e => { if (_dashDragged) { e.preventDefault(); row.classList.add(names.indexOf(_dashDragged) < i ? 'nav-opt-after' : 'nav-opt-over'); } };
    row.ondragleave = () => row.classList.remove('nav-opt-over', 'nav-opt-after');
    row.ondrop = e => { e.preventDefault(); if (_dashDragged) dashMoveSection(_dashDragged, name); };
    return row;
}

function dashDrawOptions() {
    const sections = document.getElementById('dashSections');
    if (!sections) return;
    keepNavFocus(sections, () => sections.replaceChildren(..._dskSections().map(_dashSectionRow)));
    document.getElementById('dashView').value = dashPodDensity();
    ['dashFieldsHead', 'dashFields'].forEach(id => { document.getElementById(id).style.display = dashPodDensity() === 'icons' ? 'none' : ''; });
    document.getElementById('dashColumns').value = tmPref('dashColumns');
    const fields = tmPref('dashFields');
    document.getElementById('dashFields').replaceChildren(...DASH_FIELDS.map(([field, name]) => {
        const label = document.createElement('label');
        label.className = 'dash-field';
        const box = document.createElement('input');
        box.type = 'checkbox';
        box.checked = fields.includes(field);
        box.onchange = () => dashSetField(field, box.checked);
        label.append(box, name);
        return label;
    }));
}

function _dskMeta(r) {
    const fields = tmPref('dashFields');
    const parts = [];
    if (fields.includes('service') && r.service_name) parts.push(r.service_name);
    if (fields.includes('provider') && r.provider) parts.push(r.provider);
    if (fields.includes('entrypoints') && (r.entryPoints || []).length) parts.push(r.entryPoints.join(', '));
    if (fields.includes('middlewares') && (r.middlewares || []).length) parts.push(r.middlewares.join(', '));
    return parts.join(' \u00b7 ');
}

window.dashDrawOptions = dashDrawOptions;
window.dashMoveSection = dashMoveSection;
window.dashResetOrder = async function() {
    await rmSaveConfig(config => {
        if (!(config.group_order || []).length) return false;
        config.group_order = [];
    });
    dashDrawOptions();
    dashRender();
};
window.dashSetColumns = function(value) {
    tmSetPref('dashColumns', value);
    dashRender();
};

function dashRenderPods(routes) {
    const grid = document.getElementById('dashPodsGrid');
    if (!grid) return;
    grid.innerHTML = '';
    _dskPods.clear();

    const icons    = dashPodDensity() === 'icons';
    const unfilter = !_dashSearch && _dashProto === 'all' && _dashProvider === 'all';
    const podMap   = new Map();

    if (unfilter) {
        window.rmGetCustomGroups().forEach(g => {
            podMap.set(g.name, { meta: { name: g.name, icon: 'ph-tag' }, entries: [], icons: icons });
        });
    }
    routes.forEach(r => {
        const meta = rmGetPod(r);
        if (!podMap.has(meta.name)) podMap.set(meta.name, { meta: meta, entries: [], icons: icons });
        podMap.get(meta.name).entries.push({ r: r, s: _dskState(r) });
    });

    const pods = [...podMap.values()];
    pods.forEach(p => p.entries.sort((a, b) =>
        (_dskIdleRank(a) - _dskIdleRank(b)) || _dskColl.compare(_dskLabel(a), _dskLabel(b))));
    const names = _dskOrdered(pods.map(p => p.meta.name));
    pods.sort((a, b) => names.indexOf(a.meta.name) - names.indexOf(b.meta.name));
    const columns = tmPref('dashColumns');
    grid.dataset.columns = ['1', '2', '3', '4'].includes(columns) ? columns : 'auto';
    pods.forEach(p => {
        _dskPods.set(p.meta.name, p);
        grid.appendChild(dashBuildPod(p));
    });
}

function _dskChecksOn() {
    return !(window._rhMeta && window._rhMeta.loaded && window._rhMeta.enabled === false);
}

function _dskAgo(at) {
    if (!at) return '';
    const sec = Math.max(0, Math.floor(Date.now() / 1000) - at);
    if (sec < 60)   return t('checked just now');
    if (sec < 3600) return t('checked {floor}m ago', { floor: Math.floor(sec / 60) });
    return t('checked {floor}h ago', { floor: Math.floor(sec / 3600) });
}


function _dskTogglePod(name, force, sev) {
    const entry = _dskPods.get(name);
    const grid  = document.getElementById('dashPodsGrid');
    if (!entry || !grid) return;
    const open = force === true ? true : !_dskOpen.has(name);
    if (open) _dskOpen.add(name); else _dskOpen.delete(name);

    const old = [...grid.children].find(el => el.dataset && el.dataset.pod === name);
    const fresh = dashBuildPod(entry);
    if (old) grid.replaceChild(fresh, old); else grid.appendChild(fresh);

    if (force === true) {
        const sevs = sev === 'down' || sev === 'warn' ? [sev] : ['down', 'warn'];
        const bad = sevs.map(h => fresh.querySelector('[data-health="' + h + '"]')).find(Boolean);
        if (bad) {
            const hits = fresh.querySelectorAll(sevs.map(h => '.dsk-row[data-health="' + h + '"], .dsk-tile[data-health="' + h + '"]').join(', '));
            hits.forEach(el => el.classList.add('dsk-hit'));
            document.addEventListener('pointerdown', () => hits.forEach(el => el.classList.remove('dsk-hit')), { once: true });
            bad.scrollIntoView({ block: 'nearest' });
            bad.focus({ preventScroll: true });
            return;
        }
    }
    const btn = fresh.querySelector('.dsk-more');
    if (btn) btn.focus({ preventScroll: true });
}

function _dashHostsOf(r) {
    const out = [];
    const re = /Host(?:SNI|Regexp)?\(`([^`]+)`\)/g;
    let m;
    while ((m = re.exec(r.liveRule || r.rule || '')) !== null) out.push(m[1]);
    return out;
}

function _dashFilteredRoutes() {
    return _rmAllRoutes.filter(r => {
        if (((_rmConfig.route_overrides || {})[r.id] || {}).hidden) return false;
        if (_dashProto !== 'all' && r.protocol !== _dashProto) return false;
        if (_dashProvider !== 'all' && (r.provider || 'file') !== _dashProvider) return false;
        if (_dashSearch) {
            const ov  = (_rmConfig.route_overrides || {})[r.id] || {};
            const hay = [ov.display_name || '', r.name || '', r.service_name || '', r.target || '']
                .concat(_dashHostsOf(r)).join(' ').toLowerCase();
            if (!hay.includes(_dashSearch)) return false;
        }
        return true;
    });
}

window.dashFilterProvider = function(p) {
    _dashProvider = p;
    document.querySelectorAll('#dashProviderFilters .proto-btn').forEach(b => b.classList.remove('active-http'));
    const btn = document.getElementById('dashpf-' + p);
    if (btn) btn.classList.add('active-http');
    dashRender();
};

window.dashFilterProto = function(proto) {
    _dashProto = proto;
    document.querySelectorAll('#dashProtoFilters .proto-btn').forEach(b => b.classList.remove('active-http'));
    const btn = document.getElementById('dashf-' + proto);
    if (btn) btn.classList.add('active-http');
    dashRender();
};

window.dashApplyFilter = function() {
    const el = document.getElementById('dashSearch');
    const v  = el ? el.value.trim().toLowerCase() : '';
    if (_dashFilterTimer) clearTimeout(_dashFilterTimer);
    _dashFilterTimer = setTimeout(() => {
        _dashFilterTimer = null;
        if (v === _dashSearch) return;
        _dashSearch = v;
        dashRender();
    }, 120);
};

function dashRenderProviderFilters() {
    const container = document.getElementById('dashProviderFilters');
    if (!container) return;
    const providers = [...new Set(_rmAllRoutes.map(r => r.provider || 'file'))].sort();
    if (providers.length <= 1) {
        container.style.setProperty('display', 'none', 'important');
        return;
    }
    container.style.removeProperty('display');
    container.innerHTML = '';
    ['all', ...providers].forEach(p => {
        const btn = document.createElement('button');
        btn.id = 'dashpf-' + p;
        btn.className = 'proto-btn text-xs px-3 py-1.5' + (p === _dashProvider ? ' active-http' : '');
        btn.textContent = p === 'all' ? tc('button', 'All') : p;
        btn.onclick = () => window.dashFilterProvider(p);
        container.appendChild(btn);
    });
}

function _dskEmptyPanel(total) {
    const ic   = document.getElementById('dashEmptyIc');
    const ttl  = document.getElementById('dashEmptyT');
    const note = document.getElementById('dashEmptyNote');
    const acts = document.getElementById('dashEmptyDo');
    if (!ic || !ttl || !note || !acts) return;

    const search   = !!_dashSearch;
    const proto    = _dashProto !== 'all';
    const provider = _dashProvider !== 'all';
    const f = {
        search:   tmHtml(`<code>${_esc(_dashSearch)}</code>`),
        proto:    tmHtml(`<b>${_esc(_dashProto)}</b>`),
        provider: tmHtml(`<b>${_esc(_dashProvider)}</b>`),
    };

    if (total && (search || proto || provider)) {
        ic.className  = 'ph-fill ph-funnel';
        ttl.textContent = t('Nothing matches');
        const miss = search && proto && provider
            ? thn('The search {search}, the {proto} protocol filter and the {provider} provider filter together do not match it.', 'The search {search}, the {proto} protocol filter and the {provider} provider filter together match none of them.', total, f)
            : search && proto ? thn('The search {search} and the {proto} protocol filter together do not match it.', 'The search {search} and the {proto} protocol filter together match none of them.', total, f)
            : search && provider ? thn('The search {search} and the {provider} provider filter together do not match it.', 'The search {search} and the {provider} provider filter together match none of them.', total, f)
            : proto && provider ? thn('The {proto} protocol filter and the {provider} provider filter together do not match it.', 'The {proto} protocol filter and the {provider} provider filter together match none of them.', total, f)
            : search ? thn('The search {search} does not match it.', 'The search {search} matches none of them.', total, f)
            : proto ? thn('The {proto} protocol filter does not match it.', 'The {proto} protocol filter matches none of them.', total, f)
            : thn('The {provider} provider filter does not match it.', 'The {provider} provider filter matches none of them.', total, f);
        note.innerHTML = thn('{n} route is loaded.', '{n} routes are loaded.', total) + ' ' + miss;
        acts.innerHTML = `${_dashSearch ? `<button type="button" class="sig-flag d-blue" data-dsk="act=clear;what=search"><i class="ph-bold ph-x"></i>${th('clear search')}</button>` : ''}<button type="button" class="sig-flag d-blue" data-dsk="act=clear;what=all"><i class="ph-bold ph-arrow-counter-clockwise"></i>${th('reset all filters')}</button>`;
    } else {
        ic.className  = 'ph-fill ph-plus-circle';
        ttl.textContent = t('No routes yet');
        note.innerHTML = th('No routes are managed here and the Traefik API reported none. Add one from the Routes tab, or point traefik-manager at a config file that already has some.');
        acts.innerHTML = '';
    }
}

function dashRender() {
    const pods  = document.getElementById('dashPodsContainer');
    const empty = document.getElementById('dashEmpty');
    const deg   = document.getElementById('dashDegraded');
    if (!pods || !empty) return;
    if (deg) deg.classList.add('hidden');

    const routes = _dashFilteredRoutes();
    if (!routes.length) {
        pods.classList.add('hidden');
        empty.classList.remove('hidden');
        _dskEmptyPanel(_rmAllRoutes.length);
        return;
    }
    empty.classList.add('hidden');
    pods.classList.remove('hidden');
    document.getElementById('dashBlind')?.classList.toggle('hidden', !_rmStatusBlind);
    dashRenderPods(routes);
}

function _dskGo(p) {
    if (p.act === 'info')  { window.rmOpenRouteInfo(p.id); return; }
    if (p.act === 'edit')  { window.rmOpenEditModal(p.id); return; }
    if (p.act === 'unhide') { window.rmUnhideRoute(p.id); return; }
    if (p.act === 'more')  { _dskTogglePod(p.pod, null);   return; }
    if (p.act === 'alarm') { _dskTogglePod(p.pod, true, p.sev); return; }
    if (p.act === 'retry') { _dashDrawn = false; window.refreshDashboardTab(); return; }
    if (p.act === 'clear') {
        if (p.what === 'search' || p.what === 'all') {
            _dashSearch = '';
            if (_dashFilterTimer) { clearTimeout(_dashFilterTimer); _dashFilterTimer = null; }
            const inp = document.getElementById('dashSearch');
            if (inp) inp.value = '';
        }
        if (p.what === 'all') {
            _dashProto    = 'all';
            _dashProvider = 'all';
            document.querySelectorAll('#dashProtoFilters .proto-btn').forEach(b => b.classList.remove('active-http'));
            document.getElementById('dashf-all')?.classList.add('active-http');
            document.querySelectorAll('#dashProviderFilters .proto-btn').forEach(b => b.classList.remove('active-http'));
            document.getElementById('dashpf-all')?.classList.add('active-http');
        }
        dashRender();
    }
}

function _dskBind() {
    if (_dskBound) return;
    _dskBound = true;
    document.addEventListener('click', e => {
        if (!e.target || typeof e.target.closest !== 'function') return;
        const t = e.target.closest('[data-dsk]');
        if (!t || t.hasAttribute('disabled')) return;
        const scopes = ['tab-dashboard', 'rmGroupsModal', 'rmEditModal'];
        if (!scopes.some(id => document.getElementById(id)?.contains(t))) return;
        e.preventDefault();
        e.stopPropagation();
        _dskGo(_dskParse(t.getAttribute('data-dsk')));
    });
}

window.rmOpenRouteInfo = function(routeId) {
    const r = _rmAllRoutes.find(x => x.id === routeId);
    if (r) openRouteDetail(r.name, r.protocol, r);
};

window.refreshDashboardTab = async function() {
    const loading = document.getElementById('dashLoading');
    const pods    = document.getElementById('dashPodsContainer');
    const empty   = document.getElementById('dashEmpty');
    const deg     = document.getElementById('dashDegraded');
    _dskBind();

    if (!_dashDrawn && window.rmHydrate()) {
        _dashDrawn = true;
        dashRenderProviderFilters();
        dashRender();
    }

    if (!_dashDrawn) {
        if (loading) loading.classList.remove('hidden');
        if (pods)  pods.classList.add('hidden');
        if (empty) empty.classList.add('hidden');
        if (deg)   deg.classList.add('hidden');
    }

    const ok = await window.rmEnsureData(false, { services: true });
    if (loading) loading.classList.add('hidden');

    if (!ok) {
        const first = !_dashDrawn;
        _dashDrawn = false;
        if (pods)  pods.classList.add('hidden');
        if (empty) empty.classList.add('hidden');
        if (deg)   deg.classList.remove('hidden');
        if (first) showToast(t('Could not load dashboard data.'), 'error');
        return;
    }
    if (typeof window._rhLoad === 'function') await window._rhLoad(_rmServerId());
    _dashDrawn = true;
    dashRenderProviderFilters();
    dashRender();
};

window.rmInvalidateGroups = function() {
    if (document.getElementById('tab-dashboard')?.classList.contains('active')) dashRender();
};

window.rmInvalidateDashboard = function() {
    _dashDrawn = false;
};

})();
