# Next release

Draft for `docs/release-notes.md`. Move the text there when the version is raised.

**Check before upgrading**

- With `--trusted-proxy`, the access mode and allowlist now apply to the client address that the proxy reports, not to the proxy. "This server only" therefore blocks remote clients behind a proxy. Adjust the policy first if you rely on the old behavior.
- The original design at `/?design=v1` is removed.

**New**

- Create a client with group, quota and expiry date in one step; its QR code opens right away.
- Sort, filter by group, page and select clients. Phones show each client as a card.
- Dark theme with readable text, icons and charts.
- Traffic history for 1 hour up to 30 days, with a correct time axis and values under the pointer.
- TOTP enrollment with a QR code and eight recovery codes. `--reset-admin` recovers a forgotten password without losing clients.
- Startup errors, warnings and sign-ins with their source IP in the system journal.
- A warning when IPv6 traffic can bypass the VPN, and one click to add `::/0`.
- Client details and activity as additional Prometheus metrics.

**Fixed**

- Downloaded configurations are named after the client.
- Live data no longer stops after closing a dialog.
- Changing the UDP port works while UFW is active.
- A restart no longer adds a drop to zero to the traffic chart.

**Lighter**

- The interface is compressed and cached. An open panel transfers only changes.
- History stores one total per sample and polls less often when nobody is watching.
