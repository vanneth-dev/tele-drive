# TeleDrive implementation plan and agent checklist

Start here when taking over. An empty box needs evidence. Mark a box only after recording the command, platform and result. Work in this directory. Do not request or commit Telegram credentials. Use the fake adapter for CI.

| Order | Task and owner                  | Files owned                                     | Definition of done                                                                                                                                                                          |
| ----- | ------------------------------- | ----------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1A    | Telegram and credential storage | internal/cloud                                  | Phone, QR and two-step flows, backend-only encrypted sessions, actionable keyring errors, scoped private channel, bounded transfers, flood waits, safe retries and verified logout behavior |
| 1B    | Backup engine and database      | internal/drive                                  | SQLite index, immutable remote history, replay, streaming age encryption, approved roots, scheduled reconciliation and version restore                                                      |
| 1C    | Browser UI                      | web                                             | First-run wizard, encryption choice and recovery warning, test upload, file/folder actions, version history, progress and backup schedules                                                  |
| 2     | Local service and CLI           | main.go, service\*.go                           | Embed web/dist, loopback pairing, exact Host/Origin checks, CSRF protection, browser launch, durable folder approvals and lifecycle                                                         |
| 3     | Integration and security review | tests beside implementation                     | Exercise the complete fake journey and all failure cases below, fix findings with the owning agent                                                                                          |
| 4     | Release and native CI           | .github/workflows, README.md, release artifacts | Four runnable artifacts, hashes, single-command launch and platform-specific stop, approval and uninstall instructions                                                                      |

Tasks 1A–1C can run in parallel. Agree on interfaces before changing them. Task 2 wires the three components. Task 4 may prepare CI during integration but should publish only after verification.

## Interfaces to preserve

- The backup engine accepts an immutable, channel-scoped remote object store with Put, Get and List. Only the backend selects the Telegram peer. The fake must behave like a persistent remote across restarts.
- Keep file IDs distinct from version IDs. A version download selects exactly one immutable version. A local restore names an approved folder ID and a relative destination.
- The API uses same-origin /api routes. Pair using the code printed in the local terminal. Folder approval is a local CLI capability. The web UI can change schedules for approved folder IDs.
- Keep the encryption recovery envelope on the remote. Keep its unlocked identity in the OS keyring. Reinstallation must work with a fresh data directory, the same Telegram account/channel and the recovery passphrase.

## Acceptance checklist

- [ ] Open one executable, observe browser launch and printed fallback URL. Close the tab during a backup and verify completion.
- [ ] Pair and complete the first-run sequence. Show the upload limit and lost-passphrase warning before upload.
- [ ] On a dedicated live account, exercise phone code, QR, two-step verification, private-channel creation and selection, upload/download and revocation. Record which were actually tested. Never paste credentials in a report.
- [ ] Reject foreign Host/Origin, unsigned requests, cross-site writes and arbitrary channel or local folder selection.
- [ ] Refuse unavailable or locked keyring with setup instructions. Check backend error responses and logs for secret leakage.
- [ ] With a fake remote, create drive, upload bytes A, approve a folder, back up bytes B as a new version, restart, rebuild from remote only, restore both versions and compare bytes.
- [ ] Retry a transfer interrupted before and after remote commit. Verify one logical version, intact content, bounded memory and rate-limit handling.
- [ ] Confirm unchanged local files create no version and local deletion preserves remote history.
- [ ] Cover trash/restore, rename, folders, search, offline browsing, competing filenames and restore to a new destination.
- [ ] Reject traversal, symlink/junction escape, Windows reserved names and case collisions. Exercise Unicode paths, drive letters and existing restore targets.
- [ ] Inspect an encrypted remote fixture for sensitive plaintext, recover on a fresh installation, and reject an incorrect passphrase.
- [ ] Run Go tests, TypeScript checks and Vite production build. Run native CI on macOS, Windows and Linux. Distinguish CI configured, CI passed and cross-compiled.
- [ ] Verify embedded assets and executable architecture for macOS arm64/amd64, Windows amd64 and Linux amd64. Record checksums and native smoke-test results.
- [ ] Confirm per-platform instructions cover launch, stop, folder approval, session termination, local uninstall and retention of remote files.

## Handoff report format

For each completed task, report changed paths, exact verification command/outcome, and outstanding failures or untested platforms. The release operator should record the artifact directory, hashes and native CI run URL when available. A real-account test requires the operator to enter credentials locally.
