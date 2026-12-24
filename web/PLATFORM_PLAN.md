# Transform dashboard, round 3: Vercel's platform areas (Observability, Traces, Speed Insights, Analytics, Firewall, CDN, Storage, Sandboxes, Drives, Daemons)

## Context
Phases 0–11 gave Transform a Vercel-style console: service-scoped sidebar with drill-in panels, logs, metrics, compute, disk, shell, env, domains, settings, notifications. (Phase 11 is built and **still uncommitted** — commit it before Phase 12 starts, when the user says so.)

You asked for the next layer: the platform areas in Vercel's sidebar. Sandboxes, CDN, Storage, Speed Insights, Observability, Traces and Firewall, plus anything cheap. On 2026-12-20 I walked every one of those areas on the demo Vercel account (Hobby team, project `terms-ai`). I opened every menu, dropdown, dialog and tab. I created and then deleted a test Blob store, and staged and then discarded a test firewall IP block, so the account is back to how it was.

This plan records exactly what Vercel shows. It maps each area onto Transform and breaks the build into phases. Section 1 tells the implementation agent how to use Vercel as the reference while building.

**Your decisions**
- **Placement mirrors Vercel.**
  - These traffic features go in the **service console**: Observability, Traces, Speed Insights, Analytics, Firewall, CDN.
  - **Observability** also gets an **org-wide** view. Its tables are grouped by service, and each row drills into that service.
  - **Storage** and **Sandboxes** are **org resources**, each with a "Connected projects" page. Each **project** also gets a **Storage** page.
- **Extras in scope:** Analytics, Drives (org-wide disks), Daemons (long-running services).
- **Out of scope:** Flags, and the AI "Generate Rule" boxes. The AI boxes render disabled, with the tooltip "Not available yet".
- As in earlier rounds, every new endpoint is **mocked first** (`src/api/mock/`) and recorded in `web/API_REQUESTS.md` for the control-plane agent.

---

## 1. Instructions for the implementation agent: using Vercel as the reference

**Before building each phase, open the matching Vercel pages in Chrome. Copy the sidebar panel, header controls, menus and empty states exactly. Then copy the tokens (spacing, type, radii) from `DESIGN.md`.**

- **Account.** Open `https://vercel.com/dashboard`. It redirects to the demo team, which is Hobby. Use project **terms-ai**.
  - **Team-level URLs** are `/<team>/~/<area>`.
  - **Project-level URLs** are `/<team>/terms-ai/<area>`.
  - Do not copy the team slug, name or email into code, notes or commits.
- **Viewport.** Compare at 1280px wide, in dark and light. The sidebar is 255px. If the window can't be resized, inject a fixed-width iframe as in Phase 11.
- **Fast extraction.** Navigate inside the SPA by clicking links (`document.querySelector('a[href$="/firewall/rules"]').click()`), so helpers you define on `window` survive.
  - **Panel helper.** Find the `‹` back button at x<60, y≈120 inside `document.querySelector('nav')`. Walk up its parent chain until it holds 3 or more links. Then walk the children: links are rows, and leaf text nodes are `##` section headings.
  - **Main helper.** Query `main` for `h1,h2,h3,button,a,[role=tab],input,th,label,p` with `x>250`, and dedupe the results.
  - `get_page_text` is the cheapest whole-page dump.
  - `javascript_tool` cuts strings at 1,000 chars, so slice the output.
- **Pages that only show an upsell on Hobby.** Use Vercel's docs (`vercel.com/docs/...`) and changelog screenshots for the Pro layout. Those pages are:
  - Observability: Notebooks, Alerts, editable Query.
  - CDN: Redirects.
  - Firewall: Page Integrity, Configure alerts.
  - Speed Insights and Analytics data views.
- **Demo-account rules.** Clicking, opening and filling forms is fine. But:
  - **Never press Publish** in Firewall's "Review Changes". Use **Discard All Changes**.
  - Never press Enable Attack Mode, Purge, Enable (Analytics or Speed Insights), Upgrade, or anything billing-related.
  - Delete anything you create, the same day.
- **What the demo has no data for.** Get these layouts from the docs:
  - The sandbox list and detail pages.
  - The trace list and span waterfall.
  - Routing-rule rows and their history.
  - Firewall rule rows.
  - Persistent-action rows.
- **Per-phase checklist.**
  1. Match the panel item list and section headings word for word, adapted to Transform terms where §3 says so.
  2. Match the header controls left-to-right.
  3. Match every menu's items, order, dividers, and disabled/red rows.
  4. Match empty-state copy, structure and icon.
  5. Match the top-bar centre breadcrumb (`Section / Page / Sub-page`).

---

## 2. Cross-cutting findings (apply everywhere)

### Sidebar
- **Project root list.** Dividers separate the groups:
  - Overview, Deployments, CI, Logs›, Traces›, Analytics, Speed Insights, Observability›, Firewall›, CDN›
  - Environment Variables, Domains, Connect›, Integrations, Storage, Flags›, Agent›, Scans, Vulnerabilities, AI Gateway›, Sandboxes›, Workflows, Images, Drives, Daemons›
  - Usage, Support, Settings›
- **The team list** is the same, with Projects in place of Overview, and Storage at `/~/stores`.
- **Panels can have section headings.** These are muted 12px labels such as "Compute", "CDN", "Services" and "Observability". Rows under a heading look the same as other rows.
- **Panels can nest a further drill.** In the Observability panel, "Agent Runs ›" opens a third level.
- **Panels can have external-link rows** with a trailing ↗ icon, e.g. Storage › Resources › Documentation.
- **The back row** is a full-width 36px row with `‹` on the left and the title centred. It gets the hover fill.
- **A drill-down from the team view into a project page** (an Observability table row ›) swaps the top-bar switcher to that project. The switcher popover has a "Back to team view" link.

### Top bar centre
- **On panel sub-pages it shows `Panel / Page`**, e.g. "Observability / Functions", "Firewall / Rules", "CDN / Routing Rules".
- **Sub-tabs that change the URL add a third crumb:** "CDN / Caches / History".
- **On a panel's own overview** it shows only the panel name ("Firewall", "CDN").

### Recurring controls (build once, in Phase 12)
- **Time-range combobox.**
  - A calendar icon button on the left opens a custom range. The input on the right shows e.g. "Last 12 hours", with a chevron.
  - Options: Last 5 min, 15 min, hour, 6 h, 12 h, then **grouped gated options** under muted headings ("Upgrade to Pro": 24 h; "Observability Plus": 3, 7, 14 and 30 days).
  - Firewall uses the variant "Past Day / Last 7 Days" plus a date-range button ("Dec 12 – 19").
- **Environment select:** All Environments, Production, Preview. For Transform, list the project's environments.
- **Chart card.**
  - The title is a link with `›` to the detail page.
  - Top right holds the **legend toggle buttons** ("● 4XX", "● Error 0%", "● Timeout 0%"); clicking one hides or shows that series.
  - An **"Explore query"** button opens Query pre-filled.
  - A centred **⤢ expand** button opens the chart full size.
- **Stats strip.**
  - A row of 5–6 bordered mini-cards, each with a label, an aggregation tag on the right (P75, Avg, %) and a value. A 🔒 marks a gated value.
  - A centred ⌄ below expands more metrics.
- **Resource table card.** Holds, in order:
  - A full-width search above it.
  - Sortable headers (⌄ on the sorted one).
  - Numeric cells shown as a **gray value pill with an inline sparkline**.
  - A row chevron › that drills down.
  - A footer: "Show 10 ⌄" on the left, "1 of 1 ‹ ›" on the right.
  - Some cards have a **group-by pill switcher** on the left of the search (Routes · Paths · Bot Name · ⌄ more: Bot Category, User Agent, Client IP, JA4, Referrer, Hostname, Redirect Location).
- **Top-N card** (Firewall Traffic): the title and an ⤢ expand. Rows show a value (truncated, IP rows with a country flag), a count pill with a sparkline, and `···`.
- **Bar list** (Analytics, Speed Insights): underline tabs ("Pages · Routes · Hostnames") and a right-aligned column label ("VISITORS"). In each row, a tinted bar behind the label fills in proportion to the value.
- **Upsell banner:** ✦ icon, text with a bold lead-in, an "Upgrade to Pro" white button, and a dismiss. Transform shows it only for plan-gated items.
- **Staged-changes flow** (Firewall):
  - A mutation is staged, not live.
  - The header gains **"Review Changes (n)"**, with a cloud icon and a blue count badge. A floating bottom-right card appears: "Review changes to publish the updated Firewall configuration to production", a "Review Changes" button, and ×.
  - The **Review Change dialog** lists each change as avatar, sentence and time ("You created IP Blocking Rule for host * on IP 203.0.113.7 · Just now"). Its buttons are Cancel, **Discard All Changes** and **Publish** (white).
- **Condition builder** (Firewall rule, CDN route): an `If` row with an attribute select (icon), an operator select and a value. An **AND** connector button with ⌄ adds a condition or a condition group. A `Then` row has an action select, then action-specific fields and a trash button. "+ Log request headers" and "+ AND" add more actions.
- **Large editor dialog** (Firewall rule, `?rule=new`): near full-height. Header: "All Rules" link, H1 "New Rule", Cancel and **Add Rule**. It scrolls.
- **Double type-to-confirm** (Delete Blob): lists the affected projects with their environments, then "To confirm, type `<name>`" and "To confirm, type `delete my blob`". Delete is disabled until both match.
- **Code snippet card** (Speed Insights, Blob, Sandboxes, Custom Metrics):
  - Tabs: package manager (npm · yarn · pnpm), agent (Claude · Codex · OpenCode), or file.
  - A copy icon, line numbers and a "Sandbox Shell" label row.
  - Numbered steps 1–3 on a vertical rail.

---

## 3. Area-by-area map (Vercel → Transform)

### 3.1 Observability (org `/$org/observability/*` and service `/s/$se/observability/*`)
- **Vercel panel:**
  - Overview, Query, Notebooks, Alerts, Custom Metrics
  - ## Compute: Functions, Agent Runs›, MCP, Sandboxes, Drives, Schedules, External APIs, Middleware, Runtime Cache
  - ## CDN: CDN Requests, ISR, PPR, Fast Data Transfer, Image Optimization, External Origins, Microfrontends
  - ## Deployments: Build Diagnostics
  - ## Services: AI Traffic, Blob, Queues, Connect
- **Transform panel**, the same shape trimmed to what we have:
  - Overview, Query, Notebooks, Alerts
  - ## Compute: **Services** (containers), **Instances**, **Disks**, **Sandboxes**
  - ## Edge: **Edge Requests**, **Caching**, **Data Transfer**
  - ## Deployments: **Builds**
  - ## Storage: **Blob**
  - The service-level panel is the same, minus Sandboxes. **This replaces the service "Metrics›" panel.** `/metrics/*` redirects to `/observability/*`, and the Phase 7 chart pages become the Services and Instances pages.
- **Overview:**
  - A toolbar with the environment select on the left and the time range on the right. A dismissible Observability-Plus upsell.
  - A 2×2 grid of chart cards: CDN Requests → **Edge Requests**, Fast Data Transfer → **Data Transfer**, Vercel Functions → **Service Requests**, Middleware Invocations → **Instance Restarts**.
  - A searchable table **Project | Requests** (Transform: **Service | Requests | Errors | p75**) with pagination. A row › opens the same page scoped to that service.
- **Query** (`?by=service`):
  - The builder has a metric select, an aggregation (N Sum / Avg / Min / Max / P75 / P95 / P99), "by [dimension]" pills, `+` to add a dimension, and a filter icon.
  - "+ Add Metric" and "+ Add Formula".
  - A **Filter** textarea with a **Text | Builder** segmented toggle.
  - A results bar: time range, granularity ("◷ 5 minutes"), and chart type icons (line / area / table).
  - A results table with search and Copy, then pagination, **Export data** (CSV) and **Add to Notebook**.
  - On Hobby the builder is read-only, with a lock notice. Gate it on plan in the same way.
- **Notebooks:** saved queries.
  - The empty state is an icon, "Observability Notebooks", "Store queries and share them with your team members." and a button.
  - Transform builds the Pro version: a list (name, author, updated) and a notebook page made of stacked query cells.
- **Alerts:**
  - The empty state is "Get Alerts for Your Projects", "Get notified about error and usage spikes, or alert on any query." and Learn more.
  - Transform builds a list plus a create sheet: query/metric, condition (above/below a threshold for N minutes), channel (in-app bell, or email later).
  - Fired alerts feed the Phase 11 bell.
- **Resource page** (Functions → **Services**):
  - Toolbar: environment, time range, `···` (**Show Deployments** toggles the deploy markers).
  - Charts: **Invocations** (legend "4XX") and **Error Rate** (legend Error %, Timeout %), with ⤢.
  - Stats strip: Compute Model → Instance type, Active CPU P75, Memory Usage Avg (used / limit), CPU Throttle P75, Time to First Byte P75, Cold Start % → **Restarts**.
  - Table **Route | Invocations | Active CPU | P75 Response Time | Error Rate**, with a row ›.
- **Route detail** (`/observability/route/<path>`):
  - "← Back" and an H1 with the path.
  - Underline tabs (CDN | Compute).
  - A **Logs** button that opens Logs filtered to the path, plus the environment, time range and `···`.
  - Charts: Invocations, Error Rate, **Response Time** (Average · P75 · P95 legend).
  - The stats strip, then a sub-table with a pill label, a search, and Hostname | API Calls | Cached Calls | Latency | Error Rate. Transform skips the external-API table.
- **Edge Requests** (CDN Requests):
  - Chart **Requests** (legend 4XX), plus a **Firewall Actions** card (with › to Firewall Traffic).
  - The group-by switcher (Routes | Paths | Bot Name | ⌄ …).
  - Table **Routes | Requests | Cached**.
- **Sandboxes:**
  - Charts: Sandbox Creations, Running sandboxes, CPU usage (Average / P75 / P95), Memory Usage, Data Transfer (In / Out).
  - Table **Sandbox | Active CPU Time | Provisioned Memory | Data Transfer In | Data Transfer Out**.

### 3.2 Traces (service `/s/$se/traces`, panel `traces`)
- **Panel:**
  - A segmented **Spans | Traces** toggle (`?list=traces`).
  - A **Filters** header with **Reset**.
  - Collapsible groups:
    - **Timeline:** the time combobox.
    - Spans mode: **Environment** (Production, Preview), **Status** (Error, Ok), **Kind** (Server, Client, Internal, Producer, Consumer), **Service**, **Span**. Lists with no values say "No options."
    - Traces mode: Environment, **Method** (GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS), **Route**, **Path**.
  - This reuses `logs-panel.tsx`'s collapsible checkbox-list groups.
- **Page:**
  - A search "Search spans with KQL or describe what to find" with a `/` kbd. Transform uses a plain filter syntax `key:value`.
  - **▷ Live** and ↻ refresh buttons.
  - Columns: **Time | Span | Service | Duration**.
  - The empty state is "No Spans in the Last 30 Minutes", "Configure tracing for this project, then send a request to see traces." and **Configure Tracing**.
  - In Transform, Configure Tracing opens a sheet with the OTLP endpoint, a token with copy, and code snippet tabs (Node, Python, Go).
- **Trace detail** (from the docs; the demo has none): a right sheet or page holding the span **waterfall** (name, service, bar offset/width, duration), a span attribute table, and "View logs for this trace".
- **Mock:** seeded traces for se-1 (an HTTP server span with DB and HTTP-client children; some errors).

### 3.3 Speed Insights (service, no panel; root row highlighted)
- **Toolbar:**
  - Segmented **Desktop | Mobile**, the environment select, the time range (Last 7 Days).
  - `···` "More Speed Insights Actions": Disable, Docs.
- **Get Started card** (shown until data arrives):
  - "Get Started" with a **framework select** (Next.js, SvelteKit, Remix, Astro, Nuxt, Vue.js, React, Other).
  - Three numbered columns:
    1. Install our package (npm · yarn · pnpm tabs, plus copy).
    2. Add the component (code).
    3. Deploy & Visit your Site (help text).
  - Transform's snippet is a `<script src="/_transform/insights.js">` tag served by the edge, so step 1 becomes "Add the script".
- **Body:**
  - **Left column:** metric cards: Real Experience Score (ring), First Contentful Paint, Largest Contentful Paint, Interaction to Next Paint, Cumulative Layout Shift, Time to First Byte. Each card has a value and a 3-segment distribution bar. The active card has a left accent.
  - **Right panel:**
    - The device label, the metric H2, **Navigation Type** (All | Hard | Soft) and the score ring.
    - A chart with **P75 · P90 · P95 · P99** toggles and dashed threshold lines (90 and 50 for RES).
    - Then **Routes | Paths** underline tabs over 3 columns: **Poor <50**, **Needs Improvement 50–90**, **Great >90**, each a bar list.
    - Then **Countries** (a list with a score per country; a map is optional).
- **Mock:** vitals samples per route for the static `web` service (se-2) and for se-1.

### 3.4 Analytics (service, no panel)
- **Disabled state:**
  - A hero with "Web Analytics", a description, **Enable** and **Limits & Pricing ↗**.
  - On the right, a carousel of feature cards with ‹ › controls: Real-time insights, Custom events, Privacy, First-party, Easy integration, Stays fast.
  - Under it, the full dashboard rendered **faded with a "Demo Data" badge**.
- **Enabled:**
  - A domain link ↗, the environment, the time range, `···`.
  - KPI tabs **Visitors | Page Views | Bounce Rate**, each with a value and a delta pill. The active one is underlined, with an area chart under it.
  - A 2-column card grid:
    - Pages · Routes · Hostnames
    - Referrers · UTM Parameters (rows with favicons)
    - Countries (flags)
    - Devices · Browsers
    - Operating Systems
  - Clicking a row adds a filter chip.
  - Transform drops Events and Flags.
- **Transform source:** the edge router's own request log (path, referrer, UA, IP-hash, country). No client script is needed, so "Enable" just turns on aggregation for the service-env.

### 3.5 Firewall (service, panel `firewall`)
- **Panel:** Overview, Rules, Audit Log, Bot Management, ## Observability: Traffic, Persistent Actions. Transform drops Page Integrity, which is Pro-only on Vercel.
- **Overview:**
  - Toolbar: the time range ("Past Day"); on the right, **Add New** and `···`.
  - **Add New menu:** Rule `0 / 3`, Rate Limit `0 / 1`, IP Block `0 / 10`, a divider, the muted heading "Upgrade to Pro", then System Bypass `0 / 0` (disabled). The counts are used / plan limit.
  - **`···` menu:** Configure Rules, Audit Log, a divider, **Enable Attack Mode** (red).
  - **Left card:** a gradient shield, "Firewall is active / All systems normal", then link rows: System Mitigations **Active**, Custom Rules **0**, Bot Protection **Inactive**, OWASP Ruleset **Upgrade** (blue). Transform swaps OWASP for "Rate limits".
  - **Right:** a chart whose header holds scrollable legend tabs (‹ ›): **Allowed · Denied · Challenged · Logged · Rate Limited**, each with a count. Plus Explore query.
  - **Bottom:** a **Rules** card ("There are no enforced rules"; otherwise rule name, action pill and hits), and an **Alerts** card with "🔒 Configure alerts" and an empty state.
- **Rules page:**
  - Header: **Review Changes (n)** when staged, Add New, `···`.
  - An info bar: "ⓘ Firewall rules run in order from top to bottom." with a **View Execution Order** button.
  - **Execution Order** is a right sheet. Stages run on a rail, with a "System Rules" / "Custom Rules" label in each section header and hover tooltips:
    1. System Rules
    2. Attack Challenge Mode
    3. Deployment Protection
    4. IP Blocking
    5. Custom Firewall Rules
    6. Bot Management
    7. Managed Rulesets
  - Sections:
    1. **DDoS Mitigations and System Bypasses.** A blue info banner. A card ("Skip … system mitigations for these IP addresses and CIDR ranges. **Requests count toward your bill.**") with **+ Add Bypass Rule**, a table **Host | IP Address | Note | ⋯**, and the empty state "No system bypass rules yet."
    2. **IP Blocking.** A card with **+ Add IP** and a table **Host | IP Address | Note | ⋯**. Example row: "All hosts · 203.0.113.7".
       - **Add IP Block Rule** dialog: IP Address or CIDR (placeholder `127.0.0.1/24`), Host (`*, *.example.com`), Note (textarea), then Cancel / **Add IP Block Rule**. It stages the change.
    3. **Rules → Project rules.** "Configure rules to log, deny, challenge, bypass, or rate limit traffic … Changes apply without redeployment." **+ Add Rule** and `···` (Export JSON, Import JSON).
       - Rows (from the docs): a drag handle, the name, conditions summary, an action pill, an enable toggle and `···` (Edit, Duplicate, Delete).
       - The empty state is "No Custom Rules Yet".
    4. **WAF Managed Rulesets.** Rows with a name, a description and a ⚙ (plus Upgrade). Transform ships one ruleset, **Known bad bots** (a UA list), with an action select (Log / Deny).
    5. **Danger Zone.** An **Attack Mode** card with a red-tinted border and a red **🛡 Enable Attack Mode** button that opens a confirm with a duration (1 h, 6 h, 24 h, until disabled).
- **Rule editor** (large dialog, `?rule=new` or `?rule=<id>`):
  - An AI description box with **Generate Rule**, shown disabled. A "— OR —" divider.
  - **Name** (default "New Rule") and **Description (Optional)**.
  - **Configure**, in a bordered box:
    - `If` [attribute ▾ with icon + description list] [operator ▾] [value textarea, placeholder "e.g. /api, /signup/new"].
    - An **AND ⌄** connector adds a condition or a condition group. OR groups render as stacked boxes.
    - `Then` [action ▾, rows with title + description].
    - **+ Log request headers**.
  - **Attributes Vercel offers:** Request Path, Route, Server Action Name, Raw Path, Method, User Agent, Request Header, Query, Cookie, Hostname, Environment, Domain Env, IP Address, Protocol, Scheme, Vercel Region, Continent, Country, State, City, AS Number, JA4 Digest, @vercel/firewall, Bot Name, Bot Category, Bot Status, Bot Protection, Traffic Source.
  - **Transform keeps:** Request Path, Raw Path, Method, User Agent, Request Header, Query, Cookie, Hostname, Environment, IP Address, Protocol, Scheme, Country, Bot Name, Bot Category.
  - **Operators:** Equals, Does not equal, Is any of, Is not any of, Contains, Does not contain, then (verify by scrolling the list) Starts with, Ends with, Matches regex, Exists.
  - **Actions:**
    - Log ("Log traffic without taking further action")
    - Deny ("Block traffic from accessing your site")
    - Challenge ("Verify traffic at a security checkpoint before allowing access")
    - Bypass
    - **Rate Limit**: window (seconds), requests, key (IP / header), then an action of Deny or Log, with an optional "persist for" duration that creates a Persistent Action
    - Redirect (location, permanent)
  - Saving **stages** the change and shows the review flow (§2).
- **Audit Log:** a time range, a date-range button, **All Events ▾** (Rule, IP Block, Bypass, Attack Mode, Publish), and a list of events (avatar, sentence, time, with the diff expandable). Empty state: "No firewall activity in this period".
- **Bot Management:**
  - Toolbar: time range, **Bots ▾**, **Country ▾**, **ASN ▾**, then **Add Rule** (white) and **⚙ Configure**.
  - A summary card: **Total Bot Traffic** (a % with a sparkline), then a grid of setting links: **Bot Protection** (Off), **AI Bots** (Allow), **BotID** (Not set up; Transform drops it), **Rules** (None).
  - **Verified Bot Traffic** and **Unknown Bot Traffic** cards, each with a %, a count, a chart, and a top-sources list. Each row has "View details for <bot>", copy and a count.
  - Configure is a sheet: Bot Protection (Off / Log / Challenge) and AI Bots (Allow / Log / Deny).
- **Traffic:**
  - Toolbar: time range, **⛛ Add filter**, **View logs** (opens Logs filtered), Add New, `···`.
  - A chart with **Group by Action ▾** and legend tabs.
  - A grid of Top-N cards, each row with `···` (Add rule for this value, Filter by value, Copy, Explore query):
    - **Top IPs** (flag)
    - **Top JA4 Digests** (Transform drops this)
    - **Top AS Names** (shown only when the edge has ASN data)
    - **Top User Agents**
    - **Top Request Paths**
    - **Rules**
    - **Top Hosts**
- **Persistent Actions:** filters (time, **All Types ▾**, **All Actions ▾**, "Search by IP or hostname"), a table **Type | Action | Hostname | IP Address | Start | End | Requests | ⋯** (⋯ → Remove) and pagination. Empty state: "No persistent actions. Nothing has been persistently denied or challenged in this time range."

### 3.6 CDN (service, panel `cdn`)
- **Panel:** Overview, Caches, Redirects, Routing Rules.
- **Overview:**
  - H1 "CDN", "Manage … Content Delivery Network. Learn more ↗", the time range, and **View Routing Order** (the routing sheet, listing stages: Firewall → Redirects → Routing Rules → Cache → Service).
  - A regions card with a segmented **Vercel Regions | Function Regions** toggle and a list with % per region. A **Map | Globe** icon toggle switches the dotted globe; the highlighted region gets a label pill. Transform shows **Edge routers | Hosts**, each router with its traffic share, and the map is a dotted world SVG.
  - Three cards, each with ↗ to Observability:
    - **CDN Requests:** Requests, Error Rate (5xx) with a pill, TTFB (p90), all as sparkline rows.
    - **CDN Caching:** Hit Rate with a pill, Misses, Bypasses.
    - **ISR:** Transform shows **Static assets** instead (bytes served, top files).
- **Caches:**
  - H1, Learn more, the time range, **Review Cache Order** (a sheet).
  - Cards: CDN Caching (Open in Observability ↗), ISR Caching, Runtime Cache. Transform shows Edge cache and Static site.
  - **Underline tabs that change the URL:** **Purge Cache** (`/cdn/caches`) and **History** (`/cdn/caches/history`).
  - **Purge cache card:**
    - "Programmatically purge … caches to force fresh data on the next request. Which content do you want to purge?"
    - Three radio cards: **Cache Tag**, **Source Image** (Transform: **Path prefix**), **All content ⚠**.
    - Choosing Cache Tag shows **Cache Tags** (placeholder "tag1,tag2", help "A comma-separated list of case-sensitive strings.") and **Which environments?**.
    - Choosing All content shows **From which cache layer?**: two radio cards (CDN/ISR/Image cache vs Runtime and Data cache; Transform: Edge cache vs Static origin).
    - **Purge** is disabled until valid, and shows a confirm for All content.
  - **History:** an empty state ("No Purge History", "Purge history for this project will appear here."), otherwise a table of who, what, scope and when.
- **Redirects:**
  - The Pro layout, from the docs: H1, "Redirects configured here are available instantly … without … a new deployment", Learn more.
  - A table **Source | Destination | Status | Case-sensitive | ⋯**, plus **Add Redirect** (a sheet with source, destination, 301 / 302 / 307 / 308 and case-sensitive) and Import CSV.
- **Routing Rules:**
  - H1, a description with Learn More, and underline tabs **Rules | History**.
  - An info bar with **View Routing Order** and a usage meter "Routes usage: 0 of 100".
  - Toolbar: filter-by-type ⛛, "Search by name, description, or path…", **+ Create Route** and `···` (Export, Import).
  - Rows: a drag handle ≡, the name and description, a pill, an enable toggle and `···`.
- **New Rule** (`/cdn/routing/new`, a full page):
  - "← All Routes", H1 "New Rule", the AI box (disabled), "— OR —".
  - **Conditions:** `If` Request Path [Equals ▾] [Path pattern] **Case Sensitive** toggle ⓘ, then **+ AND**.
  - `Then` [Select action… ▾]: Rewrite, Redirect, Set Status Code | Modify Response Headers, Modify Request Headers, Modify Request Query.
  - **Redirect** shows `to` [Destination URL] `with` [302 – Found ▾] 🗑. **+ AND** adds another action.
  - Name and Description (Optional).
  - Footer: Cancel / **View Code** (a dialog with the rule as JSON) / **Create Rule**.

### 3.7 Storage (org `/$org/stores`, project `/$org/p/$project/stores`)
- **The project page** is "Connect to a Database / You can connect to existing Databases from this team, or create a new one and connect it to this project." Then:
  - A search with a `/` kbd, a type filter (All ▾), **Connect Database** and **Create Database** (white).
  - A list of connected stores, or "Connect a database to this project or create a database to get started."
- **The org page** has the same toolbar and lists every store (name, type, region, size, connected projects).
- **Browse Storage dialog:** "Create databases and stores that you can connect to your projects." Its rows:
  - **Global Config** (Ultra-low latency reads)
  - **Blob** (Fast object storage)
  - "Marketplace Database Providers" (Redis, Neon, AWS, Upstash, Supabase, …)
  - Footer: Cancel / Continue.
  - **Transform ships Blob only**, with the other rows listed disabled as "Coming soon".
- **Create Blob Store dialog:**
  - **Store Name** (prefilled `<project>-blob`).
  - **Region** (select, "You can't change the region after the store is created."). Transform uses the blob backends from control-plane config.
  - **Access** radio: Private (Recommended: "Blobs require a token to read. Use this for sensitive data.") or Public ("Use this for assets like images and documents. **Anyone with the URL can access them.**" in amber).
  - **Custom Environment Variable Prefix** (`BLOB`), "Environment variables that will be created:" (`BLOB_STORE_ID`, `BLOB_READ_WRITE_TOKEN`), and a checkbox "Add a read-write token env var to this connection".
  - Footer: Go Back / **Create**, then a blue toast "Blob store created".
- **Store page** (`/stores/blob/$id/<page>`):
  - **Panel "Storage":** Manage Blobs, ## Database: Getting Started, Projects, Settings, ## Resources: Documentation ↗, SDK ↗.
  - Top bar: "Storage / Blob".
  - **Header (every page):** a store icon, an H1 with the name, a Private pill and a 🛡 icon, the breadcrumb "← All Databases / Blob Store", and **Open in Observability**.
  - **Stats row:** Region (pill), Created, Storage, Storage (average) used/limit, Simple Operations, Advanced Operations, Data Transfer.
  - **Quickstart:** a code card with tabs (Create Private Blob · Serve Private Blob · .env.local) and Copy Snippet.
  - **Manage Blobs:**
    - "View and manage the blobs in this store." and a search "by prefix or URL" with `/`.
    - A path breadcrumb (store root), **New folder** and **Upload** split (⌄ more upload options).
    - A file table (name, size, type, uploaded, ⋯ Copy URL, Download, Delete), or "There are no blobs in this store yet".
  - **Getting Started:** framework radio (Next.js, SvelteKit, …) and numbered steps.
  - **Projects:**
    - "Connections. These are the projects that are connected to this product." with **Connect to Project** (split).
    - An amber notice with **Revoke Token**.
    - A table with select-all: **Project | Prefix | Environments | Info** (env var names) and ⋯ (Disconnect, Edit prefix).
  - **Settings** (form cards):
    - Store Name (32 chars, Save)
    - Store Information (Unique Store ID with copy, region)
    - Store Access
    - Firewall (Set Up Custom Firewall; Transform drops it)
    - Transfer Store
    - **Rotate Credentials** (red footer button; can delay expiry up to 30 days)
    - **Delete Store** (red), using the double type-to-confirm dialog in §2.

### 3.8 Sandboxes (org `/$org/sandboxes`, panel `sandboxes`: Overview, Snapshots)
- **Overview, empty:** "Get Started with … Sandbox / Choose what you want to run." Three radio cards: Run a Coding Agent, Run My Code, Run AI-Generated Code. Beside them is an illustration.
  - **Set Up:**
    - **Copy Prompt for Agent** (split ⌄ "Open prompt in an agent").
    - Steps on a rail:
      1. Create the Sandbox (CLI command + copy).
      2. Start the Coding Agent (Claude · Codex · OpenCode tabs).
      3. Exit the Sandbox (help on snapshots).
    - Documentation and CLI Reference links.
  - Transform adds a **Create Sandbox** button, because there is no CLI yet. It opens a sheet: name, runtime (Node 22 / Python 3.12 / Ubuntu), vCPU, memory, timeout, an optional git repo and ref, ports.
- **Overview with sandboxes** (from the docs): a table **Name | Status dot | Runtime | Created | Timeout remaining | CPU | Memory | ⋯** (⋯ → Open shell, Snapshot, Stop, Delete).
- **Sandbox detail** (`/sandboxes/$id`):
  - Header: status, Stop, Snapshot, `···`.
  - Tabs: **Shell** (reuses the Phase 8 xterm terminal and the ticket flow), **Logs** (command output), **Ports** (exposed URL per port).
- **Snapshots:** "Reuse a sandbox's filesystem on later runs. Learn more about snapshots". A table **Name | Source sandbox | Size | Created | ⋯** (Start sandbox from snapshot, Delete). Empty state: "No Snapshots Yet".
- **Backend note:** Transform's `internal/microvm` (Firecracker) already runs builds. Sandboxes are a new control-plane resource on top of it; the request goes to API_REQUESTS.

### 3.9 Drives (org `/$org/drives`) and Daemons (project `/$org/p/$project/daemons`)
- **Drives:**
  - Vercel's version is a Sandbox drive empty state.
  - Transform's is a table of **every service disk in the org**: service · env, used/size meter, mount, host, status, and › to that service's Disk page. Toolbar: search and a status filter.
  - It reuses `useDisk` data through a new list endpoint.
- **Daemons:**
  - Vercel has a panel with one row (Daemons), "All environments ▾", a time range, and the empty state "No Daemons Configured / Daemons configured in this project appear here."
  - Transform lists the project's **container** services that run continuously: name, environment, status dot, instances, uptime, last deploy, restarts in range, and › to the service.

---

## 4. Target navigation (changes to `src/components/app/sidebar/nav.ts`)
- **Org:**
  - Projects, Activity
  - **Observability›**, **Storage**, **Sandboxes›**, **Drives**
  - Members, Usage, Audit log
  - Settings›
- **Project:**
  - Overview, Activity
  - **Storage**, **Daemons**
  - Settings›
- **Service:**
  - Overview, Deployments
  - Logs›, **Traces›**, **Analytics**, **Speed Insights**, **Observability›** (replaces Metrics›), **Firewall›**, **CDN›**
  - Compute, Disk, Shell, Connect
  - Environment Variables, Domains
  - Settings›
- **New `PanelId`s:** `observability` (org and service variants), `traces`, `firewall`, `cdn`, `store`, `sandboxes`.
- **Panel model change:**
  - `links-panel.tsx` gains **section headings**, **external rows** (↗) and a **nested panel** (a row with its own `panel` pushes a third level; Back pops one level).
  - The panel stack is an array in local state, and resets when the route's panel changes, as Phase 0 does.
- **Top bar:** routes declare `staticData.crumb` arrays (`["Firewall","Rules"]`, `["CDN","Caches","History"]`), and `top-bar.tsx` renders them `A / B / C` in place of the title.

---

## 5. Phases
Every phase follows the same pattern:
- Mock routes and seed data in `src/api/mock/<area>.ts`, registered in `mock/index.ts`.
- React Query hooks in `src/api/<area>.ts`.
- Pages in `src/features/<area>/`.
- The panel in `sidebar/panels/`.
- Tests in `web/tests/<area>/`.
- An `API_REQUESTS.md` section for the area.
- A Chrome side-by-side with Vercel (§1 checklist), in dark and light.

### Phase 12: Shared pieces
- **Nav, panels and top bar:** the nav/panel changes in §4 (section headings, external rows, nested panels, three-level crumbs) and the nav rows for every new area. Each row points to a placeholder page until its phase lands.
- **Components:**
  - `components/app/time-range.tsx`: the combobox with grouped, plan-gated options and a custom range popover.
  - `env-select.tsx`.
  - `chart-card.tsx` gains `legend` toggles, `onExplore` and `expandable`, opening a dialog.
  - `stat-strip.tsx`.
  - `bar-list.tsx`.
  - `top-n-card.tsx`.
  - `resource-table.tsx`: DataTable plus search, sparkline-pill cells, a row ›, a group-by switcher and the "Show 10 / 1 of N" footer.
  - `code-tabs.tsx`.
  - `steps.tsx`: the numbered rail.
  - `upsell-banner.tsx`.
  - `staged-changes.tsx`: the header button with count, the floating card and the review dialog.
  - `condition-builder.tsx`: attribute, operator, value rows, AND/OR groups, and action rows driven by a schema.
  - `confirm.tsx` gets a **multi-phrase** `requireText`.
- **Mock edge traffic generator** (`mock/edge.ts`): seeded request samples per service-env, each carrying time, host, path, route, method, status, ms, bytes in/out, cache (HIT/MISS/BYPASS), ip, country, asn, ua, bot name/category, referrer and router. Phases 13 and 15–17 aggregate it.
- **Plan gates:** `db.plans[...]` gains `limits.firewall {rules, rate_limits, ip_blocks}`, `routing_rules`, `observability_plus`, `analytics`, `speed_insights`, `sandboxes` and `blob_stores`. The UI shows `used / limit` and the gated options as Vercel does.
- **Tests:**
  - Panel section headings render.
  - A nested panel goes back one level.
  - The crumbs render.
  - The time range writes `?range=`.
  - The staged-changes flow counts, discards and publishes.

### Phase 13: Observability (org and service), replacing Metrics
- **Built:** every page above except Disks, Sandboxes and Blob, which stay placeholders until phases 20, 19 and 18 give them data. The route detail is `/observability/services/route?path=` (a path cannot sit in the URL path). Instances is the old Metrics page.
- **Routes:** `/$org/observability[/query|/notebooks|/notebooks/$id|/alerts|/<resource>]` and `/s/$se/observability/...`. Redirect `/s/$se/metrics/*` there.
- **Pages:** Overview, Query, Notebooks (list and detail), Alerts (list and create sheet), plus the resource pages: Services (the Phase 7 charts plus the route table and route detail), Instances, Disks, Sandboxes, Edge Requests (with the group-by switcher), Caching, Data Transfer, Builds, Blob.
- **Behaviour:**
  - An org table row › goes to the service-scoped page.
  - `···` → Show Deployments toggles the markers.
  - Explore query opens Query pre-filled through search params.
  - Export data downloads CSV.
- **Mock:**
  - `POST observability/query`.
  - `GET observability/summary?group=service`.
  - Notebooks CRUD.
  - Alerts CRUD; a firing alert emits an `alert.fired` event, and `NOTIFY_KINDS` gets `alert.fired`.
- **Tests:**
  - The org row drills into a service.
  - The query builder changes the URL and the table.
  - Creating an alert adds it to the list and puts a bell item.
  - The `/metrics` redirect works.

### Phase 14: Traces
- **Built** as planned, except the Environment filter group (a service environment already is one) and the Timeline group is a list of ranges in the panel plus the full time-range control on the page. Trace detail is the sheet `?trace=<id>`.
- **Panel:** `traces`, with Spans/Traces mode and the filter groups (`?list`, `env`, `status`, `kind`, `service`, `span`, `method`, `route`, `path`, `range`).
- **Pages:** the table, Live (polling every 5 s in mock), the trace detail sheet with the waterfall and attributes, "View logs" (opens Logs filtered), and the Configure Tracing sheet.
- **Mock:** `GET traces`, `GET traces/$id`, `GET tracing/config`.
- **Tests:**
  - A filter narrows the rows.
  - Reset clears it.
  - Opening a trace shows its spans in order.

### Phase 15: Firewall
- **Built** as planned except: no alerts card content, no OWASP ruleset (listed as "Coming soon"), up/down buttons instead of drag to reorder, no "Add filter" on Traffic, and the extra time-range gating follows the plan limits.
- **Panel:** `firewall`.
- **Pages:** Overview, Rules (all five sections), the rule editor dialog, Audit Log, Bot Management (with the configure sheet), Traffic, Persistent Actions, and the Execution Order sheet.
- **Behaviour:**
  - Every mutation is **staged** in `db.firewall[se].draft`; Publish moves it to `live` and writes audit entries.
  - Add New counts come from the plan limits.
  - Attack Mode asks for a confirm with a duration and shows a banner on Overview while it is on.
  - Traffic row `···` "Add rule for this value" opens the editor pre-filled.
- **Mock:**
  - `GET/PUT firewall/config` (draft and live).
  - `POST firewall/publish`, `POST firewall/discard`.
  - `GET firewall/traffic?group=`.
  - `GET firewall/audit`.
  - `GET/DELETE firewall/persistent-actions`.
- **Tests:**
  - Add IP stages the change: the badge shows 1, Discard clears it.
  - A new rule plus Publish adds it to the list and the audit log.
  - The rate-limit action fields validate.
  - Hitting the plan limit disables the menu item.
  - Attack Mode asks for confirmation.

### Phase 16: CDN
- **Built** as planned except: no dotted world map (the edge-router and host lists show shares instead), purge has no environment choice (a service environment is one environment), and Static assets replaces ISR on the overview.
- **Panel:** `cdn`.
- **Pages:** Overview (edge-router list, map, three cards), Caches (Purge and History tabs as routes), Redirects (table and sheet), Routing Rules (Rules and History tabs, list with reorder and toggle), New/Edit Rule page, the View Code dialog, and the Routing Order sheet.
- **Mock:**
  - `GET cdn/summary`.
  - `POST cdn/purge` and `GET cdn/purges`.
  - Redirects CRUD.
  - Routes CRUD plus reorder (`PUT routes/order`).
  - `GET routes/history`.
- **Tests:**
  - The purge form reveals the right fields per radio card.
  - All content asks for confirmation.
  - Creating a redirect lists it.
  - Creating a route with a Redirect action lists it.
  - Toggling disables it.
  - Reordering persists.

### Phase 17: Analytics and Speed Insights
- **Built** as planned except: no UTM Parameters tab and no events, the feature cards are a grid rather than a carousel, Speed Insights has no map (a Countries list only), and there is no environment select (a service environment is one environment).
- **Analytics:** the disabled hero with the faded demo preview, then Enable (gated on plan), then the dashboard (KPI tabs, chart, five bar-list cards, filter chips in the URL).
- **Speed Insights:** the Get Started card (framework select, steps, code tabs), the Desktop/Mobile toggle, the metric cards, the detail panel with percentile toggles and thresholds, the Routes/Paths three-column lists, and Countries.
- **Mock:** `GET/PUT analytics/config`, `GET analytics?…`, `GET/PUT insights/config`, `GET insights?device&metric&pct`.
- **Tests:**
  - Enable switches the view.
  - Clicking a page row adds a filter.
  - Switching to Mobile, or to P95, changes the numbers.

### Phase 18: Storage (Blob)
- **Built** as planned except: only Blob can be created (others listed as "Coming soon"), no type filter, no "Revoke Token" notice, no store firewall or transfer, upload is files only (no folder upload), and Getting Started has no per-framework text beyond the framework choice. Also built: Observability → Blob (org and service).
- **Pages:** the org Storage page, the project Storage page, the Browse Storage and Create Blob dialogs, and the store pages (Manage Blobs with upload, folders, search and row menu; Getting Started; Projects; Settings).
- **Behaviour:**
  - Connecting a store writes the `<PREFIX>_*` env vars into each service of the project, so they show on the Env page with the prefix.
  - Disconnecting removes them.
  - Rotate Credentials and Delete use confirms; Delete uses the double type-to-confirm.
- **Mock:**
  - `stores` CRUD.
  - `stores/$id/blobs` (list, put, delete, folder).
  - `stores/$id/connections`.
  - `stores/$id/rotate`.
- **Tests:**
  - Creating a store navigates to it and shows the toast.
  - An upload appears in the list.
  - Connecting adds env vars.
  - Delete needs both phrases.

### Phase 19: Sandboxes
- **Built** as planned except: no "Copy Prompt for Agent" button, and Create Sandbox is always offered (there is no CLI). Also built: Observability → Sandboxes (org).
- **Panel:** `sandboxes`.
- **Pages:** Overview (the empty getting-started page plus the Create Sandbox sheet, or the table), Sandbox detail (Shell / Logs / Ports), Snapshots.
- **Mock:**
  - `sandboxes` CRUD, stop and snapshot.
  - `sandboxes/$id/shell-tickets`, reusing `mock/shell.ts`.
  - `snapshots` list and delete.
- **Tests:**
  - Creating a sandbox shows it running.
  - Its shell connects.
  - Snapshot appears under Snapshots.
  - Stop changes the status.

### Phase 20: Drives, Daemons, docs
- **Built** as planned except: Daemons has no time range (restarts are lifetime counts), and Drives rows link to the Disk page instead of editing there. `API_REQUESTS.md` section 6.11 to 6.13 and `DESIGN.md` hold the docs. All twenty phases are done.
- **Pages:** Drives (org) and Daemons (project) as described in §3.9.
- **Mock:** `GET /orgs/$org/disks`. Daemons is derived from service-envs and instances.
- **Docs:**
  - `DESIGN.md` gets a "Platform areas" section listing the new components and panels.
  - `API_REQUESTS.md` gets the full endpoint list per area, plus the edge-router work each area needs: request log fields, WAF evaluation, staged config versions, cache purge, redirects/routes, vitals beacon, OTLP ingest, sandbox VMs.

## 6. Reused code
| Need | Reuse |
|---|---|
| Panels, filter groups, URL state | `sidebar/panels/logs-panel.tsx`, `links-panel.tsx`, `lib/search.ts` (`useSetSearch`) |
| Charts, ranges, stats, deploy markers | `components/app/chart-card.tsx`, `sparkline.tsx`, `lib/metrics.ts` (`METRIC_RANGES`, `stats`, `rangeOf`) |
| Tables, sheets, dialogs | `components/ui/data-table.tsx`, `sheet.tsx`, `confirm.tsx` (`requireText`), `popover.tsx`, `menu.tsx` |
| Choice controls | `components/ui/radio-card.tsx`, `segmented.tsx`, `checkbox-list.tsx`, `tabs.tsx` (pill and underline), `split-button.tsx` |
| Forms | `components/ui/form-card.tsx`, `field.tsx`, `features/service-settings/setting-card.tsx` |
| Meters, copy | `components/ui/meter.tsx`, `copy-button.tsx` |
| Terminal | `features/shell/terminal.tsx`, `lib/stream.ts` (`openShell`), `api/mock/shell.ts` |
| Notifications | `lib/notifications.ts` (`NOTIFY_KINDS`, `useNotifications`) |
| Mock helpers | `api/mock/router.ts` (`json`, `problem`, `empty`), `needs(role)`, `db`, `resetMock()`, `audit` from `mock/org.ts` |

## 7. Verification
- **Each phase**, in `web/`:
  - `npx tsc --noEmit`.
  - The full `npx vitest run`, in the background, about 2 minutes, writing to a file under `/tmp/claude-1001/`.
  - `npm run build`.
- **Visual:** `npm run dev:mock` on 127.0.0.1:5173. Open the Transform page and the matching Vercel page (§1) side by side at 1280px. Walk the §1 checklist, clicking every button and menu in §3, in dark and light, plus a 390px check of each new page.
- **Flows to click through in Chrome:**
  1. Firewall: add IP, see Review Changes (1), Publish, see the audit entry.
  2. CDN: create a redirect route, toggle it, reorder it.
  3. Storage: create a Blob store, upload a file, connect it, see the env vars appear.
  4. Sandboxes: create a sandbox, open its shell, snapshot it.
  5. Observability: org row → service, then Explore query, then Add to Notebook.
  6. Alerts: create an alert, see the bell item.
- **Roles:** check with `localStorage.mock_role` set to viewer, developer and admin. Write controls are hidden or disabled with a tooltip below developer. Firewall publish and store delete require admin.

## Round 4 (the API contract)

Phase 21 put every request the dashboard makes into `control-plane/api/openapi.yaml` (126 mock routes, 75 of them new,
tagged `planned`), regenerated `src/api/schema.d.ts`, switched the hand-written wire types in `src/lib/*.ts` to aliases of
the schema, and added `tests/contract/openapi.test.ts`, which fails when the mock and the spec disagree.
`control-plane/api/API_REFERENCE.md` is generated by `npm run docs:api`.

Phase 23 gave Blob stores credentials: an S3-compatible key pair per store (Access Key ID public, secret shown once), read-write
and read-only tokens, a Keys page, a `.env.local` sheet that issues fresh credentials once, environments and token kind on the
connect dialogs (plus optional S3 variables), a Revoke Token notice on Projects, and a Store Access (private/public) card.
`PATCH stores/{sid}` now takes `name`, `access` or both. Connections report `token_kind` and `s3`; stores report `s3_endpoint`.

Phase 24 added sleep and wake. Settings `run.sleep.enabled` (bool) and `run.sleep.after` (5, 10, 15, 30 or 60 minutes) apply
at once, with no deployment, because the edge reads them. A plan without always-on (`always_on: false` in platform limits) is
always on the sleep schedule and capped at `sleep_after_max_min` (Hobby 15; Pro and Scale 60); turning sleep off there is a
402. `POST service-envs/{id}/wake` starts a sleeping service now. `GET .../instances` gains `sleep {enabled, after_min,
sleeping, slept_at, wake_p50_ms, wakes_24h}` and the instance state `sleeping`; a service environment has `sleeping` and
`slept_at`. The Metrics page has a Wake time chart from the series `wake_p50`, `wake_p95` (seconds) and `wakes` (count).
What the control plane must build: the edge holds requests for a sleeping app and signals a wake; the host agent keeps a
paused or checkpointed container and resumes it; each wake's duration is recorded.

Phase 25 added the pages around the person and the team. Account (`/account`, outside any team, with its own sidebar): Overview
(teams, invitations to accept or decline), Settings (default team, delete account), Authentication (linked sign-in methods, never
the last one removed) and Tokens (personal access tokens, shown once). Team settings: Billing (plan cards, hosted checkout,
portal, billing email), Spend Management, Invoices, Webhooks (signed, test send, delivery log), Deployment Protection,
Git and My Notifications, plus Delete Team and Leave Team on General. Projects can override protection and be deleted for good
(`POST projects/{id}/delete`; the existing `DELETE projects/{id}` still archives). Every "Upgrade" now opens
`/{org}/settings/billing`, and Hobby sees a promo card in the sidebar that stays closed for 30 days once dismissed. The plan
"Team" is now shown as "Pro" (id `team` is unchanged). Prices are drafts: Hobby $0, Pro $12, Scale $49 per team per month, two
months free when paid yearly; they live in `mock/account-seed.ts` and come back as `catalog` from `GET billing`.
Not built: the account-level Billing Information and Invoices pages Vercel has; billing belongs to the team here.

Phase 26 closed the remaining gaps from the Vercel comparison. Sandboxes: environment variables (set at creation, edited on a new
Environment tab; `PUT sandboxes/{id}/env`, secrets keep their value when sent without one and are never returned), Extend
(`POST sandboxes/{id}/extend`, +15 min or +1 h, up to the plan's new `sandbox_max_min`: 60 on Hobby, 300 on Pro and Scale), and
"Copy Prompt for Agent" on Get Started and on each sandbox. Firewall: the Overview Alerts card lists this service's alerts and links
to a pre-opened new-alert sheet, and Traffic has Add Filter (`filter=dim:value,...` on `firewall/traffic`, narrowing the chart and every
card). Storage: a Type filter on the stores list, and Upload now has a menu with Upload folder (keeps relative paths). Daemons: a time
range; Restarts counts inside it (`from`/`to` on `daemons`). Analytics: a UTM Parameters card (source, medium, campaign, term,
content) with click-to-filter. Not built: the OWASP ruleset, drag-reorder of firewall rules, the dotted CDN map, custom analytics events.

Phase 28 added the public site: `/` (home, for signed-out visitors; signed-in visitors go to their dashboard), `/home` (always), `/pricing`,
`/changelog`, `/help` and `/docs`. They sit outside the signed-in shell under one `MarketingLayout` (sticky header, mega footer, theme
control), load on demand, and live in `src/features/marketing/` (home sections, pricing, plan data, motion helpers) and
`src/features/docs/` (reader). Content is Markdown in `web/docs/<group>/<slug>.md` with `title`, `description`, `order` front matter
(groups: start, run, ship, observe, secure, manage, reference) and `web/docs/changelog/*.md` (`date`, `title`, `tag`), rendered with `marked`.
The sidebar's Storage "Documentation" and "SDK" links now open `/docs/storage`. Animations are CSS only (hero wake loop, rotating lines,
marquee, wake timeline, typing terminal, spotlight cards, scroll reveal, price tween) and all stop under `prefers-reduced-motion`, where
the page shows its finished state. `plans.ts` holds the public plan sheet; `tests/marketing/plans.test.ts` fails if it drifts from the mock
plan catalog or from `docs/limits.md`.
The "38 ms" median wake (`WAKE_MS` in `hero.tsx`) was seeded; since control-plane Phase 44 it is benchmarked (p50 20.8 ms, p95 27.1 ms, max 35.4 ms over 200 wakes on a development host) but still must come from production data before launch (Business_strategy.md §9).
Deviations from the plan: framework names are plain wordmarks, not logos; the docs REST API page is a short guide that points at
`control-plane/api/API_REFERENCE.md` (173 KB) instead of embedding it; the OG image is an SVG (`public/og.svg`), because there is no PNG
tooling here; the closing CTA copies `transform deploy` (the CLI is a Go binary, not an npm package).
Not built: annual-price toggle persistence, a Guides section beyond the docs pages. (The "Recently shipped" row came with the home redesign below.)

Home redesign (after Phase 43), measured against vercel.com's home page: the hero fills the first screen (grid backdrop, headline words
rising out of a blur, the rotator on the right at 1280px and up, the framework wall at its foot) and its one animation is now the wake core
in `hero.tsx`: a dim server box with a faint bloom; a request runs down a wire, the bloom flares, a ripple goes out, a lit edge circles the
box and the status reads "Woke in 38 ms"; the response leaves on the right; 7.4s loop, only while on screen. Each proof is a headline and
lead over a wide visual on a soft glow, with a side column holding one number and a "Features" list of docs links: proof 1 is a live service
page in miniature (status that sleeps and wakes, the response-time chart, a request log that streams), proof 2 runs the push through the
terminal and out on wires to three service cards (api builds and goes ready, web and docs say why they skipped; a replay button), proof 3
is the comparison table with the Hobby column lit. New: "Recently shipped", a bento of the five newest changelog entries
(`shipped.tsx`), each card with a small visual for its tag and a link to `/changelog#<id>`. "Everything you need" is a hairline grid, and
the closing call to action sits under a horizon that lights up. Scripted animation uses `motion` (added to the home chunk only: word
reveal, the status and log swaps, the number ticker); the rest is CSS in `marketing/home.css`, loaded with the home route. All of it stops
under `prefers-reduced-motion` and in jsdom, where every visual shows its finished frame. The "38 ms" is `WAKE_MS` (see above).

Phase 29 was the audit. `tests/sweep/routes.test.tsx` opens every route the router knows (about 100, taken from the router itself, so new pages
are covered the day they are added) and fails on a page with no `<h1>`, on "undefined", "NaN", "[object Object]", and on the error or not-found
screens: none found. A 390px sweep in Chrome (a 390px iframe, because the window cannot be made that narrow) of 41 pages, looking for anything
wider than the screen that is not inside a scroll area, found two: the pricing comparison table (its hidden "Included" labels escaped the
scroll area) and the log viewer's search box on `/design`; both fixed. The light theme was checked against vercel.com's own CSS variables:
gray 100 to 1000, bg 100 and 200 and the 8% rings already matched; gray-900 (40% to 30%), the strong ring (`--ds-alpha-400`),
blue-900, red-900 and the card shadow were corrected. The home page's type and spacing were measured against the spec (H1 64/64 at -3.84px,
H2 56/60 at -3.36px, 40px pill buttons, 64px header, 160px sections, 1280px container): all equal. Not checked: Safari and Firefox, a real phone,
and a screen reader pass. `API_REQUESTS.md` §6.12 now lists the control-plane work for phases 24 to 26.

Polish pass (2026-12-24), after a scan of every page, menu and dialog in Chromium with scroll bars showing, long names, both themes and
widths from 390 to 1920. Rules it left behind:
- **The path bar** lays out path, title and button side by side (container queries on the bar), so nothing can overlap. A narrow bar drops
  the title, then the project; deployment ids are shortened to their first block.
- **Deploys show themselves.** The control plane makes a deployment only when its build is done, so `lib/releases.ts` turns pushes and
  builds into rows ("Checking", "Queued", "Building", "Deploying", and failed or refused ones, which never become deployments).
  `usePendingReleases` polls (2 s while one moves, 10 s otherwise) and `lib/live.ts` refetches what an event makes out of date. All
  followers of the timeline share one event stream, reopened when the server ends it. `followDeploy` says when nothing was deployed and why.
- **Create Deployment** ticks the service it was opened from and then opens the service that was deployed (`afterDeploy`).
- **Static sites** show only what they have: `lib/service-type.ts` lists the container-only pages; the sidebar, its panels, Find, the
  service switcher, deployment tabs and overview cards follow it. Environment variables are among them, because the control plane gives
  them to neither a static build nor its files. An old link to such a page explains itself (`ContainerOnly`).
- **Menus** rows grow with their content (`MenuOption` for a choice with an explanation); **tabs** never scroll vertically; the main
  button of a sheet is always the primary one; loading is never shown as "none".
- Observability / Disks is built, and Builds of the organization lists services. The mock deploys the way the server does
  (`api/mock/pipeline.ts`).
