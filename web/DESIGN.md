# Transform dashboard: design spec

Measured on a signed-in vercel.com dashboard (dark theme, 1280px wide). We copy type, spacing, density and
color logic only; no logos, illustrations, copy or icons. Tokens live in `src/styles/tokens.css`.

| Thing | Spec |
|---|---|
| Fonts | Geist Sans (UI), Geist Mono (logs, SHAs, keys), from the `geist` package (OFL) |
| UI text | 14/20, w400; labels, nav, buttons w500 with -0.02em; secondary text gray-900 |
| Page title | 24/32, w600, -0.04em |
| Small / meta | 13/18 and 12/16, w500; tiny eyebrow 11px +0.2px |
| Logs | Geist Mono 14/20; time `#7d7d7d`, message `#ededed`; warning rows tinted amber across the full width |
| Page / card | `#000` page, `#0a0a0a` card |
| Card edge | ring shadow `0 0 0 1px rgb(255 255 255/.145), 0 1px 2px rgb(0 0 0/.16)`, not a border |
| Dividers | 1px `rgb(255 255 255/.14)` |
| Radius | 6 (cards, buttons, inputs), 4 (kbd), 12 (popovers), full (pills) |
| Sizes | button 32 (28/36), input 36, table row 48, card header 48, top bar 56, sidebar 255 |
| Primary button | inverted: `#ededed` on `#0a0a0a` text |
| Charts | Recharts, 1px line, ~8% area fill, horizontal grid `#1a1a1a`, axis `#2e2e2e`, ticks 12px `#666`, x labels only at the two ends |
| Loading | skeletons in final geometry, no spinners |
| Status | 8px dot plus the word: ready teal, building amber, error red, queued/canceled gray |

**Not yet verified:** the light theme (values are the published Geist scale), and accents other than blue-700/900.
Run a second measuring pass on vercel.com before treating light as final.

Icons: `lucide-react`, 16px, `strokeWidth={1.5}`.

---

# Study notes, pass 2 (what we implement, page by page)

Source: a signed-in vercel.com dashboard, dark theme, 1280px. Only layout, spacing and behavior are copied.

## Auth (sign in / sign up)
Not inspectable while signed in (the site redirects `/login` to the dashboard, and we do not sign the account out).
Built from Transform's real flow instead: the control plane has `GET /auth/login[?return_to=]` (OIDC through
transform-identity, which also handles registration) and `GET /auth/github/login[?return_to=]`.
Layout: one centered column, 360px wide, no card border on small screens, mark on top, 24/32 title, provider buttons as
full-width 40px secondary buttons with an icon, a divider, then the legal line in 12px muted text. Sign-up differs only in
copy and the link to the other page.

## App shell
- Sidebar 255px, page-black, scrolls independently. Top: org switcher (avatar 20px, name 14/500, plan badge, up/down chevron),
  then a **Find** field (36px, `F` kbd hint), then the nav (36px items, 6px radius, icon 16px + label, active = `alpha-200` fill).
  Bottom: user row (avatar, name, `···` and bell). Sections that have children (Logs, Traces) open a **contextual sub-nav**
  that replaces the list: a back arrow + section title, then the sub-items and a filter rail.
- The sidebar collapses with a toggle in the top bar (state is remembered).
- Top bar 56px: [project switcher] ... centered page title (14/500) ... right-side actions (ghost buttons, icon + label).
- Org switcher and Find are popovers anchored to the sidebar: 6px radius rows, search field on top with an `Esc` chip, a
  "Create Team"-style footer action with title + gray description.
- **Find** (command menu): input with search icon + `Esc` chip; results are 2-line rows (title 14/500, path in muted 14/400),
  icon tile on the left (16px icon), highlighted row = `alpha-200`. Opens on `F` and `Ctrl/⌘ K`.

## Menus and popovers
Menu: 208px wide, `#0a0a0a`, **12px radius**, 6px padding, layered ring + soft long shadow
(`0 0 0 1px rgb(255 255 255/.145), 0 1px 1px rgb(0 0 0/.02), 0 4px 8px -4px rgb(0 0 0/.04), 0 16px 24px -8px rgb(0 0 0/.06)`).
Items 36px tall, 8px side padding, **6px radius**, 14/20 w400, trailing icon right-aligned, disabled items are muted.
Row menu order on a deployment: [Instant Rollback, Promote (disabled when current)] · divider · Redeploy, Inspect, View Source,
Copy URL, Assign Domain, Visit.

## Deployments list
- Title 24/32 left, `···` icon button right (32px, ring).
- Filter bar: pill chips (fully rounded, 32px) "Add Filter" with a filter icon, then active filters as
  *dashed-outline* pills: muted label + white value ("Author name", "Environment Production", "Status Error").
- Table is one card (ring), rows 48px, `0 12px` padding, 0.67px dividers. Columns: commit message (truncate) · status
  (dot + word + duration in muted) · environment pill (solid blue = current production) · commit (git-commit icon + mono SHA)
  · branch (git-branch icon + mono name) · date + 20px avatar · `···` menu. Text is 14px; meta is muted.
- Footer note under the table in muted 14px with an inline blue link; secondary button right ("View Recently Deleted").
- Loading: 8 skeleton rows in the same geometry. Empty: ringed icon tile + title + muted body + one button.

## Deployment detail
- Breadcrumb in the top bar center ("Deployments / <id>"), then **tabs** (Deployment · Logs · Resources · Source …) as 32px
  pills where the active tab has an `alpha-200` fill (not an underline here; underline tabs are used on settings pages).
- "Deployment Details" card: header row 56px with actions right (Logs ghost, primary "Visit" split button, `···`).
  Body: 2 columns: a preview tile (16:10) and a key/value grid (label muted 14, value 14/500): Created, Status, Duration,
  Environment (+ "Current" blue pill), Domains, Source (branch icon + name, commit icon + short SHA + message).
- Below: stacked **collapsible step rows** (chevron, title 14/500, right side: warning count chip, duration, status icon):
  Deployment Settings, Build Logs, Deployment Summary, Checks, Assigning Domains. Status icon: blue filled check circle (ok),
  clock (pending), red x (failed).
- Four small link cards at the bottom (title + muted description, optional "Not Enabled" gray chip).

## Build log viewer (inside the Build Logs step)
Toolbar 48px: copy icon, "N lines", warning chip (triangle + count), then a search field right ("Find in logs", `Ctrl F`).
Body: Geist Mono 14/20, timestamp column in `#7d7d7d` (`HH:MM:SS.mmm`, 20px gap), message `#ededed`; **warning rows have a
full-width amber tint with amber text**; scroll container with its own scrollbar; the header line shows region + machine
size. Failed builds end with a red row and the step icon turns red.

## Runtime logs
- Sidebar swaps to a sub-nav: back arrow, title, a data-source dropdown (Runtime Logs / Request Logs …), then a **Filters**
  rail of collapsible groups (Source, Environment, Route, Request Path, Host, Deployment …).
- Main: toolbar row (icon-button group: view toggle + settings, full-width search "Search logs…", `Live` toggle with play icon,
  refresh icon button, download icon button), a thin **time histogram** strip (labels in mono 12px muted at 4 ticks), then a
  table header (Time / Source / Message, muted 14px) and rows. Empty state centered: icon tile, bold title "No Runtime Logs in
  the Last 30 Minutes", muted explanation, a "Other Data Sources" divider and 3 link cards (title, muted description, chevron).

## Metrics (Observability)
Top row: environment select (left), time-range select with calendar icon (right), `···` button. Optional upsell banner.
Card grid 2 columns, gap 16px: header (title 14/600 + chevron link), legend (muted label over bold value with colored dot),
then a ~160px Recharts area. Empty/zero series draw a flat line, never an empty box. Colors: blue = primary metric,
amber = 4XX/timeouts, red = errors, gray = baseline.

## Copy and tone
Short sentence-case labels, no exclamation marks, errors are one plain line with the next action. Relative dates for under
a day ("12m ago"), otherwise "May 15". Durations as `9s`, `1m 12s`.
