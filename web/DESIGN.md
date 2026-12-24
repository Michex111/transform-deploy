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

---

# Study notes, pass 3 (sidebar, panels, buttons and menus, page by page)

Read-only pass on a signed-in dashboard (menus opened and closed, nothing saved). Measured at 1280px, dark.

## Sidebar is a two-level navigation stack
- 255px. Top to bottom: org switcher (avatar, name, plan badge, up/down chevron), **Find** field (`F` chip), nav, optional promo
  card, user row (avatar, name, `···` account menu, bell).
- Nav rows: 36px, 16px icon + label, 6px radius, active = `#1f1f1f` fill. Groups are split by inset 1px dividers. A row that owns a
  **panel** shows a right chevron. The list scrolls on its own and fades at both edges.
- **Drill-in panel:** on a page that belongs to a panel section the sidebar shows that panel instead of the list: a `‹` back button,
  a centered title, then the panel body (rows are text-only, 36px, 10px left padding).
  - Back slides to the root list **without changing the URL**; the current page stays highlighted there, with its chevron.
  - Clicking that row slides the panel back in. Navigating elsewhere resets to the new page's panel (or the root list).
- **Logs panel:** data-source dropdown (rows: icon, title, muted description, check), a dismissible notice card, a **Filters**
  header with a `Reset` button once anything is set, then collapsible groups (chevron + label). Each group is a ringed list of
  36px rows: checkbox, colored dot, label, gray count pill. Groups seen: Level (Info, Warning, Error, Fatal), Source, Environment,
  Route, Request Path, Host, Service, Request Method (own search field), Branch, Deployment ID.
- **Observability panel:** Overview, Query, Notebooks, Alerts, Custom Metrics, then one item per resource (Compute, Functions, ...).
- **Settings panel:** General, Build and Deployment, Environments, Git, Deployment Protection, ..., Activity, Advanced.
- Team level has the same shape with **Projects** where the project level has Overview.

## Top bar (56px)
Left: breadcrumb switcher (icon, name, up/down chevron). Popover: "Find Project..." field with `Esc` chip, checked list, a
"Create Project" row; a `×` beside it clears the scope. Center: page title, or on deployment pages a breadcrumb
`Deployments / <id> / Logs`. Right: **Create New** (opens a two-column menu of icon + label entries) and Agent.

## Account menu and bell
Account `···`: header (name, email, gear), Feedback, **Theme** (3-way icon toggle: system, light, dark), Home, Changelog, Help,
Docs, Log Out (each with a trailing icon), a primary Upgrade button, a status line ("All systems normal." with a blue dot).
Bell: popover with tabs (Inbox, Archive, Comments), a gear, a search field with a `+ Filter` button, an empty state, and a
push-notification prompt (Dismiss / Enable).

## Overlays
Menus 12px radius / 6px padding / 36px items / trailing icons / dividers / disabled rows muted. Tooltips are a light pill.
Create and config forms open in a **right-side sheet**: title with `×`, scrolling body, footer with Cancel and Save; some are
URL-addressable (`?create=true`). A selected option is a **radio card** tinted blue.

## Pages and buttons
- **Project overview.** "Production Deployment" card header: `Open in`, GitHub icon button, `Instant Rollback`, a **Visit split
  button** (chevron opens a QR/"Visit with Toolbar" panel), `···` (Add Favorite, Open in, View Logs, Manage Domains, Transfer
  Project, Settings | Import Directory, View Git Repository). Body: preview tile; Deployment URL; Domains (+); Status and Created
  (avatar); Source (branch, SHA, message); pulse icon. Then a "Deployment Settings" row with a blue "3 Recommendations" chip, a footer
  ("To update the Production Deployment, push to main") with **Deployments** and a book icon button, then a card grid
  (Observability sparklines, Analytics, Domains, ...).
- **Deployments.** Page `···`: Create Deployment, Git Settings, Deployment Retention. Row menu: Instant Rollback, Promote (disabled
  when current) | Redeploy, Inspect, View Source, Copy URL, Assign Domain, Visit.
- **Deployment detail.** Full-width **pill tab strip** (Deployment, Logs, Resources, Source). The **Logs tab is the runtime-logs
  view scoped to that deployment** and the sidebar shows the Logs panel. Resources: filter field with `/` chip and a sortable table
  card. Source: Source/Output sub-tabs, file tree, GitHub and copy buttons.
- **Logs.** Icon group (traces toggle with tooltip; gear opens a right sheet), full-width search, `Live`, refresh, download,
  histogram strip, then Time / Source / Message.
- **Settings.** Centered column of **form cards**: 20px padding, title 20/26 w600 -0.4px, description, field, footer strip with
  muted help text (link) on the left and **Save disabled until a change** on the right; inline field prefix. Warning card has an
  amber button; **danger card** has a red edge, red-tinted footer and a red button (`#d93036`).
- **Environment variables.** List: mono keys, warning icon, masked value with eye, environments, "Added <date>" + avatar, `···`.
  Add sheet: Type radio cards (Secret: cannot be revealed after saving; Config: readable), Key (mono), Value (mono, eye), Note,
  environments; footer: `Import .env` + "or paste .env contents in Key input", Save.
- **Domains.** Filter icon button, search field, `Add Existing`, `Buy`. Rows: verified check, hostname, environment, refresh, `···`.

---

# What the dashboard does now (phases 0 to 11)

The pass-3 notes above are what we studied; this is what `web/` implements, so the next person can find things.

## Where things live
| Area | Files |
|------|-------|
| Routes (code-based, `staticData: { title, panel?, crumb? }`) | `src/router.tsx` |
| Sidebar registry, panels, slide | `src/components/app/sidebar/{nav.ts,sidebar.tsx,panels/*}` |
| Shell: top bar, account menu, bell, mobile drawer, Find | `src/components/app/{top-bar,account-menu,notifications,app-shell}.tsx`, `src/lib/notifications.ts` |
| Pages | `src/features/<area>/` (activity, compute, connect, create, deployments, disk, domains, env, logs, metrics, org, project, projects, service, service-settings, shell) |
| API hooks | `src/api/{hooks,org,project,service}.ts`; mock in `src/api/mock/` |

## Sidebar
- **Scopes:** the root list shows the deepest scope in the URL: org (Projects, Activity | Members, Usage, Audit log | Settings), project
  (Overview, Activity | Settings), service (Overview, Deployments | Logs, Metrics | Compute, Disk, Shell, Connect | Environment
  Variables, Domains | Settings). A row with a chevron owns a **panel**; panels slide in, Back slides out without touching the URL.
- **Panels:** `logs` (data source, time range, level, source, instance, deployment, Reset; all in URL search params), `metrics`
  (Overview, then charts grouped Compute / Traffic / Latency / Network; range and instance carry over), `service-settings`,
  `project-settings`, `org-settings` (text-only rows).
- **Mobile (below 768px):** the same sidebar is a drawer from the left, opened by the top bar's menu button and closed when a page
  is chosen. The top bar then shows only the service switcher and an icon-only Create New.

## Pages added since pass 3
- **Service:** overview (production card, rollback sheet, instances, domains, activity, metrics), deployments (filters in the URL,
  row menu, confirm dialogs), deployment detail (Deployment, Logs, Instances, Source tabs), logs (live NDJSON follow, histogram
  drag, row sheet, settings sheet, load older), metrics (hover card, deploy markers, per-chart page with min/avg/p95/max),
  Compute, Disk (type-to-confirm delete), Shell (xterm, ticket + WebSocket), Connect, Environment Variables, Domains, Settings
  (General, Runtime, Environment, Advanced).
- **Bell:** failed deploys, crashes, OOM, unhealthy, full disks and suspensions, live over the events stream. Inbox and Archive tabs,
  an unread dot, Mark all as read, archive per item. Read and archive marks live in `localStorage` (`notifications:<org>`).
- **Find:** `F` or Cmd/Ctrl-K; lists the current scope's pages from the nav registry, then projects and services.

## Conventions worth keeping
- Forms are **form cards** (Save disabled until the value changes). Destructive actions are a red card plus a type-to-confirm
  dialog (`requireText`). Secrets are never shown after saving; editing one means typing a new value.
- A page that can be reached by a role that cannot act shows the controls disabled or hidden, never an error after the click.
- Both themes are tokens in `src/styles/tokens.css`; a terminal and charts use the tokens, a terminal is always dark.
- Test every page with the mock (`tests/<area>/`); `openApp(path, role?, setup?)` renders the whole app signed in.

## Platform areas (phase 12): shared pieces

Planned in `PLATFORM_PLAN.md`; the pages arrived in phases 13 to 20. Phase 12 added what they share:

- **Sidebar.** `sidebar/platform.ts` holds one table of panel rows (`PLATFORM_PANELS`): pages, muted section headings, outside
  links (↗) and nested panels. `panels/platform-panel.tsx` draws any of them, and `router.tsx` makes a route per row from the
  same table, so a row cannot exist without a page. `SidebarNav` keeps a trail of open panels: a nested panel pushes, Back pops.
  Until a phase builds a page it shows `features/platform/placeholder.tsx`.
- **Top-bar crumb.** A route's `staticData.crumb` can be a list (`["Firewall", "Rules"]`); the bar shows `Firewall / Rules`.
  A panel's own overview has no crumb and shows its name.
- **Controls.** `time-range.tsx` (range in the URL as `?range=`, plan-locked options under their heading, custom range),
  `env-select.tsx`, `staged-changes.tsx` (Review Changes, reminder card, review dialog), `upsell-banner.tsx`.
- **Cards.** `chart-card.tsx` gained legend toggles, Explore query and ⤢; `stat-strip.tsx`, `bar-list.tsx`, `top-n-card.tsx`,
  `resource-table.tsx` (search, group-by, paging, drill-down rows; `PillCell` for number-and-trend cells).
- **Code.** `code-tabs.tsx` and `steps.tsx` for the numbered "get started" columns.
- **Rules.** `lib/conditions.ts` (attributes, operators, actions, validation) and `condition-builder.tsx` serve the firewall
  and CDN rule editors. `ConfirmDialog` accepts a list for `requireText` (delete a store: its name, then "delete my blob").
- **Mock.** `api/mock/edge.ts` makes repeatable edge traffic and serves `edge/summary`; `api/mock/platform.ts` serves what each
  plan includes. See `API_REQUESTS.md` section 6.

## Observability (phase 13)

- **One panel, two scopes.** The Observability panel (`sidebar/platform.ts`) replaces the service Metrics panel. At the org
  (`/$org/observability/...`) tables are grouped by service and a row opens that service's page; in a service
  (`/s/$se/observability/...`) the same pages are by route. The environment select shows only at the org, since a service
  already is one environment.
- **Pages** live in `features/observability/`: `resources.tsx` (overview, services and route detail, edge requests, caching,
  data transfer, builds, instances), `query.tsx`, `notebooks.tsx`, `alerts.tsx`; `pages.tsx` maps panel rows to them (a row not
  in the map still shows the placeholder: Disks, Sandboxes, Blob). Metrics became **Instances**; `/metrics` URLs redirect.
- **The query is the URL.** `?metric=&agg=&by=a,b&f=status:500` (plus `range`, `env`, `view`) is everything the Query page
  shows, so a link shares it, and a chart's Explore query button is a link to it. The filter text is parsed by
  `lib/observability.ts` (`parseFilter`/`filterToText`); the same text and the builder are two views of one condition list.
  Parsed conditions get ids from their position: **a query key is made of them, so ids must not be random** or the page
  refetches forever.
- **The filter box commits on Enter or blur**, not per keystroke, and shows what is wrong as you type.
- **Plan gates:** without `observability_plus` the Query page is read-only with a note; notebooks and alerts show an empty
  state with the button disabled.

## Traces (phase 14)

- **The URL is the view.** `?list=traces&status=error&service=postgres&q=…&range=6h&live=1&trace=<id>`; the page and the
  Traces panel both call `useTraceView()` (`features/traces/view.ts`) and share one request, so the panel's counts are the
  page's facets. A trace opens as a right sheet (`?trace=`), so a link shares it and closing it removes the param.
- **Panel:** a Spans | Traces switch, then collapsible filter groups (Timeline, Status, Kind, Service, Span for spans;
  Status, Method, Route, Path for traces), each a `CheckboxList` with counts and "No options." when empty. The page also has
  the full `TimeRange`, with the plan-gated options shown locked.
- **Search box** is the same Enter-or-blur pattern as the Query page: the error shows as you type, the query runs on commit.
- **Waterfall:** spans in tree order (`spanTree`), a bar placed by start and length within the trace, colored by kind (red
  for an error); picking a span shows its attributes.
- **Mock:** time is cut into 10-second slots and a trace is a pure function of (service environment, slot), so ids are stable
  across ranges and a trace id is enough to rebuild it (`api/mock/traces.ts`).

## Firewall (phase 15)

- **Staged, not saved.** Every edit saves to a draft (`useFw().stage(edit)`) and the header shows "Review Changes (n)" with the
  floating reminder and review dialog from `StagedChanges`; Publish is admin-only. `stage` runs one change after another, each
  from the latest draft, so two quick clicks both land (a fast second click used to overwrite the first).
- **One header on every firewall page** (`FwHeader`): Review Changes, Add New (with `used / limit` per kind and the locked
  System Bypass under "Upgrade to Pro" on a plan without it) and a `···` menu (Configure Rules, Audit Log, Enable Attack Mode).
- **Dialogs live in the URL**, on the Rules page: `?rule=new|<id>` (with `kind=ratelimit`, `attr=`, `value=` to prefill),
  `?ip=new|<id>`, `?bypass=new|<id>`. Traffic and bot rows open them with the value filled, so "add a rule for this IP" is one
  click.
- **Rule editor** reuses `ConditionBuilder` and `ActionBuilder` with the schema in `lib/firewall.ts` (`FW_ATTRS`,
  `FW_ACTIONS`); `ruleError` is the same check the mock server runs, so a rule the editor accepts is one the server takes.
- **Attack Mode** is the one thing that is *not* staged: it asks for a duration (or until turned off), applies at once and
  shows a banner on the Overview.
- Pages: `features/firewall/` (`overview`, `rules`, `activity` for audit, traffic, bots and persistent actions, `shared`).

## CDN (phase 16)

- **Pages that are routes, tabs that are links.** Caches has Purge Cache / History and Routing Rules has Rules / History as
  `UnderlineTabs` whose active tab comes from the URL (`RouteTabs`), so each is linkable. The panel row stays lit on them and
  the top bar shows three parts ("CDN / Caches / History").
- **A rule is a page, not a dialog.** `/cdn/routing/new` and `/cdn/routing/$rid` are whole pages (`route-editor.tsx`), because
  a rule can have several actions. It uses the same `ConditionBuilder` and `ActionBuilder` as the firewall; `ActionBuilder`
  gained `lead` ("Then" / "And") and `onRemove`, so a rule can have many actions.
- **Applies at once.** Redirects and routing rules are not staged (unlike the firewall); the toggle, up/down buttons and
  delete save straight away. Every change lands in the History tab.
- **Plan-gated, not hidden.** Without redirects on the plan the page shows an `UpsellBanner` and disables Add Redirect and
  Import CSV; the buttons also wait until the limit has loaded, so they never flash enabled.
- **Purge** reveals fields per kind (tags, paths, or a cache layer for "All content"); "All content" asks to confirm first.
- **Order sheets** (`OrderSheet`) list a rail of numbered stages: Routing Order and Cache Order.

## Analytics and Speed Insights (phase 17)

- **Off is a page, not an error.** While a service has either turned off, its page explains it. Analytics shows the pitch,
  six feature cards and the whole dashboard faded behind a "Demo Data" badge (`inert`, hidden from assistive tech, not
  clickable). Speed Insights shows "Get Started": a framework select, a code card and three numbered steps. Both gate Enable on
  admin and the plan, with an `UpsellBanner` on a plan that lacks it.
- **Click to filter.** Every row of the Analytics cards is a button. A click adds a chip (`?filter=country:US,page:%2Fpricing`);
  a chip removes itself, "Clear all" removes them all. One value per dimension.
- **A metric is a pressed button.** In Speed Insights each metric card is `aria-pressed`, the active one has a left accent,
  and the panel on the right follows it. Device, percentile, navigation type and metric all live in the URL.
- **Score bands everywhere.** Red under 50, amber 50 to 90, teal over 90: the ring, the distribution bar under each card, and the
  three Routes/Paths columns use the same colors (`RATING_COLOR`).
- **Data stays on screen while it changes** (`placeholderData: keepPreviousData`), so switching device or metric does not flash
  a skeleton.

## Storage: Blob (phase 18)

- **One list page, two scopes.** `StoresPage` is the org's Storage page and the project's: the project's shows only connected
  stores and adds "Connect Database". Create Database always goes Browse Storage → the form for the kind; only Blob is built, and
  the others are listed disabled with "Coming soon".
- **Store pages have their own panel** (`store`, "Storage": Manage Blobs, Getting Started, Projects, Settings, Documentation ↗,
  SDK ↗) at `/{org}/stores/blob/{sid}/…`, and the top bar says "Storage / Blob". The panel's links need the store id, so `NavCtx`
  gained `sid` and the panel spec a `base: "store"`.
- **Every store page has the same head:** icon, name, an access pill, "← All Databases › Blob Store", "Open in Observability",
  and a strip of numbers (region, created, storage, simple and advanced operations, data transfer, each used / plan limit).
- **Connecting is visible.** The dialog shows the variable names it will write while you type the prefix; Disconnect says which
  variables go and from where. Deleting a store lists the projects (with environments) that lose them and asks for the name
  *and* "delete my blob" (the multi-phrase `ConfirmDialog`).
- **Blob browsing is one folder at a time.** The prefix is in the URL (`?prefix=images/`), the path above the table is a row of
  buttons, folders sort first. Upload takes files into the folder you are in.
- **Menus inside dialogs are picked with the keyboard in tests** (jsdom does not deliver the click through the dialog's pointer
  lock); a mouse works in the browser.

## Sandboxes (phase 19)

- **Org resource, own panel** (`sandboxes`: Overview, Snapshots). A sandbox page is `/{org}/sandboxes/{id}`; the panel stays
  and the top bar says "Sandboxes / Sandbox".
- **Empty is a guide, not a blank:** "Get Started with Sandbox", three radio cards (what to run) that change the command shown,
  numbered steps, and a Create Sandbox button because there is no CLI yet. Once there are sandboxes, the table takes over and
  the button moves to the header.
- **Create is a sheet:** name, runtime, vCPUs, memory, timeout, optional repository (and branch once one is typed) and ports.
  It checks as you submit and opens the new sandbox.
- **The detail page reuses the service shell:** the same dark terminal, ticket and status bar, opening in `/workspace`. A
  stopped sandbox says so instead of offering Connect. Tabs (Shell, Logs, Ports) are in the URL.
- **Time is the point:** the list shows time remaining, the page shows why it stopped (timeout or on request), and a running
  sandbox past its timeout reads as stopped without waiting for a refetch.

## Drives and Daemons (phase 20)

- **Drives (org)** is the table of every service's disk: service and environment (project beneath), a usage meter, mount, host
  and a status pill (Attached, Detached, Waiting for deletion with its date). A strip counts drives, provisioned, used and
  nearly full. Search and the status filter (`?status=`) narrow it; a row opens that service's Disk page, where a disk is
  changed. It reads like Storage's list so the two feel alike.
- **Daemons (project)** is the project's container services with a status dot (Running, Degraded, Stopped, Deploying),
  instances running of wanted, instance type, uptime, last deploy and restarts, and an environment select (`?env=`). A row
  opens the service.
- **Both are views.** Nothing is created or changed here, so a viewer sees the same as an owner.

## Platform areas, in one list (phases 12 to 20)

| Area | Where | Panel |
|---|---|---|
| Observability | org and service | `observability` (replaces Metrics) |
| Traces | service | `traces` |
| Firewall | service | `firewall` |
| CDN | service | `cdn` |
| Analytics, Speed Insights | service | none (rows in the main list) |
| Storage | org, project; store pages | `store` on a store |
| Sandboxes | org | `sandboxes` |
| Drives | org | none |
| Daemons | project | none |

Shared by all of them: `time-range`, `env-select`, `chart-card`, `stat-strip`, `bar-list`, `top-n-card`, `resource-table`,
`code-tabs`, `steps`, `upsell-banner`, `staged-changes`, `condition-builder` (all in `components/app`), and the panel table in
`sidebar/platform.ts`. A new area adds a row to that table and a page for it; a row without a page shows "Coming soon".

---

# Final comparison (phase 36, 2026-12-22)

## Rules that came out of it
- **One legend per chart.** A series appears once, as its name over its value. Where series can be hidden, that entry is the
  toggle; the card header holds only actions.
- **No flat lines.** A chart with nothing but zeros and gaps says "No data in this time range".
- **Docs travel.** Each page has Copy page and View Markdown; the build writes `/docs/<slug>.md` (`docs-markdown.ts`).
- **Reduced motion.** Overlays do not animate, pulsing placeholders and dots hold still, and in-page jumps are instant.
  Spinners keep turning, since they are the only sign that work is going on.

## Compared this round, and fixed
| Area | Fixed |
|---|---|
| Members | Filter by name or email, and by role |
| Create New | Sandbox and Store added |
| Billing | Invoices and Usage one click from the plan card |

## Differences left as they are
| Vercel has | Why we do not |
|---|---|
| A team-wide Speed Insights and Analytics table across projects | Ours are per service; a team table needs an endpoint that summarizes them |
| Pending invitations | A member is added by the email of an account that already exists |
| 2FA status and filter on Members | Transform ID has no two-factor sign-in |
| Selecting several members at once | Teams here are small; one at a time is enough for now |
| Marketplace database providers, Global Config | Blob is the one store we run |
| Feedback in the account menu | There is nowhere for it to go |

## How it was checked
90 dashboard, account and public pages at 390px wide: none scrolls sideways or shows an error. Light theme, menus and the
side sheet were looked at on a sample of pages, not all 90. Vercel was compared in its dark theme only.
