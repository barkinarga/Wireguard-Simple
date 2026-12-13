# WireGuard Simple v0.5.0

- Verify control database backups before replacement. Recover the monitor after transient read failures and apply expirations together.
- Compare imports with the running interface, retain known keys and expiry dates, and preserve server-side keepalives.
- Add optional authenticator codes, idle timeouts, session revocation, temporary lockout protection and encrypted VPN archives.
- Edit clients and groups, rotate device keys, manage selected clients and optionally enforce monthly quotas.
- Add current UTC usage totals, connection diagnostics, security notices, a manual update check and system, light and dark themes.
- Support local-only fresh installs, check configured panel ports, sign future release installers and schedule dependency audits.

Review [installation, recovery and upgrade details](https://github.com/barkinarga/Wireguard-Simple/blob/readme/INSTALL.md) before changing access rules or restoring an archive. A fresh installation continues to allow public panel access by default. Use `--local-panel` for loopback only.
