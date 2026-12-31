# Test ledger

Every pytest file of v1 has an end. The table at the bottom, "The end of every file", says what became of it; the tables above it name the Go tests by area.

| Status | Meaning |
|---|---|
| Go | Go tests carry what the pytest tests checked on v1's code. The pytest tests are gone with it |
| Stays | Reads texts, docs, JS, styles or scripts, or drives Node. Needs no code of v1 |
| Obsolete | Nothing left to test, with the reason |
| Node | Frontend driver, stays |

How it was closed: a full run of the 5,245 tests noted for each one whether v1's code ran, what it replaced in Python, the exact requests it sent and which files of v1 it read. Every request a test sent to v1 is a case of `internal/pytestcorpus` now (3,545 cases, answered by v1.17.1 and by Go). Tests that replaced Python functions or called them directly (752) were gone through one by one by what they call and check, and mapped to named Go tests.

`contract/ledger_test.go` checks that every pytest file has one end and that every Go test named here exists.

## Auth

| pytest file | Go tests | Status |
|---|---|---|
| `test_go_auth_vectors.py` | Python read what Go had written. v1.17.1 on the files of the program: `contract/upgrade/back_to_v1.py` | Obsolete |
| `test_launcher_peer.py` | The peer address came from the launcher with a token. The program answers itself now: `internal/gate` `TestClientIPLikeProxyFix` | Go |
| `test_trusted_proxies.py` | `internal/gate` `TestClientIPLikeProxyFix` (3,289 v1 cases), `TestTrustedProxiesLikeV1` (netmask forms, list text); `internal/toolsapi` `TestViewsMatchV1` (`diag-*`) | Go: the lines at the start are `internal/launcher` `TestTheStartDoesAndLogsWhatV1Does` |
| `test_secret_key_race.py` | `internal/auth` `TestSecretKeyRace`, `TestSecretKey*` | Go |
| `test_rate_limits_shared.py` | `internal/auth` `TestRateStore*`, `TestPythonRateStore`; `internal/ratelimit` | Go |
| `test_plaintext_secrets.py` | `internal/auth` `TestFernet*`, `TestPythonFernet`; `internal/settings` `TestSettingsMatchV1` | Go: `internal/agentstore` `TestConversionKeepsAPrivateBackupWithoutPlainSecrets`, `internal/launcher` `TestTheAgentsFileIsConvertedAtTheStart`, `TestTheStartDoesAndLogsWhatV1Does` (`secrets`, `secret-channel`), `internal/settings` `TestSealEncryptsPlainSecretsAndTheBackupHoldsNone` |
| `test_secret_file_modes.py` | `internal/fileio` `TestWriteAtomicPrivateIsOwnerOnly` (`Options.Private`) | Go: `internal/agentstore` `TestSecretsAreEncryptedAndTheFileIsPrivate`, `internal/launcher` `TestTheStartDoesAndLogsWhatV1Does` (`wide`) |
| `test_api_auth_401.py` | `internal/gate` `TestGateMatchesPython` (14,194 v1 answers) | Go |
| `test_api_auth_modes.py` | `internal/gate` `TestGateMatchesPython` | Go; docs check stays in pytest |
| `test_api_key_csrf.py` | `internal/gate` `TestGateMatchesPython` | Go |
| `test_csrf_tool_routes.py` | `internal/gate` corpus; `internal/toolsapi` `TestViewsMatchV1`; contract `23-tools`, `37-setup-connection`, `40-settings` | Go; `login.html` check stays in pytest |
| `test_auth.py` | `internal/gate` corpus; `internal/signin` `TestViewsMatchV1` (`logout`) | Go; the client-ip view is `internal/toolsapi` |
| `test_api_key_revoke_by_id.py` | `internal/authapi` `TestViewsMatchV1`; `internal/settings` (`APIKeyID`) | Go |
| `test_auth_external_ack.py` | `internal/authapi` `TestViewsMatchV1` | Go |
| `test_oidc_entra_issuer.py` | `internal/authapi` `TestViewsMatchV1` (`oidc-test-entra*`); `internal/oidc` `TestViewsMatchV1` (`entra`), `TestEntraIssuers` | Go |
| `test_confirm_sensitive_actions.py` | `internal/confirm` `TestGoldenCases` (15,446); `internal/authapi` confirm routes | Go, agent routes in `internal/agentsapi` (`confirm-*`, `keys-*`) |
| `test_session_only_settings.py` | `internal/gate` corpus; `internal/authapi` | Go: settings routes in `internal/settingsapi` `TestViewsMatchV1` |
| `test_session_invalidation.py` | `internal/authapi` (`change-password`, `otp/disable`, `sessions/revoke`); `internal/gate` epoch checks; `internal/signin` `TestPasswordChangedBetweenPasswordAndCode`, `TestForcedChangeKeepsTheBrowserThere`, `TestASignInStartsANewSession`; `internal/setup` `TestFinishingStartsANewSession`, `TestASessionThatIsOverDoesNotFinishSetup`; `internal/oidc` `TestASignInStartsANewSession` | Go |
| `test_password_length_limit.py` | `internal/authapi` `pw-*` cases; `internal/auth` `TestPasswordLimits`; `internal/signin` `TestViewsMatchV1` (`change-*`); `internal/setup` `TestViewsMatchV1` (`fields-*`, `reset-*`) | Go |
| `test_login_gate_hardening.py` | `internal/gate` corpus; `internal/signin` `TestViewsMatchV1` (`next-*`), `TestNextStaysOnThisAddress` | Go |
| `test_setup_reset_window.py` | `internal/authapi` (`change-password` closes the window); `internal/signin` `TestASignInClosesTheResetWindow`; `internal/setup` `TestResetWindow` | Go |
| `test_login_failure_limit.py` | `internal/ratelimit`; `internal/signin` `TestParallelWrongPasswordsAreLimited`, `TestWrongCodesEndTheAttemptForTenMinutes`, `TestViewsMatchV1` (`rate-*`) | Go: the tests that patch the limits run as corpus cases |
| `test_password_reset_mode.py` | `internal/signin` `TestViewsMatchV1` (`reset*` settings); `internal/setup` `TestResetWindow`, `TestParallelResets`, `TestViewsMatchV1` | Go: the command is `internal/command` `TestResetMatchesV1`, the limit with other settings `internal/signin` `TestViewsMatchV1` (`rate-*`) |
| `test_login_feedback.py` | `internal/signin` `TestPagesLikeV1`; `internal/oidc` `TestViewsMatchV1` (every refusal with its log line) | Go |
| `test_login_theme.py` | `internal/signin` `TestPagesLikeV1` | Go |
| `test_rate_limit_bursts.py` | `internal/signin` `TestParallelWrongPasswordsAreLimited`, `TestParallelWrongCodesAreLimited`, `TestTwoProcessesShareTheLimit`; `internal/authapi` `TestParallelWrongConfirmationsAreLimited` | Go: the bursts patch Python, so the Go tests carry the check |
| `test_signin_shared.py` | New in v2: Go and v1 behind one address share session, CSRF token, message and counters | Obsolete |
| `test_oidc_client_auth.py` | `internal/oidc` `TestViewsMatchV1` (`second-*`, `token-*`) | Go |
| `test_oidc_client_auth_encoding.py` | `internal/oidc` `TestViewsMatchV1` (`second-*` with a secret that needs encoding, `public`, `info-*`) | Go |
| `test_oidc_id_token.py` | `internal/oidc` `TestIDTokens`, `TestKeysAreKeptAndRefreshedOnce`, `TestState`, `TestWhoMayComeIn`, `TestViewsMatchV1` (`alg-*`, `jwt-*`, `keys-*`, `claim-*`); contract `38-oidc-*` | Go |
| `test_oidc_pkce.py` | `internal/oidc` `TestPKCE`, `TestNonceAndCodeOfAnotherSignIn`, `TestTextOfTheProviderIsText` | Go |
| `test_setup_probe_auth.py` | `internal/setup` `TestProbesAreClosed`, `TestProbeAddresses`, `TestProbesDoNotCarrySecretsElsewhere`; contract `32-setup` | Go |
| `test_setup_wizard_channel.py`, `test_setup_wizard_fields.py` | `internal/setup` `TestViewsMatchV1` (`fields-*`, `finish-full`), `TestSecretsStaySecret`, `TestValuesStayValuesInManagerYML` | Go |
| `test_setup_needs_a_readable_config.py` | `internal/setup` `TestSetupIsClosed`; `internal/gate` probes; `internal/launcher` `TestSettingsNobodyCanReadAnswer503` | Go |
| `test_auto_password_once.py` | `internal/launcher` `TestTwoStartsAtTheSameTimeMakeOnePassword`, `TestNoPasswordIsShownWhenItCannotBeStored`; `tests/test_go_start.py` | Go |
| `test_reset_password_cli.py` | `internal/command` `TestResetMatchesV1` (55 v1 runs, two names), `TestStdinReadsOneLineWithoutWaitingForTheEnd`; `tests/test_go_start.py` (terminal, running program, `ps`) | Go: `traefik-manager reset-password`, in the image also `flask reset-password` |
| `test_startup_log_keys.py` | `internal/launcher` `TestTheStartDoesAndLogsWhatV1Does` | Go |
| `test_confirm_prompt_dom.py` | - | Node |

## Settings

| pytest file | Go tests | Status |
|---|---|---|
| `test_ui_prefs.py` | `internal/settingsapi` `TestViewsMatchV1` (2,205 v1 answers); `internal/settings` (`SanitizeUIPrefs`) | Go |
| `test_log_line_steps.py` | `internal/settingsapi` `TestViewsMatchV1`; `internal/settings` (`ParseLogLineSteps`) | Go; `/api/traefik/logs`: `internal/logsapi` `TestViewsMatchV1` (`steps`, `lines*`) |
| `test_route_health.py` | `internal/settingsapi` `TestViewsMatchV1` (`/api/settings/route-health`); `internal/routesapi` `TestViewsMatchV1` (`/api/routes/health`, 31 `monitor.json` variants) | Go: the checker (`internal/monitor` `TestChecksMatchV1` (`routes`, 900 v1 cycles), `TestHostRoutesMatchV1`, `TestAgentRoutesMatchV1`, `TestARouteIsToldOnceWhenItFailsTwice`) runs in Go |
| `test_route_cards_health.py` | - | Node: the cards are page code. The data: `internal/routesapi` `TestViewsMatchV1` (`/api/routes/health`), the page `internal/pages` `TestPagesLikeV1` |
| `test_i18n.py`, `test_i18n_python.py` | `internal/settingsapi` (`/api/settings/language`); `internal/i18n` | Go: prefixes, order of the choices and page texts are `internal/pages` `TestPagesLikeV1`, `TestManyLanguagesAtTheSameTime`, `internal/gate` `TestGateMatchesPython`, `internal/i18n` `TestBrowserCatalogue`, `TestLanguageOptionsMatchV1`, `TestTheCataloguesOfTheRepositoryReadLikeV1` |
| `test_concurrent_writes.py` | `internal/settings` locks; `internal/settingsapi` writes through `Update`/`Save` | Go: GeoIP reader in `internal/geoip` `TestReaderFollowsTheFile` |
| `test_upgrade_from_1_14.py` | `internal/settings` `TestSettingsMatchV1` | Go |
| `test_webhook_test_error_text.py` | `internal/settingsapi` `TestViewsMatchV1` (`w-refused`, `w-dns`, `w-timeout`, `w-reset`), `TestWebhookErrorHidesSecretsAndIsCut` | Go: every test patches Python, so the corpus carries the check |
| `test_traefik_api_password_scope.py` | `internal/settingsapi` `TestViewsMatchV1` (`t-*` cases: saved password only for the saved origin) | Go |
| `test_settings_secret_destinations.py` | `internal/settingsapi` `TestViewsMatchV1`; `internal/authapi` `TestViewsMatchV1` (OIDC); `internal/secreturl` `TestHelpersMatchV1`; `internal/notify` `TestScrubMatchesV1` | Go: `internal/notifyapi`, `internal/agentsapi`, `internal/backupsapi` `TestStoredTokenStaysWithItsRepository`, `internal/oidc` corpora; the lines at the start `internal/launcher` `TestTheStartDoesAndLogsWhatV1Does` (`login-in-url`) |

## Routes

| pytest file | Go tests | Status |
|---|---|---|
| `test_router_detail_name.py` | `internal/routesapi` `TestViewsMatchV1` (`detail-*`: 40 names, traversal and dot forms, the URL sent to Traefik), `TestQuoteKeepsTheNameOneSegment` | Go |
| `test_entrypoints_pagination.py` | `internal/traefikapi` `TestNextPageLikeV1`, `TestPagesAreFollowedOnTheConfiguredAddressOnly`; `internal/routesapi` corpus (`routers-pages*`); `internal/dashboardapi` `TestViewsMatchV1` (`entrypoints-*`) | Go for the reads; `_best_entrypoint` is Go for self-route |
| `test_config_paths_refresh.py` | `internal/configpaths` `TestDirectoryScan`, `TestSingleAndListForms`; `internal/routesapi` corpus (`configs-*`, 15 settings x 6 trees) | Go: `TestScanCachedForTwoSecondsKeyedOnDirMtime` shows a scan is never older than the folder, `TestScanFindsWhatPythonFinds`. Several workers with their own list are gone |
| `test_route_cards_health.py` | - | Node: the cards are page code. The data: `internal/routesapi` `TestViewsMatchV1` (`/api/routes/health`), the page `internal/pages` `TestPagesLikeV1` |
| `test_endpoints.py` | `internal/routesapi` corpus (`/api/configs`, `/api/traefik/routers`) | Go: CrowdSec `internal/crowdsecapi` `TestViewsMatchV1`, GeoIP `internal/logsapi` `TestViewsMatchV1`, TLS options of an agent `internal/routesapi` `TestTLSOptionViewsMatchV1` |
| `test_routes.py` | `internal/routesapi` `TestListViewsMatchV1` (`/api/routes`, `/api/routes/all`) | Go |
| `test_disabled_route_config.py` | `internal/routes` builder vectors; `internal/routesapi` corpus (`dis-*`, `ledger`), `TestToggleViewsMatchV1` (disable, enable from the result, `snap-*`) | Go; edits of disabled routes: `internal/routesapi` `TestSaveViewsMatchV1` (`dis-*`, `dischain-*`) |
| `test_route_server_name.py` | `internal/routesapi` corpus (`self-*`, `shape-self-route-*`) | Go |
| `test_routes_config_errors.py` | `internal/routesapi` corpus (`german-errors`, `shape-broken-*`, `shape-dup-*`) | Go: every test patches Python, so the corpus carries the check |
| `test_routes_endpoint_speed.py` | `internal/routesapi` corpus (`script-*`: down, timeout, partial, paged, slow) | Go: every test patches Python, so the corpus carries the check |
| `test_core_routes_build.py` | `internal/routes` builder vectors | Go |
| `test_live_tls.py` | `internal/routes` builder vectors | Go |
| `test_live_rule_templates.py` | `internal/routes` builder vectors | Go |
| `test_bare_string_servers.py` | `internal/routes` builder vectors | Go |
| `test_route_raw_dependencies.py` | `internal/routesapi` `TestRawViewsMatchV1` (3368 v1 answers with every file after the request, 419 of them different on purpose in `views-raw-differs.txt`: `sh-*` shared definitions, `copy*`, `ref-*`, fingerprints, read-only, stale), `TestRawSaveAndV1EditsShareTheLock`; contract `11-routes-raw`, `11-routes-raw-kept` | Go: the multi-file tests patch `CONFIG_PATHS` in Python, so the corpus carries them |
| `test_route_child_cleanup.py` | `internal/routesapi` `TestToggleViewsMatchV1` (`own-*-children*`: `-backend-` children and `svc::` ledger rows on delete) | Go: the rename is `TestSaveViewsMatchV1` (`cmp-*`), the services tab `TestServiceViewsMatchV1` |
| `test_delete_transport_cleanup.py` | `internal/routesapi` `TestToggleViewsMatchV1` (`own-*`: `tp::` and `tcptp::` rows, shared transports, protecting snapshots) | Go |
| `test_http_transport_route_cleanup.py` | `internal/routesapi` `TestToggleViewsMatchV1` (`own-*`, `ag-*` deletes) | Go: made with `TestSaveViewsMatchV1`, on agents `TestAgentEditViewsMatchV1`, `TestToggleViewsMatchV1` (`ag-*`, `agsc-*`) |
| `test_shared_service_multifile.py` | `internal/routesapi` `TestToggleViewsMatchV1` (`sh-svc-shared-file-*`, `sh-same-name-*`, `sh-svc-other*`, `ag-*`) | Go: every test runs v1 in a subprocess, so the corpus carries the check |
| `test_orphan_child_safety.py` | `internal/routesapi` `TestToggleViewsMatchV1` (`own-*`, composite users) | Go: HTTP `/save` (`TestSaveViewsMatchV1` `cmp-*`), service edits (`TestServiceViewsMatchV1`, `TestOnlyUnusedOwnChildrenAreRemoved`) |
| `test_config_edit_lock.py` | `internal/routesapi` `TestRawSaveAndV1EditsShareTheLock`, `TestToggleAndDeleteShareTheLockWithV1`, `TestRawSaveWithoutTheFileLockIsRefused`; `internal/fileio` `TestStrictEditLockReportsAMissingFlock` | Go: the other writers are `internal/launcher` `TestEditsWithAutoPushStayInGoAndPushTheSavedFile` and the lock tests of their packages |
| `test_ping_liveness.py` | `internal/routesapi` `TestSelfPingViewsMatchV1` (`ping-*`); `internal/reach` `TestProbe*` | Go |
| `test_ping_ssrf.py` | `internal/routesapi` `TestSelfPingViewsMatchV1` (`ping-refused-*`, `ping-auth-fb-refused-*`, `ping-pool-meta`); `internal/reach` `TestProbeRefusesBlockedAddressAtDialTime` | Go: every test patches Python or makes no request, so the corpus carries the check |
| `test_ping_auth_redirect.py` | `internal/reach` `TestRedirectTargetHostMatchesV1` (11,680); `internal/routesapi` `TestSelfPingViewsMatchV1` (`ping-auth-*`, `ping-loc-*`) | Go: every test patches Python or calls it directly, so the corpus and vectors carry the check |
| `test_dashboard_ping_hybrid.py` | - | Node |
| `test_outbound_address_check.py` | `internal/reach` `TestProbeRefusesBlockedAddressAtDialTime`, `transport_test.go` | Go: `TestDialRefusesBlockedAddresses`, `TestTheCheckedHostIsTheDialledHost`, `TestProxyDialSkipsTheCheckOnlyForProxiedRequests`, `TestOpenRequestsSkipTheAddressCheckOnlyWhenAsked`; setup `internal/setup` `TestProbeAddresses` |

## Notification store (JSON)

| pytest file | Go tests | Status |
|---|---|---|
| `test_notification_names.py` | `internal/notify` `TestNotificationNamesWriteLikePython` (30,000 names), `TestStateFileBytesMatchPython`, `TestBrokenNotificationsAreKeptAndHistoryGoesOn`, `TestCorruptNameTaken`, `TestNotificationsWithoutReadPermissionStay` | Go: the YAML writer of v1 is gone, names in every own file `internal/ownfile` `TestReadsEveryFormV1Reads`, groups `internal/dashboardapi` `TestViewsMatchV1` |
| `test_ownfile.py` | `internal/ownfile` (32,960 texts read by ruamel, backup, links); `internal/notify` `TestOldNotificationsAreStoredAsJSONOnce`, `TestV1ReadsTheConvertedFileAfterARollback` | Go |
| `test_notification_ids.py`, `test_notifications_multiworker.py` | `internal/notify` `TestStoreMatchesV1`; `internal/notifyapi` `TestViewsMatchV1`, `TestParallelWritesKeepEveryNotification` | Go |

## Notifications

| pytest file | Go tests | Status |
|---|---|---|
| `test_notification_channels_api.py` | `internal/notifyapi` `TestViewsMatchV1` (1,847 v1 answers), `TestParallelChannelChangesAllStay`, `TestStoredSecretsAreEncryptedAndNeverAnswered` | Go |
| `test_settings_channel_secrets.py` | `internal/notifyapi` corpus (`move-*`, `put-*`); `internal/settingsapi` corpus (`post-chan-*`) | Go |
| `test_app_notifications_i18n.py` | `internal/notifyapi` corpus (`list-specs`, `update-*` in two languages) | Go: each area compares the stored text with its values (`notifications.yml` in every corpus); the stale note `internal/crowdsecapi` `TestViewsMatchV1` |
| `test_notification_routing.py`, `test_notification_digest_flush.py` | `internal/notify` `TestFlushMatchesV1` (850 reports in 16 languages, 218 flushes), `TestQuietHoursMatchV1`; `internal/notifyapi` corpus (`rule-*`, `queue-*`) | Go: the check that runs the flush (`internal/monitor` `TestTheQueueIsSentOnce`) runs in Go |
| `test_notify_providers.py` | `internal/notify` `TestProvidersMatchV1`; `internal/notifyapi` corpus (`add-*`, `test-*`, every kind) | Go |
| `test_notify_no_redirects.py` | `internal/notify` `TestChannelsDoNotFollowRedirects` | Go: the old webhook sender has its test in `internal/settingsapi` |
| `test_notify_secret_scrub.py` | `internal/notify` `TestScrubMatchesV1`, `TestAServerThatEchoesTheRequestShowsNoSecret`, `TestTheServerTextIsLeftOutWhenASecretIsShort` | Go |
| `test_credential_encoding.py`, `test_user_agent.py`, `test_outbound_redirect_secrets.py` | `internal/notify` `TestSecretHeaderThatCannotBeSentIsRefused`, `TestProvidersMatchV1` | Go: every caller goes through `internal/reach` `TestSecretHeadersAreLatin1`, `TestSecretHeadersAreChecked`, `TestCredentialErrorHasNoCharacter`; user agent `internal/launcher` `TestRequestsAreOnlyBuiltWhereTheyNameTheProgram`; redirects `internal/crowdsec` `TestSecretsGoNowhereElse`, `internal/traefikapi` `TestRedirectIsNotFollowedAndCredentialsStayWithTheirAddress`, `internal/oidc` `TestViewsMatchV1`, `internal/notify` `TestChannelsDoNotFollowRedirects` |
| `test_core_services.py` | `internal/notify` `TestStoreMatchesV1` (notification part) | Go: service edits in `internal/routesapi` `TestServiceViewsMatchV1` |
| `test_notif_filters.py`, `test_toast_category.py` | - | Node |

## Monitoring

| pytest file | Go tests | Status |
|---|---|---|
| `test_storage_writable.py` | `internal/monitorapi` `TestViewsMatchV1` (92 v1 answers), `TestTheProbeRunsOncePerHalfMinute`; `internal/monitor` `TestAFailedSaveLetsTheMemoryWin` | Go: the storage check (`internal/monitor` `TestChecksMatchV1`, `TestStorageWithRealFolders`) runs in Go |
| `test_monitor.py` | `internal/monitor` `TestStateFilesMatchV1`, `TestCyclesMatchV1`, `TestChecksMatchV1` (`certs`, `traefik`, `agents`) | Go. Lock and owner: `internal/monitor` `TestGoAndV1NeverOwnTheMonitorTogether`, `TestAWaitingOwnerWritesNothingAndTakesOver`, `internal/launcher` `TestGoOwnsTheMonitorAndWaitsForSettingsItCanRead` |
| `test_monitor_switch.py` | New in v2: every upgrade fixture started twice with Go as owner, odd and broken `manager.yml`, take over of a held lock, the lock and the signal each alone. `internal/monitor` `TestChangingOwnersSendsEverythingOnce`, `TestV1ReadsEverythingGoAdds`, `TestAKillDuringAWriteLeavesAWholeState`; `internal/launcher` `checks_test.go` | Obsolete |
| `test_monitor_checks.py`, `test_agent_update_checks.py` | `internal/monitor` `TestChecksMatchV1` (`traefik`, `updates`, `storage`, `geoip`: 1,320 v1 cycles), `TestAReleaseIsToldOnceAndGitHubAskedOnce`, `TestVersionsCompareByNumber`; `internal/crowdsec` `TestSummariesLikeV1` | Go |
| `test_monitor_agents.py`, `test_agent_events.py` | `internal/monitor` `TestChecksMatchV1` (`agents`, `certs`, `crowdsec_agents`, `agent_events`: 1,700 v1 cycles), `TestAgentEventsAreToldOnceAndNoneIsLost`, `TestAgentAttacksAreToldOnceAlsoAfterAResetDatabase`, `TestTwoCertificatesWithOneNameAreToldOnceEach` | Go |
| `test_provider_tabs.py` | `internal/providers` `TestTabsMatchV1` (1,390 v1 answers), `TestFilesMatchV1` (1,200 changes to `manager.yml` and `agents.yml`), `TestATabTurnedOffStaysOffAfterARestart`, `TestV1AndGoChangeTheFilesAtTheSameTime` | Go: the setup wizard is `internal/setup` `TestViewsMatchV1`, the JS checks stay |

## Static config

| pytest file | Go tests | Status |
|---|---|---|
| `test_docker_api.py` | `internal/traefikctl` (fake Docker API over TCP, TLS and a socket: answers, labels, proxy probe, names), `internal/dockerhost` (host forms); `internal/staticapi` `TestViewsMatchV1`; `internal/launcher` `TestLabelsReachEveryPage` | Go: the self-route label lookup is `internal/setup` `TestOnlyOurOwnLabels`; docs and image checks stay in pytest |
| `test_restart_rate_limit.py` | `internal/traefikctl` `TestRestartsPerCallerAndInTotal`, `TestGiveBack`, `TestSimultaneousRestartsStayWithinTheLimit`; `internal/staticapi` corpus (`rate-*`, `limit-*`); `internal/certsapi` corpus (`del-rate-*`, `del-agent-rate-*`), `TestRestartLimitIsSharedWithV1` | Go: the agent proxy is `internal/agentsapi` `TestProxyMatchesV1`, the restore of a store `internal/backupsapi` `TestViewsMatchV1` (`store-*`) |
| `test_static_status_shape.py` | `internal/staticapi` `TestViewsMatchV1` (`status-*`) | Go; the agent field check stays in pytest |
| `test_entrypoint_address.py`, `test_entrypoint_header_strategy.py`, `test_entrypoint_http3.py` | `internal/staticedit` `TestVectorsMatchV1` (entry points: addresses, header strategy, HTTP/3 ports and clashes); `internal/staticapi` `TestConfigViewsMatchV1` (`save-clash*`) | Go; page checks stay in pytest |
| `test_static_provider_keys.py` | `internal/staticedit` `TestVectorsMatchV1` (providers), `TestProviderWithBrokenYAMLIsRefused` | Go |
| `test_servers_transport_tls.py`, `test_traefik_38_options.py` (static parts) | `internal/tlsnames` `TestVectorsMatchV1`, `TestNamesMatchV1`; `internal/staticedit` `TestVectorsMatchV1` (system) | Go; `/api/tls-options` is `internal/routesapi` `TestTLSOptionViewsMatchV1` |
| `test_keep_plugin_settings.py`, `test_plugin_cascade.py` | `internal/staticedit` `TestVectorsMatchV1` (plugins), `TestPluginRenamesAndRemovals`; `internal/staticapi` `TestConfigViewsMatchV1` (`save-plugin-*`) | Go: install `internal/staticapi` `TestInstallViewsMatchV1` |
| `test_settings_path_policy.py` | `internal/settings` path tests; `internal/staticapi` `TestConfigViewsMatchV1` (`path-*`), `TestSaveRefusesTraefikManagersOwnFiles` | Go: log and GeoIP paths `internal/monitorpaths` `TestPathsLikeV1` |
| `test_static_save_host_only.py` | `internal/staticapi` `TestSaveForAnAgentNeverTouchesTheHostFile` | Go |

## Certs

| pytest file | Go tests | Status |
|---|---|---|
| `test_acme_paths.py` | `internal/certsapi` `TestViewsMatchV1` (`path-*`: lists, folders, links, refused paths); `internal/acmestore` `TestSpecialAndLargeFiles` | Go: the tests call Python, so the corpus carries the check |
| `test_acme_permission_hint.py` | `internal/certsapi` corpus (`path-locked`) | Go: patches Python, so the corpus carries the check |
| `test_cert_delete.py` | `internal/acmestore` `store_test.go` (one test per failure path) and vectors; `internal/certsapi` corpus (`del-*`, `path-*`, `method-*`) | Go: the restore of a store `internal/backupsapi` corpus (`store-*`, `stores-*`); page checks stay |
| `test_cert_bulk_removal.py` | - | Node |
| `test_cert_usage.py` | `internal/certusage` `TestRulesLikeV1`, `TestCoversLikeV1`, `TestAnalyzeLikeV1` (4,000 v1 analyses) | Go |
| `test_cert_usage_endpoint.py` | `internal/certsapi` corpus (`use-*`, `static-*`, `exclude-*`, `far-*` for `server`), contract `21-certs-agent` | Go; page checks stay in pytest |
| `test_certs_manage_agent_errors.py` | `internal/certsapi` corpus (`agent-*`), `internal/agenterrors` `TestLocalizeLikeV1` | Go: every test patches Python, so the corpus carries the check |

## Backups and git

| pytest file | Go tests | Status |
|---|---|---|
| `test_backups.py` | `internal/backupsapi` `TestViewsMatchV1` (873 v1 answers: `list*`, `create*`) | Go |
| `test_restore_static_target.py` | `internal/backupsapi` `TestViewsMatchV1` (`restore-*` with a static config) | Go |
| `test_restore_same_second.py` | `internal/backupsapi` `TestBackupsInOneSecondAreAllKept` | Go: every test patches Python |
| `test_restore_keys.py` | `internal/backupsapi` `TestViewsMatchV1` (`twins` layout, 409 for a name that matches two files) | Go: the git restore tests patch Python, so the corpus (`git-restore-*`) and `gitrestore_test.go` carry them |
| `test_config_keys.py` | `internal/backupsapi` `TestViewsMatchV1` (`twins`, `dir`: backup names and pushed paths) | Go: every test patches Python |
| `test_core_git.py` | `internal/gitbackup` `TestAddressVectorsMatchV1`, `TestBranchVectorsMatchV1`, `TestPushWritesExactBytesAndHistory`, `TestRefusedAddressesNeverReachGit`, `TestPushWaitsForTheV1Lock` | Go |
| `test_git_clone_files.py` | `internal/gitbackup` `TestLinksFromTheRemoteAreNeverFollowed`, `TestNamesTakenByOthersAreReported`, `TestFileModes`, `TestOddNamesAreSkipped`, `TestUnreachableRemoteIsReportedAndSentLater`; `internal/backupsapi` `TestAgentPushEndToEnd`, `TestUnreachableRemoteIsNotASuccess` | Go: the tests call Python functions. |
| `test_git_test_address_pin.py` | `internal/gitbackup` vectors (4,582 URLs, 43 proxy settings), `TestGitConnectsToTheCheckedAddress`, `TestUnresolvableHostGoesThroughTheProxy`, `TestAskpass*`, `TestTokenGoesOnlyToTheRepository` | Go: `/setup/test-git` is `internal/setup`. A real `ssh://` or `git://` connection is checked by its arguments |
| `test_git_token_scope.py` | `internal/backupsapi` `TestStoredTokenStaysWithItsRepository`, corpus (`git-test-*`); `internal/gitbackup` `TestTokenGoesOnlyToTheRepository` | Go |
| `test_outbound_redirect_secrets.py` | `internal/gitbackup` `TestTokenGoesOnlyToTheRepository` (redirect); `internal/backupsapi` corpus (`git-push-agent-redirect`) | Go |
| `test_i18n_background_crowdsec_updates_git.py` | `internal/backupsapi` corpus (`german` callers, stored message specs), `TestAutoPush`, `TestAgentPushEndToEnd` | Go: CrowdSec `internal/crowdsec` `TestSummariesLikeV1`, `TestLocalAlertsLikeV1`, updates `internal/monitor` `TestChecksMatchV1`, `TestAReleaseIsToldOnceAndGitHubAskedOnce` |
| `test_agent_rename_git_branch.py` | `internal/gitbackup` `TestBranchVectorsMatchV1`; `internal/backupsapi` corpus (`git-status-*` with agents) | Go, see Agents |

## Agents

| pytest file | Go tests | Status |
|---|---|---|
| `test_agent_config_templates.py` | `internal/routes` `TestAgentTextMatchesV1` (3,307 texts); `internal/routesapi` `TestAgentEditViewsMatchV1`, `TestAgentEditKeepsTemplatesInComments`; `internal/yamlrt` `TestOnlyOwnMarkersDecode` | Go: plugin middlewares in `internal/staticapi` `TestInstallViewsMatchV1` (`ag-*`), `TestInstallOnAnAgent` |
| `test_agent_unparseable_files.py` | `internal/routesapi` `TestAgentEditViewsMatchV1` (`list`, `scalar`, `dup`, `broken` files), `TestSingleFileAgentKeepsItsRoutesUnderAnotherName` | Go: middlewares, services, TLS options and plugins too (`ag-broken*`, `ag-list*` in their corpora, `TestAgentMiddlewareEdits`) |
| `test_agent_single_file.py` | `internal/routesapi` `TestSingleFileAgentKeepsItsRoutesUnderAnotherName`, `TestAgentEditViewsMatchV1` (`twin-*`, `single-*`), `ag-one-*` and `ag-other-name-*` in the middleware, service and TLS corpora; `internal/staticapi` `TestInstallViewsMatchV1` (`ag-one-*`); `internal/backupsapi` `TestAgentRestoreBringsTheOnlyFileBack` | Go: the tests patch Python. |
| `test_route_save_unknown_agent.py`, `test_route_edit_unknown_agent.py` | `internal/routesapi` `TestUnknownAgentsNeverReachTheHost`, `TestAFormDoesWhatTheFetchAnswerDoes` (forms without the header); contract `11-routes-twin`, `39-plain-forms` | Go |
| `test_settings_secret_destinations.py`, logins without a scheme | `internal/secreturl` vectors, `internal/pyurl` `TestLogin`; `TestLoginsWithoutASchemeAreHiddenAndKept` (`agentsapi`), `TestAChannelLoginWithoutASchemeIsHiddenAndKept` (`notifyapi`), `TestAMaskedRepositoryWithoutASchemeIsTheStoredOne` (`backupsapi`), `TestARefusedAddressIsLoggedWithoutItsLogin` (`settings`), start log in `internal/agentrole/run_test.go` | Go |
| `test_host_with_both_agents.py` | New in v2: 53 steps through the Go host with the frozen v1 agent and the v2 agent, folder and one file: same answers, files, backups, git commits, Docker and LAPI requests. Differences on purpose are listed in the test | Stays: starts its own programs |
| `test_delete_twin_routes.py` | `internal/routesapi` `TestDeletingADisabledRouteKeepsALiveTwin`, `TestSwitchingOffKeepsTheSavedCopyOfAnotherProtocol` (409), corpora (`twin-*`); contract `11-routes-twin` | Go |
| `test_agent_delete_cleanup.py` | `internal/agentsapi` `TestViewsMatchV1` (`delete-owned*`), `TestDeleteTakesTheAgentLockAndItsClone` | Go |
| `test_agent_errors.py` | `internal/agentsapi` `TestProxyMatchesV1` (`answer-code-*`, `de` caller); `internal/agenterrors` `TestLocalizeLikeV1` | Go: the tests patch Python, so the corpus carries them |
| `test_agent_events.py` | `internal/monitor` `TestChecksMatchV1` (`agent_events`) | Go |
| `test_agent_field_roundtrip.py` | `internal/agentstore` `TestStoreMatchesV1`; `internal/agentsapi` `TestViewsMatchV1` (29 fields x 11 values) | Go; the form checks are Node |
| `test_agent_health_errors.py`, `test_agent_reach_errors.py` | `internal/agentsapi` `TestViewsMatchV1` (`health-*`, `routes-*`), `TestProxyMatchesV1`, `TestAPlainAgentBehindAnHTTPSURLNamesTheHandshake` | Go, with Go's certificate texts; the Traefik API test belongs to settings |
| `test_agent_offline_reporting.py` | `internal/agentsapi` `TestViewsMatchV1` (`health-refused`) | Go: the alerts (`internal/monitor`) run in Go |
| `test_agent_key_cascade.py` | See Middlewares | Go |
| `test_agent_rename_git_branch.py` | `internal/agentsapi` `TestViewsMatchV1` (`branch-*`) | Go |
| `test_agent_url_changes.py`, `test_agent_url_validation.py` | `internal/agentsapi` `TestViewsMatchV1` (`url-*`, `move-*`, `create-url-*`), `TestWrongAgentKeysAreLimited` | Go |
| `test_agent_compose_acme.py`, `test_domain_list_parsing.py` | `internal/agentsapi` `TestViewsMatchV1` (`update-acme_writable-*`, `update-domains*`) | Go for the saves; the compose text is Node |
| `test_settings_cache.py` | `internal/agentstore` `TestLoadedAgentsAreCopies`, `TestAWrongKeyLosesNoSecret` | Go: every test patches Python |
| `test_agents_store_unreadable.py` | `internal/agentstore` (`TestUnreadableFilesAreNeverWrittenOver`, `TestAFileWithoutReadPermissionIsKept`, `TestAWrongKeyLosesNoSecret`, `TestAKeyThatCannotBeUsedRefusesTheSave`); `internal/agentsapi` `TestViewsMatchV1` (`bad-*`, `*-lost`) | Go: the tests patch the path in Python |
| `test_agent_proxy_answers.py`, `test_agent_proxy_dot_segments.py`, `test_agent_proxy_scope.py` | `internal/agentproxy` `TestPathsMatchV1` (20,325 paths); `internal/agentsapi` `TestProxyMatchesV1` | Go; the agent checks for itself, `internal/agentrole` `TestOrderOfTheChecks` |

## Tools

| pytest file | Go tests | Status |
|---|---|---|
| `test_api_docs_coverage.py` | `internal/toolsapi` `TestViewsMatchV1` (`docs-*`, `spec-*`) for the pages | Stays |
| `test_version_sync.py` | `internal/version` `TestTheVersionIsARelease`; `internal/toolsapi` (`spec-*`: version line) | Stays |
| `test_tooling_card.py` | - | Node |

## Dashboard

| pytest file | Go tests | Status |
|---|---|---|
| `test_about_release_info.py` | `internal/dashboard` `TestReleaseCacheTimes`, `TestTheLastGoodReleaseIsKept`; `internal/dashboardapi` `TestViewsMatchV1` (`mv-*`) | Go: every test patches Python, so the corpus carries them. Release links outside `https://github.com/` are dropped in Go |
| `test_github_rate_limit.py` | `internal/dashboard` `TestReleaseCacheTimes`, `TestTheLastGoodReleaseIsKept` | Go: `check_updates` (`internal/monitor`) runs in Go |
| `test_user_agent.py` | `internal/reach` (`Prepare`) | Go |
| `test_concurrent_writes.py`, `test_notification_names.py` (dashboard parts) | `internal/dashboard` `TestSavesShareTheFileLock`; `internal/dashboardapi` `TestSavesFromGoAndPythonShareTheLock`, `TestViewsMatchV1` (`cfg-*`) | Go |
| `test_dashboard_file_unreadable.py` | `internal/dashboard` `TestAnUnreadableFileIsKeptBesideTheNewOne`, `TestTheSaveIsRefusedWhenTheFileCannotBeKept`, `TestABindMountedUnreadableFileIsCopied`, `TestFilesThatCannotBeOpenedAreNotReplaced` | Go: the file patches the path in Python |
| `test_dashboard_model.py`, `test_dashboard_status_dot.py`, `test_stats_dom.py`, `test_stats_compact_css.py`, `test_stats_entrypoints_independent.py`, `test_stale_server_data.py`, `test_traefik_advisories.py` | - | Node |

## CrowdSec

| pytest file | Go tests | Status |
|---|---|---|
| `test_crowdsec_mtls.py` | `internal/crowdsec` `TestConfigLikeV1`; `internal/reach` `TestClientCertificateAndCA`, `TestReplacedCertificateIsUsed`; `internal/crowdsecapi` corpus (`cert`, `config`) | Go: patches Python, so the corpus carries the check |
| `test_crowdsec_token_refresh.py`, `test_crowdsec_token_address.py` | `internal/crowdsec` `TestRefusedTokenLogsInOnce`, `TestTokenStaysWithItsAddressAndCredentials`, `TestChangedCredentialsDropBothCaches` | Go: patches Python, so the Go tests carry the check |
| `test_crowdsec_stream_shared.py` | `internal/crowdsec` `TestGoAndV1ShareTheCaches`, `TestGoAndV1NeverLoseADelta`, `TestBusyCacheIsServedWithoutPolling` | Go |
| `test_crowdsec_stream_resync.py` | `internal/crowdsecapi` corpus (`cache-*`, `acache-*`, `file-*`, `afile-*`); `internal/crowdsec` `TestDurationsLikeV1` | Go: patches Python, so the corpus carries the check |
| `test_crowdsec_stale_cache.py` | `internal/crowdsecapi` corpus (`cache-*`: `X-CS-Stale`, ages) | Go; page checks stay in pytest |
| `test_crowdsec_scale.py` | `internal/crowdsec` `TestConfigLikeV1`; `internal/crowdsecapi` corpus (`limit-*`, `cache-*`) | Go: patches Python, so the corpus carries the check |
| `test_crowdsec_alert_limit_chain.py` | `internal/settingsapi` corpus (`post-alert-*`); `internal/crowdsecapi` corpus (`limit-*`) | Go; agent and page checks stay in pytest |
| `test_crowdsec_summary_endpoint.py` | `internal/crowdsecapi` corpus (`many*`, `search-*`, `acache-*`, `add-*`) | Go: patches Python, so the corpus carries the check |
| `test_crowdsec_manual_decisions.py` | `internal/crowdsecapi` corpus (`search-origin=byhand`, `add-*`, `unban-*`) | Go; page checks stay in pytest |
| `test_crowdsec_summary.py`, `test_crowdsec_local_alerts.py`, `test_i18n_background_crowdsec_updates_git.py` (CrowdSec part) | `internal/crowdsec` `TestSummariesLikeV1`, `TestLocalAlertsLikeV1` | Go: the checks that send them (`internal/monitor` `TestHostAttacksAreToldOnce`) run in Go |
| `test_outbound_redirect_secrets.py` (CrowdSec part) | `internal/crowdsec` `TestSecretsGoNowhereElse`; `internal/crowdsecapi` corpus (`bad-redirect`) | Go |
| `test_crowdsec_route_evidence.py`, `test_attack_evidence_compact.py`, `test_decision_origin_parity.py` | - | Node |
| `test_agent_401_dom.py` | `internal/agentrole` `TestARefusalOfLAPIIsNotARefusedAgentKey` | Node: a 401 an agent passed on is not a lost session |
| `test_crowdsec_ranges.py` | `internal/crowdsec` `TestScopeOfABan`, `TestOldRangeBansReadAsRange`; `internal/crowdsecapi` `TestRangesOfTheHostHaveScopeRange`; `internal/agentrole` `TestARangeIsBannedWithScopeRange`, `TestOldRangeBansAreShownFoundAndRemoved`; a ban of something else: `TestOnlyAddressesAndRangesReachLAPI`, `TestABanOfSomethingElseIsRefusedBeforeLAPI` | Go; the page check stays in pytest |

## Logs and GeoIP

| pytest file | Go tests | Status |
|---|---|---|
| `test_logs_large.py`, `test_logs_tail_count.py` | `internal/logtail` `TestTailLikeV1` (4,704), `TestLargeFilesStaySmallInMemory` | Go |
| `test_logs_lines_param.py` | `internal/logsapi` corpus (`lines*`) | Go |
| `test_monitoring_paths.py` | `internal/monitorpaths` `TestPathsLikeV1` (6,204), `TestGuardIsNeeded`; `internal/logsapi` corpus (`file-*`, `save-*`, `status`, `update-*`); `internal/settingsapi` corpus (`post-log-*`) | Go: the daily check `internal/geoip` `TestAManualUpdateDuringTheDailyCheckSharesOneDownload`, `internal/monitor` `TestChecksMatchV1` |
| `test_settings_path_policy.py`, `test_read_path_scope.py`, `test_settings_paths_readable.py` | `internal/settings` path tests; `internal/logsapi` corpus (`file-link*`, `file-secrets`) | Go |
| `test_v115_hardening.py` (GeoIP part) | `internal/geoip` `TestUpdate` (sizes) | Go: patches Python, so the Go tests carry the check |
| `test_access_log_parse.py`, `test_country_flags.py` | - | Node |

## Middlewares

| pytest file | Go tests | Status |
|---|---|---|
| `test_middleware_templates.py` | `internal/mwtemplates` (1,552 files read by v1's own loader, unreadable files, modes, two writers); `internal/middlewaresapi` `TestViewsMatchV1` (`tpl-*`), `TestTemplate*` | Go |
| `test_plugin_catalog.py` | `internal/middlewaresapi` `TestViewsMatchV1` (`cat-*`), `TestCatalog*`, `TestParallelReadersSendOneRequest` | Go: every test patches Python, so the corpus carries them |
| `test_middlewares.py` | `internal/routesapi` `TestMiddlewareViewsMatchV1` (7,376 v1 answers with every file) | Go |
| `test_middleware_live_usage.py` | `internal/routesapi` `TestMiddlewareViewsMatchV1` (`live-*`, `ag-live-*`); `internal/routes` `TestMiddlewareUsersLikeV1` | Go: every request test patches Python, so the corpus carries them; the dialog is Node |
| `test_reference_cascade.py`, `test_cascade_multifile.py` | `internal/routesapi` `TestMiddlewareEditsTouchOnlyRoutesThatUseIt`, `TestServiceRenameTouchesOnlyItsOwnUsers`, `TestTLSProfileRenameTouchesOnlyItsRoutes`, corpora (`*-rename-*` on two files) | Go |
| `test_keep_plugin_settings.py` | `internal/staticapi` `TestInstallViewsMatchV1` (`st-known*`, `st-same*`) | Go |
| `test_agent_key_cascade.py` (middlewares, plugins) | `internal/routesapi` corpora (`ag-*`: only `/api/...` of the agent), `TestAgentKeyStaysOnTheAgent`; `internal/staticapi` `TestInstallOnAnAgent` | Go |
| `test_force_delete_ui.py`, `test_mw_wizard_dom.py`, `test_forwardauth_maxbody.py` | - | Node |

## Services

| pytest file | Go tests | Status |
|---|---|---|
| `test_service_config_file.py` | `internal/routesapi` `TestServiceViewsMatchV1` (`cf-*`, `*-new-b`) | Go |
| `test_service_force_delete.py` | `internal/routesapi` `TestServiceViewsMatchV1` (`*-force-*`), `TestServiceDeleteFollowsTraefik` | Go |
| `test_composite_authoring.py`, `test_service_cycles.py`, `test_service_used_by_middleware.py` (service edits) | `internal/routesapi` `TestServiceViewsMatchV1` (4,479 v1 answers with every file and `manager.yml`), `TestTakenServiceNamesAreRefused` | Go |
| `test_service_authoring.py`, `test_agent_service_authoring.py` (service edits) | `internal/routesapi` `TestServiceViewsMatchV1` (`ag-*`), `TestAgentServiceEdits` | Go |
| `test_route_decorator_binding.py` | - | Obsolete |

## TLS options

| pytest file | Go tests | Status |
|---|---|---|
| `test_tls_options_keep_fields.py` | `internal/routesapi` `TestTLSOptionViewsMatchV1` (`*-edit-*`), `TestTLSProfileKeepsWhatTheFormDoesNotShow` | Go |
| `test_dashboard_saves.py` | Node driver `scripts/test_dashboard_saves.mjs`, new in v2 | Kept |
| `test_stat_card_tips.py` | Node driver `scripts/test_stat_card_tips.mjs`, new in v2 | Kept |
| `test_tls_profile_list.py` | Node driver `scripts/test_tls_profile_list.mjs`, new in v2; server side `internal/routesapi` `TestTLSProfilesInNewFilesAreListed` | Kept |
| `test_tls_default_confirm.py` | Node driver `scripts/test_tls_default_confirm.mjs`, new in v2; server side `internal/routesapi` `TestRemovingTheDefaultProfileNamesItsRoutes` | Kept |
| `test_tls_options_validation.py` | `internal/tlsnames` vectors; `internal/routesapi` `TestTLSOptionViewsMatchV1` (`b-*`) | Go |
| `test_modal_fast_open.py` | - | Node |

## Static files and plain error pages

| pytest file | Go tests | Status |
|---|---|---|
| None requests a file under `/static/`, an unknown path, a wrong method or `OPTIONS` | `internal/assets` `TestViewsMatchV1` (805 v1 answers), `TestNothingOutsideTheFolder`; `internal/policy` `TestMatchesWerkzeug` (13,846); `internal/launcher` `TestStaticFilesAndPlainErrorsComeFromGo`; contract `13-static-plain`, `13-static-base-path` | Go |
| `test_base_path.py` | `internal/assets` corpus for static files and redirects; `internal/pagecorpus` (`base/*`, `manifest/*`) for the pages | Go: sign-in, setup and OIDC below a base path `internal/signin`, `internal/setup`, `internal/oidc` `TestPagesLikeV1`; wrong values `internal/launcher` `TestTheStartDoesAndLogsWhatV1Does` (`base-path*`), `internal/gate` `TestBasePath`; JS checks stay in pytest |
| `test_asset_versioning.py` | `internal/pages` `TestPagesLikeV1`, `TestAssetVersionIsTheNewestStyleOrScript` (asks v1's function) | Go; template checks stay in pytest |
| `test_assets.py`, `test_setup_assets.py` | - | Stays in pytest: templates, JS and scripts as text |

## Index page and manifest

| pytest file | Go tests | Status |
|---|---|---|
| `test_pages_convert.py` | The converter from `templates/` to `internal/pages/templates/` | Obsolete |
| `test_stats_dom.py`, `test_language_pickers.py`, `test_ui_prefs.py` (page) | `internal/pages` `TestPagesLikeV1`, `TestIndexPagesFromTheirData` (127 v1 pages, 16 languages) | Go |
| `test_inline_handler_escaping.py`, `test_i18n_templates.py` | `internal/pages` `TestHostileValuesStayValues` for the values | Stays in pytest: templates and JS as text |

## More files

| pytest file | Go tests | Status |
|---|---|---|
| `test_atomic_config_write.py` | `internal/fileio` `TestWriteAtomicReplacesAndKeepsMode`, `TestLockedWritesLeaveNoLockFile`, `TestAMountedFileIsCompleteAfterEveryStep`; `internal/routes` `TestAFileChangedDuringAnEditIsKept` | Go |
| `test_composite_emitter.py` | `internal/routesapi` `TestServiceViewsMatchV1` (4,498 v1 answers with every file and the ledger), `TestSaveViewsMatchV1` (`cmp-*`) | Go |
| `test_composite_service_safety.py` | `internal/routesapi` `TestSaveViewsMatchV1` (`cmp-*`), `TestServiceViewsMatchV1` | Go |
| `test_config_write_fallback.py` | `internal/fileio` `TestAMountedFileIsCompleteAfterEveryStep`, `TestAReadOnlyFolderIsWrittenTheSameWay`, `TestAFullDiskLeavesTheMountedFileAsItWas` | Go |
| `test_core_config.py` | `internal/yamlrt` `TestRoundTripMatchesRuamel`, `TestTemplatesRestoredInValues`; `internal/dynconfig` `TestLoadAndSaveMatchPython`; `internal/settings` `TestSavedPathProblemMatchesV1`, `TestARefusedAddressIsLoggedWithoutItsLogin`; `internal/configpaths` `TestSingleAndListForms` | Go |
| `test_core_env.py` | `internal/configpaths` `TestSingleAndListForms`; `internal/auth` `TestPythonFernet` | Go |
| `test_core_settings.py` | `internal/settings` `TestSettingsMatchV1`; `internal/agentstore` `TestStoreMatchesV1`, `TestSecretsAreEncryptedAndTheFileIsPrivate` | Go |
| `test_disabled_route_templates.py` | `internal/routesapi` `TestToggleViewsMatchV1`; `internal/routes` `TestTemplatesRestoredInValues`, `TestCommentsOfADisabledRouteOutliveEditsAndRenames` | Go |
| `test_entity_names.py` | `internal/routesapi` `TestSaveViewsMatchV1`, `TestMiddlewareViewsMatchV1`, `TestServiceViewsMatchV1` (hostile names, same text) | Go |
| `test_file_certs.py` | `internal/acmestore` `TestVectorsMatchV1`; `internal/certsapi` `TestViewsMatchV1` | Go |
| `test_go_start.py` | New in v2. The start of v1: `internal/launcher` `TestTheStartDoesAndLogsWhatV1Does`, `TestAStartReadsWhatV1Reads`; v1.17.1 on JSON files: `internal/settings` `TestConvertedFixturesAreTheOnesV1Loads`, `contract/upgrade/back_to_v1.py` | Go |
| `test_http_tls_domains_edit.py` | `internal/routesapi` `TestSaveViewsMatchV1`, `TestAgentEditViewsMatchV1` (clone, move, rename) | Go |
| `test_i18n_checks.py` | `internal/i18n` `TestLanguageOptionsMatchV1`; `internal/pages` `TestSmallFunctions` | Go |
| `test_i18n_js.py` | `internal/i18n` `TestBrowserCatalogue`, `TestTheCataloguesOfTheRepositoryReadLikeV1` | Go |
| `test_i18n_lazy.py` | `internal/i18n` `TestRenderMatchesPython`, `TestPluralExpressions`; `internal/notify` `TestStoreMatchesV1`, `TestFlushMatchesV1`; `internal/notifyapi` `TestViewsMatchV1` (`list-specs`) | Go |
| `test_i18n_security.py` | `internal/pages` `TestHostileValuesStayValues`, `TestEveryTemplateIsParsedAndEscaped` | Go |
| `test_keep_forwarding_timeouts.py` | `internal/routesapi` `TestSaveViewsMatchV1` | Go |
| `test_named_volume_paths.py` | `internal/settings` `TestConfiguredPath`, `TestSavedPathProblemMatchesV1` | Go |
| `test_noop_router.py` | `internal/routesapi` `TestSaveViewsMatchV1`; `internal/monitor` `TestHostRoutesMatchV1`; `internal/reach` `TestProbeDoesNotFollowRedirects` | Go |
| `test_own_state_not_config.py` | `internal/configpaths` `TestScanFindsWhatPythonFinds`, `TestDirectoryScan`; `internal/settings` `TestCopiesOfOwnFilesAreOwnState`; `internal/backupsapi` `TestViewsMatchV1` | Go |
| `test_presets.py` | `internal/routesapi` `TestSaveViewsMatchV1` | Go |
| `test_reachability_errors.py` | `internal/reach` `TestFailureKinds`, `TestFailuresOfTheResolverAndTheKernelLikeV1`, `TestTLSToAPlainPortIsATLSFailure`, `TestProbeTLSFailureIsDown`, `TestReadTimeoutBetweenBytes`, `TestSendWaitsForHeadersUpToTheRequestTimeout` | Go |
| `test_reachability_head_fallback.py` | `internal/reach` `TestProbeRetriesWithGetWithoutReadingTheBody`, `TestProbeClosedConnectionRetriesWithGet`, `TestPoolChecksAFewServersAtOnce` | Go |
| `test_request_logging.py` | `internal/gate` `TestGateMatchesPython`; `internal/launcher` `TestLogLinesMatchTheV1Format` | Go |
| `test_route_move_validation.py` | `internal/routesapi` `TestSaveViewsMatchV1` (moves); `internal/routes` `TestMoveWritesTargetBeforeSource`, `TestAFailedSecondWriteUndoesTheFirst`, `TestOneFileUnderTwoNamesIsNotAMove` | Go |
| `test_route_policy.py` | `internal/gate` `TestGateMatchesPython`; `internal/policy` `TestEveryRouteHasAPolicy` | Go |
| `test_route_rename_collision.py` | `internal/routesapi` `TestSaveViewsMatchV1`, `TestAgentEditViewsMatchV1`; `internal/routes` `TestSameNameInAnotherProtocolStays` | Go |
| `test_service_ownership.py` | `internal/routesapi` `TestServiceViewsMatchV1` (ownership, `*-backend-*`), `TestToggleViewsMatchV1` (`own-*`); `internal/routes` `TestOnlyOwnedChildrenAndTransportsGo` | Go |
| `test_service_port_override.py` | `internal/routesapi` `TestSaveViewsMatchV1` | Go |
| `test_ssrf_redirect_hops.py` | `internal/reach` `TestSafeGetLikeV1`, `TestSSRFOKLikeV1`, `TestRedirectTargetHostMatchesV1`; `internal/setup` `TestProbesDoNotCarrySecretsElsewhere` | Go |
| `test_static_path_allowed.py` | `internal/settings` `TestSavedPathProblemMatchesV1`, `TestConfiguredPath`; `internal/staticapi` `TestConfigViewsMatchV1` (`path-*`) | Go |
| `test_strip_empty_tls.py` | `internal/dynconfig` `TestLoadAndSaveMatchPython` (`*.strip`) | Go |
| `test_tcp_tls_edit.py` | `internal/routesapi` `TestSaveViewsMatchV1` (`t*`), `TestAgentEditViewsMatchV1` | Go |
| `test_tcp_transports.py` | `internal/routesapi` `TestSaveViewsMatchV1`, `TestAgentEditViewsMatchV1`; `internal/routes` `TestVectorsMatchV1` | Go |
| `test_transport_ownership.py` | `internal/routes` `TestOnlyOwnedChildrenAndTransportsGo`, `TestOnlyTCPSnapshotsProtectATCPTransport`; `internal/settings` `TestSettingsMatchV1` | Go |

## pytest over HTTP

`internal/pytestcorpus` replays the requests of the suite in Go, with v1.17.1 as the judge of the whole answer (status, body, headers, cookie, files, log, requests sent), and needs neither Flask nor the tests.

## v1 agent tests

The 264 Go tests of `agent/`, ported to `internal/agentrole` or mapped to a shared package. The code of the v1 agent stays in `contract/agent-v1/`.

| v1 agent test | v2 test | Status |
|---|---|---|
| `keys_test.go` (5) | `TestALastUseNeverBringsADeletedKeyBack`, `TestParallelKeyChangesKeepAValidFile`, `TestBrokenJSONIsKeptAside`, `TestTheKeyFileStaysPrivateAndFollowsALink`, `TestADeleteIsOnlyAnsweredOnceItIsWritten` | Go |
| `events_test.go` (12) | `TestTheRingKeepsTheNewestEvents`, `TestEventsOfAnotherStartAreSentAgain`, `TestStartCheckOfTheFolders`, `TestAnswersMatchTheV1Agent` (bad cursors) | Go (A save whose backup fails: corpus `configs/no backup possible`) |
| `request_limits_test.go` (3) | `TestOrderOfTheChecks`, `TestBodyLimitRange`, `TestAnswersMatchTheV1Agent` | Go (File names: corpus `configs/bad names`) |
| `restart_limit_test.go` (14) | `TestDefaultsAreTheAgentsOwn`, `TestRestartLimitWords`, `TestConfigMatchesTheV1Agent`, `TestRestartLimits`, `TestManyCallersDoNotResetTheTotal`, `TestSimultaneousRestartsStayWithinTheLimit`, `TestCertificateChangesShareTheRestartLimit`, corpus `restart/the limit`, `restart/failed restarts do not count` | Go |
| `restart_method_env_test.go` (1) | `TestRestartMethodIsCaseInsensitive` | Go |
| `error_codes_test.go` (2) | `TestErrorShape` | Go |
| `useragent_test.go`: `TestAgentUserAgentValue`, `TestTraefikCallsSendAgentUserAgent` | `TestHealth`, `TestThePasswordGoesOnlyToTheConfiguredAddress` | Go: Docker is in `TestTheRestartFollowsTheAnswer`, CrowdSec in `TestLAPIRequestsNameTheAgent` |
| `useragent_test.go`: `TestNoBareOutboundRequests` | `TestRequestsAreOnlyBuiltWhereTheyNameTheAgent` (all packages of the agent) | Go |
| `traefik_pagination_test.go` (11) | `TestEveryPageIsRead`, `TestAListWithoutAnEndIsCutAndNotComplete`, `TestCorpusOfTheV1Agent` (`traefik/several pages`, `traefik/an object`, `traefik/not found`) | Go. No caller passes its own query any more |
| `traefik_parallel_test.go` (2) | `TestTheProtocolsAreAskedAtTheSameTime`, `TestCorpusOfTheV1Agent` (`traefik/* lists fail`) | Go |
| `router_detail_test.go` (5) | `TestCorpusOfTheV1Agent` (`traefik/router names`) | Go |
| `outbound_redirect_test.go`: the two Traefik tests | `TestThePasswordGoesOnlyToTheConfiguredAddress`, `TestCorpusOfTheV1Agent` (`traefik/user and password`) | Go, git is `TestTheStoredTokenStaysWithItsRepository` |
| `agent_input_test.go`: `TestLogs*`, `TestJSONStringCostMatchesTheEncoder`, `TestValidLogLineReplacesEachInvalidByte`, `TestTailMatchesAFullRead` (12) | `TestNumberOfLogLines`, `TestTheLogAnswerStaysWithinItsSize`, `TestOnlyARegularFileIsReadAsTheAccessLog`, `TestCorpusOfTheV1Agent` (`logs/*`), `internal/logtail` `TestTailLikeV1`, `TestLargeFilesStaySmallInMemory` | Go. A log line with many letters outside ASCII counts as larger than in v1, so a 20 MiB answer can hold fewer lines. |
| `agent_input_test.go`: backup and file names (4) | `TestBackupsKeepModeNameAndUTCTime`, `TestOneConfigFileTakesOnlyItsOwnName`, corpus `configs/bad names`, `backups/restore bad names` | Go, the log tests are the row above |
| `backups_static_test.go` (3) | Corpus `backups/every kind`, `backups/restore the static config`, `backups/restore` | Go |
| `certs_restore_test.go` (9, without git) | Corpus `backups/every kind`, `backups/restore toml and odd names`, `backups/restore`; `TestRestoringAStoreGoesToTheCertificates`; `internal/acmestore` `TestBackupKeysLikeV1`, `TestARestoredStoreIsWrittenInPlace`, `TestABackupThatIsNoStoreIsNeverRestored`, corpus `backups/restore a store*` | Go. What a git backup holds: `TestStoresAndOwnFilesStayOutOfTheBackup` |
| `certs_test.go` (8), `certs_permission_test.go` (1) | Corpus `certs/*`, `TestStoresThatCannotBeReadAreNamed` | Go |
| `certs_delete_test.go` (7) | `TestAnInvalidOrReadOnlySecondStoreChangesNothing`, `TestAStoreTraefikChangedIsPlannedAgain`, `TestDeletesAtTheSameTimeKeepBoth`, `TestADeletedCertificateKeepsTheFileAndItsMode`; `internal/acmestore` `store_test.go` (write in place, backup names) | Go |
| `restart_test.go` (4), `static_restart_test.go` (3), `restart_preflight_test.go` (1), `static_status_up_test.go` (1) | `TestTheRestartFollowsTheAnswer`, `TestAFailedRestartStaysInTheStatusUntilTheNextOne`, `TestTheProxyCheckRunsOnceInFiveMinutes`, `TestStatusUpNeedsAnAnswerOfTraefikInThreeSeconds`, corpus `restart/*` | Go |
| `docker_host_unix_test.go` (1) | `internal/dockerhost` `TestHostForms`, `TestDirectUsesTheProxyOnlyForTCP`, corpus `restart/DOCKER_HOST with unix` | Go |
| `config_errors_test.go` (2) | Corpus `configs/read a folder`, `rawroutes/read beside broken and unreadable files`; `TestRawEditorWorksBesideABrokenFile` | Go |
| `config_write_lock_test.go` (2) | `TestParallelSavesKeepOneWholeFile` | Go |
| `single_file_test.go` (6), `unreadable_file_test.go` (1) | `TestOneConfigFileTakesOnlyItsOwnName`, `TestAnUnreadableFileIsListedAndNeverReplaced`, corpus `configs/one file: *`, `rawroutes/save one file` | Go. An unreadable file in a raw save is 409 `raw_file_unreadable`, not 500 |
| `static_save_checks_test.go` (3) | Corpus `static/*`, `TestStaticConfigMustBeAMap`, `TestAUsedPluginIsFoundBehindTemplates` | Go |
| `routeraw_test.go` (19) | Corpus `rawroutes/*`; `internal/routes` and `internal/routesapi` raw tests (3,323 cases) | Go |
| `route_templates_test.go` (10), `templates_placeholder_test.go` (6) | Corpus `rawroutes/read templates`, `rawroutes/save templates`, `configs/read a folder`; `internal/routes` raw text tests | Go: v2 has no placeholders of its own in the answer, the raw editor keeps the text |
| `crowdsec_body_retry_test.go` (3), `crowdsec_token_test.go` (8) | corpus `crowdsec/a refused token`, `a token refused twice`, `an old token`, `add empties the kept lists`, `without a machine login`, `remove` | Go |
| `crowdsec_decision_id_test.go` (1) | `TestOnlyAPositiveWholeNumberReachesLAPI`, corpus `crowdsec/remove` | Go |
| `crowdsec_decisions_test.go` (5) | corpus `crowdsec/an old LAPI *`, `decisions that end`; `internal/crowdsec` `TestWalkIsBounded` | Go |
| `crowdsec_mtls_test.go` (6) | corpus `crowdsec/a client certificate*`, `a CA that is *`; `TestAnUnusableClientCertificateLeavesTheBouncerKey`, `TestLAPIUsesTheProxyLikeV1`; `internal/reach` `TestClientCertificateAndCA` | Go: an unusable CA is an error, not the system certificates |
| `crowdsec_redirect_test.go` (3) | `TestLAPISecretsGoOnlyToTheConfiguredAddress`, corpus `crowdsec/a redirect` | Go |
| `crowdsec_stream_resync_test.go` (10) | `TestDecisionsAreReadInFullEveryHourAndAfterALostAnswer`, corpus `crowdsec/changes after the first read`, `decisions that end`; `internal/crowdsec` `TestDurationsLikeV1`; `internal/crowdsecapi` corpus (`cache-*`, `acache-*`) | Go |
| `crowdsec_stream_test.go` (5) | corpus `crowdsec/an old LAPI without a stream`, `alerts and their limit`; `TestLAPIReadTimeout`, `TestConfigMatchesTheV1Agent` | Go |
| `crowdsec_summary_test.go` (8) | corpus `crowdsec/summary*`, `search`, `alerts *`, `add empties the kept lists`; `TestManyCallersOfCrowdSecAgree` | Go |
| `useragent_test.go` (CrowdSec part) | `TestLAPIRequestsNameTheAgent` | Go |
| `git_clone_files_test.go` (4) | `internal/gitbackup` `TestLinksFromTheRemoteAreNeverFollowed`, `TestNamesTakenByOthersAreReported`, `TestUnreachableRemoteIsReportedAndSentLater`; `TestSavesAtTheSameTimeEndWithTheLastContent`, `TestAPushIsOnlyReportedWhenTheRemoteHasIt`, corpus `git/push over *` | Go |
| `git_credentials_test.go` (2) | `internal/gitbackup` `TestTokenGoesOnlyToTheRepository`, `TestSurroundingEnvironmentCannotSteerGit` | Go |
| `git_pin_test.go` (29) | `internal/gitbackup` `TestAddressVectorsMatchV1`, `TestProxyVectorsMatchV1`, `TestAskpass*`, `TestGitConnectsToTheCheckedAddress`, `TestRefusedAddressesNeverReachGit`, `TestUnresolvableHostGoesThroughTheProxy`, `TestOnlyAMissingNameMayGoThroughTheProxy`; `TestGitGetsTheVariablesOfTheAgentWithoutItsSecrets`, `TestAPushGoesThroughTheProxyOfTheAgent`, corpus `git/addresses that are not allowed` | Go |
| `git_push_branch_test.go` (1) | `TestPushToAnExactBranch`, corpus `git/push to another branch` | Go |
| `git_restore_test.go` (7) | `TestARestoreWritesOnlyWhatDiffers`, `TestARestoreOfAnAgentWithOneFile`, `TestARestoreChangesNothingWhenOneFileCannotBeSaved`, `TestAnAgentWithoutConfigFilesGetsAllOfThemBack`, corpus `git/restore *` | Go. Deleted files do not come back |
| `git_test_ssrf_test.go` (3) | Corpus `git/addresses that are not allowed`, `git/a server that redirects`; `internal/gitbackup` vectors | Go |
| `git_token_leak_test.go` (3) | `TestTheStoredTokenStaysWithItsRepository`, corpus `git/test with other credentials` | Go |

New: `TestConfigMatchesTheV1Agent` (every variable, 21 values), `TestRateLimitMatchesTheV1Agent`, `TestFailedStartsMatchTheV1Agent`, `TestTheKeyFileWorksInBothDirections` run the v1 agent and the new one side by side.

Config files also: `TestLinksOnlyLeadToConfigFiles`, `TestPipesAndLargeFilesAreListedAndKept`, `TestAFullDiskKeepsTheOldFile`, `TestABindMountedFileIsWrittenInPlace` (needs user namespaces, else skipped), `TestAFileChangedDuringTheSaveIsNotLost`, `TestSavesLeaveNothingInTheConfigFolder`, `TestASharedServiceSurvivesARawSaveWithoutIt`. A 1.17 host with the `unreadable` list: `tests/test_git_clone_files.py`.

Git also: `TestTheCloneWorksInBothDirections` (v1 and new agent take turns in one clone), `TestFilesTheAgentCannotReadKeepTheirLastVersion`, `TestAFileChangedDuringARestoreIsSavedToo`, `TestStopWaitsForARunningPush`, `TestStopDoesNotWaitForeverForAPush`, `TestSecretsInAGitAddressAreHidden`, `TestABranchNameGitRefusesIsAnError`.

Recorded answers of the final v1 agent: `internal/agentcorpus` (407 cases, all 42 routes), compared by `TestCorpusOfTheV1Agent`.

## pytest files that read `agent/`

| pytest file | Reads now | Moved to Go |
|---|---|---|
| `test_agent_errors.py` | Codes of `contract/agent-v1/` (v2 hosts keep v1 agents) and `internal/agentrole/` | - |
| `test_api_docs_coverage.py` | `internal/agentrole/routes.go`: method and path, in both directions | - |
| `test_cert_delete.py` | - | `test_the_agent_can_be_asked_and_told`: `TestADeletedCertificateKeepsTheFileAndItsMode`, corpus `certs/delete*`. `test_the_agent_refuses_without_a_restart_method`: corpus `certs/delete without a restart method`, `certs/read-only`. The store names: `TestBackupKeysLikeV1` with the same names in its vectors |
| `test_cert_usage_endpoint.py` | - | `test_the_agent_reports_its_tcp_and_udp_errors`: corpus `traefik/*`, `TestEveryPageIsRead` |
| `test_crowdsec_alert_limit_chain.py` | - | `test_the_agent_honours_a_limit_query_and_clamps_it`, `test_capped_is_measured_before_the_lists_filter`, `test_the_agent_sets_both_headers`: corpus `crowdsec/alerts and their limit` |
| `test_decision_origin_parity.py` | `internal/agentrole/crowdsec.go` | - |
| `test_docker_entrypoint.py` | `Dockerfile.agent`, one entrypoint for both images | - |
| `test_git_token_scope.py` | `internal/gitbackup/run.go` | - |
| `test_no_comments.py` | `cmd/`, `internal/`, `contract/` | - |
| `test_sample_files.py` | `internal/agentrole/config.go`, `.env.agent.example` | - |
| `test_static_status_shape.py` | `internal/agentrole/restart.go` | - |
| `test_version_sync.py` | `internal/version/version.go` | - |

New: `test_image.py` (the same for the image of the host), `test_agent_image.py` (image check, pinned images, release file names), `test_audit_patched_yaml.py` (upstream version of the YAML library copy in `audit.yml`).

## Page work

| pytest file | Go tests | Status |
|---|---|---|
| `test_refusals_shown_dom.py` (new) | `internal/agentsapi` `TestFilesTheAgentCannotReadAreNamedWithTheReason`, `internal/backupsapi` `TestAHostPushSaysWhatItLeftOut`, `TestARestoreSaysWhatItLeftOut`; contract `54-agent-unreadable` | Node: every code and refusal is shown as it is |
| `test_route_icons_dom.py` (new) | `internal/dashboard` `TestASourceThatDoesNotAnswerIsLeftAloneForAMinute` | Node |
| `test_service_worker_dom.py` (new) | - | Node |
| `test_copy_buttons_dom.py` (new) | - | Node |
| `test_markup_escaped.py` (new) | - | Node: every value the page code puts into HTML |
| `test_no_outside_addresses.py` (new) | `internal/gate` `TestPolicyAllowsNoOtherServerAndNoEval`; the contract run asks for the policy on every page | Stays in pytest: templates, JS and CSS as text |
| `scripts/browser` (new) | - | Chrome, job `browser` in `tests.yml` |

## Single cases

| pytest file | Case | Go test |
|---|---|---|
| `test_git_token_scope.py` | A credential helper of the machine is never asked and never gets the token | `internal/gitbackup` `TestCredentialHelpersOfTheMachineAreNeverUsed` |
| `test_outbound_redirect_secrets.py` | Pushover, Pushbullet and Telegram do not follow redirects | `internal/notify` `TestServicesWithAFixedAddressDoNotFollowRedirects` |
| `test_i18n_security.py` | A hostile translation stays text on every page | `internal/pages` `TestTranslationsStayText` |
| `test_plaintext_secrets.py` | The ten `OIDC_*` variables, the file wins, words for on and off | `internal/settings` `TestOIDCVariablesCountUntilTheFileNamesAValue` |
| `test_agents_store_unreadable.py` | The start encrypts a plain secret and keeps those of another key | `internal/agentstore` `TestTheStartKeepsSecretsItCannotRead` |
| `test_agent_url_changes.py` | 301, 302, 303, 307 and 308 of an agent, five methods, headers not passed on | `internal/agentsapi` `TestNoRedirectOfAnAgentIsFollowed` |
| `test_config_edit_lock.py` | Routes saved at the same time through the API all stay | `internal/routesapi` `TestRoutesSavedAtTheSameTimeAllStay` |

Two tests read v1's code and have no place any more: every writer has the lock decorator (`test_config_edit_lock.py`, the locks are tested by what they do), and which files the list `ALLOWED_FILE_PREFIXES` opens (`test_read_path_scope.py`: that list is gone, a request names one of the config files, and absolute paths, `..` and own files are refused: `internal/routesapi` `TestSaveViewsMatchV1` (`cf-trav`, `cf-abs`), `TestMiddlewareViewsMatchV1`).

## The end of every file

| End | Files |
|---|---|
| Go | 176 |
| Go, part stays | 50 |
| Stays | 85 |
| Obsolete | 8 |
| All | 318 |

"Kept" names the tests that are still in the file. Tests of texts read `internal/pages/templates/` now.

| pytest file | End | Kept |
|---|---|---|
| `test_about_release_info.py` | Go | - |
| `test_access_log_parse.py` | Stays | All |
| `test_acme_paths.py` | Go | - |
| `test_acme_permission_hint.py` | Go | - |
| `test_agent_401_dom.py` | Stays | All |
| `test_agent_chooser_dom.py` | Stays | All |
| `test_agent_compose_acme.py` | Go, part stays | `the_driver_ships_with_the_repo`, `the_agent_compose_follows_the_cert_removal_choice`, `the_template_has_the_toggle` |
| `test_agent_config_templates.py` | Go | - |
| `test_agent_container_field_dom.py` | Stays | All |
| `test_agent_delete_cleanup.py` | Go | - |
| `test_agent_errors.py` | Go, part stays | `every_agent_code_has_a_message_and_none_are_stale` |
| `test_agent_events.py` | Go | - |
| `test_agent_field_roundtrip.py` | Go, part stays | `the_parser_covers_every_field_the_update_endpoint_accepts` |
| `test_agent_health_errors.py` | Go | - |
| `test_agent_image.py` | Stays | All |
| `test_agent_key_cascade.py` | Go | - |
| `test_agent_keys_refused_dom.py` | Stays | All |
| `test_agent_offline_reporting.py` | Go, part stays | `switching_to_an_offline_agent_explains_why` |
| `test_agent_proxy_answers.py` | Go | - |
| `test_agent_proxy_dot_segments.py` | Go | - |
| `test_agent_proxy_scope.py` | Go | - |
| `test_agent_reach_errors.py` | Go, part stays | `the_ui_shows_the_server_reason_for_a_502` |
| `test_agent_rename_git_branch.py` | Go | - |
| `test_agent_restart_chips_dom.py` | Stays | All |
| `test_agent_restart_error.py` | Stays | All |
| `test_agent_service_authoring.py` | Go, part stays | `the_client_sends_the_agent_id_rather_than_proxying`, `the_client_lists_services_through_the_host` |
| `test_agent_single_file.py` | Go, part stays | `the_forms_offer_a_new_file_only_to_folder_agents` |
| `test_agent_unparseable_files.py` | Go | - |
| `test_agent_update_checks.py` | Go | - |
| `test_agent_url_changes.py` | Go, part stays | `an_agent_url_edit_sends_the_key_only_when_the_url_changed` |
| `test_agent_url_validation.py` | Go | - |
| `test_agents_store_unreadable.py` | Go | - |
| `test_api_auth_401.py` | Go | - |
| `test_api_auth_modes.py` | Go, part stays | `the_mobile_docs_describe_the_real_behaviour` |
| `test_api_docs_coverage.py` | Stays | All |
| `test_api_key_csrf.py` | Go | - |
| `test_api_key_revoke_by_id.py` | Go, part stays | `the_settings_page_revokes_by_id` |
| `test_app_notifications_i18n.py` | Go | - |
| `test_asset_versioning.py` | Go, part stays | `every_versioned_asset_uses_the_app_version` |
| `test_assets.py` | Stays | All |
| `test_atomic_config_write.py` | Go | - |
| `test_attack_evidence_compact.py` | Stays | All |
| `test_audit_patched_yaml.py` | Stays | All |
| `test_auth.py` | Go | - |
| `test_auth_external_ack.py` | Go | - |
| `test_auto_password_once.py` | Go | - |
| `test_backend_row_kinds.py` | Stays | All |
| `test_backup_list_escaping.py` | Stays | All |
| `test_backups.py` | Go | - |
| `test_bare_string_servers.py` | Go | - |
| `test_base_path.py` | Go, part stays | `no_template_still_hardcodes_a_static_path`, `the_fetch_wrapper_prefixes_relative_urls`, `tm_url_is_a_no_op_without_a_base_path`, `the_login_redirect_goes_through_tm_url`, `the_service_worker_registers_under_the_prefix`, `both_page_templates_publish_the_base_path`, `no_script_hardcodes_a_static_path_outside_fetch`, `the_monaco_loader_follows_the_base_path` |
| `test_cascade_multifile.py` | Go | - |
| `test_cert_bulk_removal.py` | Stays | All |
| `test_cert_delete.py` | Go, part stays | `the_delete_button_follows_the_mount`, `removal_uses_the_same_confirm_as_every_other_delete`, `the_rate_limit_warning_only_appears_when_it_applies`, `the_shared_confirm_gained_notes_a_checkbox_and_a_red_button`, `a_bulk_route_delete_names_the_routes`, `a_restart_shows_the_waiting_screen_not_a_toast`, `the_backups_pane_has_somewhere_to_show_them`, `the_docs_say_how_to_turn_it_on`, `a_partial_removal_keeps_the_restart_screen_up`, `certificate_backups_are_always_reachable_from_settings` |
| `test_cert_expiry_text.py` | Stays | All |
| `test_cert_removal_restart.py` | Stays | All |
| `test_cert_usage.py` | Go | - |
| `test_cert_usage_endpoint.py` | Go, part stays | `the_certs_tab_explains_itself_rather_than_guessing` |
| `test_certs_manage_agent_errors.py` | Go | - |
| `test_compose_sample.py` | Stays | All |
| `test_composite_authoring.py` | Go | - |
| `test_composite_display.py` | Stays | All |
| `test_composite_edit_payload.py` | Stays | All |
| `test_composite_emitter.py` | Go | - |
| `test_composite_service_edit.py` | Stays | All |
| `test_composite_service_safety.py` | Go | - |
| `test_concurrent_writes.py` | Go | - |
| `test_config_edit_lock.py` | Go | - |
| `test_config_keys.py` | Go | - |
| `test_config_paths_refresh.py` | Go | - |
| `test_config_write_fallback.py` | Go | - |
| `test_confirm_prompt_dom.py` | Stays | All |
| `test_confirm_sensitive_actions.py` | Go | - |
| `test_copy_buttons_dom.py` | Stays | All |
| `test_core_config.py` | Go | - |
| `test_core_env.py` | Go | - |
| `test_core_git.py` | Go, part stays | `no_test_ever_touches_the_real_global_gitconfig` |
| `test_core_routes_build.py` | Go | - |
| `test_core_services.py` | Go | - |
| `test_core_settings.py` | Go | - |
| `test_country_flags.py` | Stays | All |
| `test_credential_encoding.py` | Go | - |
| `test_crowdsec_alert_limit_chain.py` | Go, part stays | `the_frontend_reads_the_cap_headers`, `the_hub_passes_its_limit_to_agents_only` |
| `test_crowdsec_local_alerts.py` | Go | - |
| `test_crowdsec_manual_decisions.py` | Go, part stays | `manual_counts_as_added_by_hand`, `neither_by_hand_origin_is_treated_as_a_subscription`, `the_by_hand_chip_matches_both_origins`, `the_other_bucket_no_longer_swallows_manual` |
| `test_crowdsec_mtls.py` | Go | - |
| `test_crowdsec_ranges.py` | Go, part stays | `the_page_shows_old_range_bans_as_ranges` |
| `test_crowdsec_route_evidence.py` | Stays | All |
| `test_crowdsec_scale.py` | Go | - |
| `test_crowdsec_stale_cache.py` | Go, part stays | `the_bans_card_says_when_its_numbers_are_old`, `the_client_reads_the_header` |
| `test_crowdsec_stream_resync.py` | Go | - |
| `test_crowdsec_stream_shared.py` | Go | - |
| `test_crowdsec_summary.py` | Go | - |
| `test_crowdsec_summary_endpoint.py` | Go | - |
| `test_crowdsec_token_address.py` | Go | - |
| `test_crowdsec_token_refresh.py` | Go | - |
| `test_csrf_tool_routes.py` | Go, part stays | `setup_page_sends_the_token` |
| `test_css.py` | Stays | All |
| `test_dashboard_file_unreadable.py` | Go | - |
| `test_dashboard_model.py` | Stays | All |
| `test_dashboard_ping_hybrid.py` | Stays | All |
| `test_dashboard_saves.py` | Stays | All |
| `test_dashboard_status_dot.py` | Stays | All |
| `test_decision_origin_parity.py` | Stays | All |
| `test_delete_transport_cleanup.py` | Go | - |
| `test_delete_twin_routes.py` | Go, part stays | `the_route_menu_sends_the_protocol` |
| `test_disabled_route_config.py` | Go, part stays | `the_web_route_detail_uses_the_saved_tls` |
| `test_disabled_route_templates.py` | Go | - |
| `test_docker_api.py` | Go, part stays | `every_proxy_example_pins_the_same_image`, `every_proxy_example_uses_the_restart_only_settings`, `tm_cli_finds_restart_support_in_the_image` |
| `test_docker_entrypoint.py` | Stays | All |
| `test_domain_list_parsing.py` | Go | - |
| `test_endpoints.py` | Go | - |
| `test_entity_names.py` | Go | - |
| `test_entrypoint_address.py` | Go | - |
| `test_entrypoint_header_strategy.py` | Go, part stays | `the_form_rules_hold` |
| `test_entrypoint_http3.py` | Go, part stays | `a_warning_is_shown_only_for_the_server_that_was_saved` |
| `test_entrypoints_pagination.py` | Go | - |
| `test_file_certs.py` | Go | - |
| `test_file_external_empty.py` | Stays | All |
| `test_force_delete_ui.py` | Stays | All |
| `test_forwardauth_maxbody.py` | Stays | All |
| `test_gatekeeper_wizard.py` | Stays | All |
| `test_git_clone_files.py` | Go | - |
| `test_git_test_address_pin.py` | Go | - |
| `test_git_token_scope.py` | Go | - |
| `test_github_rate_limit.py` | Go | - |
| `test_go_auth_vectors.py` | Obsolete: Opens Go cookies and secrets in Flask. Secrets are read by v1.17.1 in `contract/upgrade/back_to_v1.py` | - |
| `test_go_start.py` | Go, part stays | `a_first_start_shows_one_password_and_every_line_once`, `a_running_program_sees_the_reset_at_once_and_sessions_end`, `the_health_check_works_below_a_base_path`, `the_prompt_hides_what_is_typed`, `the_prompt_without_a_terminal_is_an_error`, `stdin_keeps_the_password_out_of_the_process_list`, `the_name_flask_only_knows_the_reset` |
| `test_gunicorn_behind_launcher.py` | Obsolete: gunicorn behind the launcher | - |
| `test_gunicorn_config.py` | Obsolete: gunicorn settings. Go serves requests in parallel by itself; the variables that stay are in `internal/launcher` `TestLoadDefaults` | - |
| `test_h2c_backends.py` | Stays | All |
| `test_host_with_both_agents.py` | Go | - |
| `test_http_rule_split.py` | Stays | All |
| `test_http_tls_domains_edit.py` | Go, part stays | `the_form_sends_where_a_clone_came_from` |
| `test_http_transport_route_cleanup.py` | Go | - |
| `test_i18n.py` | Go, part stays | `persian_is_shipped` |
| `test_i18n_background_crowdsec_updates_git.py` | Go | - |
| `test_i18n_checks.py` | Go, part stays | `a_clean_translation_passes`, `hostile_or_broken_translations_are_rejected`, `percent_is_plain_text_in_brace_messages`, `raw_control_characters_are_rejected`, `markup_already_in_the_source_may_be_kept`, `fuzzy_entries_are_not_checked_because_they_never_ship`, `plural_forms_must_be_complete`, `plural_forms_may_spell_out_one`, `tampered_plural_rule_is_rejected`, `language_header_must_match_the_folder`, `catalogue_must_match_the_template`, `compiled_catalogue_round_trips`, `source_strings_are_checked`, `percent_after_a_brace_placeholder_is_allowed_in_sources`, `layout_rejects_unexpected_files_and_names`, `the_image_ships_the_catalogues`, `mo_files_are_never_committed`, `external_tools_flag_a_bad_catalogue`, `missing_tools_fail_only_when_required`, `js_extractor_survives_what_broke_babel`, `js_extractor_rejects_dynamic_messages`, `js_extractor_reads_inline_template_scripts`, `js_extractor_reports_unparseable_files`, `repository_catalogues_pass_every_check`, `the_plural_rule_weblate_writes_is_accepted`, `a_plural_rule_that_picks_a_different_form_is_still_refused`, `a_plural_rule_with_the_wrong_count_is_still_refused`, `the_plural_rule_the_browser_uses_is_accepted`, `the_gettext_rule_is_still_accepted`, `a_rule_matching_neither_is_refused`, `the_browser_rule_sets_the_number_of_forms`, `a_form_missing_under_the_browser_rule_is_still_refused`, `the_rule_gettext_writes_is_accepted_for_every_starter_locale`, `a_gettext_rule_belongs_to_its_own_language`, `ci_runs_the_translation_checks`, `catalogues_are_wrapped_the_way_weblate_writes_them`, `normalising_a_catalogue_is_skipped_without_the_template`, `the_picker_shows_a_flag_or_a_globe_and_keeps_the_code_for_screen_readers`, `english_catalogues_respell_the_canadian_source`, `respelling_leaves_placeholders_links_code_and_header_names_alone`, `english_catalogues_hold_only_the_spellings_that_differ`, `a_header_name_in_a_sentence_is_not_respelled`, `the_british_spelling_does_not_reach_the_other_catalogues`, `the_check_finds_a_leaked_spelling`, `other_languages_are_not_respelled`, `a_missing_spelling_in_an_english_catalogue_fails_the_check`, `texts_in_go_join_the_template_without_the_browser_mark`, `a_go_text_with_another_plural_is_a_problem`, `the_go_extractor_reads_the_repository`, `the_go_extractor_reports_code_that_does_not_build` |
| `test_i18n_js.py` | Go, part stays | `plain_translations_in_html_are_rejected`, `safe_uses_of_translations_pass`, `html_helpers_are_extracted`, `a_local_named_like_a_helper_is_rejected`, `translations_never_become_styles_classes_or_ids`, `placeholders_and_values_must_match`, `placeholder_values_that_line_up_pass`, `shadowing_elsewhere_does_not_hide_the_helper`, `there_is_one_escaping_helper`, `code_never_reads_displayed_text_back`, `no_confirmation_asks_for_a_fixed_word`, `numbers_follow_the_interface_language` |
| `test_i18n_lazy.py` | Go | - |
| `test_i18n_pseudo.py` | Stays | All |
| `test_i18n_python.py` | Go | - |
| `test_i18n_security.py` | Go, part stays | `the_shim_never_writes_html` |
| `test_i18n_shim.py` | Stays | All |
| `test_i18n_templates.py` | Go, part stays | `untranslated_text_is_found`, `the_templates_have_no_untranslated_text` |
| `test_image.py` | Stays | All |
| `test_inline_handler_escaping.py` | Stays | All |
| `test_keep_forwarding_timeouts.py` | Go | - |
| `test_keep_plugin_settings.py` | Go | - |
| `test_language_pickers.py` | Go | - |
| `test_launcher_peer.py` | Go | - |
| `test_lint.py` | Stays | All |
| `test_live_rule_templates.py` | Go, part stays | `the_browser_prefers_the_resolved_rule_for_the_launch_link`, `the_routes_tab_uses_the_resolved_rule_everywhere_it_shows_a_host`, `the_route_map_and_certs_read_the_resolved_rule_too` |
| `test_live_tls.py` | Go | - |
| `test_log_line_steps.py` | Go | - |
| `test_login_failure_limit.py` | Go | - |
| `test_login_feedback.py` | Stays | All that do not read v1 |
| `test_login_gate_hardening.py` | Go | - |
| `test_login_theme.py` | Go | - |
| `test_logs_large.py` | Go, part stays | `the_large_logs_driver_ships_with_the_repo`, `the_logs_tab_handles_custom_steps_and_50000_lines` |
| `test_look.py` | Stays | All |
| `test_logs_lines_param.py` | Go | - |
| `test_logs_tail_count.py` | Go | - |
| `test_markup_escaped.py` | Stays | All |
| `test_middleware_live_usage.py` | Go, part stays | `the_browser_counts_other_providers` |
| `test_middleware_templates.py` | Go | - |
| `test_middlewares.py` | Go | - |
| `test_modal_fast_open.py` | Stays | All |
| `test_monitor.py` | Go | - |
| `test_monitor_agents.py` | Go | - |
| `test_monitor_checks.py` | Go | - |
| `test_monitor_switch.py` | Obsolete: Which of the two runs the checks: only Go does. Every fixture started twice: `test_upgrade_fixtures.py`, `contract/upgrade/back_to_v1.py` | - |
| `test_monitoring_paths.py` | Go | - |
| `test_mw_wizard_dom.py` | Stays | All |
| `test_named_volume_paths.py` | Go, part stays | `the_docker_docs_show_the_named_volume_shape`, `both_path_variables_document_the_named_volume_case` |
| `test_native_files.py` | Stays | - |
| `test_no_comments.py` | Stays | All |
| `test_no_dashes.py` | Stays | All |
| `test_no_outside_addresses.py` | Stays | All |
| `test_noop_router.py` | Go, part stays | `the_route_form_offers_noop_for_http_only`, `the_picker_offers_every_providers_services`, `a_route_refresh_does_not_wipe_the_provider_services`, `the_service_list_follows_the_selected_agent`, `the_internal_provider_uses_one_icon_and_opens_its_own_tab` |
| `test_notif_filters.py` | Go, part stays | `the_filter_driver_ships_with_the_repo`, `notification_category_filters_behave` |
| `test_notification_channels_api.py` | Go | - |
| `test_notification_digest_flush.py` | Go | - |
| `test_notification_ids.py` | Go | - |
| `test_notification_names.py` | Go | - |
| `test_notification_routing.py` | Go | - |
| `test_notifications_multiworker.py` | Go | - |
| `test_notify_no_redirects.py` | Go | - |
| `test_notify_providers.py` | Go | - |
| `test_notify_secret_scrub.py` | Go | - |
| `test_oidc_client_auth.py` | Go | - |
| `test_oidc_client_auth_encoding.py` | Go | - |
| `test_oidc_entra_issuer.py` | Go | - |
| `test_oidc_id_token.py` | Go | - |
| `test_oidc_pkce.py` | Go | - |
| `test_optional_tabs_sync.py` | Stays | All |
| `test_orphan_child_safety.py` | Go | - |
| `test_outbound_address_check.py` | Go | - |
| `test_outbound_redirect_secrets.py` | Go | - |
| `test_own_state_not_config.py` | Go | - |
| `test_owned_backend_services.py` | Stays | All |
| `test_ownfile.py` | Go | - |
| `test_pages_convert.py` | Obsolete: The converter goes with the Jinja templates | - |
| `test_password_length_limit.py` | Go | - |
| `test_password_reset_mode.py` | Go | - |
| `test_ping_auth_redirect.py` | Go | - |
| `test_ping_liveness.py` | Go | - |
| `test_ping_ssrf.py` | Go | - |
| `test_plaintext_secrets.py` | Go, part stays | `the_docs_list_every_oidc_variable`, `the_docs_explain_hand_written_secrets` |
| `test_plugin_cascade.py` | Go | - |
| `test_plugin_catalog.py` | Go | - |
| `test_post_quantum_ui.py` | Stays | All |
| `test_presets.py` | Go | - |
| `test_provider_tabs.py` | Go, part stays | `the_setup_wizard_ticks_what_traefik_reports`, `external_file_routes_compare_against_the_selected_server` |
| `test_rate_limit_bursts.py` | Go | - |
| `test_rate_limits_shared.py` | Go | - |
| `test_reachability_errors.py` | Go | - |
| `test_reachability_head_fallback.py` | Go | - |
| `test_read_path_scope.py` | Go | - |
| `test_reference_cascade.py` | Go | - |
| `test_refusals_shown_dom.py` | Stays | All |
| `test_release_files.py` | Stays | - |
| `test_request_logging.py` | Go | - |
| `test_reset_password_cli.py` | Go | - |
| `test_restart_rate_limit.py` | Go | - |
| `test_restore_keys.py` | Go | - |
| `test_restore_same_second.py` | Go | - |
| `test_restore_static_target.py` | Go | - |
| `test_route_cards_health.py` | Stays | All |
| `test_route_child_cleanup.py` | Go | - |
| `test_route_decorator_binding.py` | Obsolete: Flask decorators. Who may call what: `internal/gate` `TestGateMatchesPython`, `internal/launcher` `TestEveryAddressHasAHandler` | - |
| `test_route_edit_unknown_agent.py` | Go | - |
| `test_route_form_tabs_ui.py` | Stays | All |
| `test_route_health.py` | Go | - |
| `test_route_icons_dom.py` | Stays | All |
| `test_route_move_validation.py` | Go | - |
| `test_route_no_tls_edit.py` | Stays | All that do not read v1 |
| `test_route_policy.py` | Go | - |
| `test_route_raw_dependencies.py` | Go | - |
| `test_route_rename_collision.py` | Go | - |
| `test_route_save_unknown_agent.py` | Go | - |
| `test_route_server_name.py` | Go, part stays | `the_route_detail_service_section_shows_the_transport` |
| `test_route_tls_domains.py` | Stays | All that do not read v1 |
| `test_route_view_toggle.py` | Stays | All |
| `test_route_yaml_completions.py` | Stays | All |
| `test_routemap_live.py` | Stays | All |
| `test_router_detail_name.py` | Go | - |
| `test_routes.py` | Go | - |
| `test_routes_config_errors.py` | Go | - |
| `test_routes_endpoint_speed.py` | Go | - |
| `test_rtl_logical_properties.py` | Stays | All |
| `test_sample_files.py` | Go, part stays | `every_host_variable_is_in_the_env_example`, `every_agent_variable_is_in_the_agent_env_example`, `the_env_examples_invent_nothing`, `the_sample_does_not_promise_an_empty_allowlist_admits_everyone` |
| `test_secret_file_modes.py` | Go | - |
| `test_secret_key_race.py` | Go | - |
| `test_servers_transport_tls.py` | Go | - |
| `test_servers_transport_tls_ui.py` | Stays | All |
| `test_service_authoring.py` | Go | - |
| `test_service_config_file.py` | Go | - |
| `test_service_cycles.py` | Go | - |
| `test_service_edit_protocol.py` | Stays | All |
| `test_service_force_delete.py` | Go, part stays | `the_client_never_forces_on_the_first_attempt`, `the_client_offers_the_dialog_on_a_refusal`, `the_dialog_says_routes_will_be_deleted` |
| `test_service_modal_dom.py` | Stays | All |
| `test_service_ownership.py` | Go | - |
| `test_service_port_override.py` | Go | - |
| `test_service_port_override_ui.py` | Stays | All |
| `test_service_used_by_middleware.py` | Go | - |
| `test_service_worker_dom.py` | Stays | All |
| `test_session_invalidation.py` | Go | - |
| `test_session_only_settings.py` | Go | - |
| `test_settings_agent_mobile.py` | Stays | All |
| `test_settings_cache.py` | Go | - |
| `test_settings_channel_secrets.py` | Go | - |
| `test_settings_path_policy.py` | Go | - |
| `test_settings_paths_readable.py` | Go | - |
| `test_settings_secret_destinations.py` | Go, part stays | `agent_compose_does_not_use_masked_urls` |
| `test_settings_titles.py` | Stays | All |
| `test_setup_assets.py` | Stays | All |
| `test_setup_needs_a_readable_config.py` | Go | - |
| `test_setup_probe_auth.py` | Go | - |
| `test_check_latest.py` | Stays | - |
| `test_route_page_actions.py` | Stays | All |
| `test_same_name_routes.py` | Stays | The page names the type of a route with a shared name |
| `test_setup_program.py` | Stays | - |
| `test_setup_reset_window.py` | Go | - |
| `test_setup_wizard_channel.py` | Go | - |
| `test_setup_wizard_fields.py` | Go | - |
| `test_shared_service_multifile.py` | Go | - |
| `test_signin_shared.py` | Obsolete: Go and v1 behind one address: there is no v1 behind it any more | - |
| `test_split_router_names.py` | Stays | All |
| `test_ssrf_redirect_hops.py` | Go | - |
| `test_stale_server_data.py` | Stays | All |
| `test_startup_log_keys.py` | Go | - |
| `test_stat_card_tips.py` | Stays | All |
| `test_static_form_save_error.py` | Stays | All |
| `test_static_path_allowed.py` | Go | - |
| `test_static_provider_keys.py` | Go, part stays | `every_provider_option_is_a_key_traefik_understands`, `every_template_is_a_key_traefik_understands`, `every_option_has_a_template`, `the_crd_provider_is_offered` |
| `test_static_save_host_only.py` | Go | - |
| `test_static_status_shape.py` | Go, part stays | `host_and_agent_static_status_share_one_shape` |
| `test_stats_compact_css.py` | Stays | All |
| `test_stats_dom.py` | Go, part stays | `the_stats_section_has_no_duplicate_ids`, `the_stats_section_declares_every_id_the_javascript_drives`, `every_stat_panel_id_the_javascript_looks_up_exists`, `compact_mode_is_not_baked_into_the_markup`, `the_retired_stat_card_vocabulary_is_gone` |
| `test_stats_entrypoints_independent.py` | Stays | All |
| `test_storage_writable.py` | Go, part stays | `the_banner_element_sits_outside_any_tab`, `the_banner_is_refreshed_on_load` |
| `test_strip_empty_tls.py` | Go | - |
| `test_style_tokens.py` | Stays | All |
| `test_tcp_resolver_select.py` | Stays | All |
| `test_tcp_tls_edit.py` | Go | - |
| `test_tcp_transport_form.py` | Stays | All |
| `test_tcp_transports.py` | Go | - |
| `test_tls_default_confirm.py` | Stays | All |
| `test_tls_options_keep_fields.py` | Go | - |
| `test_tls_options_validation.py` | Go | - |
| `test_tls_profile_list.py` | Stays | All |
| `test_toast_category.py` | Go, part stays | `the_driver_ships_with_the_repo`, `toast_category_inference` |
| `test_tooling_card.py` | Stays | All |
| `test_traefik_38_forms.py` | Stays | All |
| `test_traefik_38_options.py` | Go | - |
| `test_traefik_advisories.py` | Stays | All |
| `test_traefik_api_password_scope.py` | Go | - |
| `test_transport_ownership.py` | Go | - |
| `test_trusted_proxies.py` | Go | - |
| `test_ui_prefs.py` | Go | - |
| `test_unraid_docs.py` | Stays | All |
| `test_upgrade_fixtures.py` | Stays | All |
| `test_upgrade_from_1_14.py` | Go | Delete the file |
| `test_user_agent.py` | Go | - |
| `test_v115_hardening.py` | Go | - |
| `test_version_sync.py` | Stays | All |
| `test_versions_dom.py` | Stays | All |
| `test_webhook_test_error_text.py` | Go | - |
| `test_zz_module_state_restored.py` | Obsolete: State of the Python modules between tests | - |
