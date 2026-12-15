# Security Policy

## Security Model

- **Local-only execution:** TeleDrive binds exclusively to `127.0.0.1` (loopback) with strict `Host`/`Origin` and CSRF checks.
- **Client-side encryption:** Files and remote metadata are encrypted in a bounded stream using `age` before leaving your machine.
- **Key storage:** Encryption identities and Telegram session keys stay in your OS Keyring (macOS Keychain, Linux Secret Service, Windows Credential Manager).
- **Scoped channel access:** TeleDrive only reads/writes to Telegram channels you explicitly create or authorize.

## Reporting a Vulnerability

If you discover a security issue, please report it privately via [GitHub Security Advisories](https://github.com/vanneth-dev/tele-drive/security/advisories/new) rather than opening a public issue.
