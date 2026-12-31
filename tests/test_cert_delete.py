import os
import re



ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def test_the_delete_button_follows_the_mount():
    js = _read('static', 'js', 'certs.js')
    assert 'function _certCanDelete()' in js
    assert '_certManage.available' in js, \
        'a read-only mount must not expose a destructive button'
    assert "resolver === 'file'" in js, 'a file certificate is not in acme.json'


def test_removal_uses_the_same_confirm_as_every_other_delete():
    js = _read('static', 'js', 'certs.js')
    body = js[js.index('async function removeCerts('):js.index('async function _loadCertUsage(')]
    assert "_confirmWith(" in body, 'a bespoke panel meant one confirm style for certificates and another everywhere else'
    assert "typeWord: _confirmWordFor(names)" in body, (
        'removing a certificate can trigger a reissue and spend a rate limit, so it needs at least '
        'the friction of deleting a route')
    assert "typeWord: _confirmWordFor(shown)" in _read('static', 'js', 'routes.js'), \
        'a route delete and a certificate removal ask for the same typed confirmation'
    assert 'notes' in body and 'restarted afterwards' in body, 'the warnings have to survive the move'
    assert "Let's Encrypt allows five identical certificates per week" in body
    assert not os.path.exists(os.path.join(ROOT, 'internal/pages/templates', 'modals', 'cert_delete_modal.html')), \
        'the panel was replaced, it should not linger'
    idx = _read('internal/pages/templates', 'index.html')
    assert 'cert_delete_modal' not in idx


def test_the_rate_limit_warning_only_appears_when_it_applies():
    js = _read('static', 'js', 'certs.js')
    body = js[js.index('async function removeCerts('):js.index('async function _loadCertUsage(')]
    assert 'if (inUse)' in body, \
        'warning about reissue when every selected certificate is already dead is noise'


def test_the_shared_confirm_gained_notes_a_checkbox_and_a_red_button():
    js = _read('static', 'js', 'static-config.js')
    body = js[js.index('function _confirmWith(o)'):js.index('let _staticParsedData')]
    assert "ok.classList.toggle('btn-red'" in body, 'a destructive confirm should not look like a save'
    assert 'customConfirmNotes' in body and 'customConfirmCheck' in body
    assert "resolve({ ok:" in body, 'the checkbox answer has to come back to the caller'
    old_api = js[js.index('function _confirm(message'):js.index('function _confirmWith(o)')]
    assert '.then(r => r.ok)' in old_api, \
        'every existing caller expects a boolean, changing that would break them all'
    html = _read('internal/pages/templates', 'index.html')
    for el in ('customConfirmNotes', 'customConfirmCheckWrap', 'customConfirmCheck', 'customConfirmCheckLabel'):
        assert f'id="{el}"' in html, f'{el} missing from the dialog'


def test_a_bulk_route_delete_names_the_routes():
    js = _read('static', 'js', 'routes.js')
    body = js[js.index('async function bulkDelete()'):js.index('async function bulkToggle(')] \
        if 'async function bulkToggle(' in js else js[js.index('async function bulkDelete()'):][:1200]
    assert '_routeNameList(picked)' in body, \
        'telling someone they are deleting "2 routes" does not let them check it is the right two'


def test_a_restart_shows_the_waiting_screen_not_a_toast():
    js = _read('static', 'js', 'certs.js')
    body = js[js.index('async function removeCerts('):js.index('async function _loadCertUsage(')]
    assert '_showRestartOverlay()' in body and '_waitForReconnect(' in body, (
        'Traefik Manager sits behind Traefik, so restarting it takes the interface down. '
        'A toast leaves the user looking at a dead page')
    settings = _read('static', 'js', 'settings-modal.js')
    restore = settings[settings.index('async function restoreBackup('):settings.index('async function deleteBackup(')]
    assert '_showRestartOverlay()' in restore, 'restoring a certificate store restarts Traefik too'
    assert 'data.restarted' in restore, 'a config restore does not restart anything, keep its toast'


def test_the_backups_pane_has_somewhere_to_show_them():
    html = _read('internal/pages/templates', 'modals', 'settings_modal.html')
    assert 'id="backup-tab-certs"' in html and 'id="sm-cert-backups-list"' in html
    js = _read('static', 'js', 'settings-modal.js')
    assert "b.kind === 'certs'" in js


def test_the_docs_say_how_to_turn_it_on():
    doc = _read('docs', 'tab-certs.md')
    section = doc[doc.index('## Removing a certificate'):doc.index('## Enabling the tab')]
    assert 'RESTART_METHOD=proxy' in section and 'RESTART_METHOD=poison-pill' in section, \
        'pointing at another page is not instructions, the steps have to be runnable from here'
    assert ':::tabs' in section, 'every other mount in these docs shows Docker and Linux side by side'
    assert 'tecnativa/docker-socket-proxy' in section, \
        'naming the proxy method without the sidecar leaves people with nothing to run'
    assert 'ALLOW_RESTARTS: 1' in section and 'CONTAINERS: 0' in section and 'internal: true' in section
    assert 'Already using the Static Config editor' in section, \
        'most people already have a restart method and only need the mount change'
    assert re.search(r'- \S*acme\.json:/app/acme\.json:rw', section), \
        'say :rw rather than dropping :ro, so the change reads as deliberate'
    assert ':rw,z' in section, 'Podman needs the SELinux flag kept alongside the mode'
    for step in ('### 1.', '### 2.'):
        assert step in section, f'{step} missing, the two gates need to be two steps'
    assert '### 3.' not in section, 'there is no third gate, removal works once the mount and restart are set'
    assert 'Settings - Interface - Tabs' not in section, 'nothing has to be switched on'


def test_a_partial_removal_keeps_the_restart_screen_up():
    js = _read('static', 'js', 'certs.js')
    body = js[js.index('async function _sendCertRemoval('):js.index('async function _loadCertUsage(')]
    assert 'body.partial && body.restarted' in body, \
        'Traefik restarts after a partial removal, so the page is about to go away'


def test_certificate_backups_are_always_reachable_from_settings():
    html = _read('internal/pages/templates', 'modals', 'settings_modal.html')
    tab = html[html.index('id="backup-tab-certs"'):]
    tab = tab[:tab.index('>')]
    assert 'display:none' not in tab, 'the Certificates backups tab stayed hidden until a backup existed'
    assert 'id="msc-backups-certs"' in html, 'the desktop Backups menu has no Certificates entry'
    assert "openSettingsChild('backups', 'certs')" in html.replace('id="msc-backups-certs" ', ''), \
        'the mobile Backups menu has no Certificates entry'
    js = _read('static', 'js', 'settings-modal.js')
    assert "certTab.style.display" not in js
