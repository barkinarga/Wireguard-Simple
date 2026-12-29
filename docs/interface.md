# Interface

The interface is plain TypeScript without a framework. `npm run build` bundles
`ui/` into `internal/web/dist`, which Go embeds in the binary. Commit the built
files together with their sources; CI fails when they differ.

## Modules

| File | Contents |
| --- | --- |
| `app.ts` | Start-up |
| `auth.ts`, `shell.ts`, `language.ts`, `theme.ts` | Sign-in, navigation and preferences |
| `views/*.ts` | One file per page |
| `client-dialogs.ts`, `security.ts`, `reports.ts` | Dialogs for clients, account and backup, reports |
| `live.ts`, `snapshot.ts`, `store.ts` | Polling and the current server state |
| `render.ts`, `dialog.ts`, `forms.ts`, `chart.ts`, `icons.ts` | Shared building blocks |
| `events.ts`, `api.ts`, `feedback.ts`, `format.ts` | Listeners, requests, notices and formatting |

Pages are redrawn from the server state. Listeners therefore live on the
document and match elements by `data-action` or id. Every value from the server
passes through `esc` before it reaches the page.

The browser sends the cursor of its last snapshot and receives only what
changed. The live chart keeps up to 120 samples in memory; history is read for
the chosen period and reduced to at most 360 points by the server.

## Styles

`ui/style.css` is the only stylesheet. Colours are custom properties at the top
of the file, once for the light and once for the dark theme. Components use
logical properties (`margin-inline-start`), so Arabic needs no separate rules.
Below 760px the menu becomes a drawer. The client list follows the width of its
panel instead: below 660px each client becomes a card.

The content security policy does not allow inline styles or scripts.

## Demo mode

The executable starts in live mode, which requires Linux. For work on the
interface, `npm run dev`, `start-demo.ps1` and `start-design-preview.ps1` use
`--mode demo` with sample data. The demo never changes a real network.

## Tests

`npm run test:ui` drives the built interface in a real browser: contrast in both
themes, layout on a phone and a small laptop, client management, dialogs,
language changes, first setup, two-step sign-in and recovery codes. It uses the
installed Chrome; set `WGS_BROWSER` to use another Chromium binary.
