# WireGuard Simple v0.7.0

This release fixes client downloads and live updates, adds account recovery, and rebuilds the interface with a proper dark theme and phone layout. Clients, keys, settings and the panel certificate are kept during the upgrade.

**Check before upgrading**

- With `--trusted-proxy`, the access mode and allowlist now apply to the client address that the proxy reports, not to the proxy. "This server only" therefore blocks remote clients behind a proxy. Adjust the policy first if you rely on the old behavior.
- The original design at `/?design=v1` is removed.
- If TOTP is already on, turn it off and on again to receive recovery codes.

**New**

- Create a client with group, quota and expiry date in one step; its QR code opens right away.
- Sort clients, filter them by group, page through the list and select them all. On phones and tablets each client is shown as a card.
- Dark theme with readable text, icons and charts.
- Traffic history for 1 hour up to 30 days, with a correct time axis and values under the pointer.
- TOTP enrollment with a QR code and eight recovery codes.
- `--reset-admin` recovers a forgotten password without losing clients.
- Startup errors, warnings and sign-ins with their source IP in the system journal.
- A warning when IPv6 traffic can bypass the VPN, and one click to add `::/0`.
- Client name, group, address, activity and last handshake as Prometheus metrics.

**Fixed**

- Downloaded configurations are named after the client.
- Live data no longer stops after closing a dialog.
- Changing the UDP port works while UFW is active.
- Expired clients can be edited without changing their expiry date.
- A restart no longer adds a drop to zero to the traffic chart.

**Lighter**

- The interface is compressed and cached, and an open panel receives only what changed.
- Traffic totals are saved once a minute instead of on every reading.
- The server reads WireGuard less often while no panel is open.

[Installation and upgrade guide](https://github.com/barkinarga/Wireguard-Simple/blob/v0.7.0/INSTALL.md)
