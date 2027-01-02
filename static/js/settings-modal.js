function _backupFetch(path, opts) {
    if (typeof agentFetch === 'function') return agentFetch(path, opts);
    return fetch(path, opts);
}

async function createAndLoadStaticBackup() {
    if (typeof _activeAgent !== 'undefined' && _activeAgent) {
        try {
            const res  = await _backupFetch('/api/backups', { method: 'POST' });
            if (!res.ok) { showToast(await _errText(res, t('Backup failed')), 'error'); return; }
            const data = await res.json();
            if (data.ok) { showToast(t('Backup created on {name}', { name: _activeAgent.name }), 'success'); loadBackups(); }
            else showToast(data.error || data.message || t('Backup failed'), 'error');
        } catch(e) { showToast(_netErrText(e, t('Backup failed')), 'error'); }
        return;
    }
    const btn = document.querySelector('[onclick="createAndLoadStaticBackup()"]');
    if (btn) { btn.disabled = true; btn.innerHTML = `<i class="ph-light ph-spinner-gap animate-spin"></i> ${thc('label', 'Creating…')}`; }
    try {
        const res  = await fetch('/api/static/backup/create', { method: 'POST', headers: _csrfHeaders() });
        if (!res.ok) { showToast(await _errText(res, t('Backup failed')), 'error'); return; }
        const data = await res.json();
        if (data.success) {
            showToast(t('Static config backup created'), 'success');
            loadBackups();
        } else {
            showToast(t('Backup failed: {error}', { error: data.error || data.message || t('the server did not say why') }), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Backup failed')), 'error'); }
    finally {
        if (btn) { btn.disabled = false; btn.innerHTML = `<i class="ph-bold ph-plus"></i> ${th('Create Backup')}`; }
    }
}

function switchBackupTab(id, btn) {
    const isAgent = typeof _activeAgent !== 'undefined' && !!_activeAgent;
    const chip = document.getElementById('backupRemoteChip');
    if (chip) { chip.textContent = isAgent ? _activeAgent.name : ''; chip.style.display = isAgent ? '' : 'none'; }
    document.querySelectorAll('#mpanel-backups .auth-sub-tab').forEach(b => b.classList.remove('active'));
    document.querySelectorAll('#mpanel-backups .auth-sub-panel').forEach(p => p.style.display = 'none');
    const activeTabBtn = btn || document.getElementById('backup-tab-' + id);
    if (activeTabBtn) activeTabBtn.classList.add('active');
    const panel = document.getElementById('backup-sub-' + id);
    if (panel) panel.style.display = 'flex';
    if (id === 'git') loadGitTab();
}

let _gitBackupEnabled  = false;
let _gitAutoPushEnabled = true;

function toggleGitBackupEnabled() {
    _gitBackupEnabled = !_gitBackupEnabled;
    const el = document.getElementById('toggle-git-backup');
    if (el) el.classList.toggle('on', _gitBackupEnabled);
}

function toggleGitAutoPush() {
    _gitAutoPushEnabled = !_gitAutoPushEnabled;
    const el = document.getElementById('toggle-git-autopush');
    if (el) el.classList.toggle('on', _gitAutoPushEnabled);
}

function _gitFetch(path, opts) {
    const isAgent = typeof _activeAgent !== 'undefined' && !!_activeAgent;
    if (isAgent && _activeAgent.git_host_backup) {
        const sep = path.includes('?') ? '&' : '?';
        return fetch(path + sep + 'agent_id=' + encodeURIComponent(_activeAgent.id), opts);
    }
    return _backupFetch(path, opts);
}

let _gitHostAgentOn = false;

function toggleGitHostAgent() {
    _gitHostAgentOn = !_gitHostAgentOn;
    const tog = document.getElementById('toggle-git-host-agent');
    if (tog) tog.classList.toggle('on', _gitHostAgentOn);
}

async function saveGitHostAgent() {
    const agent = _activeAgent;
    if (!agent) return;
    const on = _gitHostAgentOn;
    const branch = (document.getElementById('gitHostAgentBranch')?.value || '').trim();
    try {
        const res  = await fetch('/api/agents/' + agent.id, {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify({ git_host_backup: on, git_host_branch: branch }),
        });
        if (!res.ok) { showToast(await _errText(res, t('Save failed')), 'error'); return; }
        const data = await res.json();
        if (data.error) { showToast(data.error, 'error'); return; }
        agent.git_host_backup = on;
        agent.git_host_branch = branch;
        if (agent !== _activeAgent) return;
        showToast(t('Git settings saved'), 'success');
        loadGitTab();
    } catch (e) {
        showToast(_netErrText(e, t('Save failed')), 'error');
    }
}

async function loadGitTab() {
    const isAgent = typeof _activeAgent !== 'undefined' && !!_activeAgent;
    const configForm    = document.getElementById('gitConfigForm');
    const saveBtn       = document.getElementById('gitSaveSettingsBtn');
    const resetBtn      = document.getElementById('gitResetBtn');
    const envNote       = document.getElementById('gitEnvNote');
    const hostForm      = document.getElementById('gitHostAgentForm');
    const testBtn       = document.getElementById('gitTestBtn');
    if (configForm) configForm.style.display = isAgent ? 'none' : 'flex';
    if (saveBtn)    saveBtn.style.display    = isAgent ? 'none' : '';
    if (resetBtn)   resetBtn.style.display   = isAgent ? 'none' : '';
    if (testBtn)    testBtn.style.display    = isAgent ? 'none' : '';
    if (envNote)    envNote.style.display    = isAgent ? '' : 'none';
    if (hostForm)   hostForm.style.display   = isAgent ? 'flex' : 'none';
    if (isAgent) {
        _gitHostAgentOn = !!_activeAgent.git_host_backup;
        const tog = document.getElementById('toggle-git-host-agent');
        if (tog) tog.classList.toggle('on', _gitHostAgentOn);
        const br = document.getElementById('gitHostAgentBranch');
        if (br) br.value = _activeAgent.git_host_branch || (_activeAgent.name || '').toLowerCase().replace(/[^\w.-]+/g, '-').replace(/^-+|-+$/g, '');
    }
    if (!isAgent) {
        try {
            const res  = await fetch('/api/settings');
            const data = await res.json();
            _gitBackupEnabled  = bool(data.git_backup_enabled);
            _gitAutoPushEnabled = bool(data.git_backup_auto_push !== false);
            const tog1 = document.getElementById('toggle-git-backup');
            const tog2 = document.getElementById('toggle-git-autopush');
            if (tog1) tog1.classList.toggle('on', _gitBackupEnabled);
            if (tog2) tog2.classList.toggle('on', _gitAutoPushEnabled);
            _setVal('gitBackupRepo',      data.git_backup_repo || '');
            _setVal('gitBackupBranch',    data.git_backup_branch || 'main');
            _setVal('gitBackupUsername',  data.git_backup_username || '');
            _setVal('gitBackupCommitMsg', data.git_backup_commit_message || 'traefik-manager: {action} at {timestamp}');
            const tokenSet = document.getElementById('gitTokenSet');
            if (tokenSet) tokenSet.style.display = data.git_backup_token_set ? '' : 'none';
        } catch(e) {}
    }
    loadGitStatus();
    loadGitCommits();
}

async function loadGitStatus() {
    try {
        const res  = await _gitFetch('/api/backup/git/status');
        const data = await res.json();
        const line = document.getElementById('gitStatusLine');
        if (!line) return;
        if (data.last_sha) {
            line.style.display = '';
            line.innerHTML = `<i class="ph-bold ph-check-circle" style="color:var(--green)"></i> ${th('Last push: {span} · {last_push}', { span: tmHtml(`<span class="font-mono">${_esc(data.last_sha)}</span>`), last_push: data.last_push || '' })}`;
        } else {
            line.style.display = 'none';
        }
    } catch(e) {}
}

async function loadGitCommits() {
    const list = document.getElementById('gitCommitsList');
    if (!list) return;
    list.innerHTML = `<div class="text-center py-4" style="color:var(--muted)"><i class="ph-light ph-spinner-gap animate-spin text-xl block mb-1"></i></div>`;
    const server = _serverNow();
    try {
        const res     = await _gitFetch('/api/backup/git/commits');
        if (!res.ok) {
            list.innerHTML = `<p class="text-xs" style="color:var(--red)">${_esc(await _errText(res, t('Failed to load commits')))}</p>`;
            return;
        }
        const commits = await res.json();
        if (server !== _serverNow()) return;
        if (!commits.length) {
            list.innerHTML = `<div class="text-center py-6" style="color:var(--muted)"><i class="ph-light ph-git-commit text-3xl block mb-2 opacity-30"></i><p class="text-xs">${th('No commits yet')}</p></div>`;
            return;
        }
        list.innerHTML = commits.map(c => `
            <div class="sc-set">
                <div class="sc-set-l">
                    <div class="flex items-center gap-1.5">
                        <span class="font-mono text-xs px-1.5 py-0.5 rounded" style="background:var(--input-bg);color:var(--muted);flex-shrink:0;">${_esc(c.sha_short)}</span>
                        <span class="sc-set-n truncate">${_esc(c.message)}</span>
                    </div>
                    <div class="sc-set-d">${_esc(c.timestamp)}</div>
                </div>
                <div class="sc-set-v">
                    <button onclick="gitViewDiff(${_jsArg(c.sha)})" class="btn-secondary text-xs py-1 px-2" title="${th('View diff')}">
                        <i class="ph-bold ph-code text-xs"></i>
                    </button>
                    <button onclick="gitRestoreCommit(${_jsArg(c.sha)}, ${_jsArg(c.sha_short)})" class="btn-secondary text-xs py-1 px-2.5">
                        <i class="ph-bold ph-arrow-counter-clockwise text-xs"></i> ${thc('button', 'Restore')}
                    </button>
                </div>
            </div>`).join('');
    } catch(e) {
        list.innerHTML = `<p class="text-xs" style="color:var(--red)">${_esc(_netErrText(e, t('Failed to load commits')))}</p>`;
    }
}

async function saveGitBackupSettings() {
    const btn = document.querySelector('[onclick="saveGitBackupSettings()"]');
    if (btn) { btn.disabled = true; btn.innerHTML = `<i class="ph-light ph-spinner-gap animate-spin"></i> ${thc('label', 'Saving…')}`; }
    try {
        const settings = await (await fetch('/api/settings')).json();
        const token    = document.getElementById('gitBackupToken')?.value || '';
        const payload  = {
            ...settings,
            git_backup_enabled:        _gitBackupEnabled,
            git_backup_repo:           document.getElementById('gitBackupRepo')?.value.trim() || '',
            git_backup_branch:         document.getElementById('gitBackupBranch')?.value.trim() || 'main',
            git_backup_username:       document.getElementById('gitBackupUsername')?.value.trim() || '',
            git_backup_commit_message: document.getElementById('gitBackupCommitMsg')?.value.trim() || 'traefik-manager: {action} at {timestamp}',
            git_backup_auto_push:      _gitAutoPushEnabled,
        };
        if (token) payload.git_backup_token = token;
        const res  = await fetch('/api/settings', { method: 'POST', headers: { 'Content-Type': 'application/json', ..._csrfHeaders() }, body: JSON.stringify(payload) });
        if (!res.ok) { showToast(await _errText(res, t('Save failed')), 'error'); return; }
        const data = await res.json();
        if (data.success) {
            showToast(t('Git settings saved'), 'success');
            document.getElementById('gitBackupToken').value = '';
            const tokenSet = document.getElementById('gitTokenSet');
            if (tokenSet && token) tokenSet.style.display = '';
        } else {
            showToast(t('Save failed: {error}', { error: data.error || data.message || t('the server did not say why') }), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Save failed')), 'error'); }
    finally {
        if (btn) { btn.disabled = false; btn.innerHTML = `<i class="ph-bold ph-floppy-disk"></i> ${th('Save Git Settings')}`; }
    }
}

async function gitTestConnection() {
    const btn = document.getElementById('gitTestBtn');
    if (btn) { btn.disabled = true; btn.innerHTML = `<i class="ph-light ph-spinner-gap animate-spin text-xs"></i> ${thc('label', 'Testing…')}`; }
    try {
        const isAgent = typeof _activeAgent !== 'undefined' && !!_activeAgent;
        const payload = isAgent ? {} : {
            repo_url: document.getElementById('gitBackupRepo')?.value.trim() || '',
            username: document.getElementById('gitBackupUsername')?.value.trim() || '',
        };
        const token = !isAgent && document.getElementById('gitBackupToken')?.value || '';
        if (token) payload.token = token;
        const res  = await _backupFetch('/api/backup/git/test', { method: 'POST', headers: { 'Content-Type': 'application/json', ..._csrfHeaders() }, body: JSON.stringify(payload) });
        if (!res.ok) { showToast(await _errText(res, t('Connection test failed')), 'error'); return; }
        const data = await res.json();
        if (data.ok) {
            showToast(t('Connection successful'), 'success');
        } else {
            showToast(t('Connection failed: {error}', { error: data.error || data.message || t('Could not reach repository') }), 'error');
        }
    } catch(e) {
        showToast(_netErrText(e, t('Connection test failed')), 'error');
    }
    finally {
        if (btn) { btn.disabled = false; btn.innerHTML = `<i class="ph-bold ph-plugs-connected text-xs"></i> ${thc('label', 'Test')}`; }
    }
}

function _gitByAgent() {
    return typeof _activeAgent !== 'undefined' && !!_activeAgent && !_activeAgent.git_host_backup;
}

function _gitLeftOut(data, restored) {
    const missed = Array.isArray(data.unreadable) ? data.unreadable.map(u => u.error || u.name) : [];
    const names  = Array.isArray(data.skipped) ? data.skipped : [];
    if (restored && _gitByAgent() && names.length) {
        return [t('These files were not restored, because the agent does not have them or they are empty: {files}', { files: names.join(', ') })];
    }
    return (data.warning ? String(data.warning).split('\n') : []).concat(missed);
}

async function gitPushNow() {
    const btn = document.getElementById('gitPushBtn');
    if (btn) { btn.disabled = true; btn.innerHTML = `<i class="ph-light ph-spinner-gap animate-spin text-xs"></i> ${thc('label', 'Pushing…')}`; }
    const msgEl   = document.getElementById('gitCommitMessage');
    const message = msgEl ? msgEl.value.trim() : '';
    try {
        const res  = await _gitFetch('/api/backup/git/push', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify({ message }),
        });
        if (!res.ok) { showToast(await _errText(res, t('Push failed')), 'error'); return; }
        const data = await res.json();
        if (data.ok) {
            const left = _gitLeftOut(data, false);
            showToast(t('Pushed successfully'), 'success');
            if (left.length) _notice(t('Git backup'), t('Pushed, but some files were left out.'), left);
            if (msgEl) msgEl.value = '';
            loadGitStatus();
            loadGitCommits();
        } else {
            showToast(t('Push failed: {error}', { error: data.error || data.message || t('the server did not say why') }), 'error');
        }
        if (typeof fetchNotifications === 'function') fetchNotifications();
    } catch(e) {
        showToast(_netErrText(e, t('Push failed')), 'error');
    }
    finally {
        if (btn) { btn.disabled = false; btn.innerHTML = `<i class="ph-bold ph-cloud-arrow-up text-xs"></i> ${th('Push Now')}`; }
    }
}

async function gitResetRepo() {
    if (!await _confirm(t('This will delete the local git repository clone. TM will re-initialize it on the next push.\n\nThis does NOT affect your remote repository or any commits.'), t('Reset Git Repository'), tc('button', 'Reset'))) return;
    const btn = document.getElementById('gitResetBtn');
    if (btn) { btn.disabled = true; }
    try {
        const res  = await _gitFetch('/api/backup/git/repo', { method: 'DELETE', headers: _csrfHeaders() });
        if (!res.ok) { showToast(await _errText(res, t('Reset failed')), 'error'); return; }
        const data = await res.json();
        if (data.ok) {
            showToast(t('Repository reset - push again to re-initialize'), 'success');
            loadGitStatus();
            loadGitCommits();
            if (typeof fetchNotifications === 'function') fetchNotifications();
        } else {
            showToast(t('Reset failed: {error}', { error: data.error || data.message || t('the server did not say why') }), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Reset failed')), 'error'); }
    finally {
        if (btn) { btn.disabled = false; }
    }
}

async function gitRestoreCommit(sha, shaShort) {
    if (!await _confirm(t('Restore every config file from commit {shaShort}? Local backups are created first.', { shaShort }),
                        t('Git Restore'), tc('button', 'Restore'), 'RESTORE')) return;
    try {
        const res  = await _gitFetch(`/api/backup/git/restore/${sha}`, { method: 'POST', headers: _csrfHeaders() });
        if (!res.ok) { showToast(await _errText(res, t('Restore failed')), 'error'); return; }
        const data = await res.json();
        if (data.ok) {
            const left = _gitLeftOut(data, true);
            showToast(t('Restored successfully'), 'success');
            closeSettingsModal();
            if (left.length) await _notice(t('Git Restore'), t('Restored, but check these files.'), left);
            setTimeout(() => location.reload(), left.length ? 0 : 1500);
        } else {
            showToast(t('Restore failed: {error}', { error: data.error || data.message || t('the server did not say why') }), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Restore failed')), 'error'); }
}

async function gitViewDiff(sha) {
    try {
        const res  = await _gitFetch(`/api/backup/git/commit/${sha}/diff`);
        if (!res.ok) { showToast(await _errText(res, t('Failed to load diff')), 'error'); return; }
        const data = await res.json();
        if (data.error) { showToast(t('Diff error: {error}', { error: data.error }), 'error'); return; }
        if (!data.files || !data.files.length) { showToast(t('No changes in this commit'), 'info'); return; }
        if (typeof openGitDiffPopout === 'function') openGitDiffPopout(sha, data.files);
    } catch(e) { showToast(_netErrText(e, t('Failed to load diff')), 'error'); }
}

function bool(v) { return v === true || v === 1 || v === 'true'; }
function _setVal(id, val) { const el = document.getElementById(id); if (el) el.value = val; }

function hideStaticDangerWarn() {
    localStorage.setItem('staticWarnHidden', '1');
    const warn = document.getElementById('staticDangerWarn');
    if (warn) warn.style.display = 'none';
}

function switchAuthTab(id, btn) {
    document.querySelectorAll('#mpanel-auth .auth-sub-tab').forEach(b => b.classList.remove('active'));
    document.querySelectorAll('#mpanel-auth .auth-sub-panel').forEach(p => p.style.display = 'none');
    if (btn) btn.classList.add('active');
    const panel = document.getElementById('auth-sub-' + id);
    if (panel) panel.style.display = 'flex';
}

function switchUiTab(id, btn) {
    document.querySelectorAll('#mpanel-ui .auth-sub-tab').forEach(b => b.classList.remove('active'));
    document.querySelectorAll('#mpanel-ui .auth-sub-panel').forEach(p => p.style.display = 'none');
    if (btn) btn.classList.add('active');
    const panel = document.getElementById('ui-sub-' + id);
    if (panel) panel.style.display = 'flex';
    _markSettingsChild('ui', id);
}

function switchSystemTab(id, btn) {
    document.querySelectorAll('#mpanel-system .auth-sub-tab').forEach(b => b.classList.remove('active'));
    document.querySelectorAll('#mpanel-system .auth-sub-panel').forEach(p => p.style.display = 'none');
    if (btn) btn.classList.add('active');
    const panel = document.getElementById('system-sub-' + id);
    if (panel) panel.style.display = 'flex';
}

const AGENT_HIDDEN_MOBILE_ROWS = [
    "switchSettingsPanel('auth')",
    "openSettingsChild('auth'",
    "switchSettingsPanel('connection')",
    "switchSettingsPanel('notifications')",
    "openSettingsChild('system', 'crowdsec')",
];

function _updateMobileRowsForAgent(active) {
    document.querySelectorAll('#settingsMobileRoot .settings-mobile-row').forEach(btn => {
        const target = btn.getAttribute('onclick') || '';
        if (AGENT_HIDDEN_MOBILE_ROWS.some(p => target.includes(p))) {
            btn.style.display = active ? 'none' : '';
        }
    });
}

function _settleSettingsLayout() {
    const modal = document.getElementById('settingsModal');
    if (!modal || modal.style.display === 'none') return;
    ['settingsMobileRoot', 'settingsPanelWrapper'].forEach(id => {
        const el = document.getElementById(id);
        if (el) el.scrollTop = 0;
    });
    document.querySelectorAll('#settingsPanelWrapper .modal-panel').forEach(el => {
        el.scrollTop = 0;
    });
}

function _applySettingsBreakpoint() {
    const modal = document.getElementById('settingsModal');
    if (!modal || modal.style.display !== 'flex') return;
    const wrapper = document.getElementById('settingsPanelWrapper');
    const root = document.getElementById('settingsMobileRoot');
    if (!wrapper || !root) return;
    const narrow = window.innerWidth < 640;
    const onRoot = root.style.display === 'flex';
    const back = document.getElementById('settingsMobileBack');
    if (!narrow && onRoot) {
        root.style.display = 'none';
        wrapper.style.display = 'flex';
        if (back) back.style.display = 'none';
    } else if (narrow && !onRoot && wrapper.style.display !== 'flex') {
        root.style.display = 'flex';
        if (back) back.style.display = 'none';
    }
    _settleSettingsLayout();
}

window.addEventListener('resize', _applySettingsBreakpoint);
window.addEventListener('orientationchange', () => setTimeout(_applySettingsBreakpoint, 150));

function _updateSettingsSidebarForAgent(active) {
    _updateMobileRowsForAgent(active);
    const localOnly = ['auth', 'connection', 'notifications'];
    localOnly.forEach(id => {
        const btn = document.getElementById('msb-' + id);
        if (btn) btn.style.display = active ? 'none' : '';
        const mob = document.getElementById('msb-' + id + '-mobile');
        if (mob) mob.style.display = active ? 'none' : '';
    });
    const keysBtn = document.getElementById('msb-agent-keys');
    if (keysBtn) keysBtn.style.display = active ? '' : 'none';
    const keysMob = document.getElementById('msb-agent-keys-mobile');
    if (keysMob) keysMob.style.display = active ? '' : 'none';
    const csChild = document.getElementById('msc-system-crowdsec');
    if (csChild) csChild.style.display = active ? 'none' : '';
    const csTab = document.getElementById('system-tab-crowdsec');
    if (csTab) {
        csTab.style.display = active ? 'none' : '';
        if (active && csTab.classList.contains('active')) {
            const firstTab = document.querySelector('#mpanel-system .auth-sub-tab:not([style*="display: none"])');
            if (firstTab) firstTab.click();
        }
    }
}

async function _loadAboutAgentInfo() {
    const row = document.getElementById('sm-agent-version-row');
    if (!row) return;
    if (!_activeAgent) { row.classList.add('hidden'); return; }
    document.getElementById('agentVersionName').textContent = _activeAgent.name;
    document.getElementById('agentVersionCurrent').textContent = '-';
    document.getElementById('agentVersionHint').classList.add('hidden');
    row.classList.remove('hidden');
    row.style.removeProperty('display');
    try {
        const d = await fetch('/api/agents/' + _activeAgent.id + '/health').then(r => r.json());
        const cur = (d.version || '').replace(/^v/, '');
        if (!cur) return;
        document.getElementById('agentVersionCurrent').textContent = t('v{cur}', { cur });
        const latest = (document.getElementById('mgrUpdateLatestVer').textContent || '').replace(/^v/, '');
        if (latest && latest !== '-' && compareVersions(latest, cur) > 0) {
            const hint = document.getElementById('agentVersionHint');
            hint.textContent = t('v{latest} available', { latest });
            hint.classList.remove('hidden');
        }
    } catch (e) {}
}

const SETTINGS_CHILDREN = {
    ui:      { first: 'general',     switch: (k) => switchUiTab(k, document.getElementById('ui-tab-' + k)) },
    system:  { first: 'tabs',        switch: (k) => switchSystemTab(k) },
    auth:    { first: 'password',    switch: (k) => switchAuthTab(k) },
    backups: { first: 'routes',      switch: (k) => switchBackupTab(k) },
    static:  { first: 'entrypoints', switch: (k) => switchStaticSettingsSection(k) },
};

function openSettingsChild(parent, child) {
    switchSettingsPanel(parent);
    const spec = SETTINGS_CHILDREN[parent];
    if (spec) spec.switch(child);
    _markSettingsChild(parent, child);
    if (window.innerWidth < 640) {
        document.getElementById('settingsMobileRoot').style.display = 'none';
        document.getElementById('settingsPanelWrapper').style.display = 'flex';
        document.getElementById('settingsMobileBack').style.display = 'flex';
    }
}

function _markSettingsChild(parent, child) {
    Object.keys(SETTINGS_CHILDREN).forEach(p => {
        document.querySelectorAll('#mss-' + p + ' .modal-sidebar-btn').forEach(b => b.classList.remove('active'));
    });
    const btn = document.getElementById('msc-' + parent + '-' + child);
    if (btn) btn.classList.add('active');
}

function _syncSettingsSubmenu(id) {
    Object.keys(SETTINGS_CHILDREN).forEach(p => {
        const sub = document.getElementById('mss-' + p);
        if (sub) sub.classList.toggle('open', p === id);
    });
    const spec = SETTINGS_CHILDREN[id];
    if (!spec) return;
    const already = document.querySelector('#mss-' + id + ' .modal-sidebar-btn.active');
    if (!already) _markSettingsChild(id, spec.first);
}

function switchSettingsPanel(id, btn) {
    setTimeout(() => {
        if (typeof filterSettings === 'function') filterSettings();
        if (id === 'static') {
            if (typeof applyStaticPlacement === 'function' && typeof getStaticPlacement === 'function') {
                applyStaticPlacement(getStaticPlacement());
            }
            if (typeof openStaticTab === 'function') openStaticTab();
            if (typeof _applyStaticWarnState === 'function') _applyStaticWarnState();
        }
    }, 0);
    document.querySelectorAll('.modal-sidebar-btn').forEach(b => b.classList.remove('active'));
    document.querySelectorAll('.modal-panel').forEach(p => p.classList.remove('active'));
    const activeBtn = btn || document.getElementById('msb-' + id);
    if (activeBtn) activeBtn.classList.add('active');
    document.getElementById('mpanel-' + id).classList.add('active');
    _syncSettingsSubmenu(id);
    if (id === 'about') _loadAboutAgentInfo();
    if (id === 'notifications') { loadChannelsList(); renderBrowserNotifs(); }
    if (window.innerWidth < 640) {
        const titles = {connection:tc('button', 'Connection'),routes:t('Route Monitoring'),system:t('System Monitoring'),auth:tc('button', 'Authentication'),backups:tc('button', 'Backups'),ui:tc('button', 'Interface'),notifications:tc('button', 'Notifications'),about:tc('button', 'About'),'agent-keys':t('API Keys'),static:t('Static Config')};
        document.getElementById('settingsModalTitle').textContent = titles[id] || tc('label', 'Settings');
        document.getElementById('settingsGearIcon').style.display = 'none';
        document.getElementById('settingsMobileRoot').style.display = 'none';
        document.getElementById('settingsPanelWrapper').style.display = 'flex';
        document.getElementById('settingsMobileBack').style.display = 'flex';
    }
}

function settingsMobileBack() {
    document.getElementById('settingsMobileRoot').style.display = 'flex';
    document.getElementById('settingsPanelWrapper').style.display = 'none';
    document.getElementById('settingsMobileBack').style.display = 'none';
    document.getElementById('settingsGearIcon').style.display = '';
    document.getElementById('settingsModalTitle').textContent = tc('label', 'Settings');
}

async function openSettingsModal(panel) {
    closeOtherPanels('settingsModal');
    document.documentElement.classList.add('tm-settings-open');
    document.getElementById('settingsSavedNotice').classList.add('hidden');
    document.getElementById('apiTestResult').textContent = '';

    ['pwCurrent','pwNew','pwConfirm'].forEach(id => { const el = document.getElementById(id); if(el) el.value = ''; });
    const msg = document.getElementById('pwChangeMsg');
    if (msg) { msg.classList.add('hidden'); msg.textContent = ''; }
    const apikeyDisplay = document.getElementById('apikeyDisplay');
    if (apikeyDisplay) apikeyDisplay.classList.add('hidden');
    const apikeyValue = document.getElementById('apikeyValue');
    if (apikeyValue) apikeyValue.value = '';

    document.getElementById('settingsModal').style.display = 'flex';
    document.body.style.overflow = 'hidden';
    _updateSettingsSidebarForAgent(!!_activeAgent);
    requestAnimationFrame(_settleSettingsLayout);

    if (window.innerWidth < 640 && !panel) {
        document.getElementById('settingsMobileRoot').style.display = 'flex';
        document.getElementById('settingsPanelWrapper').style.display = 'none';
        document.getElementById('settingsMobileBack').style.display = 'none';
        document.getElementById('settingsGearIcon').style.display = '';
        document.getElementById('settingsModalTitle').textContent = tc('label', 'Settings');
    } else {
        document.getElementById('settingsMobileRoot').style.display = 'none';
        document.getElementById('settingsPanelWrapper').style.display = 'flex';
        if (panel) switchSettingsPanel(panel);
    }

    try {
        const res  = await fetch('/api/settings');
        const data = await res.json();
        document.getElementById('settingsDomains').value          = (data.domains || []).join(', ');
        _rememberConnectionSaved({ domains: data.domains || [], resolver: data.cert_resolver || '', apiUrl: data.traefik_api_url || '', apiUser: data.traefik_api_user || '' });
        syncThemeButtons(data.default_theme || 'dark');
        document.getElementById('settingsCertResolver').value     = data.cert_resolver || '';
        document.getElementById('settingsApiUrl').value           = data.traefik_api_url || '';
        document.getElementById('settingsApiUser').value          = data.traefik_api_user || '';
        document.getElementById('settingsApiPassword').value      = '';
        _setConnectionSaveState('clean');
        const apiPwHint = document.getElementById('apiPasswordSetHint');
        if (apiPwHint) apiPwHint.classList.toggle('hidden', !data.traefik_api_password_set);
        document.getElementById('settingsAcmeJsonPath').value     = data.acme_json_path || '';
        document.getElementById('settingsAccessLogPath').value    = data.access_log_path || '';
        document.getElementById('settingsStaticConfigPath').value = data.static_config_path || '';
        document.getElementById('settingsCrowdSecUrl').value      = data.crowdsec_lapi_url || '';
        document.getElementById('settingsCrowdSecAlertLimit').value = data.crowdsec_alert_limit || '';
        window._tmAlertLimit = data.crowdsec_alert_limit || '';
        _routeCheckState = data.route_check_enabled !== false;
        document.getElementById('toggle-route-check')?.classList.toggle('on', _routeCheckState);
        const rcSel = document.getElementById('routeCheckInterval');
        if (rcSel) rcSel.value = String(data.route_check_interval || 300);
        _lgStepsFill(data.log_line_steps);
        const csKeyHint = document.getElementById('crowdsecKeySetHint');
        if (csKeyHint) csKeyHint.classList.toggle('hidden', !data.crowdsec_api_key_set);
        const csMidEl = document.getElementById('settingsCrowdSecMachineId');
        if (csMidEl) csMidEl.value = data.crowdsec_machine_id || '';
        const csMachineHint = document.getElementById('crowdsecMachineSetHint');
        if (csMachineHint) csMachineHint.classList.toggle('hidden', !data.crowdsec_machine_password_set);
        const csCcEl = document.getElementById('settingsCrowdSecClientCert');
        if (csCcEl) csCcEl.value = data.crowdsec_client_cert || '';
        const csCkEl = document.getElementById('settingsCrowdSecClientKey');
        if (csCkEl) csCkEl.value = data.crowdsec_client_key || '';
        const csCaEl = document.getElementById('settingsCrowdSecCaCert');
        if (csCaEl) csCaEl.value = data.crowdsec_ca_cert || '';
        _legacyWebhook.url      = data.webhook_url || '';
        _legacyWebhook.type     = data.webhook_type || 'discord';
        _legacyWebhook.username = data.webhook_username || '';

        if (data.visible_tabs) {
            _localTabsCache = data.visible_tabs;
            if (!_activeAgent) _visibleTabsCache = data.visible_tabs;
        }
        loadTabTogglesIntoModal();
        loadUiTogglesIntoModal();
        _applyTraefikBadgeVisibility();
        _applyTmBadgeVisibility();
        _applyDocsLinkVisibility();
        _applyApiLinkVisibility();
        loadOtpStatus();
        loadApiKeyStatus();
        loadOidcStatus();
        loadSelfRoute();

        const authSection   = document.getElementById('authSection');
        const toggleBtn     = document.getElementById('authToggleBtn');
        const stateLabel    = document.getElementById('authStateLabel');
        const toggleLabel   = document.getElementById('authToggleLabel');
        const envForcedNote = document.getElementById('authEnvForcedNote');
        const changePwForm  = document.getElementById('changePwForm');

        if (data.has_password !== undefined) {
            document.getElementById('authHiddenMsg') && (document.getElementById('authHiddenMsg').classList.add('hidden'));
            const isOn = data.auth_enabled;
            stateLabel.textContent  = isOn ? tc('label', 'enabled') : tc('label', 'disabled');
            stateLabel.dataset.state = isOn ? 'on' : 'off';
            stateLabel.style.color  = isOn ? 'var(--green)' : 'var(--muted)';
            if (!data.auth_env_forced && toggleBtn) {
                toggleBtn.classList.remove('hidden');
                toggleLabel.textContent = isOn ? tc('label', 'Disable') : tc('label', 'Enable');
            } else {
                envForcedNote.classList.remove('hidden');
            }
            if (changePwForm) changePwForm.style.display = isOn ? '' : 'none';
        }
        _paintAuthState(data.no_auth, data.auth_external_ack);
    } catch(e) {
        console.error('Could not load settings', e);
    }
    const target = panel || 'ui';
    const rootWasOpen = document.getElementById('settingsMobileRoot').style.display === 'flex';
    switchSettingsPanel(target);
    if (rootWasOpen && !panel) _showSettingsMobileRoot();
    if (target === 'backups') loadBackups();
}

function _showSettingsMobileRoot() {
    document.getElementById('settingsMobileRoot').style.display = 'flex';
    document.getElementById('settingsPanelWrapper').style.display = 'none';
    document.getElementById('settingsMobileBack').style.display = 'none';
    document.getElementById('settingsGearIcon').style.display = '';
    document.getElementById('settingsModalTitle').textContent = tc('label', 'Settings');
}

function closeSettingsModal() {
    document.documentElement.classList.remove('tm-settings-open');
    document.getElementById('settingsModal').style.display = 'none';
    document.body.style.overflow = '';
}

async function changePassword() {
    const current = document.getElementById('pwCurrent').value;
    const newPw   = document.getElementById('pwNew').value;
    const confirm = document.getElementById('pwConfirm').value;
    const msg     = document.getElementById('pwChangeMsg');

    const show = (text, ok) => {
        msg.textContent  = text;
        msg.style.background = ok ? 'rgba(63,185,80,0.1)' : 'rgba(248,81,73,0.1)';
        msg.style.border     = ok ? '1px solid rgba(63,185,80,0.3)' : '1px solid rgba(248,81,73,0.3)';
        msg.style.color      = ok ? 'var(--green)' : 'var(--red)';
        msg.classList.remove('hidden');
    };

    if (!current || !newPw || !confirm) return show(t('Please fill in all fields.'), false);
    const pwErr = _passwordError(newPw, true);
    if (pwErr)                         return show(pwErr, false);
    if (newPw !== confirm)             return show(t('Passwords do not match.'), false);

    try {
        const res  = await fetch('/api/auth/change-password', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': _csrfHeaders()['X-CSRF-Token'] },
            body: JSON.stringify({ current_password: current, new_password: newPw, confirm_password: confirm })
        });
        if (!res.ok) return show(await _errText(res, t('Failed to update password')), false);
        const data = await res.json();
        if (data.success) {
            show(t('Password updated. Every other session was signed out.'), true);
            ['pwCurrent','pwNew','pwConfirm'].forEach(id => document.getElementById(id).value = '');
        } else {
            show(data.error || data.message || t('Failed to update password.'), false);
        }
    } catch(e) {
        show(_netErrText(e, t('Request failed')), false);
    }
}

async function revokeOtherSessions() {
    if (!await _confirm(t('Sign out every other browser session? This one stays signed in, and API keys keep working.'),
                        t('Sign Out Other Sessions'), t('Sign out'))) return;
    try {
        const res = await fetch('/api/auth/sessions/revoke', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
        });
        if (!res.ok) { showToast(await _errText(res, t('Could not sign out other sessions')), 'error'); return; }
        showToast(t('Every other session was signed out'), 'success');
    } catch (e) {
        showToast(_netErrText(e, t('Could not sign out other sessions')), 'error');
    }
}

function _paintAuthState(noAuth, ack) {
    const warn = document.getElementById('noAuthWarning');
    const note = document.getElementById('authDelegatedNote');
    if (warn) warn.style.display = (noAuth && !ack) ? '' : 'none';
    if (note) note.style.display = (noAuth && ack) ? '' : 'none';
    _paintSettingsVerdict(noAuth && !ack);
}

function _paintSettingsVerdict(noAuth) {
    const el = document.getElementById('settingsVerdict');
    if (!el) return;
    const items = [];
    if (noAuth) {
        items.push(`<button type="button" class="sig-flag d-bad" onclick="switchSettingsPanel('auth')" title="${th('No password and no OIDC - anything that reaches this instance has full access')}"><i class="ph-bold ph-lock-open"></i><span class="sig-fl">${th('no authentication')}</span></button>`);
    }
    if (!items.length) { el.style.display = 'none'; el.innerHTML = ''; return; }
    el.style.display = '';
    el.dataset.health = 'down';
    el.innerHTML = '<i class="ph-fill ph-warning-octagon sig-verdict-ic"></i>'
        + '<span class="sig-verdict-txt">' + thn('{n} thing to look at', '{n} things to look at', items.length) + '</span>'
        + '<span class="sig-verdict-items">' + items.join('') + '</span>';
}

async function setAuthExternalAck(on) {
    if (on && !await _confirm(
        t('Only do this if something in front of Traefik Manager already requires a login, such as Authelia, Authentik or a forward-auth middleware. Traefik Manager will stop warning you, but it still does not check who you are, so anything that reaches it directly gets full access.'),
        t('Authentication is handled elsewhere'), t('I understand'))) return;
    try {
        const res = await fetch('/api/auth/external-ack', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify({ auth_external_ack: !!on }),
        });
        if (!res.ok) { showToast(await _errText(res, t('Failed to update')), 'error'); return; }
        const data = await res.json();
        if (!data.success) { showToast(data.error || data.message || t('Failed to update.'), 'error'); return; }
        _paintAuthState(true, !!on);
        const banner = document.getElementById('noAuthBanner');
        if (banner) banner.style.display = on ? 'none' : '';
        showToast(on ? t('Warning hidden. Traefik Manager still does not authenticate anyone.') : t('Warning restored.'), 'success');
    } catch (e) { showToast(_netErrText(e, t('Request failed')), 'error'); }
}

async function toggleAuth() {
    const stateLabel  = document.getElementById('authStateLabel');
    const toggleLabel = document.getElementById('authToggleLabel');
    const changePwForm = document.getElementById('changePwForm');
    const currentlyOn = stateLabel.dataset.state === 'on';
    const newState    = !currentlyOn;

    if (currentlyOn) {
        let oidcOn = false;
        try {
            const r = await fetch('/api/auth/oidc');
            oidcOn = !!(await r.json()).oidc_enabled;
        } catch (e) {
            oidcOn = false;
        }
        const warning = oidcOn
            ? t('Disable built-in authentication? Sign-in continues through your OIDC provider.')
            : t('Disable built-in authentication? Anyone who can reach this URL will have full access.');
        if (!await _confirm(warning, t('Disable Authentication'), tc('button', 'Disable'))) return;
    }

    try {
        const res  = await tmConfirmedFetch('/api/auth/toggle', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': _csrfHeaders()['X-CSRF-Token'] },
            body: JSON.stringify({ auth_enabled: newState })
        });
        if (!res) return;
        if (!res.ok) { showToast(await _errText(res, t('Failed to update auth')), 'error'); return; }
        const data = await res.json();
        if (data.success) {
            if (data.reauth_required) return _redirectToLoginAfterAuthEnable(t('Authentication enabled'));
            stateLabel.textContent = newState ? tc('label', 'enabled') : tc('label', 'disabled');
            stateLabel.dataset.state = newState ? 'on' : 'off';
            stateLabel.style.color = newState ? 'var(--green)' : 'var(--muted)';
            toggleLabel.textContent = newState ? tc('label', 'Disable') : tc('label', 'Enable');
            if (changePwForm) changePwForm.style.display = newState ? '' : 'none';
            _paintAuthState(false, false);
            showToast(newState ? t('Authentication enabled.') : t('Authentication disabled.'), 'success');
        } else {
            showToast(data.error || data.message || t('Failed to update auth.'), 'error');
        }
    } catch(e) {
        showToast(_netErrText(e, t('Request failed')), 'error');
    }
}

let _legacyWebhook = { url: '', type: 'discord', username: '' };

const CHANNEL_KIND_SPEC = {
    unifiedpush: { label: t('Mobile app'),
                  fields: { url:         { label: t('Device endpoint'), desc: t('Registered by the Traefik Manager app on your phone. Editing it stops push to that device.'), ph: '' } } },
    discord:    { label: 'Discord',      fields: { url:    { label: t('Webhook URL'),  desc: t('Where notifications are delivered.'), ph: 'https://discord.com/api/webhooks/...' } } },
    slack:      { label: 'Slack',        fields: { url:    { label: t('Webhook URL'),  desc: t('Incoming webhook created in your Slack workspace.'), ph: 'https://hooks.slack.com/services/...' } } },
    ntfy:       { label: 'ntfy',         auth: true,
                  fields: { url:         { label: 'URL',         desc: t('Full topic URL on ntfy.sh or your own server.'), ph: 'https://ntfy.sh/my-topic' } } },
    generic:    { label: t('Generic JSON'), auth: true,
                  fields: { url:         { label: 'URL',         desc: t('Receives a JSON body you can shape downstream.'), ph: 'https://example.com/hooks/traefik' } } },
    gotify:     { label: 'Gotify',
                  fields: { url:         { label: t('Server URL'),  desc: t('Base URL of your Gotify server.'), ph: 'https://gotify.example.com' },
                            token:       { label: t('App Token'),   desc: t('Application token from Gotify. Stored encrypted.'), secret: true } } },
    pushover:   { label: 'Pushover',
                  fields: { token:       { label: t('App Token'),   desc: t('Application token from your Pushover app. Stored encrypted.'), secret: true },
                            token2:      { label: t('User Key'),    desc: t('Your Pushover user or group key. Stored encrypted.'), secret: true } } },
    pushbullet: { label: 'Pushbullet',
                  fields: { token:       { label: t('Access Token'), desc: t('Access token from your Pushbullet account. Stored encrypted.'), secret: true } } },
    telegram:   { label: 'Telegram',
                  fields: { token:       { label: t('Bot Token'),   desc: t('Token issued by BotFather. Stored encrypted.'), secret: true },
                            token2:      { label: t('Chat ID'),     desc: t('Target chat, group or channel to post into.'), ph: '-1001234567890' } } },
};

const CHANNEL_CATEGORY_LABELS = NOTIF_CATEGORY_LABELS;

const CHANNEL_SEVERITY_LABELS = { info: t('Info'), success: t('Success'), warning: t('Warning'), error: t('Error') };

const CHANNEL_DIGEST_LABELS = { immediate: t('Immediate'), hourly: t('Hourly'), daily: t('Daily') };

let _channels    = [];
let _chEditId    = null;
let _chCats      = [];
let _chSeverity  = 'info';
let _chDigest    = 'immediate';

function _channelKindLabel(kind) {
    return (CHANNEL_KIND_SPEC[kind] || {}).label || kind || '';
}

function _channelFields(kind) {
    return (CHANNEL_KIND_SPEC[kind] || {}).fields || {};
}

function _channelMissing(ch) {
    const fields = _channelFields(ch.kind);
    return Object.keys(fields).filter(k => !String(ch[k] || '').trim()).map(k => fields[k].label);
}

function _channelSummary(ch) {
    const all   = Object.keys(CHANNEL_CATEGORY_LABELS);
    const cats  = (ch.categories || []).filter(c => all.includes(c));
    const parts = [];
    parts.push(!cats.length || cats.length === all.length
        ? th('All categories')
        : cats.map(c => _esc(CHANNEL_CATEGORY_LABELS[c])).join(', '));
    const sev = ch.min_severity || 'info';
    if (sev !== 'info') parts.push(th('{severity} and above', { severity: CHANNEL_SEVERITY_LABELS[sev] || sev }));
    const digest = ch.digest || 'immediate';
    if (digest !== 'immediate') parts.push(th('{digest} digest', { digest: CHANNEL_DIGEST_LABELS[digest] || digest }));
    if (ch.quiet_hours) {
        parts.push(ch.break_through
            ? th('Quiet {hours}, errors break through', { hours: ch.quiet_hours })
            : th('Quiet {hours}', { hours: ch.quiet_hours }));
    }
    return parts.join(' &middot; ');
}

async function loadChannelsList() {
    const body = document.getElementById('channelsListBody');
    if (!body) return;
    document.getElementById('channelListView').style.display = 'flex';
    document.getElementById('channelEditView').style.display = 'none';
    try {
        const res  = await fetch('/api/notifications/channels');
        if (!res.ok) {
            body.innerHTML = `<div class="text-center py-6 text-xs" style="color:var(--red)">${_esc(await _errText(res, t('Failed to load channels')))}</div>`;
            return;
        }
        const data = await res.json();
        _channels = data.channels || [];
        if (!_channels.length) {
            body.innerHTML = `<div class="text-center py-8" style="color:var(--muted)"><i class="ph-light ph-bell text-4xl block mb-2 opacity-30"></i><p class="text-xs font-medium mb-1">${th('No channels configured')}</p><p class="text-xs">${th('Add a channel to get a message when routes change, backups run or certificates expire.')}</p></div>`;
            return;
        }
        body.innerHTML = _channels.map(c => {
            const missing = _channelMissing(c);
            const detail  = missing.length
                ? `<span style="color:var(--yellow)">${th('Needs {missing}', { missing: tmList(missing) })}</span>`
                : _channelSummary(c);
            return `
            <div class="sc-set" data-channel-id="${_esc(c.id)}"${missing.length ? ' data-health="warn"' : ''}>
                <div class="sc-set-l">
                    <div class="flex items-center gap-2">
                        <span class="sc-set-n truncate">${_esc(c.name)}</span>
                        <span class="text-xs flex-shrink-0" style="color:var(--muted)">${_esc(_channelKindLabel(c.kind))}</span>
                    </div>
                    <div class="sc-set-d">${detail}</div>
                </div>
                <div class="sc-set-v">
                    <div class="toggle-switch${c.enabled ? ' on' : ''}" onclick="toggleChannelEnabled(${_jsArg(c.id)})" title="${thc('tooltip', 'Enabled')}"><div class="toggle-knob"></div></div>
                    <button onclick="testChannelRow(${_jsArg(c.id)})" class="btn-icon" title="${th('Send test')}"><i class="ph-bold ph-paper-plane-tilt text-xs"></i></button>
                    <button onclick="editChannel(${_jsArg(c.id)})" class="btn-icon" title="${thc('tooltip', 'Edit')}"><i class="ph-bold ph-gear text-xs"></i></button>
                    <button onclick="deleteChannel(${_jsArg(c.id)})" class="btn-icon" title="${thc('tooltip', 'Remove')}" style="color:var(--red)"><i class="ph-bold ph-trash text-xs"></i></button>
                </div>
            </div>`;
        }).join('');
    } catch(e) {
        body.innerHTML = `<div class="text-center py-6 text-xs" style="color:var(--red)">${_esc(_netErrText(e, t('Failed to load channels')))}</div>`;
    }
}

function _channelById(id) {
    return _channels.find(c => c.id === id) || null;
}

function _renderChannelChips() {
    const cats = document.getElementById('chCategories');
    if (cats) cats.innerHTML = Object.keys(CHANNEL_CATEGORY_LABELS).map(c =>
        `<button type="button" class="agent-chip${_chCats.includes(c) ? ' active' : ''}" onclick="toggleChannelCategory(${_jsArg(c)})">${_esc(CHANNEL_CATEGORY_LABELS[c])}</button>`).join('');
    const sev = document.getElementById('chSeverity');
    if (sev) sev.innerHTML = Object.keys(CHANNEL_SEVERITY_LABELS).map(s =>
        `<button type="button" class="agent-chip${_chSeverity === s ? ' active' : ''}" onclick="selectChannelSeverity(${_jsArg(s)})">${_esc(CHANNEL_SEVERITY_LABELS[s])}</button>`).join('');
    const dig = document.getElementById('chDigest');
    if (dig) dig.innerHTML = Object.keys(CHANNEL_DIGEST_LABELS).map(d =>
        `<button type="button" class="agent-chip${_chDigest === d ? ' active' : ''}" onclick="selectChannelDigest(${_jsArg(d)})">${_esc(CHANNEL_DIGEST_LABELS[d])}</button>`).join('');
}

function toggleChannelCategory(cat) {
    _chCats = _chCats.includes(cat) ? _chCats.filter(c => c !== cat) : _chCats.concat([cat]);
    _renderChannelChips();
}

function selectChannelSeverity(sev) {
    _chSeverity = sev;
    _renderChannelChips();
}

function selectChannelDigest(digest) {
    _chDigest = digest;
    _renderChannelChips();
}

function clearChannelQuietHours() {
    document.getElementById('chQuietStart').value = '';
    document.getElementById('chQuietEnd').value   = '';
}

function onChannelKindChange() {
    const kind   = document.getElementById('chKind').value;
    const spec   = CHANNEL_KIND_SPEC[kind] || {};
    const fields = spec.fields || {};
    ['url', 'token', 'token2'].forEach(key => {
        const cap  = key.charAt(0).toUpperCase() + key.slice(1);
        const wrap = document.getElementById('chFld' + cap);
        const meta = fields[key];
        wrap.style.display = meta ? '' : 'none';
        if (!meta) return;
        document.getElementById('ch' + cap + 'Label').textContent = meta.label;
        document.getElementById('ch' + cap + 'Desc').textContent  = meta.desc;
        const input = document.getElementById('ch' + cap);
        input.placeholder = meta.ph || '';
        input.type = meta.secret ? 'password' : (key === 'url' ? 'url' : 'text');
    });
    document.getElementById('chFldAuth').style.display = spec.auth ? '' : 'none';
}

function _openChannelEditor(title) {
    document.getElementById('channelEditTitle').textContent = title;
    document.getElementById('chEditErr').style.display    = 'none';
    document.getElementById('chTestResult').style.display = 'none';
    document.getElementById('channelListView').style.display = 'none';
    document.getElementById('channelEditView').style.display = 'flex';
    onChannelKindChange();
    _renderChannelChips();
}

function startAddChannel() {
    _chEditId   = null;
    _chCats     = [];
    _chSeverity = 'info';
    _chDigest   = 'immediate';
    document.getElementById('chName').value       = '';
    document.getElementById('chKind').value       = 'discord';
    document.getElementById('chUrl').value        = '';
    document.getElementById('chToken').value      = '';
    document.getElementById('chToken2').value     = '';
    document.getElementById('chUsername').value   = '';
    document.getElementById('chPassword').value   = '';
    document.getElementById('chQuietStart').value = '';
    document.getElementById('chQuietEnd').value   = '';
    document.getElementById('chEnabled').classList.add('on');
    document.getElementById('chBreakThrough').classList.remove('on');
    _openChannelEditor(t('Add Channel'));
    setTimeout(() => document.getElementById('chName').focus(), 50);
}

function editChannel(id) {
    const ch = _channelById(id);
    if (!ch) return;
    _chEditId   = id;
    _chCats     = (ch.categories || []).filter(c => c in CHANNEL_CATEGORY_LABELS);
    _chSeverity = ch.min_severity || 'info';
    _chDigest   = ch.digest || 'immediate';
    document.getElementById('chName').value     = ch.name || '';
    document.getElementById('chKind').value     = ch.kind || 'discord';
    document.getElementById('chUrl').value      = ch.url || '';
    document.getElementById('chToken').value    = ch.token || '';
    document.getElementById('chToken2').value   = ch.token2 || '';
    document.getElementById('chUsername').value = ch.username || '';
    document.getElementById('chPassword').value = ch.password || '';
    const quiet  = String(ch.quiet_hours || '');
    const bounds = quiet.includes('-') ? quiet.split('-') : ['', ''];
    document.getElementById('chQuietStart').value = bounds[0].trim();
    document.getElementById('chQuietEnd').value   = bounds[1].trim();
    document.getElementById('chEnabled').classList.toggle('on', !!ch.enabled);
    document.getElementById('chBreakThrough').classList.toggle('on', !!ch.break_through);
    _openChannelEditor(t('Edit Channel'));
}

function cancelChannelEdit() {
    _chEditId = null;
    document.getElementById('channelEditView').style.display = 'none';
    document.getElementById('channelListView').style.display = 'flex';
}

function _channelPayload() {
    const kind   = document.getElementById('chKind').value;
    const spec   = CHANNEL_KIND_SPEC[kind] || {};
    const fields = spec.fields || {};
    const start  = document.getElementById('chQuietStart').value.trim();
    const end    = document.getElementById('chQuietEnd').value.trim();
    const value  = key => (fields[key] ? document.getElementById('ch' + key.charAt(0).toUpperCase() + key.slice(1)).value.trim() : '');
    return {
        name:          document.getElementById('chName').value.trim(),
        kind:          kind,
        enabled:       document.getElementById('chEnabled').classList.contains('on'),
        url:           value('url'),
        token:         value('token'),
        token2:        value('token2'),
        username:      spec.auth ? document.getElementById('chUsername').value.trim() : '',
        password:      spec.auth ? document.getElementById('chPassword').value : '',
        categories:    _chCats.slice(),
        min_severity:  _chSeverity,
        digest:        _chDigest,
        quiet_hours:   start && end ? start + '-' + end : '',
        break_through: document.getElementById('chBreakThrough').classList.contains('on'),
    };
}

function _channelError(message) {
    const box = document.getElementById('chEditErr');
    if (!box) return;
    box.textContent = message;
    box.style.display = message ? '' : 'none';
}

async function _persistChannel() {
    const payload = _channelPayload();
    const missing = _channelMissing(payload);
    if (missing.length) { _channelError(t('Fill in {missing} first.', { missing: tmList(missing) })); return null; }
    const start = document.getElementById('chQuietStart').value.trim();
    const end   = document.getElementById('chQuietEnd').value.trim();
    if (!!start !== !!end) { _channelError(t('Set both a start and an end time for quiet hours, or clear them both.')); return null; }
    _channelError('');
    const path   = _chEditId ? '/api/notifications/channels/' + encodeURIComponent(_chEditId) : '/api/notifications/channels';
    const method = _chEditId ? 'PUT' : 'POST';
    try {
        const res  = await fetch(path, {
            method,
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify(payload)
        });
        if (!res.ok) { _channelError(await _errText(res, t('Failed to save channel'))); return null; }
        const data = await res.json();
        if (data.error) { _channelError(data.error); return null; }
        const id = (data.channel && data.channel.id) || data.id || _chEditId;
        _chEditId = id;
        return id;
    } catch(e) {
        _channelError(_netErrText(e, t('Failed to save channel')));
        return null;
    }
}

async function saveChannel() {
    const btn = document.getElementById('chSaveBtn');
    btn.disabled = true;
    const id = await _persistChannel();
    btn.disabled = false;
    if (!id) return;
    showToast(t('Channel saved'), 'success');
    await loadChannelsList();
}

async function _sendChannelTest(id) {
    const res  = await fetch('/api/notifications/channels/' + encodeURIComponent(id) + '/test', {
        method: 'POST', headers: _csrfHeaders()
    });
    if (!res.ok) return { ok: false, error: await _errText(res, t('Test message could not be sent')) };
    const data = await res.json();
    return { ok: !data.error, error: data.error || t('Test message could not be sent.') };
}

async function testChannel() {
    const out = document.getElementById('chTestResult');
    const btn = document.getElementById('chTestBtn');
    out.style.display = '';
    out.style.color = 'var(--muted)';
    out.textContent = tc('label', 'Sending…');
    btn.disabled = true;
    const id = await _persistChannel();
    if (!id) { btn.disabled = false; out.style.display = 'none'; return; }
    try {
        const result = await _sendChannelTest(id);
        out.style.color   = result.ok ? 'var(--green)' : 'var(--red)';
        out.textContent   = result.ok ? tc('label', 'Delivered.') : result.error;
    } catch(e) {
        out.style.color = 'var(--red)';
        out.textContent = _netErrText(e, t('Test message could not be sent'));
    }
    btn.disabled = false;
}

async function testChannelRow(id) {
    try {
        const result = await _sendChannelTest(id);
        showToast(result.ok ? t('Test message delivered') : result.error, result.ok ? 'success' : 'error');
    } catch(e) {
        showToast(_netErrText(e, t('Test failed')), 'error');
    }
}

async function toggleChannelEnabled(id) {
    const ch = _channelById(id);
    if (!ch) return;
    const knob = document.querySelector(`[data-channel-id="${id}"] .toggle-switch`);
    if (knob) knob.classList.toggle('on');
    try {
        const res  = await fetch('/api/notifications/channels/' + encodeURIComponent(id), {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify({ ...ch, enabled: !ch.enabled })
        });
        if (!res.ok) { showToast(await _errText(res, t('Failed to update channel')), 'error'); loadChannelsList(); return; }
        const data = await res.json();
        if (data.error) showToast(data.error, 'error');
    } catch(e) {
        showToast(_netErrText(e, t('Failed to update channel')), 'error');
    }
    loadChannelsList();
}

async function deleteChannel(id) {
    const ch = _channelById(id);
    if (!ch) return;
    const warning = ch.kind === 'unifiedpush'
        ? t('Remove "{name}"? Push notifications to that phone stop until the app registers again.', { name: ch.name })
        : t('Remove channel "{name}"? Events will stop being delivered to it.', { name: ch.name });
    if (!await _confirm(warning, t('Remove Channel'), tc('button', 'Remove'))) return;
    try {
        const res  = await fetch('/api/notifications/channels/' + encodeURIComponent(id), { method: 'DELETE', headers: _csrfHeaders() });
        if (!res.ok) { showToast(await _errText(res, t('Failed to remove channel')), 'error'); return; }
        const data = await res.json();
        if (data.error) { showToast(data.error, 'error'); return; }
        showToast(t('Channel removed'), 'success');
        loadChannelsList();
    } catch(e) {
        showToast(_netErrText(e, t('Failed to remove channel')), 'error');
    }
}

const BROWSER_NOTIF_SEVERITY_LABELS = { all: t('All events'), warning: t('Warnings and errors') };

const BROWSER_NOTIF_NOTES = {
    insecure:    t('Desktop notifications need a secure origin. Browsers only expose the Notification API over HTTPS or on localhost, so open Traefik Manager over HTTPS to use them.'),
    unsupported: t('This browser does not support desktop notifications.'),
    denied:      t('This browser is blocking notifications for this site. Allow them in the site permissions, then turn this back on.'),
    dismissed:   t('Permission was not granted, so desktop notifications stayed off. Turn the toggle on again to ask.'),
};

function _browserNotifNote(message, color) {
    const el = document.getElementById('browserNotifNote');
    if (!el) return;
    el.textContent = message || '';
    el.style.color = color || 'var(--muted)';
    el.style.display = message ? '' : 'none';
}

function renderBrowserNotifs() {
    const tog = document.getElementById('toggle-browser-notif');
    if (!tog) return;
    const support = browserNotifSupport();
    const on      = browserNotifsActive();
    tog.classList.toggle('on', on);
    tog.style.opacity = support.ok ? '' : '0.4';
    const fld = document.getElementById('browserNotifSevFld');
    if (fld) fld.style.display = on ? '' : 'none';
    const sev = document.getElementById('browserNotifSeverity');
    if (sev) sev.innerHTML = Object.keys(BROWSER_NOTIF_SEVERITY_LABELS).map(s =>
        `<button type="button" class="agent-chip${browserNotifSeverity() === s ? ' active' : ''}" onclick="selectBrowserNotifSeverity(${_jsArg(s)})">${_esc(BROWSER_NOTIF_SEVERITY_LABELS[s])}</button>`).join('');
    if (!support.ok) { _browserNotifNote(BROWSER_NOTIF_NOTES[support.reason], 'var(--yellow)'); return; }
    if (Notification.permission === 'denied') { _browserNotifNote(BROWSER_NOTIF_NOTES.denied, 'var(--yellow)'); return; }
    _browserNotifNote('');
}

async function toggleBrowserNotifs() {
    const support = browserNotifSupport();
    if (!support.ok) { renderBrowserNotifs(); return; }
    if (browserNotifsEnabled()) {
        disableBrowserNotifs();
        renderBrowserNotifs();
        return;
    }
    const result = await enableBrowserNotifs();
    renderBrowserNotifs();
    if (result.ok) { showToast(t('Desktop notifications on for this browser'), 'success'); return; }
    if (Notification.permission !== 'denied') _browserNotifNote(BROWSER_NOTIF_NOTES.dismissed, 'var(--yellow)');
}

function selectBrowserNotifSeverity(sev) {
    setBrowserNotifSeverity(sev);
    renderBrowserNotifs();
}

let _geoipEnabledState = false;

async function loadGeoipSettings() {
    try {
        const r = await fetch('/api/geoip/status').then(r => r.json());
        _geoipEnabledState = !!r.enabled;
        const tog = document.getElementById('toggle-geoip');
        if (tog) tog.classList.toggle('on', _geoipEnabledState);
        if (typeof applyGeoipRelevance === 'function') applyGeoipRelevance();
        const st = document.getElementById('geoipDbStatus');
        if (st) st.textContent = r.available ? (r.db_date ? t('Ready - {date}', { date: r.db_date }) : t('Ready')) : t('Not downloaded');
        const btn = document.getElementById('geoipUpdateBtn');
        if (btn) btn.innerHTML = r.available ? `<i class="ph-bold ph-arrows-clockwise text-xs"></i> ${thc('label', 'Update')}` : `<i class="ph-bold ph-download-simple text-xs"></i> ${thc('label', 'Download')}`;
    } catch(_) {}
}

let _routeCheckState = true;

async function _saveRouteCheck(body) {
    const res = await fetch('/api/settings/route-health', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
        body: JSON.stringify(body)
    });
    if (!res.ok) throw new Error(await _errText(res, t('Failed to save')));
    if (typeof window._rhPoll === 'function') window._rhPoll();
}

async function toggleRouteCheck() {
    _routeCheckState = !_routeCheckState;
    const tog = document.getElementById('toggle-route-check');
    if (tog) tog.classList.toggle('on', _routeCheckState);
    try {
        await _saveRouteCheck({ enabled: _routeCheckState });
        showToast(_routeCheckState ? t('Route checks on') : t('Route checks off'), 'success');
    } catch (e) {
        _routeCheckState = !_routeCheckState;
        if (tog) tog.classList.toggle('on', _routeCheckState);
        showToast(e.message || t('Failed to save'), 'error');
    }
}

async function saveRouteCheckInterval(value) {
    try {
        await _saveRouteCheck({ interval: parseInt(value, 10) });
        showToast(t('Route check interval saved'), 'success');
    } catch (e) {
        showToast(e.message || t('Failed to save'), 'error');
    }
}

async function toggleGeoip() {
    _geoipEnabledState = !_geoipEnabledState;
    const tog = document.getElementById('toggle-geoip');
    if (tog) tog.classList.toggle('on', _geoipEnabledState);
    try {
        const svRes = await fetch('/api/settings/geoip', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify({ geoip_enabled: _geoipEnabledState })
        });
        if (!svRes.ok) throw new Error(await _errText(svRes, t('Failed to save')));
        const sv = await svRes.json();
        if (!sv || sv.success === false) throw new Error((sv && (sv.error || sv.message)) || '');
        if (typeof _geoStatusLoaded !== 'undefined') { try { await loadGeoStatus(true); } catch(_) {} }
        if (_geoipEnabledState) {
            const r = await fetch('/api/geoip/status').then(r => r.json());
            if (!r.available) { showToast(t('Geolocation on - downloading database…'), 'info'); updateGeoipDb(); }
        }
        loadGeoipSettings();
    } catch(e) {
        _geoipEnabledState = !_geoipEnabledState;
        if (tog) tog.classList.toggle('on', _geoipEnabledState);
        showToast(_netErrText(e, t('Failed to save')), 'error');
    }
}

async function updateGeoipDb(btn) {
    if (btn) { btn.disabled = true; btn.innerHTML = `<i class="ph-bold ph-spinner-gap animate-spin text-xs"></i> ${thc('label', 'Downloading…')}`; }
    try {
        const res = await fetch('/api/geoip/update', { method: 'POST', headers: _csrfHeaders() });
        if (!res.ok) { showToast(await _errText(res, t('Download failed')), 'error'); return; }
        const r = await res.json();
        if (r.success) {
            showToast(t('GeoIP database updated (DB-IP {db_month})', { db_month: r.db_month }), 'success');
            if (typeof _geoStatusLoaded !== 'undefined') { _geoStatusLoaded = false; try { await loadGeoStatus(true); } catch(_) {} }
        } else {
            showToast(r.error || r.message || t('Download failed'), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Download failed')), 'error'); }
    finally { if (btn) btn.disabled = false; loadGeoipSettings(); }
}

let _connSaved = null;

function _connectionFieldValues() {
    return {
        domains:     _parseDomainList(document.getElementById('settingsDomains').value),
        resolver:    document.getElementById('settingsCertResolver').value.trim(),
        apiUrl:      document.getElementById('settingsApiUrl').value.trim(),
        apiUser:     document.getElementById('settingsApiUser')?.value.trim() || '',
        apiPassword: document.getElementById('settingsApiPassword')?.value || '',
    };
}

function _connectionDirty() {
    if (!_connSaved) return false;
    const now = _connectionFieldValues();
    return now.apiPassword !== '' || now.resolver !== _connSaved.resolver || now.apiUrl !== _connSaved.apiUrl
        || now.apiUser !== _connSaved.apiUser || now.domains.join(',') !== _connSaved.domains.join(',');
}

function _setConnectionSaveState(state) {
    const el = document.getElementById('connectionSaveState');
    const btn = document.getElementById('connectionSaveBtn');
    if (btn) btn.disabled = state !== 'dirty';
    if (!el) return;
    el.dataset.state = state;
    if (state === 'dirty') {
        el.innerHTML = `<i class="ph-bold ph-circle"></i> ${th('Unsaved changes')}`;
        el.style.color = 'var(--yellow, #d4a017)';
    } else if (state === 'saved') {
        el.innerHTML = `<i class="ph-bold ph-check-circle"></i> ${thc('status', 'Saved')}`;
        el.style.color = 'var(--green)';
    } else {
        el.innerHTML = '';
        el.style.color = 'var(--muted)';
    }
}

function _syncConnectionSaveState() {
    if (_connectionDirty()) {
        _setConnectionSaveState('dirty');
        document.getElementById('settingsSavedNotice')?.classList.add('hidden');
    } else {
        const el = document.getElementById('connectionSaveState');
        _setConnectionSaveState(el && el.dataset.state === 'saved' ? 'saved' : 'clean');
    }
}

function _rememberConnectionSaved(values) {
    _connSaved = { domains: values.domains.slice(), resolver: values.resolver, apiUrl: values.apiUrl, apiUser: values.apiUser };
}

function _connectionFieldKey(event) {
    if (event.key !== 'Enter' || event.isComposing) return;
    event.preventDefault();
    if (_connectionDirty()) saveConnectionSettings();
}

async function saveConnectionSettings() {
    const btn = document.getElementById('connectionSaveBtn');
    if (btn) btn.disabled = true;
    const ok = await saveSettings({ connection: true });
    if (!ok) _syncConnectionSaveState();
    return ok;
}

function _applySavedDomains(domains) {
    if (typeof availableDomains !== 'undefined') {
        availableDomains.length = 0;
        domains.forEach(d => availableDomains.push(d));
        const sel = document.getElementById('domain');
        if (sel) sel.innerHTML = domains.map(d => `<option value="${_esc(d)}">${_esc(d)}</option>`).join('');
    }
    if (typeof window._domainChipRender === 'function') window._domainChipRender();
}

function _settingsPayload(conn) {
    return {
        domains: conn.domains, cert_resolver: conn.resolver, traefik_api_url: conn.apiUrl,
        acme_json_path:     document.getElementById('settingsAcmeJsonPath')?.value.trim() || '',
        access_log_path:    document.getElementById('settingsAccessLogPath')?.value.trim() || '',
        static_config_path: document.getElementById('settingsStaticConfigPath')?.value.trim() || '',
        webhook_url: _legacyWebhook.url, webhook_type: _legacyWebhook.type,
        webhook_username: _legacyWebhook.username, webhook_password: '',
        crowdsec_lapi_url:         document.getElementById('settingsCrowdSecUrl')?.value.trim() || '',
        crowdsec_api_key:          document.getElementById('settingsCrowdSecKey')?.value || '',
        crowdsec_alert_limit:      (document.getElementById('settingsCrowdSecAlertLimit')?.value || '').trim(),
        crowdsec_machine_id:       document.getElementById('settingsCrowdSecMachineId')?.value.trim() || '',
        crowdsec_machine_password: document.getElementById('settingsCrowdSecMachinePassword')?.value || '',
        crowdsec_client_cert:      document.getElementById('settingsCrowdSecClientCert')?.value.trim() || '',
        crowdsec_client_key:       document.getElementById('settingsCrowdSecClientKey')?.value.trim() || '',
        crowdsec_ca_cert:          document.getElementById('settingsCrowdSecCaCert')?.value.trim() || '',
        traefik_api_user: conn.apiUser, traefik_api_password: conn.apiPassword,
    };
}

function _payloadFromSavedSettings(data, domains) {
    return {
        domains, cert_resolver: data.cert_resolver || '', traefik_api_url: data.traefik_api_url || '',
        acme_json_path: data.acme_json_path || '', access_log_path: data.access_log_path || '',
        static_config_path: data.static_config_path || '',
        webhook_url: data.webhook_url || '', webhook_type: data.webhook_type || 'discord',
        webhook_username: data.webhook_username || '', webhook_password: '',
        crowdsec_lapi_url: data.crowdsec_lapi_url || '', crowdsec_api_key: '',
        crowdsec_alert_limit: String(data.crowdsec_alert_limit || ''),
        crowdsec_machine_id: data.crowdsec_machine_id || '', crowdsec_machine_password: '',
        crowdsec_client_cert: data.crowdsec_client_cert || '', crowdsec_client_key: data.crowdsec_client_key || '',
        crowdsec_ca_cert: data.crowdsec_ca_cert || '',
        traefik_api_user: data.traefik_api_user || '', traefik_api_password: '',
    };
}

async function _postSettings(payload) {
    const res = await fetch('/api/settings', {
        method: 'POST',
        headers: {'Content-Type': 'application/json', 'X-CSRF-Token': _csrfHeaders()['X-CSRF-Token']},
        body: JSON.stringify(payload)
    });
    if (!res.ok) return { ok: false, error: await _errText(res, t('Failed to save settings')) };
    const data = await res.json();
    if (!data.success) return { ok: false, error: data.error || data.message || t('Failed to save settings') };
    return { ok: true };
}

async function saveSettingsDomains(domains) {
    const list = _parseDomainList(domains);
    if (!list.length) { showToast(t('At least one domain is required'), 'error'); return false; }
    try {
        const res = await fetch('/api/settings');
        if (!res.ok) { showToast(await _errText(res, t('Failed to save settings')), 'error'); return false; }
        const current = await res.json();
        const result = await _postSettings(_payloadFromSavedSettings(current, list));
        if (!result.ok) { showToast(result.error, 'error'); return false; }
    } catch(e) {
        showToast(_netErrText(e, t('Failed to save settings')), 'error');
        return false;
    }
    if (_connSaved) {
        const pending = _connectionDirty();
        _connSaved.domains = list.slice();
        const field = document.getElementById('settingsDomains');
        if (field && !pending) field.value = list.join(', ');
        _syncConnectionSaveState();
    }
    _applySavedDomains(list);
    return true;
}

async function saveSettings(opts) {
    const fromConnection = !!(opts && opts.connection);
    const conn = fromConnection || !_connSaved ? _connectionFieldValues() : { ..._connSaved, apiPassword: '' };
    if (!conn.domains.length) {
        if (fromConnection) showToast(t('At least one domain is required'), 'error');
        return false;
    }
    const payload = _settingsPayload(conn);
    let result;
    try {
        result = await _postSettings(payload);
    } catch(e) {
        showToast(_netErrText(e, t('Failed to save settings')), 'error');
        return false;
    }
    if (!result.ok) { showToast(result.error, 'error'); return false; }
    if (fromConnection) {
        _rememberConnectionSaved(conn);
        document.getElementById('settingsDomains').value = conn.domains.join(', ');
        document.getElementById('settingsSavedNotice').classList.remove('hidden');
        _setConnectionSaveState('saved');
        showToast(t('Connection settings saved'), 'success');
    }
    document.getElementById('pathsSavedNotice')?.classList.remove('hidden');
    setTimeout(() => document.getElementById('pathsSavedNotice')?.classList.add('hidden'), 3000);
    document.getElementById('crowdsecSavedNotice')?.classList.remove('hidden');
    setTimeout(() => document.getElementById('crowdsecSavedNotice')?.classList.add('hidden'), 3000);
    if (payload.crowdsec_api_key) {
        document.getElementById('settingsCrowdSecKey').value = '';
        document.getElementById('crowdsecKeySetHint')?.classList.remove('hidden');
    }
    if (payload.crowdsec_machine_password) {
        document.getElementById('settingsCrowdSecMachinePassword').value = '';
        document.getElementById('crowdsecMachineSetHint')?.classList.remove('hidden');
    }
    if (conn.apiPassword) {
        document.getElementById('settingsApiPassword').value = '';
        document.getElementById('apiPasswordSetHint')?.classList.remove('hidden');
    }
    _applySavedDomains(conn.domains);
    return true;
}

async function resetCrowdSecConfig() {
    if (!confirm(t('Remove the saved CrowdSec LAPI URL and API key?'))) return;
    document.getElementById('settingsCrowdSecUrl').value = '';
    document.getElementById('settingsCrowdSecKey').value = '';
    document.getElementById('crowdsecKeySetHint')?.classList.add('hidden');
    const csMid = document.getElementById('settingsCrowdSecMachineId');
    if (csMid) csMid.value = '';
    const csMpw = document.getElementById('settingsCrowdSecMachinePassword');
    if (csMpw) csMpw.value = '';
    document.getElementById('crowdsecMachineSetHint')?.classList.add('hidden');
    ['settingsCrowdSecClientCert', 'settingsCrowdSecClientKey', 'settingsCrowdSecCaCert'].forEach(id => {
        const el = document.getElementById(id);
        if (el) el.value = '';
    });
    await saveSettings();
}

async function testTraefikApi() {
    const result = document.getElementById('apiTestResult');
    result.textContent = tc('label', 'Testing…');
    result.style.color = 'var(--muted)';
    try {
        const url  = document.getElementById('settingsApiUrl')?.value.trim() || '';
        const user = document.getElementById('settingsApiUser')?.value.trim() || '';
        const pw   = document.getElementById('settingsApiPassword')?.value || '';
        const res  = await fetch('/api/settings/test-connection', {
            method: 'POST',
            headers: {'Content-Type': 'application/json', 'X-CSRF-Token': _csrfHeaders()['X-CSRF-Token']},
            body: JSON.stringify({ url, user, password: pw })
        });
        const d = await res.json();
        if (d.ok) {
            result.textContent = t('✓ Connected - Traefik v{version}', { version: d.version });
            result.style.color = 'var(--green)';
        } else {
            const err = String(d.error || t('No response from API'));
            result.textContent = `✗ ${err.length > 120 ? err.slice(0, 120) + '…' : err}`;
            result.title = err;
            result.style.color = 'var(--red)';
        }
    } catch(e) {
        result.textContent = '✗ ' + _netErrText(e, t('Connection failed'));
        result.style.color = 'var(--red)';
    }
}

function _renderBackupList(containerId, backups) {
    const list = document.getElementById(containerId);
    if (!list) return;
    if (!backups.length) {
        list.innerHTML = `<div class="text-center py-8" style="color:var(--muted)"><i class="ph-light ph-archive-box text-4xl block mb-2 opacity-30"></i><p>${th('No backups yet')}</p></div>`;
        return;
    }
    list.innerHTML = backups.map(b => `
        <div class="sc-set">
            <div class="sc-set-l">
                <div class="sc-set-n">${_esc(b.name)}</div>
                <div class="sc-set-d">${_esc(b.modified)} · ${_esc(formatBytes(Number(b.size) || 0))}</div>
            </div>
            <div class="sc-set-v">
                ${b.restoreBlocked ? `<button class="btn-secondary text-xs py-1 px-2.5" disabled style="opacity:.5;cursor:not-allowed" title="${th('This agent is running an older version that restores static backups to the wrong path. Update the agent, then restore.')}">
                        <i class="ph-bold ph-arrow-counter-clockwise text-xs"></i> ${thc('button', 'Restore')}
                    </button>` : `<button onclick="restoreBackup(${_jsArg(b.name)})" class="btn-secondary text-xs py-1 px-2.5">
                    <i class="ph-bold ph-arrow-counter-clockwise text-xs"></i> ${thc('button', 'Restore')}
                </button>`}
                <button onclick="deleteBackup(${_jsArg(b.name)})" class="btn-icon" title="${thc('tooltip', 'Delete')}" style="color:var(--red)">
                    <i class="ph-bold ph-trash text-sm"></i>
                </button>
            </div>
        </div>
    `).join('');
}

async function loadBackups() {
    const isAgent    = typeof _activeAgent !== 'undefined' && !!_activeAgent;
    const staticTab  = document.getElementById('backup-tab-static');
    const chip = document.getElementById('backupRemoteChip');
    if (chip) { chip.textContent = isAgent ? _activeAgent.name : ''; chip.style.display = isAgent ? '' : 'none'; }
    const retRow     = document.getElementById('backupRetentionRow');
    const retEnvNote = document.getElementById('backupRetentionEnvNote');
    if (retRow)     retRow.style.display     = isAgent ? 'none' : 'flex';
    if (retEnvNote) retEnvNote.style.display = isAgent ? '' : 'none';
    const gitPane = document.getElementById('backup-sub-git');
    if (gitPane && gitPane.style.display !== 'none') loadGitTab();
    if (!isAgent) {
        try {
            const sres = await fetch('/api/settings');
            const sdat = await sres.json();
            _setVal('backupKeepCount', (sdat.backup_keep_count ?? 0));
        } catch (e) {}
    }
    const routesList  = document.getElementById('sm-backups-list');
    const staticList  = document.getElementById('sm-static-backups-list');
    const certList    = document.getElementById('sm-cert-backups-list');
    const spinner = `<div class="text-center py-8" style="color:var(--muted)"><i class="ph-light ph-spinner-gap text-2xl animate-spin block mb-2"></i>${thc('label', 'Loading…')}</div>`;
    if (routesList) routesList.innerHTML = spinner;
    if (staticList) staticList.innerHTML = spinner;
    if (certList)   certList.innerHTML   = spinner;
    const server = _serverNow();
    try {
        const res  = await _backupFetch('/api/backups');
        if (!res.ok) {
            const msg = await _errText(res, t('Could not load backups'));
            if (routesList) routesList.innerHTML = `<p class="text-sm px-1" style="color:var(--red)">${_esc(msg)}</p>`;
            if (staticList) staticList.innerHTML = '';
            if (certList)   certList.innerHTML   = '';
            return;
        }
        const raw     = await res.json();
        if (server !== _serverNow()) return;
        const rawArr  = Array.isArray(raw) ? raw : (raw.backups || []);
        const oldAgent = isAgent && rawArr.length > 0 && !rawArr.some(b => b.kind);
        const kindOf  = b => b.kind || (/^traefik\.ya?ml\.\d{8}_\d{6}\.bak$/.test(b.name) ? 'static' : 'routes');
        const backups = rawArr.map(b => ({ ...b, kind: kindOf(b), modified: b.modified || b.date || '',
            restoreBlocked: isAgent && oldAgent && kindOf(b) === 'static' }));
        const routes  = backups.filter(b => b.kind !== 'static' && b.kind !== 'certs');
        const statics = backups.filter(b => b.kind === 'static');
        const certs   = backups.filter(b => b.kind === 'certs');
        const hasStaticSide = !isAgent || !!raw.static_configured || statics.length > 0;
        if (staticTab) staticTab.style.display = hasStaticSide ? '' : 'none';
        _renderBackupList('sm-backups-list', routes);
        _renderBackupList('sm-static-backups-list', statics);
        _renderBackupList('sm-cert-backups-list', certs);
        if (isAgent && !hasStaticSide && document.getElementById('backup-sub-static')?.style.display !== 'none') {
            switchBackupTab('routes', document.getElementById('backup-tab-routes'));
        }
    } catch (e) {
        const msg = _esc(_netErrText(e, t('Failed to load backups')));
        if (routesList) routesList.innerHTML = `<p class="text-sm px-1" style="color:var(--red)">${msg}</p>`;
        if (staticList) staticList.innerHTML = `<p class="text-sm px-1" style="color:var(--red)">${msg}</p>`;
        if (certList)   certList.innerHTML   = `<p class="text-sm px-1" style="color:var(--red)">${msg}</p>`;
    }
}

const LG_STEPS_DEFAULT = [100, 200, 500, 1000];
const LG_STEPS_WARN_AT = 10000;

function _lgStepsFill(steps) {
    const list = Array.isArray(steps) && steps.length === LG_STEPS_DEFAULT.length ? steps : LG_STEPS_DEFAULT;
    list.forEach((n, i) => _setVal('logLineStep' + i, n));
    lgStepsWarn();
}

function _lgStepsRead() {
    return LG_STEPS_DEFAULT.map((_, i) => (document.getElementById('logLineStep' + i)?.value || '').trim());
}

function lgStepsWarn() {
    const warn = document.getElementById('logLineStepsWarn');
    if (!warn) return;
    const high = _lgStepsRead().some(v => Number(v) >= LG_STEPS_WARN_AT);
    warn.classList.toggle('hidden', !high);
}

function resetLogLineSteps() {
    _lgStepsFill(LG_STEPS_DEFAULT);
}

async function saveLogLineSteps() {
    const btn = document.getElementById('logLineStepsBtn');
    if (btn) { btn.disabled = true; btn.innerHTML = `<i class="ph-light ph-spinner-gap animate-spin text-xs"></i> ${thc('label', 'Saving…')}`; }
    try {
        const res = await fetch('/api/settings/log-lines', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify({ steps: _lgStepsRead() }),
        });
        if (res.ok) {
            const data = await res.json();
            _lgStepsFill(data.steps);
            if (typeof lgSetLineSteps === 'function') lgSetLineSteps(data.steps);
            showToast(t('Log line counts saved'), 'success');
        } else {
            showToast(await _errText(res, t('Failed to save log line counts')), 'error');
        }
    } catch (e) {
        showToast(_netErrText(e, t('Failed to save log line counts')), 'error');
    }
    if (btn) { btn.disabled = false; btn.innerHTML = `<i class="ph-bold ph-floppy-disk"></i> ${thc('label', 'Save')}`; }
}

async function saveBackupKeepCount(sourceId) {
    const input = document.getElementById(sourceId || 'backupKeepCount');
    if (!input) return;
    const btnId = 'backupKeepBtn';
    const btn   = document.getElementById(btnId);
    let n = parseInt(input.value, 10);
    if (isNaN(n) || n < 0) n = 0;
    _setVal('backupKeepCount', n);
    if (btn) { btn.disabled = true; btn.innerHTML = `<i class="ph-light ph-spinner-gap animate-spin text-xs"></i> ${thc('label', 'Saving…')}`; }
    try {
        const res = await fetch('/api/settings/backup-retention', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify({ backup_keep_count: n }),
        });
        if (res.ok) showToast(t('Retention saved'), 'success');
        else        showToast(await _errText(res, t('Failed to save retention')), 'error');
    } catch (e) {
        showToast(_netErrText(e, t('Failed to save retention')), 'error');
    }
    if (btn) { btn.disabled = false; btn.innerHTML = `<i class="ph-bold ph-floppy-disk"></i> ${thc('label', 'Save')}`; }
}

async function createAndLoadBackups() {
    const btn = document.querySelector('[onclick="createAndLoadBackups()"]');
    if (btn) { btn.disabled = true; btn.innerHTML = `<i class="ph-light ph-spinner-gap animate-spin"></i> ${thc('label', 'Creating…')}`; }
    try {
        const res  = await _backupFetch('/api/backup/create', { method: 'POST', headers: _csrfHeaders() });
        if (!res.ok) { showToast(await _errText(res, t('Backup failed')), 'error'); return; }
        const data = await res.json();
        if (data.success || data.ok) {
            const n = data.count || 1;
            showToast(tn('Backup created ({n} file)', 'Backup created ({n} files)', n), 'success');
            loadBackups();
        } else {
            showToast(t('Backup failed: {error}', { error: data.error || data.message || t('the server did not say why') }), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Backup failed')), 'error'); }
    finally {
        if (btn) { btn.disabled = false; btn.innerHTML = `<i class="ph-bold ph-plus"></i> ${th('Create Backup')}`; }
    }
}

async function restoreBackup(name) {
    if (!await _confirm(t('Restore "{name}"? This replaces the config file it came from. Your current config is backed up first.', { name }),
                        t('Restore Backup'), tc('button', 'Restore'), 'RESTORE')) return;
    try {
        const res  = await _backupFetch(`/api/restore/${encodeURIComponent(name)}`, { method: 'POST', headers: _csrfHeaders() });
        if (!res.ok) { showToast(await _errText(res, t('Restore failed')), 'error'); return; }
        const data = await res.json();
        if (data.success || data.ok) {
            if (data.restarted && typeof _showRestartOverlay === 'function' && typeof _waitForReconnect === 'function') {
                closeSettingsModal();
                _showRestartOverlay();
                _waitForReconnect(false);
                return;
            }
            showToast(t('Backup restored successfully!'), 'success');
            closeSettingsModal();
            setTimeout(() => location.reload(), 1500);
        } else {
            showToast(t('Restore failed: {error}', { error: data.error || data.message || t('the server did not say why') }), 'error');
        }
    } catch (e) {
        showToast(_netErrText(e, t('Restore failed')), 'error');
    }
}

async function deleteBackup(name) {
    if (!await _confirm(t('Delete backup "{name}"?', { name }), t('Delete Backup'), tc('button', 'Delete'))) return;
    try {
        const res  = await _backupFetch(`/api/backup/delete/${encodeURIComponent(name)}`, { method: 'POST', headers: _csrfHeaders() });
        if (!res.ok) { showToast(await _errText(res, t('Delete failed')), 'error'); return; }
        const data = await res.json();
        if (data.success || data.ok) { showToast(t('Backup deleted'), 'success'); loadBackups(); }
        else showToast(t('Delete failed: {error}', { error: data.error || data.message || t('the server did not say why') }), 'error');
    } catch(e) { showToast(_netErrText(e, t('Delete failed')), 'error'); }
}

function formatBytes(bytes) {
    if (bytes < 1024) return bytes + ' B';
    return (bytes / 1024).toFixed(1) + ' KB';
}

function toggleTraefikBadge() {
    const show = tmPref('showTraefikBadge');
    tmSetPref('showTraefikBadge', !show);
    _applyTraefikBadgeVisibility();
}

function toggleRouteIcons() {
    const show = tmPref('showRouteIcons');
    tmSetPref('showRouteIcons', !show);
    window._showRouteIcons = !show;
    const tog = document.getElementById('toggle-route-icons');
    if (tog) tog.classList.toggle('on', !show);
    if (typeof renderRouteGrid === 'function' && window._lastRenderedApps) {
        renderRouteGrid(window._lastRenderedApps);
        if (typeof filterRoutes === 'function') filterRoutes();
    }
}

function _applyTraefikBadgeVisibility() {
    const show = tmPref('showTraefikBadge');
    const hasVersion = (document.getElementById('versionText').textContent || '').trim() !== '-';
    const badge  = document.getElementById('versionBadge');
    const badgeM = document.getElementById('versionBadgeMobile');
    if (badge)  badge.classList.toggle('hidden', !show || !hasVersion);
    if (badgeM) {
        badgeM.classList.toggle('hidden', !show || !hasVersion);
        if (show && hasVersion) badgeM.classList.add('flex');
    }
    const tog = document.getElementById('toggle-traefik-badge');
    if (tog) tog.classList.toggle('on', show);
}

function toggleTmBadge() {
    const show = tmPref('showTmBadge');
    tmSetPref('showTmBadge', !show);
    _applyTmBadgeVisibility();
}

function _applyTmBadgeVisibility() {
    const show = tmPref('showTmBadge');
    const hasVersion = (document.getElementById('tmVersionText').textContent || '').trim() !== '-';
    const badge  = document.getElementById('tmVersionBadge');
    const badgeM = document.getElementById('tmVersionBadgeMobile');
    if (badge)  badge.classList.toggle('hidden', !show || !hasVersion);
    if (badgeM) {
        badgeM.classList.toggle('hidden', !show || !hasVersion);
        if (show && hasVersion) badgeM.classList.add('flex');
    }
    const tog = document.getElementById('toggle-tm-badge');
    if (tog) tog.classList.toggle('on', show);
}

function toggleShortcutsBtn() {
    const show = tmPref('showShortcutsBtn');
    tmSetPref('showShortcutsBtn', !show);
    document.documentElement.classList.toggle('tm-hide-shortcuts', show);
    const t = document.getElementById('toggle-shortcuts-btn');
    if (t) t.classList.toggle('on', !show);
}

function toggleIpDiagBtn() {
    const show = tmPref('showIpDiagBtn');
    tmSetPref('showIpDiagBtn', !show);
    document.documentElement.classList.toggle('tm-hide-ipdiag', show);
    const t = document.getElementById('toggle-ipdiag-btn');
    if (t) t.classList.toggle('on', !show);
}

function toggleLangPickerBtn() {
    const show = tmPref('showLangPicker');
    tmSetPref('showLangPicker', !show);
    document.documentElement.classList.toggle('tm-hide-lang', show);
    const tog = document.getElementById('toggle-lang-picker');
    if (tog) tog.classList.toggle('on', !show);
}

function toggleDocsLink() {
    const show = tmPref('showDocsLink');
    tmSetPref('showDocsLink', !show);
    _applyDocsLinkVisibility();
}

function _applyDocsLinkVisibility() {
    const show = tmPref('showDocsLink');
    document.documentElement.classList.toggle('tm-hide-docs', !show);
    document.querySelectorAll('.nav-docs-link').forEach(el => el.classList.toggle('hidden', !show));
    const tog = document.getElementById('toggle-docs-link');
    if (tog) tog.classList.toggle('on', show);
}

function toggleApiLink() {
    const show = tmPref('showApiLink');
    tmSetPref('showApiLink', !show);
    _applyApiLinkVisibility();
}

function _applyApiLinkVisibility() {
    const show = tmPref('showApiLink');
    document.documentElement.classList.toggle('tm-hide-api', !show);
    document.querySelectorAll('.nav-api-link').forEach(el => el.classList.toggle('hidden', !show));
    const tog = document.getElementById('toggle-api-link');
    if (tog) tog.classList.toggle('on', show);
}

function renderReleaseNotes(md) {
    function safeUrl(u) {
        try {
            const parsed = new URL(u, window.location.origin);
            if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return '';
            return parsed.href.replace(/["'<>`]/g, encodeURIComponent);
        } catch (e) {
            return '';
        }
    }
    function inline(s) {
        return _esc(s)
            .replace(/\*\*(.+?)\*\*/g, '<strong style="color:var(--text)">$1</strong>')
            .replace(/`([^`]+)`/g, '<code style="background:var(--border);padding:1px 5px;border-radius:3px;font-size:11px;font-family:monospace">$1</code>')
            .replace(/\[([^\]]+)\]\((https?:\/\/[^)]+)\)/g, (m, text, url) => {
                const href = safeUrl(url.replace(/&amp;/g, '&'));
                return href
                    ? `<a href="${_esc(href)}" target="_blank" rel="noopener noreferrer" style="color:var(--accent);text-decoration:none">${text}</a>`
                    : text;
            });
    }
    function isTableRow(l) { const t = l.trim(); return t.startsWith('|') && t.endsWith('|'); }
    function isSepRow(l) { return l.replace(/^\||\|$/g, '').split('|').every(c => /^[\s\-:]+$/.test(c)); }
    function parseCells(l) { return l.replace(/^\||\|$/g, '').split('|').map(c => c.trim()); }

    const lines = md.replace(/\r\n/g, '\n').split('\n');
    let html = '', inList = false, i = 0;

    while (i < lines.length) {
        const line = lines[i].trimEnd();

        if (isTableRow(line)) {
            if (inList) { html += '</ul>'; inList = false; }
            const block = [];
            while (i < lines.length && isTableRow(lines[i].trimEnd())) { block.push(lines[i].trimEnd()); i++; }
            const rows = block.filter(l => !isSepRow(l));
            if (rows.length) {
                html += '<table style="width:100%;border-collapse:collapse;font-size:11px;margin:6px 0">';
                rows.forEach((row, idx) => {
                    const tag = idx === 0 ? 'th' : 'td';
                    const st  = idx === 0
                        ? 'padding:3px 8px;border-bottom:1px solid var(--border);color:var(--text);font-weight:600;text-align:start;white-space:nowrap'
                        : 'padding:3px 8px;border-bottom:1px solid var(--border);color:var(--muted)';
                    html += '<tr>' + parseCells(row).map(c => `<${tag} style="${st}">${inline(c)}</${tag}>`).join('') + '</tr>';
                });
                html += '</table>';
            }
            continue;
        }

        if (/^>\s?/.test(line)) {
            if (inList) { html += '</ul>'; inList = false; }
            const quote = [];
            while (i < lines.length && /^>\s?/.test(lines[i].trimEnd())) {
                quote.push(lines[i].trimEnd().replace(/^>\s?/, ''));
                i++;
            }
            const ALERTS = {
                NOTE:      ['var(--accent)',   'ph-info'],
                TIP:       ['var(--green)',  'ph-lightbulb'],
                IMPORTANT: ['var(--purple)', 'ph-seal-warning'],
                WARNING:   ['var(--orange)', 'ph-warning'],
                CAUTION:   ['var(--red)',    'ph-prohibit'],
            };
            const tag  = quote.length ? quote[0].trim().match(/^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]$/i) : null;
            const key  = tag ? tag[1].toUpperCase() : null;
            const col  = key ? ALERTS[key][0] : 'var(--accent)';
            const body = (key ? quote.slice(1) : quote).filter(l => l.trim()).map(inline).join('<br>');
            const head = key
                ? `<div style="font-weight:700;color:${col};display:flex;align-items:center;gap:5px;margin-bottom:3px">`
                    + `<i class="ph-bold ${ALERTS[key][1]}"></i>${_esc(key.charAt(0) + key.slice(1).toLowerCase())}</div>`
                : '';
            html += `<div style="margin:8px 0;padding:7px 10px;border-inline-start:3px solid ${col};`
                + `background:color-mix(in srgb, ${col} 8%, transparent);border-start-start-radius:0; border-start-end-radius:4px; border-end-end-radius:4px; border-end-start-radius:0;`
                + `font-size:11px;color:var(--muted)">${head}${body}</div>`;
            continue;
        }

        if (/^---+$/.test(line.trim())) {
            if (inList) { html += '</ul>'; inList = false; }
            html += '<hr style="border:none;border-top:1px solid var(--border);margin:10px 0">';
            i++; continue;
        }

        if (/^#{1,4} /.test(line)) {
            if (inList) { html += '</ul>'; inList = false; }
            const lvl   = line.match(/^(#{1,4}) /)[1].length;
            const text  = inline(line.replace(/^#{1,4} /, ''));
            const sz    = lvl <= 2 ? '12px' : '11px';
            const mt    = lvl <= 2 ? '14px' : '10px';
            const extra = lvl <= 2 ? 'border-bottom:1px solid var(--border);padding-bottom:4px;' : '';
            html += `<div style="font-weight:700;color:var(--text);font-size:${sz};margin:${mt} 0 4px;${extra}">${text}</div>`;
            i++; continue;
        }

        if (/^[-*] /.test(line)) {
            if (!inList) { html += '<ul style="margin:4px 0 6px;padding-inline-start:16px;list-style:disc">'; inList = true; }
            html += `<li style="margin:2px 0;color:var(--text)">${inline(line.replace(/^[-*] /, ''))}</li>`;
            i++; continue;
        }

        if (line.trim() === '') {
            if (inList) { html += '</ul>'; inList = false; }
            i++; continue;
        }

        if (inList) { html += '</ul>'; inList = false; }
        html += `<p style="margin:3px 0;color:var(--muted)">${inline(line)}</p>`;
        i++;
    }

    if (inList) html += '</ul>';
    return html;
}

function _uiPref(key) { return tmPref(key); }

function _applyEntrypointsVisibility() {
    const bar  = document.getElementById('entrypointsBar');
    const list = document.getElementById('entrypointsList');
    if (!bar) return;
    const hasData = list && list.children.length > 0;
    bar.classList.toggle('hidden', !_uiPref('showEntrypoints') || !hasData);
}

function applyUiPrefs() {
    const html = document.documentElement;
    const showStats = _uiPref('showStatCards');
    const compact = tmPref('compactStatCards');
    html.classList.toggle('tm-hide-stats', !showStats);
    html.classList.toggle('tm-compact-stats', compact);
    html.classList.toggle('tm-hide-entrypoints', !_uiPref('showEntrypoints'));
    html.classList.toggle('tm-hide-pq', !_uiPref('showPqCard'));
    if (_uiPref('showPqCard') && typeof _sdPqLoad === 'function') _sdPqLoad();
    const _act = document.querySelector('.tab-content.active');
    html.classList.toggle('tm-stats-here', !!_act && _statTabSet().has(_act.id.replace(/^tab-/, '')));
    const _pref = tmPref('layoutMode');
    html.classList.toggle('tm-fixed', _pref === 'fixed' || _pref === 'classic');
    syncDetailDock();
    buildSideNav();
    placeStatCards();
    const statsPanelEl = document.getElementById('statsPanel');
    if (statsPanelEl) statsPanelEl.classList.toggle('hidden', !showStats);
    _applyEntrypointsVisibility();
    const overviewSection = document.getElementById('overviewSection');
    const barEl = document.getElementById('entrypointsBar');
    const barShown = !!barEl && !barEl.classList.contains('hidden');
    if (overviewSection) overviewSection.classList.toggle('hidden', !showStats && !barShown);
    const panel = document.getElementById('statsPanel');
    if (panel) panel.classList.toggle('sig-compact', compact);
    const logPanel = document.getElementById('logStatsPanel');
    if (logPanel) logPanel.classList.toggle('sig-compact', compact);
}

function loadUiTogglesIntoModal() {
    const on = _statTabSet();
    STAT_TABS.forEach(t => {
        const b = document.getElementById('scope-stats-' + t);
        if (b) b.className = 'proto-btn' + (on.has(t) ? ' active-http' : '');
    });
    const _lm = tmPref('layoutMode');
    const layout = (_lm === 'fixed' || _lm === 'classic') ? 'fixed' : 'fluid';
    const lFl = document.getElementById('layout-fluid');
    const lFx = document.getElementById('layout-fixed');
    if (lFl) lFl.className = 'proto-btn' + (layout === 'fluid' ? ' active-http' : '');
    if (lFx) lFx.className = 'proto-btn' + (layout === 'fixed' ? ' active-http' : '');
    const dens = tmPref('dashPodDensity') === 'icons' ? 'icons' : 'list';
    const dL = document.getElementById('dashdens-list');
    const dI = document.getElementById('dashdens-icons');
    if (dL) dL.className = 'proto-btn' + (dens === 'list' ? ' active-http' : '');
    if (dI) dI.className = 'proto-btn' + (dens === 'icons' ? ' active-http' : '');
    const sc = document.getElementById('toggle-ui-statcards');
    const ep = document.getElementById('toggle-ui-entrypoints');
    const cs = document.getElementById('toggle-ui-compact-stats');
    const sh = document.getElementById('toggle-shortcuts-btn');
    if (sc) sc.classList.toggle('on', _uiPref('showStatCards'));
    if (ep) ep.classList.toggle('on', _uiPref('showEntrypoints'));
    const pqt = document.getElementById('toggle-ui-pq');
    if (pqt) pqt.classList.toggle('on', _uiPref('showPqCard'));
    if (cs) cs.classList.toggle('on', tmPref('compactStatCards'));
    if (sh) sh.classList.toggle('on', tmPref('showShortcutsBtn'));
    const ipd = document.getElementById('toggle-ipdiag-btn');
    if (ipd) ipd.classList.toggle('on', tmPref('showIpDiagBtn'));
    const lp = document.getElementById('toggle-lang-picker');
    if (lp) lp.classList.toggle('on', tmPref('showLangPicker'));
    const ri = document.getElementById('toggle-route-icons');
    if (ri) ri.classList.toggle('on', tmPref('showRouteIcons'));
    loadGeoipSettings();
}

function toggleUiPref(key) {
    tmSetPref(key, !tmPref(key));
    applyUiPrefs();
    loadUiTogglesIntoModal();
}

function setLayoutMode(v) {
    tmSetPref('layoutMode', v);
    loadUiTogglesIntoModal();
    applyUiPrefs();
    _rerenderCardGrids();
}

function _rerenderCardGrids() {
    if (typeof renderRouteGrid === 'function' && window._lastRenderedApps) {
        renderRouteGrid(window._lastRenderedApps);
        if (typeof filterRoutes === 'function') filterRoutes();
    }
    if (typeof renderMwGrid === 'function' && typeof _allMiddlewares !== 'undefined' && _allMiddlewares) {
        renderMwGrid(_allMiddlewares);
        if (typeof filterMw === 'function') filterMw();
    }
    if (typeof renderServicesTable === 'function' && typeof _allServices !== 'undefined' && _allServices.length) {
        renderServicesTable();
    }
    if (typeof renderCertCards === 'function' && typeof _allCerts !== 'undefined' && _allCerts.length) {
        renderCertCards();
    }
    if (typeof renderTlsOptions === 'function' && typeof _tlsOptions !== 'undefined' && _tlsOptions.length) {
        renderTlsOptions(_tlsOptions);
    }
    if (typeof rerenderStaticBody === 'function') rerenderStaticBody();
    if (typeof renderPluginCards === 'function' && typeof _allPlugins !== 'undefined' && _allPlugins.length) {
        renderPluginCards();
    }
    const active = document.querySelector('.tab-content.active');
    if (active && typeof switchTab === 'function') switchTab(active.id.replace(/^tab-/, ''));
}

function toggleStatTab(tab) {
    const on = _statTabSet();
    if (on.has(tab)) on.delete(tab); else on.add(tab);
    tmSetPref('statBarScope', STAT_TABS.filter(t => on.has(t)).join(',') || 'none');
    applyUiPrefs();
    loadUiTogglesIntoModal();
    placeStatCards();
}

function setDashPodDensity(v) {
    tmSetPref('dashPodDensity', v);
    loadUiTogglesIntoModal();
    if (typeof window.dashDrawOptions === 'function') window.dashDrawOptions();
    if (typeof window.refreshDashboardTab === 'function') window.refreshDashboardTab();
}

let _otpEnabled = false;

async function loadOtpStatus() {
    try {
        const res  = await fetch('/api/auth/otp/status');
        const data = await res.json();
        _otpEnabled = !!data.otp_enabled;
        const label = document.getElementById('otpStatusLabel');
        const btn   = document.getElementById('otpToggleBtnLabel');
        if (label) {
            label.textContent  = _otpEnabled ? tc('label', 'Enabled') : tc('label', 'Disabled');
            label.style.color  = _otpEnabled ? 'var(--green)' : 'var(--muted)';
        }
        if (btn) btn.textContent = _otpEnabled ? t('Disable 2FA') : t('Enable 2FA');
    } catch(e) {}
}

async function otpToggleFlow() {
    if (_otpEnabled) {
        if (!await _confirm(t('Disable two-factor authentication?'), t('Disable 2FA'), tc('button', 'Disable'))) return;
        try {
            const res  = await tmConfirmedFetch('/api/auth/otp/disable', { method: 'POST', headers: _csrfHeaders() });
            if (!res) return;
            if (!res.ok) { showToast(await _errText(res, t('Could not disable 2FA')), 'error'); return; }
            const data = await res.json();
            if (data.success) { showToast(t('2FA disabled'), 'success'); loadOtpStatus(); }
            else showToast(data.error || data.message || t('Could not disable 2FA'), 'error');
        } catch(e) { showToast(_netErrText(e, t('Could not disable 2FA')), 'error'); }
        return;
    }
    try {
        const res  = await tmConfirmedFetch('/api/auth/otp/setup', { method: 'POST', headers: _csrfHeaders() });
        if (!res) return;
        if (!res.ok) { showToast(await _errText(res, t('Failed to start 2FA setup')), 'error'); return; }
        const data = await res.json();
        if (data.error) { showToast(data.error, 'error'); return; }

        document.getElementById('otpManualSecret').textContent = data.secret;
        const canvas = document.getElementById('otpQrCanvas');
        canvas.innerHTML = '';
        const qrDiv = document.createElement('div');
        canvas.appendChild(qrDiv);

        if (typeof QRCode !== 'undefined') {
            new QRCode(qrDiv, { text: data.uri, width: 160, height: 160, correctLevel: QRCode.CorrectLevel.M });
        } else {
            qrDiv.innerHTML = `<div class="text-xs" style="color:var(--muted)">${th('Manual entry: use the secret below.')}</div>`;
        }

        const flow = document.getElementById('otpSetupFlow');
        flow.style.display = 'flex';
        flow.classList.remove('hidden');
        document.getElementById('otpVerifyCode').value = '';
        const msg = document.getElementById('otpSetupMsg');
        if (msg) msg.classList.add('hidden');
    } catch(e) { showToast(_netErrText(e, t('Failed to start 2FA setup')), 'error'); }
}

async function otpConfirmEnable() {
    const code = (document.getElementById('otpVerifyCode').value || '').trim();
    const msg  = document.getElementById('otpSetupMsg');
    const show = (text, ok) => {
        msg.textContent = text;
        msg.style.background = ok ? 'rgba(63,185,80,0.1)' : 'rgba(248,81,73,0.1)';
        msg.style.border     = ok ? '1px solid rgba(63,185,80,0.3)' : '1px solid rgba(248,81,73,0.3)';
        msg.style.color      = ok ? 'var(--green)' : 'var(--red)';
        msg.classList.remove('hidden');
    };
    if (!code || code.length !== 6) return show(t('Enter the 6-digit code.'), false);
    try {
        const res  = await fetch('/api/auth/otp/enable', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': _csrfHeaders()['X-CSRF-Token'] },
            body: JSON.stringify({ code })
        });
        if (!res.ok) return show(await _errText(res, t('Could not enable 2FA')), false);
        const data = await res.json();
        if (data.success) {
            show(t('2FA enabled successfully!'), true);
            setTimeout(() => { otpCancelSetup(); loadOtpStatus(); }, 1200);
        } else {
            show(data.error || t('Invalid code. Try again.'), false);
        }
    } catch(e) { show(_netErrText(e, t('Could not enable 2FA')), false); }
}

function otpCancelSetup() {
    const flow = document.getElementById('otpSetupFlow');
    flow.style.display = 'none';
    flow.classList.add('hidden');
}

async function loadOidcStatus() {
    try {
        const res  = await fetch('/api/auth/oidc');
        const data = await res.json();
        const label = document.getElementById('oidcStatusLabel');
        const btn   = document.getElementById('oidcToggleBtn');
        const isOn  = !!data.oidc_enabled;
        if (label) { label.textContent = isOn ? tc('label', 'Enabled') : tc('label', 'Disabled'); label.dataset.state = isOn ? 'on' : 'off'; label.style.color = isOn ? 'var(--green)' : 'var(--muted)'; }
        if (btn)   btn.textContent = isOn ? tc('button', 'Disable') : tc('button', 'Enable');
        const set = e => { const el = document.getElementById(e[0]); if (el) el.value = e[1] || ''; };
        set(['oidcProviderUrl', data.oidc_provider_url]);
        set(['oidcClientId',    data.oidc_client_id]);
        set(['oidcDisplayName', data.oidc_display_name]);
        set(['oidcAllowedEmails', data.oidc_allowed_emails]);
        set(['oidcAllowedGroups', data.oidc_allowed_groups]);
        set(['oidcGroupsClaim', data.oidc_groups_claim]);
        const _anyEl = document.getElementById('oidcAllowAny'); if (_anyEl) _anyEl.checked = !!data.oidc_allow_any_authenticated;
        const _httpEl = document.getElementById('oidcAllowHttp'); if (_httpEl) _httpEl.checked = !!data.oidc_allow_http;
        const _autoEl = document.getElementById('oidcAutoLogin'); if (_autoEl) _autoEl.checked = !!data.oidc_auto_login;
        document.getElementById('oidcClientSecret') && (document.getElementById('oidcClientSecret').value = '');
        const secretLabel = document.getElementById('oidcSecretSetLabel');
        if (secretLabel) secretLabel.classList.toggle('hidden', !data.oidc_client_secret_set);
    } catch(e) {}
}

async function oidcToggleEnabled() {
    const btn   = document.getElementById('oidcToggleBtn');
    const label = document.getElementById('oidcStatusLabel');
    const isOn  = !!label && label.dataset.state === 'on';
    const url   = document.getElementById('oidcProviderUrl')?.value.trim() || '';
    const id    = document.getElementById('oidcClientId')?.value.trim() || '';
    const sec   = document.getElementById('oidcClientSecret')?.value.trim() || '';
    const disp  = document.getElementById('oidcDisplayName')?.value.trim() || 'OIDC';
    const ae    = document.getElementById('oidcAllowedEmails')?.value.trim() || '';
    const ag    = document.getElementById('oidcAllowedGroups')?.value.trim() || '';
    const gc    = document.getElementById('oidcGroupsClaim')?.value.trim() || 'groups';
    const any   = document.getElementById('oidcAllowAny')?.checked || false;
    const auto  = document.getElementById('oidcAutoLogin')?.checked || false;
    const http  = document.getElementById('oidcAllowHttp')?.checked || false;
    try {
        const res = await tmConfirmedFetch('/api/auth/oidc', {
            method: 'POST',
            headers: {'Content-Type': 'application/json', 'X-CSRF-Token': _csrfHeaders()['X-CSRF-Token']},
            body: JSON.stringify({ oidc_enabled: !isOn, oidc_provider_url: url, oidc_client_id: id, oidc_client_secret: sec, oidc_display_name: disp, oidc_allowed_emails: ae, oidc_allowed_groups: ag, oidc_groups_claim: gc, oidc_allow_any_authenticated: any, oidc_auto_login: auto, oidc_allow_http: http })
        });
        if (!res) return;
        if (!res.ok) { showToast(await _errText(res, t('Failed to update OIDC')), 'error'); return; }
        const data = await res.json();
        if (data.ok) {
            if (data.reauth_required) return _redirectToLoginAfterAuthEnable(t('OIDC enabled'));
            loadOidcStatus();
        } else {
            showToast(data.error || data.message || t('Failed to update OIDC'), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Failed to update OIDC')), 'error'); }
}

function _redirectToLoginAfterAuthEnable(what) {
    showToast(t('{what} - authentication is now required, redirecting to sign in', { what }), 'info');
    setTimeout(() => { window.location.href = tmUrl('/login'); }, 1200);
}

async function saveOidcConfig() {
    const url  = document.getElementById('oidcProviderUrl')?.value.trim() || '';
    const id   = document.getElementById('oidcClientId')?.value.trim() || '';
    const sec  = document.getElementById('oidcClientSecret')?.value.trim() || '';
    const disp = document.getElementById('oidcDisplayName')?.value.trim() || 'OIDC';
    const ae   = document.getElementById('oidcAllowedEmails')?.value.trim() || '';
    const ag   = document.getElementById('oidcAllowedGroups')?.value.trim() || '';
    const gc   = document.getElementById('oidcGroupsClaim')?.value.trim() || 'groups';
    const any  = document.getElementById('oidcAllowAny')?.checked || false;
    const auto = document.getElementById('oidcAutoLogin')?.checked || false;
    const http = document.getElementById('oidcAllowHttp')?.checked || false;
    const label = document.getElementById('oidcStatusLabel');
    const isOn  = !!label && label.dataset.state === 'on';
    try {
        const res = await tmConfirmedFetch('/api/auth/oidc', {
            method: 'POST',
            headers: {'Content-Type': 'application/json', 'X-CSRF-Token': _csrfHeaders()['X-CSRF-Token']},
            body: JSON.stringify({ oidc_enabled: isOn, oidc_provider_url: url, oidc_client_id: id, oidc_client_secret: sec, oidc_display_name: disp, oidc_allowed_emails: ae, oidc_allowed_groups: ag, oidc_groups_claim: gc, oidc_allow_any_authenticated: any, oidc_auto_login: auto, oidc_allow_http: http })
        });
        if (!res) return;
        if (!res.ok) { showToast(await _errText(res, t('Failed to save OIDC config')), 'error'); return; }
        const data = await res.json();
        if (data.ok) {
            if (data.reauth_required) return _redirectToLoginAfterAuthEnable(t('OIDC saved'));
            const msg = document.getElementById('oidcSavedMsg');
            if (msg) { msg.classList.remove('hidden'); setTimeout(() => msg.classList.add('hidden'), 2500); }
            loadOidcStatus();
        } else {
            showToast(data.error || data.message || t('Failed to save OIDC config'), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Failed to save OIDC config')), 'error'); }
}

async function testOidcProvider() {
    const url    = document.getElementById('oidcProviderUrl')?.value.trim() || '';
    const result = document.getElementById('oidcTestResult');
    if (!url) return;
    if (result) { result.textContent = tc('label', 'Testing…'); result.style.color = 'var(--muted)'; }
    try {
        const res  = await fetch('/api/auth/oidc/test', {
            method: 'POST',
            headers: {'Content-Type': 'application/json', 'X-CSRF-Token': _csrfHeaders()['X-CSRF-Token']},
            body: JSON.stringify({ provider_url: url, allow_http: document.getElementById('oidcAllowHttp')?.checked || false })
        });
        const data = await res.json();
        if (result) {
            result.textContent = data.ok
                ? t('Provider reachable - issuer: {issuer}. Credentials are not checked until you sign in.', { issuer: data.issuer })
                : t('Error: {error}', { error: data.error });
            result.style.color = data.ok ? 'var(--green)' : 'var(--red)';
        }
    } catch(e) {
        if (result) { result.textContent = _netErrText(e, t('Request failed')); result.style.color = 'var(--red)'; }
    }
}

let _agentWizId   = null;
let _agentWizKey  = null;
let _agentWizStep = 0;
let _agentRestartMethod = '';

async function refreshAgentRegistry() {
    try {
        const res = await fetch('/api/agents');
        if (!res.ok) return;
        const data = await res.json();
        if (typeof updateServerSwitcher === 'function') updateServerSwitcher(data.agents || []);
    } catch (e) {}
}

async function loadAgentsList() {
    const body = document.getElementById('agentsListBody');
    if (!body) return;
    document.getElementById('agentListView').style.display    = 'flex';
    document.getElementById('agentWizardView').style.display  = 'none';
    document.getElementById('agentKeysView').style.display    = 'none';
    try {
        const res  = await fetch('/api/agents');
        if (!res.ok) {
            body.innerHTML = `<div class="text-center py-6 text-xs" style="color:var(--red)">${_esc(await _errText(res, t('Failed to load agents')))}</div>`;
            return;
        }
        const data = await res.json();
        const agents = data.agents || [];
        if (!agents.length) {
            body.innerHTML = `<div class="text-center py-8" style="color:var(--muted)"><i class="ph-light ph-robot text-4xl block mb-2 opacity-30"></i><p class="text-xs font-medium mb-1">${th('No agents configured')}</p><p class="text-xs">${th('Add a remote agent to manage multiple Traefik instances from one TM.')}</p></div>`;
            updateServerSwitcher(agents);
            return;
        }
        body.innerHTML = agents.map(a => `
            <div class="sc-set" data-agent-id="${_esc(a.id)}">
                <div class="sc-set-l">
                    <div class="flex items-center gap-2">
                        <span class="w-2 h-2 rounded-full flex-shrink-0" id="agent-dot-${_esc(a.id)}" style="background:var(--muted)"></span>
                        <span class="agent-name-label sc-set-n truncate" id="agent-name-${_esc(a.id)}">${_esc(a.name)}</span>
                    </div>
                    <div class="flex items-center gap-1">
                        <span class="agent-url-label sc-set-d truncate">${_esc(a.url)}</span>
                    </div>
                    <div class="agent-link" id="agent-link-${_esc(a.id)}"></div>
                </div>
                <div class="sc-set-v">
                    <button onclick="openAgentKeys(${_jsArg(a.id)},${_jsArg(a.name)})" class="btn-icon" title="${th('API Keys')}"><i class="ph-bold ph-key text-xs"></i></button>
                    <button onclick="openAgentSetup(${_jsArg(a.id)})" class="btn-icon" title="${th('Edit Settings')}"><i class="ph-bold ph-gear text-xs"></i></button>
                    <button onclick="deleteAgent(${_jsArg(a.id)},${_jsArg(a.name)})" class="btn-icon" title="${thc('tooltip', 'Remove')}" style="color:var(--red)"><i class="ph-bold ph-trash text-xs"></i></button>
                </div>
            </div>`).join('');
        agents.forEach(a => { _agentLinkDraw(a, null); pingAgent(a.id, a.url, a); });
        updateServerSwitcher(agents);
    } catch(e) {
        body.innerHTML = `<div class="text-center py-6 text-xs" style="color:var(--red)">${_esc(_netErrText(e, t('Failed to load agents')))}</div>`;
    }
}

let _keysAgentId = null;

function openAgentKeys(agentId, agentName) {
    _keysAgentId = agentId;
    document.getElementById('agentKeysTitle').textContent = th('{agentName} - API Keys', { agentName });
    document.getElementById('agentListView').style.display   = 'none';
    document.getElementById('agentWizardView').style.display = 'none';
    document.getElementById('agentKeysView').style.display   = 'flex';
    hideAddKeyForm();
    loadAgentKeys();
}

function closeAgentKeys() {
    document.getElementById('agentKeysView').style.display = 'none';
    loadAgentsList();
}

async function loadAgentKeys() {
    const list = document.getElementById('agentKeysList');
    if (!list || !_keysAgentId) return;
    list.innerHTML = `<div class="text-xs" style="color:var(--muted)">${thc('label', 'Loading…')}</div>`;
    try {
        const res  = await fetch('/api/agents/proxy/' + _keysAgentId + '/keys', { headers: _csrfHeaders() });
        if (!res.ok) {
            list.innerHTML = `<div class="text-xs" style="color:var(--red)">${_esc(await _errText(res, t('Failed to load keys')))}</div>`;
            return;
        }
        const data = await res.json();
        const keys = data.keys || [];
        if (!keys.length) {
            list.innerHTML = `<div class="text-center py-6 text-xs" style="color:var(--muted)">${th('No API keys yet. Add one to allow external clients like the mobile app to connect to this agent.')}</div>`;
            return;
        }
        list.innerHTML = keys.map(k => `
            <div class="sc-set">
                <div class="sc-set-l">
                    <div class="sc-set-n">${_esc(k.name)}</div>
                    <div class="sc-set-d">${th('Created {date}', { date: tmDate(k.created_at) }) + (k.last_used_at ? ' &middot; ' + th('Last used {date}', { date: tmDate(k.last_used_at) }) : '')}</div>
                </div>
                <div class="sc-set-v"><button onclick="deleteAgentKey(${_jsArg(_keysAgentId)},${_jsArg(k.id)},${_jsArg(k.name)})" class="btn-icon flex-shrink-0" title="${thc('tooltip', 'Revoke')}" style="color:var(--red)"><i class="ph-bold ph-trash text-xs"></i></button></div>
            </div>`).join('');
    } catch(e) {
        list.innerHTML = `<div class="text-xs" style="color:var(--red)">${_esc(_netErrText(e, t('Failed to load keys')))}</div>`;
    }
}

function showAddKeyForm() {
    const form = document.getElementById('agentKeysAddForm');
    if (form) { form.style.display = 'flex'; }
    document.getElementById('agentKeyNameInput').value = '';
    document.getElementById('agentKeyNewDisplay').style.display = 'none';
    document.getElementById('agentKeyCreateErr').style.display  = 'none';
    document.getElementById('agentKeyCreateBtn').textContent = tc('button', 'Create');
    setTimeout(() => document.getElementById('agentKeyNameInput').focus(), 50);
}

function hideAddKeyForm() {
    const form = document.getElementById('agentKeysAddForm');
    if (form) form.style.display = 'none';
}

async function createAgentKey() {
    const name = document.getElementById('agentKeyNameInput').value.trim();
    const errEl = document.getElementById('agentKeyCreateErr');
    if (!name) { errEl.textContent = t('Enter a name for this key'); errEl.style.display = ''; return; }
    const btn = document.getElementById('agentKeyCreateBtn');
    btn.disabled = true; btn.textContent = tc('button', 'Creating…');
    errEl.style.display = 'none';
    try {
        const res  = await tmConfirmedFetch('/api/agents/proxy/' + _keysAgentId + '/keys', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify({ name })
        });
        if (!res) { btn.disabled = false; btn.textContent = tc('button', 'Create'); return; }
        if (!res.ok) { errEl.textContent = await _errText(res, t('Failed to create key')); errEl.style.display = ''; btn.disabled = false; btn.textContent = tc('button', 'Create'); return; }
        const data = await res.json();
        if (!data.ok) { errEl.textContent = data.error || data.message || t('Failed to create key'); errEl.style.display = ''; btn.disabled = false; btn.textContent = tc('button', 'Create'); return; }
        document.getElementById('agentKeyNewValue').textContent = data.key;
        document.getElementById('agentKeyNewDisplay').style.display = 'flex';
        btn.textContent = tc('button', 'Done');
        btn.onclick = () => { hideAddKeyForm(); loadAgentKeys(); btn.onclick = createAgentKey; };
        btn.disabled = false;
    } catch(e) {
        errEl.textContent = _netErrText(e, t('Failed to create key')); errEl.style.display = '';
        btn.disabled = false; btn.textContent = tc('button', 'Create');
    }
}

function copyNewAgentKey() {
    const val = document.getElementById('agentKeyNewValue').textContent;
    _writeClipboard(val).then(() => showToast(t('Key copied'), 'success')).catch(_copyFailed);
}

async function deleteAgentKey(agentId, keyId, keyName) {
    if (!await _confirm(t('Revoke key "{keyName}"? Any client using it will lose access immediately.', { keyName }), t('Revoke Key'), tc('button', 'Revoke'))) return;
    try {
        const res  = await fetch('/api/agents/proxy/' + agentId + '/keys/' + keyId, { method: 'DELETE', headers: _csrfHeaders() });
        if (!res.ok) { showToast(await _errText(res, t('Revoke failed')), 'error'); return; }
        const data = await res.json();
        if (data.ok) { showToast(t('Key revoked'), 'success'); loadAgentKeys(); }
        else showToast(t('Revoke failed: {error}', { error: data.error || data.message || t('the server did not say why') }), 'error');
    } catch(e) { showToast(_netErrText(e, t('Revoke failed')), 'error'); }
}

async function loadActiveAgentKeys() {
    if (!_activeAgent) return;
    const server = _serverNow();
    const sub = document.getElementById('agentKeysSubtitle');
    if (sub) sub.textContent = _activeAgent.name;
    hideActiveAgentAddKeyForm();
    const list = document.getElementById('activeAgentKeysList');
    if (!list) return;
    list.innerHTML = `<div class="text-xs" style="color:var(--muted)">${thc('label', 'Loading…')}</div>`;
    try {
        const res  = await fetch('/api/agents/proxy/' + _activeAgent.id + '/keys', { headers: _csrfHeaders() });
        if (!res.ok) {
            list.innerHTML = `<div class="text-xs" style="color:var(--red)">${_esc(await _errText(res, t('Failed to load keys')))}</div>`;
            return;
        }
        const data = await res.json();
        if (server !== _serverNow()) return;
        const keys = data.keys || [];
        if (!keys.length) {
            list.innerHTML = `<div class="text-center py-6 text-xs" style="color:var(--muted)">${th('No API keys yet.{line_break}Add one to let external clients like the mobile app connect directly to this agent.', { line_break: tmHtml(`<br>`) })}</div>`;
            return;
        }
        list.innerHTML = keys.map(k => `
            <div class="sc-set">
                <div class="sc-set-l">
                    <div class="sc-set-n">${_esc(k.name)}</div>
                    <div class="sc-set-d">${th('Created {date}', { date: tmDate(k.created_at) }) + (k.last_used_at ? ' &middot; ' + th('Last used {date}', { date: tmDate(k.last_used_at) }) : '')}</div>
                </div>
                <div class="sc-set-v"><button onclick="deleteActiveAgentKey(${_jsArg(k.id)},${_jsArg(k.name)})" class="btn-icon flex-shrink-0" title="${thc('tooltip', 'Revoke')}" style="color:var(--red)"><i class="ph-bold ph-trash text-xs"></i></button></div>
            </div>`).join('');
    } catch(e) {
        list.innerHTML = `<div class="text-xs" style="color:var(--red)">${_esc(_netErrText(e, t('Failed to load keys')))}</div>`;
    }
}

function showActiveAgentAddKeyForm() {
    const form = document.getElementById('activeAgentKeysAddForm');
    if (form) form.style.display = 'flex';
    document.getElementById('activeAgentKeyNameInput').value = '';
    document.getElementById('activeAgentKeyNewDisplay').style.display = 'none';
    document.getElementById('activeAgentKeyCreateErr').style.display  = 'none';
    const btn = document.getElementById('activeAgentKeyCreateBtn');
    btn.textContent = tc('button', 'Create'); btn.onclick = createActiveAgentKey;
    setTimeout(() => document.getElementById('activeAgentKeyNameInput').focus(), 50);
}

function hideActiveAgentAddKeyForm() {
    const form = document.getElementById('activeAgentKeysAddForm');
    if (form) form.style.display = 'none';
}

async function createActiveAgentKey() {
    if (!_activeAgent) return;
    const name = document.getElementById('activeAgentKeyNameInput').value.trim();
    const errEl = document.getElementById('activeAgentKeyCreateErr');
    if (!name) { errEl.textContent = t('Enter a name for this key'); errEl.style.display = ''; return; }
    const btn = document.getElementById('activeAgentKeyCreateBtn');
    btn.disabled = true; btn.textContent = tc('button', 'Creating…');
    errEl.style.display = 'none';
    try {
        const res  = await tmConfirmedFetch('/api/agents/proxy/' + _activeAgent.id + '/keys', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify({ name })
        });
        if (!res) { btn.disabled = false; btn.textContent = tc('button', 'Create'); return; }
        if (!res.ok) { errEl.textContent = await _errText(res, t('Failed to create key')); errEl.style.display = ''; btn.disabled = false; btn.textContent = tc('button', 'Create'); return; }
        const data = await res.json();
        if (!data.ok) { errEl.textContent = data.error || data.message || t('Failed to create key'); errEl.style.display = ''; btn.disabled = false; btn.textContent = tc('button', 'Create'); return; }
        document.getElementById('activeAgentKeyNewValue').textContent = data.key;
        document.getElementById('activeAgentKeyNewDisplay').style.display = 'flex';
        btn.textContent = tc('button', 'Done'); btn.disabled = false;
        btn.onclick = () => { hideActiveAgentAddKeyForm(); loadActiveAgentKeys(); btn.onclick = createActiveAgentKey; };
    } catch(e) {
        errEl.textContent = _netErrText(e, t('Failed to create key')); errEl.style.display = '';
        btn.disabled = false; btn.textContent = tc('button', 'Create');
    }
}

function copyActiveAgentKey() {
    const val = document.getElementById('activeAgentKeyNewValue').textContent;
    _writeClipboard(val).then(() => showToast(t('Key copied'), 'success')).catch(_copyFailed);
}

async function deleteActiveAgentKey(keyId, keyName) {
    if (!_activeAgent) return;
    if (!await _confirm(t('Revoke key "{keyName}"? Any client using it will lose access immediately.', { keyName }), t('Revoke Key'), tc('button', 'Revoke'))) return;
    try {
        const res  = await fetch('/api/agents/proxy/' + _activeAgent.id + '/keys/' + keyId, { method: 'DELETE', headers: _csrfHeaders() });
        if (!res.ok) { showToast(await _errText(res, t('Revoke failed')), 'error'); return; }
        const data = await res.json();
        if (data.ok) { showToast(t('Key revoked'), 'success'); loadActiveAgentKeys(); }
        else showToast(t('Revoke failed: {error}', { error: data.error || data.message || t('the server did not say why') }), 'error');
    } catch(e) { showToast(_netErrText(e, t('Revoke failed')), 'error'); }
}

function _agentLinkDraw(a, d) {
    const box = document.getElementById('agent-link-' + a.id);
    if (!box) return;
    if (d && d.pq_link) a.pq_link = d.pq_link;
    const plain = !/^https:/i.test(a.url), only = a.pq_link === 'require', link = plain ? 'none' : d && d.link || '', refused = only && link === 'classic';
    const open = !plain && !a.pq_link && !!link && (a.linkTries || 0) < 12;
    const [state, label] = plain ? ['unknown', t('Not TLS')] : link === 'pq' ? ['pq', t('Post-quantum')] : link === 'classic' ? ['classic', t('Classic')] : ['unknown', d ? t('Connection not known') : t('Checking…')];
    const note = plain ? t('Traefik Manager cannot judge the network below an HTTP address, for example a VPN.')
        : refused ? t('Its address no longer offers post-quantum encryption, so Traefik Manager does not send its key.')
            : only ? t('Its key is only sent over post-quantum encryption.') : open ? t('Being checked…') : !link && a.pq_link !== 'allow' ? '' : link === 'classic' ? t('Its address does not offer post-quantum encryption.') : t('It also accepts older encryption.');
    const held = box.contains(document.activeElement);
    box.innerHTML = `<span class="pq-seen pq-seen-${_esc(state)}">${_esc(label)}${d && d.curve ? ` <span dir="ltr">${_esc(d.curve)}</span>` : ''}</span><p class="${refused ? 'pqw-warn' : ''}">${_esc(note)}</p>`
        + (refused ? `<button type="button" class="btn-secondary text-xs" data-agent-link="allow">${th('Also accept older encryption')}</button>`
            : plain || open || !only && link !== 'pq' ? '' : `<div class="agent-link-only"><button type="button" class="toggle-switch${only ? ' on' : ''}" role="switch" aria-checked="${only}" aria-labelledby="agent-link-name-${_esc(a.id)} agent-name-${_esc(a.id)}" data-agent-link="${only ? 'allow' : 'require'}"><span class="toggle-knob"></span></button><span id="agent-link-name-${_esc(a.id)}">${th('Post-quantum only')}</span></div>`);
    const button = box.querySelector('[data-agent-link]');
    if (held) button?.focus();
    if (open) {
        clearTimeout(a.linkTimer);
        a.linkTimer = setTimeout(() => { if (box.isConnected && box.getClientRects().length) { a.linkTries = (a.linkTries || 0) + 1; pingAgent(a.id, a.url, a); } }, 5000);
    }
    if (button) button.onclick = async () => {
        if (button.ariaBusy === 'true') return;
        button.ariaBusy = 'true';
        const next = button.dataset.agentLink, done = await setAgentLink(a.id, next);
        button.ariaBusy = 'false';
        if (done) { a.pq_link = next; _agentLinkDraw(a, d); }
        box.querySelector('[data-agent-link]')?.focus();
        if (done) pingAgent(a.id, a.url, a);
    };
}

async function pingAgent(id, url, agent) {
    const dot = document.getElementById('agent-dot-' + id);
    if (!dot) return;
    try {
        const res  = await fetch('/api/agents/' + id + '/health');
        const data = await res.json();
        dot.style.background = data.ok ? 'var(--green)' : 'var(--red)';
        if (agent) _agentLinkDraw(agent, data);
    } catch(e) { if (dot) dot.style.background = 'var(--red)'; }
}


async function deleteAgent(id, name, force) {
    if (!force && !await _confirm(t('Remove agent "{name}"? This only removes it from TM settings - the agent service on the remote server is unaffected.', { name }), t('Remove Agent'), tc('button', 'Remove'))) return;
    try {
        const res  = await tmConfirmedFetch('/api/agents/' + id, { method: 'DELETE', headers: _csrfHeaders(), ...(force ? { body: JSON.stringify({ force: true }) } : {}) });
        if (!res) return;
        if (res.status === 409) {
            const why = await res.json().catch(() => ({}));
            if (why.code !== 'pq_waiting' || !why.may_force || force) { showToast(why.error || t('Remove failed'), 'error'); return; }
            if (await _confirm(why.error, t('Remove Agent'), tc('button', 'Remove anyway'))) deleteAgent(id, name, true);
            return;
        }
        if (!res.ok) { showToast(await _errText(res, t('Remove failed')), 'error'); return; }
        const data = await res.json();
        if (data.ok) { showToast(t('Agent removed'), 'success'); loadAgentsList(); }
        else showToast(t('Remove failed: {error}', { error: data.error || data.message || t('the server did not say why') }), 'error');
    } catch(e) { showToast(_netErrText(e, t('Remove failed')), 'error'); }
}

let _agentAddMode = 'manual';

function startAddAgent() {
    document.getElementById('agentListView').style.display    = 'none';
    document.getElementById('agentWizardView').style.display  = 'none';
    document.getElementById('agentChooserView').style.display = 'flex';
}

function startAgentAdd(mode) {
    _agentAddMode        = mode === 'cli' ? 'cli' : 'manual';
    _agentWizId          = null;
    _agentWizKey         = null;
    _agentWizStep        = 1;
    _agentRestartMethod  = '';
    document.getElementById('agentChooserView').style.display = 'none';
    document.getElementById('agentListView').style.display    = 'none';
    document.getElementById('agentWizardView').style.display  = 'flex';
    document.getElementById('agentWizardTitle').textContent   = _agentAddMode === 'cli'
        ? t('Install with the tm CLI') : t('Add Agent');
    document.getElementById('agentWizardStepPills').style.display = _agentAddMode === 'cli' ? 'none' : '';
    resetAgentWizard();
    showAgentWizStep(1);
}

function _renderAgentCliStep() {
    const name = document.getElementById('agentWizName').value.trim();
    const host = document.getElementById('agentCliHostName');
    if (host) host.textContent = name || t('the remote host');
    const cmd = document.getElementById('agentCliCmd');
    if (cmd) {
        cmd.textContent = `export TMA_API_KEY='${_agentWizKey || ''}'\n`
                        + `curl -fsSL https://get-traefik.xyzlab.dev | bash -s -- --mode agent`;
    }
    const key = document.getElementById('agentCliKey');
    if (key) key.textContent = _agentWizKey || '';
    const res = _agentVerifyEl();
    if (res) { res.textContent = ''; res.style.color = 'var(--muted)'; }
}

function copyAgentCliCmd() {
    _agentCopy(document.getElementById('agentCliCmd').textContent, t('Command copied'));
}

function _agentVerifyEl() {
    const summary = document.getElementById('agentSummaryView');
    if (summary && summary.style.display !== 'none' && summary.offsetParent !== null) {
        return document.getElementById('agentVerifyResultEdit');
    }
    return document.getElementById('agentVerifyResult')
        || document.getElementById('agentVerifyResultEdit');
}

async function verifyAgentInstall() {
    const btn = document.getElementById('agentVerifyBtn');
    const out = _agentVerifyEl();
    if (!_agentWizId || !out) return;
    btn.disabled = true;
    out.style.color = 'var(--muted)';
    out.textContent = tc('label', 'Checking…');
    const say = (text, color) => { out.textContent = text; out.style.color = color; };
    try {
        const health = await fetch('/api/agents/' + _agentWizId + '/health').then(r => r.json());
        if (!health.ok) {
            say(health.error || t('Not reachable yet - check the URL, the port and any firewall.'), 'var(--red)');
            return;
        }
        const keys = await fetch('/api/agents/proxy/' + _agentWizId + '/keys', { headers: _csrfHeaders() });
        if (keys.status === 401) {
            say(t('Reachable, but it is refusing this key. Re-run the command, or rotate the key.'), 'var(--yellow)');
            return;
        }
        const ver = await fetch('/api/agents/proxy/' + _agentWizId + '/traefik/version', { headers: _csrfHeaders() });
        if (!ver.ok) {
            say(t('Agent is up, but it cannot reach Traefik yet.'), 'var(--yellow)');
            return;
        }
        say(t('Connected. The agent is answering and can see Traefik.'), 'var(--green)');
        loadAgentsList();
    } catch (e) {
        say(_netErrText(e, t('Could not check the agent')), 'var(--red)');
    } finally {
        btn.disabled = false;
    }
}

async function openAgentSetup(id, titleOverride) {
    _agentWizId = id;
    _agentWizKey = null;
    document.getElementById('agentListView').style.display   = 'none';
    document.getElementById('agentWizardView').style.display = 'flex';
    document.getElementById('agentWizardTitle').textContent  = titleOverride || t('Setup Commands');
    document.getElementById('agentWizardStepPills').style.display = 'none';
    document.getElementById('agentRotateKeyBanner').style.display = '';
    document.getElementById('agentRotatedKeyDisplay').style.display = 'none';
    document.getElementById('agentRotatedKeyText').textContent = '';
    resetAgentWizardCfgFields();
    showAgentWizStep(3);
    hideAgentComposeConfig();
    document.getElementById('agentWizardTitle').textContent = titleOverride || tc('label', 'Agent');
    document.getElementById('agentWizSaveBtn').style.display = 'inline-flex';
    document.getElementById('agentWizKeyDisplay').textContent = '';
    try {
        const res  = await fetch('/api/agents');
        const data = await res.json();
        const a    = (data.agents || []).find(x => x.id === id);
        if (a) {
            document.getElementById('agCfgTraefikUrl').value = a.traefik_api_url || '';
            document.getElementById('agCfgCertResolver').value = a.cert_resolver || '';
            _applyAgentInstallMethod(a.install_method);
            _agEditOrig = { name: a.name || '', url: a.url || '' };
            document.getElementById('agEditName').value = _agEditOrig.name;
            document.getElementById('agEditUrl').value  = _agEditOrig.url;
            document.getElementById('agEditKey').value  = '';
            _agentIdentityChanged();
            document.getElementById('agCfgTraefikApiUser').value = a.traefik_api_user || '';
            document.getElementById('agCfgTraefikApiPassword').value =
                a.traefik_api_password === '***' ? '' : (a.traefik_api_password || '');
            document.getElementById('agCfgGitCommitMessage').value = a.git_backup_commit_message || '';
            const tlsEl = document.getElementById('agCfgInsecureTLS');
            if (tlsEl) { tlsEl.classList.toggle('on', !!a.traefik_insecure_skip_verify); }
            document.getElementById('agCfgAcmeWritable')?.classList.toggle('on', !!a.acme_writable);
            document.getElementById('agCfgConfigPath').value = a.config_path || '';
            if (a.static_config_path) document.getElementById('agCfgStaticPath').value  = a.static_config_path;
            if (a.backup_dir)         document.getElementById('agCfgBackupDir').value   = a.backup_dir;
            if (a.backup_keep_count)  { const el = document.getElementById('agCfgKeepCount'); if (el) el.value = a.backup_keep_count; }
            if (a.acme_json_path)     document.getElementById('agCfgAcmePath').value    = a.acme_json_path;
            if (a.access_log_path)    document.getElementById('agCfgLogPath').value     = a.access_log_path;
            if (a.plugins_dir)        document.getElementById('agCfgPluginsDir').value  = a.plugins_dir;
            if (a.docker_host)        document.getElementById('agCfgDockerHost').value  = a.docker_host;
            if (a.signal_file_path)   document.getElementById('agCfgSignalFile').value  = a.signal_file_path;
            if (a.crowdsec_lapi_url)  document.getElementById('agCfgCsUrl').value       = a.crowdsec_lapi_url;
            if (a.crowdsec_machine_id) document.getElementById('agCfgCsMachineId').value = a.crowdsec_machine_id;
            if (a.crowdsec_client_cert) document.getElementById('agCfgCsClientCert').value = a.crowdsec_client_cert;
            if (a.crowdsec_client_key)  document.getElementById('agCfgCsClientKey').value  = a.crowdsec_client_key;
            if (a.crowdsec_ca_cert)    document.getElementById('agCfgCsCaCert').value     = a.crowdsec_ca_cert;
            if (a.restart_method)     selectRestartMethod(a.restart_method, null);
            const container = a.traefik_container || '';
            if (container) {
                document.getElementById('agCfgContainer').value = container;
            }
            document.getElementById('agCfgGitEnabled').checked = !!a.git_backup_enabled;
            document.getElementById('agentGitFields').style.display = a.git_backup_enabled ? 'block' : 'none';
            document.getElementById('agCfgGitRepo').value   = a.git_backup_repo || '';
            document.getElementById('agCfgGitBranch').value = a.git_backup_branch || '';
            document.getElementById('agCfgGitUser').value   = a.git_backup_username || '';
            document.getElementById('agCfgGitAutoPush').checked = a.git_backup_auto_push !== false;
            if (a.tma_port)       { const el = document.getElementById('agCfgPort');      if (el) el.value = a.tma_port; }
            if (a.tma_rate_limit) { const el = document.getElementById('agCfgRateLimit'); if (el) el.value = a.tma_rate_limit; }
            if (a.domains && a.domains.length) { const el = document.getElementById('agCfgDomains'); if (el) el.value = a.domains.join(', '); }
        }
    } catch(e) {}
    agentCfgChanged();
}

function cancelAddAgent() {
    const chooser = document.getElementById('agentChooserView');
    if (chooser) chooser.style.display = 'none';
    document.getElementById('agentWizardView').style.display = 'none';
    loadAgentsList();
}

function resetAgentWizard() {
    document.getElementById('agentWizName').value = '';
    document.getElementById('agentWizUrl').value  = '';
    document.getElementById('agentWizStep1Err').style.display = 'none';
    resetAgentWizardCfgFields();
}

function toggleAgentDockerOutputs() {
    const el = document.getElementById('agentDockerOutputsWrap');
    if (!el) return;
    const open = !el.classList.contains('open');
    el.classList.toggle('open', open);
    try { localStorage.setItem('tmAgentComposeOpen', open ? '1' : '0'); } catch (e) {}
}

let _agEditOrig = { name: '', url: '' };

function showAgentComposeConfig() {
    document.getElementById('agentSummaryView').style.display = 'none';
    document.getElementById('agentComposeConfig').style.display = '';
    agentCfgChanged();
}

function hideAgentComposeConfig() {
    document.getElementById('agentComposeConfig').style.display = 'none';
    document.getElementById('agentSummaryView').style.display = '';
}

function _agentUrlChanged(url) {
    const norm = (u) => u.trim().replace(/\/+$/, '');
    return norm(url) !== norm(_agEditOrig.url);
}

function _agentIdentityChanged() {
    const name = document.getElementById('agEditName').value.trim();
    const url  = document.getElementById('agEditUrl').value.trim();
    const btn  = document.getElementById('agEditSaveBtn');
    const key  = document.getElementById('agEditKey').value.trim();
    const moved = _agentUrlChanged(url);
    document.getElementById('agEditKeyFld').style.display = moved ? '' : 'none';
    if (btn) btn.disabled = !name || !url || (name === _agEditOrig.name && url === _agEditOrig.url) || (moved && !key);
    const msg = document.getElementById('agEditMsg');
    if (msg) msg.textContent = '';
}

async function saveAgentIdentity(accept) {
    if (!_agentWizId) return;
    const name = document.getElementById('agEditName').value.trim();
    const url  = document.getElementById('agEditUrl').value.trim();
    const msg  = document.getElementById('agEditMsg');
    const btn  = document.getElementById('agEditSaveBtn');
    const body = { name, url };
    if (_agentUrlChanged(url)) body.current_api_key = document.getElementById('agEditKey').value.trim();
    if (accept === true) body.pq_link = 'allow';
    btn.disabled = true;
    try {
        const res = await fetch('/api/agents/' + _agentWizId, {
            method: 'PUT',
            headers: { ..._csrfHeaders(), 'Content-Type': 'application/json' },
            body: JSON.stringify(body),
        });
        const data = await res.json().catch(() => ({}));
        if (!res.ok || !data.ok) {
            if (data.code === 'weaker_link' && !accept) {
                if (await _confirmWith({ title: t('Also accept older encryption?'), message: data.error, okLabel: t('Also accept older encryption'), danger: true }).then(r => r.ok)) return saveAgentIdentity(true);
                document.getElementById('agEditUrl').value = _agEditOrig.url;
                _agentIdentityChanged();
                msg.textContent = t('The address was not changed');
                msg.style.color = 'var(--muted)';
                return;
            }
            msg.textContent = data.error || data.message || await _errText(res, t('Save failed'));
            msg.style.color = 'var(--red)';
            btn.disabled = false;
            return;
        }
        _agEditOrig = { name, url };
        document.getElementById('agEditKey').value = '';
        _agentIdentityChanged();
        msg.textContent = data.link_note || tc('label', 'Saved');
        msg.style.color = 'var(--green)';
        refreshAgentRegistry();
    } catch (e) {
        msg.textContent = _netErrText(e, t('Save failed'));
        msg.style.color = 'var(--red)';
        btn.disabled = false;
    }
}

function _applyAgentInstallMethod(method) {
    const cli = method === 'cli';
    const wrap = document.getElementById('agentDockerOutputsWrap');
    if (wrap) {
        wrap.style.display = cli ? 'none' : '';
        let open = false;
        try { open = localStorage.getItem('tmAgentComposeOpen') === '1'; } catch (e) {}
        wrap.classList.toggle('open', open);
    }
    const note = document.getElementById('agentCliManagedNote');
    if (note) note.style.display = cli ? '' : 'none';
}

function resetAgentWizardCfgFields() {
    document.getElementById('agCfgTraefikUrl').value  = 'http://traefik:8080';
    document.getElementById('agCfgCertResolver').value = '';
    document.getElementById('agCfgConfigPath').value  = '/app/config';
    document.getElementById('agCfgStaticPath').value  = '';
    document.getElementById('agCfgBackupDir').value   = '';
    { const el = document.getElementById('agCfgKeepCount'); if (el) el.value = ''; }
    document.getElementById('agCfgAcmePath').value    = '';
    document.getElementById('agCfgLogPath').value     = '';
    document.getElementById('agCfgPluginsDir').value  = '';
    document.getElementById('agCfgDockerHost').value  = '';
    document.getElementById('agCfgContainer').value = 'traefik';
    _applyAgentInstallMethod('manual');
    document.getElementById('agCfgTraefikApiUser').value = '';
    document.getElementById('agCfgTraefikApiPassword').value = '';
    document.getElementById('agCfgGitCommitMessage').value = '';
    document.getElementById('agCfgSignalFile').value  = '';
    document.getElementById('agCfgGitEnabled').checked = false;
    document.getElementById('agentGitFields').style.display = 'none';
    document.getElementById('agCfgGitRepo').value     = '';
    document.getElementById('agCfgGitBranch').value   = 'main';
    document.getElementById('agCfgGitUser').value     = '';
    document.getElementById('agCfgGitToken').value    = '';
    document.getElementById('agCfgGitAutoPush').checked = true;
    document.getElementById('agCfgCsUrl').value       = '';
    const portEl = document.getElementById('agCfgPort'); if (portEl) portEl.value = '';
    const rlEl   = document.getElementById('agCfgRateLimit'); if (rlEl) rlEl.value = '';
    const domsEl = document.getElementById('agCfgDomains'); if (domsEl) domsEl.value = '';
    document.getElementById('agCfgCsKey').value       = '';
    document.getElementById('agCfgCsMachineId').value = '';
    document.getElementById('agCfgCsMachinePassword').value = '';
    document.getElementById('agCfgCsClientCert').value = '';
    document.getElementById('agCfgCsClientKey').value  = '';
    document.getElementById('agCfgCsCaCert').value     = '';
    document.getElementById('agCfgInsecureTLS')?.classList.remove('on');
    document.getElementById('agCfgAcmeWritable')?.classList.remove('on');
    selectRestartMethod('', document.querySelector('#restartMethodChips .agent-chip'));
}

function showAgentWizStep(n) {
    const cliStep = document.getElementById('agentWizStepCli');
    if (cliStep) cliStep.style.display = n === 'cli' ? '' : 'none';
    [1,2,3].forEach(i => {
        const el = document.getElementById('agentWizStep' + i);
        if (el) el.style.display = i === n ? '' : 'none';
        const pill = document.getElementById('wiz-step-pill-' + i);
        if (pill) {
            pill.classList.toggle('on', i === n);
            pill.classList.toggle('done', i < n);
        }
    });
    _agentWizStep = n;
    if (n === 3) { switchAgentCfgTab('traefik', document.querySelector('#agentCfgTabs .auth-sub-tab')); agentCfgChanged(); }
}

async function agentWizStep1Next() {
    const name = document.getElementById('agentWizName').value.trim();
    const url  = document.getElementById('agentWizUrl').value.trim();
    const err  = document.getElementById('agentWizStep1Err');
    if (!name || !url) { err.textContent = t('Name and URL are required.'); err.style.display = ''; return; }
    const btn = document.getElementById('agentWizStep1Btn');
    btn.disabled = true; btn.innerHTML = `<i class="ph-light ph-spinner-gap animate-spin text-xs"></i> ${thc('label', 'Creating…')}`;
    try {
        const res  = await tmConfirmedFetch('/api/agents', { method: 'POST', headers: { ..._csrfHeaders(), 'Content-Type': 'application/json' }, body: JSON.stringify({ name, url, install_method: _agentAddMode === 'cli' ? 'cli' : 'manual' }) });
        if (!res) return;
        if (!res.ok) { err.textContent = await _errText(res, t('Failed to create agent')); err.style.display = ''; return; }
        const data = await res.json();
        if (!data.ok) { err.textContent = data.error || data.message || t('Failed to create agent'); err.style.display = ''; return; }
        _agentWizId  = data.agent.id;
        _agentWizKey = data.agent.api_key_raw;
        document.getElementById('agentWizKeyDisplay').textContent = _agentWizKey;
        err.style.display = 'none';
        if (_agentAddMode === 'cli') {
            _renderAgentCliStep();
            showAgentWizStep('cli');
        } else {
            showAgentWizStep(2);
        }
        refreshAgentRegistry();
    } catch(e) { err.textContent = _netErrText(e, t('Failed to create agent')); err.style.display = ''; }
    finally { btn.disabled = false; btn.innerHTML = `${thc('label', 'Continue')} <i class="ph-bold ph-caret-right text-xs"></i>`; }
}

function agentWizStep2Next() {
    document.getElementById('agentRotateKeyBanner').style.display = 'none';
    showAgentWizStep(3);
    showAgentComposeConfig();
}

async function agentWizStep3Save() {
    if (!_agentWizId) return;
    const cfg = buildAgentCfgPayload();
    try {
        const res  = await fetch('/api/agents/' + _agentWizId, { method: 'PUT', headers: { ..._csrfHeaders(), 'Content-Type': 'application/json' }, body: JSON.stringify(cfg) });
        if (!res.ok) { showToast(await _errText(res, t('Save failed')), 'error'); return; }
        const data = await res.json();
        if (data.ok) { showToast(t('Agent config saved'), 'success'); refreshAgentRegistry(); }
        else showToast(t('Save failed: {error}', { error: data.error || data.message || t('the server did not say why') }), 'error');
    } catch(e) { showToast(_netErrText(e, t('Save failed')), 'error'); }
}

async function agentWizDone() {
    await agentWizStep3Save();
    document.getElementById('agentWizardView').style.display = 'none';
    document.getElementById('agentListView').style.display   = 'flex';
    loadAgentsList();
}

function _agentCopy(text, okMsg) {
    _writeClipboard(text || '')
        .then(() => showToast(okMsg, 'success'))
        .catch(_copyFailed);
}

function copyAgentKey() {
    _agentCopy(_agentWizKey || '', t('Key copied'));
}

function copyAgentCompose() {
    _agentCopy(document.getElementById('agentComposeOutput').textContent, t('Copied'));
}

function copyAgentRun() {
    _agentCopy(document.getElementById('agentRunOutput').textContent, t('Copied'));
}

function copyRotatedKey() {
    _agentCopy(document.getElementById('agentRotatedKeyText').textContent, t('Key copied'));
}

async function rotateAgentKey() {
    const btn = document.getElementById('agentRotateKeyBtn');
    btn.disabled = true;
    btn.innerHTML = '<i class="ph-bold ph-spinner-gap animate-spin text-xs"></i>';
    try {
        const res = await tmConfirmedFetch('/api/agents/' + _agentWizId + '/rotate-key', {
            method: 'POST', headers: { ..._csrfHeaders() }
        });
        if (!res) {
            btn.disabled = false;
            btn.innerHTML = `<i class="ph-bold ph-arrows-clockwise text-xs"></i> ${th('Rotate Key')}`;
            return;
        }
        let data = {};
        try { data = await res.json(); } catch(je) { data = {}; }
        if (!res.ok) throw new Error(data.error || data.message || await _errText(res, t('Rotation failed')));
        const rotated = (data.agent && data.agent.api_key_raw) || data.api_key_raw;
        if (!rotated) throw new Error(data.error || data.message || t('The server did not return a new key.'));
        _agentWizKey = rotated;
        document.getElementById('agentRotatedKeyText').textContent = _agentWizKey;
        document.getElementById('agentRotatedKeyDisplay').style.display = '';
        btn.innerHTML = `<i class="ph-bold ph-check text-xs"></i> ${thc('label', 'Rotated')}`;
        agentCfgChanged();
        showToast(t('API key rotated - update your agent'), 'warning');
    } catch(e) {
        btn.disabled = false;
        btn.innerHTML = `<i class="ph-bold ph-arrows-clockwise text-xs"></i> ${th('Rotate Key')}`;
        showToast(_netErrText(e, t('Rotation failed')), 'error');
    }
}

function switchAgentCfgTab(id, btn) {
    document.querySelectorAll('#agentCfgTabs .auth-sub-tab').forEach(b => b.classList.remove('active'));
    document.querySelectorAll('[id^="agentCfgPane-"]').forEach(p => { p.style.display = 'none'; });
    if (btn) btn.classList.add('active');
    const pane = document.getElementById('agentCfgPane-' + id);
    if (pane) pane.style.display = id === 'restart' ? '' : 'flex';
}

function selectRestartMethod(method, btn) {
    _agentRestartMethod = method;
    document.querySelectorAll('#restartMethodChips .agent-chip').forEach(b => b.classList.remove('active'));
    const chip = btn || Array.from(document.querySelectorAll('#restartMethodChips .agent-chip'))
        .find(b => (b.getAttribute('data-method') || '') === (method || ''));
    if (chip) chip.classList.add('active');
    document.getElementById('restartProxyFields').style.display     = method === 'proxy'       ? '' : 'none';
    document.getElementById('restartPoisonPillFields').style.display = method === 'poison-pill' ? '' : 'none';
    document.getElementById('restartSocketFields').style.display    = method === 'socket'      ? '' : 'none';
    const containerField = document.getElementById('restartContainerField');
    if (containerField) containerField.style.display = (method === 'proxy' || method === 'socket') ? '' : 'none';
    agentCfgChanged();
}

document.getElementById('agCfgGitEnabled').addEventListener('change', function() {
    document.getElementById('agentGitFields').style.display = this.checked ? 'block' : 'none';
    agentCfgChanged();
});

function buildAgentCfgPayload() {
    return {
        traefik_api_url:          document.getElementById('agCfgTraefikUrl').value.trim(),
        cert_resolver:            document.getElementById('agCfgCertResolver').value.trim(),
        traefik_insecure_skip_verify: document.getElementById('agCfgInsecureTLS')?.classList.contains('on') || false,
        acme_writable:            document.getElementById('agCfgAcmeWritable')?.classList.contains('on') || false,
        config_path:        document.getElementById('agCfgConfigPath').value.trim(),
        static_config_path: document.getElementById('agCfgStaticPath').value.trim(),
        backup_dir:         document.getElementById('agCfgBackupDir').value.trim(),
        backup_keep_count:  document.getElementById('agCfgKeepCount')?.value.trim() || '',
        acme_json_path:     document.getElementById('agCfgAcmePath').value.trim(),
        access_log_path:    document.getElementById('agCfgLogPath').value.trim(),
        plugins_dir:        document.getElementById('agCfgPluginsDir').value.trim(),
        restart_method:     _agentRestartMethod,
        traefik_container:  (document.getElementById('agCfgContainer').value || 'traefik').trim(),
        traefik_api_user:     document.getElementById('agCfgTraefikApiUser').value.trim(),
        traefik_api_password: document.getElementById('agCfgTraefikApiPassword').value,
        git_backup_commit_message: document.getElementById('agCfgGitCommitMessage').value.trim(),
        docker_host:        document.getElementById('agCfgDockerHost').value.trim(),
        signal_file_path:   document.getElementById('agCfgSignalFile').value.trim(),
        crowdsec_lapi_url:  document.getElementById('agCfgCsUrl').value.trim(),
        crowdsec_api_key:   document.getElementById('agCfgCsKey').value,
        crowdsec_machine_id:       document.getElementById('agCfgCsMachineId').value.trim(),
        crowdsec_machine_password: document.getElementById('agCfgCsMachinePassword').value,
        crowdsec_client_cert:      document.getElementById('agCfgCsClientCert').value.trim(),
        crowdsec_client_key:       document.getElementById('agCfgCsClientKey').value.trim(),
        crowdsec_ca_cert:          document.getElementById('agCfgCsCaCert').value.trim(),
        git_backup_enabled: document.getElementById('agCfgGitEnabled').checked,
        git_backup_repo:    document.getElementById('agCfgGitRepo').value.trim(),
        git_backup_branch:  document.getElementById('agCfgGitBranch').value.trim() || 'main',
        git_backup_username:document.getElementById('agCfgGitUser').value.trim(),
        git_backup_token:   document.getElementById('agCfgGitToken').value,
        git_backup_auto_push: document.getElementById('agCfgGitAutoPush').checked,
        tma_port:        (document.getElementById('agCfgPort')?.value.trim()) || '',
        tma_rate_limit:  (document.getElementById('agCfgRateLimit')?.value.trim()) || '',
        domains:         _parseDomainList(document.getElementById('agCfgDomains')?.value || ''),
    };
}

function agentCfgChanged() {
    const _composeUrl = (value, placeholder) => value.includes('***') ? placeholder : value;
    const key       = _agentWizKey || '<your-api-key>';
    const traefik   = _composeUrl(document.getElementById('agCfgTraefikUrl').value.trim(), '<traefik-api-url>') || 'http://traefik:8080';
    const configPath= document.getElementById('agCfgConfigPath').value.trim() || '/app/config';
    const staticPath= document.getElementById('agCfgStaticPath').value.trim();
    const backupDir = document.getElementById('agCfgBackupDir').value.trim();
    const acmePath  = document.getElementById('agCfgAcmePath').value.trim();
    const logPath   = document.getElementById('agCfgLogPath').value.trim();
    const pluginsDir= document.getElementById('agCfgPluginsDir').value.trim();
    const restart   = _agentRestartMethod;
    const container = (document.getElementById('agCfgContainer').value || 'traefik').trim();
    const dockerHost= document.getElementById('agCfgDockerHost').value.trim();
    const signalFile= document.getElementById('agCfgSignalFile').value.trim();
    const csUrl     = _composeUrl(document.getElementById('agCfgCsUrl').value.trim(), '<crowdsec-lapi-url>');
    const csKey     = document.getElementById('agCfgCsKey').value.trim();
    const csMid     = document.getElementById('agCfgCsMachineId').value.trim();
    const csMpw     = document.getElementById('agCfgCsMachinePassword').value.trim();
    const csCc      = document.getElementById('agCfgCsClientCert').value.trim();
    const csCk      = document.getElementById('agCfgCsClientKey').value.trim();
    const csCa      = document.getElementById('agCfgCsCaCert').value.trim();
    const gitOn     = document.getElementById('agCfgGitEnabled').checked;
    const gitRepo   = _composeUrl(document.getElementById('agCfgGitRepo').value.trim(), '<git-repo-url>');
    const gitBranch = document.getElementById('agCfgGitBranch').value.trim() || 'main';
    const gitUser   = document.getElementById('agCfgGitUser').value.trim();
    const gitToken  = document.getElementById('agCfgGitToken').value.trim();
    const gitAuto   = document.getElementById('agCfgGitAutoPush').checked;

    const insecureTLS = document.getElementById('agCfgInsecureTLS')?.classList.contains('on');
    const acmeWritable = document.getElementById('agCfgAcmeWritable')?.classList.contains('on');
    const agentPort   = document.getElementById('agCfgPort')?.value.trim() || '8090';
    const rateLimit   = document.getElementById('agCfgRateLimit')?.value.trim();
    const keepCount   = document.getElementById('agCfgKeepCount')?.value.trim();
    const envLines = [`      - TMA_API_KEY=${key}`, `      - TRAEFIK_API_URL=${traefik}`, `      - CONFIG_PATH=${configPath}`];
    if (agentPort !== '8090') envLines.push(`      - TMA_PORT=${agentPort}`);
    if (rateLimit && rateLimit !== '300') envLines.push(`      - TMA_RATE_LIMIT=${rateLimit}`);
    if (insecureTLS) envLines.push(`      - TRAEFIK_INSECURE_SKIP_VERIFY=true`);
    const tApiUser = document.getElementById('agCfgTraefikApiUser')?.value.trim() || '';
    const tApiPass = document.getElementById('agCfgTraefikApiPassword')?.value || '';
    if (tApiUser) envLines.push(`      - TRAEFIK_API_USER=${tApiUser}`);
    if (tApiPass) envLines.push(`      - TRAEFIK_API_PASSWORD=${tApiPass}`);
    const gitMsg = document.getElementById('agCfgGitCommitMessage')?.value.trim() || '';
    if (gitMsg) envLines.push(`      - GIT_BACKUP_COMMIT_MESSAGE=${gitMsg}`);
    if (staticPath)  envLines.push(`      - STATIC_CONFIG_PATH=${staticPath}`);
    if (restart)     envLines.push(`      - RESTART_METHOD=${restart}`);
    if (restart && container) envLines.push(`      - TRAEFIK_CONTAINER=${container}`);
    if (restart === 'proxy' && dockerHost)  envLines.push(`      - DOCKER_HOST=${dockerHost}`);
    if (restart === 'poison-pill' && signalFile) envLines.push(`      - SIGNAL_FILE_PATH=${signalFile}`);
    if (acmePath)    envLines.push(`      - ACME_JSON_PATH=${acmePath}`);
    if (logPath)     envLines.push(`      - ACCESS_LOG_PATH=${logPath}`);
    if (pluginsDir)  envLines.push(`      - PLUGINS_DIR=${pluginsDir}`);
    if (backupDir)   envLines.push(`      - BACKUP_DIR=${backupDir}`);
    if (keepCount && keepCount !== '0') envLines.push(`      - BACKUP_KEEP_COUNT=${keepCount}`);
    if (csUrl)       envLines.push(`      - CROWDSEC_LAPI_URL=${csUrl}`);
    if (csKey)       envLines.push(`      - CROWDSEC_API_KEY=${csKey}`);
    if (csMid)       envLines.push(`      - CROWDSEC_MACHINE_ID=${csMid}`);
    if (csMpw)       envLines.push(`      - CROWDSEC_MACHINE_PASSWORD=${csMpw}`);
    if (csCc)        envLines.push(`      - CROWDSEC_CLIENT_CERT=${csCc}`);
    if (csCk)        envLines.push(`      - CROWDSEC_CLIENT_KEY=${csCk}`);
    if (csCa)        envLines.push(`      - CROWDSEC_CA_CERT=${csCa}`);
    if (gitOn) {
        envLines.push(`      - GIT_BACKUP_ENABLED=true`);
        if (gitRepo)   envLines.push(`      - GIT_BACKUP_REPO=${gitRepo}`);
        envLines.push(`      - GIT_BACKUP_BRANCH=${gitBranch}`);
        if (gitUser)   envLines.push(`      - GIT_BACKUP_USERNAME=${gitUser}`);
        if (gitToken)  envLines.push(`      - GIT_BACKUP_TOKEN=${gitToken}`);
        envLines.push(`      - GIT_BACKUP_AUTO_PUSH=${gitAuto}`);
    }

    const volLines = [`      - ${configPath}:${configPath}`];
    if (staticPath)  volLines.push(`      - ${staticPath}:${staticPath}`);
    if (backupDir)   volLines.push(`      - ${backupDir}:/app/backups`);
    else             volLines.push(`      - tma_backups:/app/backups`);
    if (acmePath)    volLines.push(`      - ${acmePath}:${acmePath}${acmeWritable ? '' : ':ro'}`);
    if (logPath)     volLines.push(`      - ${logPath}:${logPath}:ro`);
    if (pluginsDir)  volLines.push(`      - ${pluginsDir}:${pluginsDir}:ro`);
    if (csCc)        volLines.push(`      - ${csCc}:${csCc}:ro`);
    if (csCk)        volLines.push(`      - ${csCk}:${csCk}:ro`);
    if (csCa)        volLines.push(`      - ${csCa}:${csCa}:ro`);
    if (restart === 'socket') volLines.push(`      - /var/run/docker.sock:/var/run/docker.sock:ro`);
    if (restart === 'poison-pill') volLines.push(`      - traefik-signals:/signals`);

    const namedVols = [];
    if (!backupDir) namedVols.push(`  tma_backups:`);
    if (restart === 'poison-pill') namedVols.push(`  traefik-signals:`);

    const proxyHost = restart === 'proxy'
        ? (/^tcp:\/\/([A-Za-z][A-Za-z0-9._-]*):(\d+)/.exec(dockerHost || '') || [])
        : [];
    const proxyName = proxyHost[1] && proxyHost[1] !== 'localhost' ? proxyHost[1] : '';
    const proxyPort = proxyHost[2] || '2375';
    const proxyNet  = proxyName ? `${proxyName}-net` : '';

    let compose = `services:\n  traefik-manager-agent:\n    image: ghcr.io/chr0nzz/traefik-manager-agent:latest\n    restart: unless-stopped\n    ports:\n      - "${agentPort}:${agentPort}"\n    environment:\n${envLines.join('\n')}\n    volumes:\n${volLines.join('\n')}`;
    if (proxyName) compose += `\n    networks:\n      - ${proxyNet}`;

    if (proxyName) {
        compose += `\n\n  ${proxyName}:\n    image: tecnativa/docker-socket-proxy:3.4@sha256:4b1720d61e834edd1045a6ea10ed1695d86a61b9e84ea4a4fd07069298cc8fd2\n    restart: unless-stopped\n    environment:\n      ALLOW_RESTARTS: 1\n      POST: 1\n      CONTAINERS: 0\n      EVENTS: 0\n    volumes:\n      - /var/run/docker.sock:/var/run/docker.sock:ro\n    networks:\n      - ${proxyNet}`;
        if (proxyPort !== '2375') compose += `\n    expose:\n      - "${proxyPort}"`;
    }

    if (namedVols.length) compose += `\n\nvolumes:\n${namedVols.join('\n')}`;
    if (proxyName) compose += `\n\nnetworks:\n  ${proxyNet}:\n    internal: true`;
    if (restart === 'poison-pill') {
        compose += `\n\n# The poison pill also needs a healthcheck on your Traefik service:\n`
            + `#   healthcheck:\n`
            + `#     test: ["CMD-SHELL", "[ ! -f ${signalFile || '/signals/restart.sig'} ] || (rm ${signalFile || '/signals/restart.sig'} && kill -TERM 1)"]\n`
            + `#     interval: 5s\n`
            + `#   volumes:\n`
            + `#     - traefik-signals:/signals`;
    }

    const runParts = [`docker run -d \\`, `  --name traefik-manager-agent \\`, `  -p ${agentPort}:${agentPort} \\`];
    envLines.forEach(e => runParts.push(`  -e ${e.replace(/^\s+- /, '')} \\`));
    volLines.forEach(v => runParts.push(`  -v ${v.replace(/^\s+- /, '')} \\`));
    runParts.push(`  ghcr.io/chr0nzz/traefik-manager-agent:latest`);

    const co = document.getElementById('agentComposeOutput');
    const ro = document.getElementById('agentRunOutput');
    if (co) co.textContent = compose;
    if (ro) ro.textContent = runParts.join('\n');
}

function updateServerSwitcher(agents) {
    if (typeof _updateServerSwitcherList === 'function') _updateServerSwitcherList(agents);
}

let _editingTemplateId = null;

function openTemplatesPanel() {
    closeOtherPanels('mwTplPanel');
    const panel = document.getElementById('mwTplPanel');
    const back  = document.getElementById('mwTplBackdrop');
    if (!panel) return;
    closeTemplateEditor(true);
    loadTemplatesList();
    panel.classList.add('open');
    if (back) back.classList.add('open');
    if (!setDetailDockOpen(true)) document.body.style.overflow = 'hidden';
}

function closeTemplatesPanel() {
    setDetailDockOpen(false);
    document.getElementById('mwTplPanel')?.classList.remove('open');
    document.getElementById('mwTplBackdrop')?.classList.remove('open');
    document.body.style.overflow = '';
}

async function loadTemplatesList() {
    const listEl = document.getElementById('templateListItems');
    if (!listEl) return;
    try {
        const res  = await fetch('/api/mw/templates');
        if (!res.ok) {
            listEl.innerHTML = `<div class="text-center py-10 text-xs" style="color:var(--red)">${_esc(await _errText(res, t('Could not load templates')))}</div>`;
            return;
        }
        const data = await res.json();
        const templates = data.templates || [];
        if (templates.length === 0) {
            listEl.innerHTML = `<div class="text-center py-10" style="color:var(--muted)">
                <i class="ph-light ph-cards text-3xl block mb-2 opacity-40"></i>
                <p class="text-xs">${th('No custom templates yet. Click {add_template} to create one.', { add_template: tmHtml(`<strong>${th('Add Template')}</strong>`) })}</p>
            </div>`;
            return;
        }
        listEl.innerHTML = templates.map(t => `
            <div class="flex items-center justify-between px-3 py-2.5 rounded-lg" style="background:var(--input-bg);border:1px solid var(--border)">
                <div class="flex items-center gap-2 min-w-0">
                    <i class="ph-bold ph-cards text-sm flex-shrink-0" style="color:var(--accent)"></i>
                    <span class="text-sm font-medium truncate" style="color:var(--text)">${_esc(t.name)}</span>
                </div>
                <div class="flex gap-1 flex-shrink-0">
                    <button onclick="openTemplateEditor(${_jsArg(t.id)})" class="btn-icon text-xs" title="${thc('tooltip', 'Edit')}"><i class="ph-bold ph-pencil text-xs"></i></button>
                    <button onclick="deleteTemplate(${_jsArg(t.id)})" class="btn-icon text-xs" title="${thc('tooltip', 'Delete')}" style="color:var(--red)"><i class="ph-bold ph-trash text-xs"></i></button>
                </div>
            </div>`).join('');
    } catch(e) {
        listEl.innerHTML = `<div class="text-xs py-4 text-center" style="color:var(--muted)">${_esc(_netErrText(e, t('Failed to load templates')))}</div>`;
    }
}

async function openTemplateEditor(id) {
    _editingTemplateId = id;
    document.getElementById('templateListView').style.display = 'none';
    document.getElementById('templateEditorView').style.display = '';
    document.getElementById('mwTplFoot').style.display = '';
    document.getElementById('mwTplPanelTitle').textContent = id ? t('Edit Template') : t('Add Template');
    document.getElementById('tplName').value = '';
    document.getElementById('tplYaml').value = '';
    if (id) {
        try {
            const res  = await fetch('/api/mw/templates');
            const data = await res.json();
            const t    = (data.templates || []).find(x => x.id === id);
            if (t) {
                document.getElementById('tplName').value = t.name;
                document.getElementById('tplYaml').value = t.yaml;
            }
        } catch(e) {}
    }
}

function closeTemplateEditor(skipReload) {
    _editingTemplateId = null;
    const ed = document.getElementById('templateEditorView');
    const li = document.getElementById('templateListView');
    const ft = document.getElementById('mwTplFoot');
    const ti = document.getElementById('mwTplPanelTitle');
    if (ed) ed.style.display = 'none';
    if (li) li.style.display = '';
    if (ft) ft.style.display = 'none';
    if (ti) ti.textContent = t('Middleware Templates');
    if (skipReload !== true) loadTemplatesList();
}

async function saveTemplate() {
    const name = document.getElementById('tplName').value.trim();
    const yaml = document.getElementById('tplYaml').value;
    if (!name) { showToast(t('Name is required'), 'error'); return; }
    try {
        let res;
        if (_editingTemplateId) {
            res = await fetch('/api/mw/templates/' + _editingTemplateId, {
                method: 'PUT', headers: { ..._csrfHeaders(), 'Content-Type': 'application/json' },
                body: JSON.stringify({ name, yaml })
            });
        } else {
            res = await fetch('/api/mw/templates', {
                method: 'POST', headers: { ..._csrfHeaders(), 'Content-Type': 'application/json' },
                body: JSON.stringify({ name, yaml })
            });
        }
        if (!res.ok) { showToast(await _errText(res, t('Save failed')), 'error'); return; }
        const data = await res.json();
        if (data.ok) {
            showToast(_editingTemplateId ? t('Template updated') : t('Template created'), 'success');
            closeTemplateEditor();
            if (typeof _loadCustomMwTemplates === 'function') _loadCustomMwTemplates();
        } else {
            showToast(data.error || data.message || t('Save failed'), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Save failed')), 'error'); }
}

async function deleteTemplate(id) {
    const ok = (typeof _confirm === 'function')
        ? await _confirm(t('Delete this template? Middlewares already created from it are not affected.'), t('Delete template'), tc('button', 'Delete'))
        : confirm(t('Delete this template?'));
    if (!ok) return;
    try {
        const res  = await fetch('/api/mw/templates/' + id, { method: 'DELETE', headers: _csrfHeaders() });
        if (!res.ok) { showToast(await _errText(res, t('Delete failed')), 'error'); return; }
        const data = await res.json();
        if (data.ok) {
            showToast(t('Template deleted'), 'success');
            loadTemplatesList();
            if (typeof _loadCustomMwTemplates === 'function') _loadCustomMwTemplates();
        } else {
            showToast(data.error || data.message || t('Delete failed'), 'error');
        }
    } catch(e) { showToast(_netErrText(e, t('Delete failed')), 'error'); }
}

const SETTINGS_SEARCH_FIELDS = '.sc-set-n, .sc-set-d, .settings-section-label, .tab-toggle-row > span, label';

function _setUnitText(el) {
    let out = '';
    el.querySelectorAll(SETTINGS_SEARCH_FIELDS).forEach(f => { out += ' ' + f.textContent; });
    if (!out.trim()) out = el.textContent;
    el.querySelectorAll('[data-tip]').forEach(t => { out += ' ' + t.getAttribute('data-tip'); });
    out += ' ' + _setSectionText(el);
    return out.toLowerCase();
}

function _setSectionText(el) {
    let node = el;
    while (node && !node.classList.contains('modal-panel')) {
        let sib = node.previousElementSibling;
        while (sib) {
            const head = sib.classList.contains('sc-sec-head') ? sib : sib.querySelector?.('.sc-sec-head');
            if (head) {
                const tip = head.querySelector('[data-tip]')?.getAttribute('data-tip') || '';
                return (head.textContent || '') + ' ' + tip;
            }
            sib = sib.previousElementSibling;
        }
        node = node.parentElement;
    }
    return '';
}

function _settingsUnits(pane) {
    const units = [];
    pane.querySelectorAll('.sc-set, .tab-toggle-row, .sc-fld').forEach(el => units.push(el));
    if (units.length) return units;
    pane.querySelectorAll(':scope > div, :scope > .auth-sub-panel > div').forEach(el => {
        if (el.querySelector('input, select, textarea, .toggle-switch, button')) units.push(el);
    });
    return units;
}

function _scopeBlocks(pane) {
    const sub = pane.querySelectorAll(':scope > div > .auth-sub-panel');
    if (sub.length) {
        const out = [];
        sub.forEach(sp => sp.querySelectorAll(':scope > div').forEach(d => out.push(d)));
        return out;
    }
    return [...pane.querySelectorAll(':scope > div')];
}

function _scHide(el, off) {
    el.classList.toggle('sc-filtered-out', !!off);
}

function _filterOnePane(pane, q) {
    const units = _settingsUnits(pane);
    let hits = 0;
    units.forEach(el => {
        const match = !q || _setUnitText(el).indexOf(q) !== -1;
        _scHide(el, !match);
        if (match) hits++;
    });
    _scopeBlocks(pane).forEach(block => {
        const own = block.querySelectorAll('.sc-set, .tab-toggle-row, .sc-fld');
        if (!own.length) {
            if (units.indexOf(block) === -1) _scHide(block, !!q);
            return;
        }
        const alive = [...own].some(c => !c.classList.contains('sc-filtered-out'));
        _scHide(block, !!q && !alive);
    });
    pane.querySelectorAll('.sc-panel').forEach(g => {
        const kids = [...g.children].filter(c => !c.classList.contains('sc-filtered-out'));
        _scHide(g, !!q && kids.length === 0);
    });
    return hits;
}

function filterSettings() {
    const box = document.getElementById('settingsSearch');
    const q = (box ? box.value : '').trim().toLowerCase();
    const wrap = document.getElementById('settingsClearWrap');
    if (wrap) wrap.style.display = q ? '' : 'none';

    let activeHits = 0;
    const scBox = document.getElementById('staticSearch');
    if (scBox && typeof filterStatic === 'function') {
        scBox.value = q;
        filterStatic();
    }
    document.querySelectorAll('#settingsPanelWrapper .modal-panel').forEach(pane => {
        if (pane.id === 'mpanel-static' || pane.id === 'mpanel-about') return;
        const hits = _filterOnePane(pane, q);
        const btn = document.getElementById('msb-' + pane.id.replace('mpanel-', ''));
        if (btn) {
            let tag = btn.querySelector('.settings-hit');
            if (q && hits) {
                if (!tag) {
                    tag = document.createElement('span');
                    tag.className = 'settings-hit d-n';
                    btn.appendChild(tag);
                }
                tag.textContent = hits;
            } else if (tag) {
                tag.remove();
            }
        }
        if (pane.classList.contains('active')) activeHits = hits;
    });

    const elsewhere = [];
    document.querySelectorAll('.modal-sidebar-btn .settings-hit').forEach(t => {
        const btn = t.closest('.modal-sidebar-btn');
        if (btn.classList.contains('active')) return;
        const label = (btn.textContent || '').replace(t.textContent, '').trim();
        elsewhere.push({ id: btn.id.replace('msb-', ''), label, hits: t.textContent });
    });

    const empty = document.getElementById('settingsNoMatch');
    if (!empty) return;
    if (!q || activeHits) { empty.style.display = 'none'; return; }
    empty.style.display = '';
    empty.innerHTML = elsewhere.length ? th('No matches here. Found in {sections}', { sections: tmHtml(tmList(elsewhere.map(e =>
              `<button type="button" class="settings-jump" onclick="switchSettingsPanel(${_jsArg(e.id)})">`
              + `${_esc(e.label)} <span>${_esc(e.hits)}</span></button>`))) }) : th('No settings match your search');
}

function clearSettingsSearch() {
    const box = document.getElementById('settingsSearch');
    if (box) box.value = '';
    filterSettings();
    if (box) box.focus();
}
