# Transform: business strategy

> **Status: DRAFT, v0.1.** This is the business source of truth for Transform. Anything marked **DRAFT** is a proposal the
> owner can change; anything marked **MEASURE** is a number we must not publish until we have measured it.
> Plan numbers are taken from the dashboard's plan catalog (`web/src/api/mock/data.ts`, `platform.ts`, `account-seed.ts`),
> so the product, the pricing page and this file stay in step. If you change a number here, change it there.

---

## 1. Positioning

**One line:** *The free plan that behaves like Pro.*

Transform is a deploy platform for apps, APIs and side projects. A push to GitHub deploys only the services whose files
changed. On the free plan, services **sleep when idle and wake in milliseconds**, so a portfolio project feels always-on
and costs nothing.

**The promise, in three claims we can each prove in the product:**

1. **Free, and useful.** The Hobby plan has a custom domain, logs, a firewall, a blob store and a sandbox. It is a real
   plan, not a trial.
2. **Fast from sleep.** The first request after idle is answered in milliseconds. The dashboard shows the wake time
   (Observability, Wake time) and the home page quotes it. **MEASURE** before we print a number anywhere public.
3. **Small steps up.** Pro costs the price of a lunch, per team (not per seat), and gives the few things a growing project
   needs first: always-on, longer logs, analytics, more room.

**What we are not:** a hyperscaler console, a framework, or a "free until you succeed, then a surprise bill" trap.
There is a hard spend limit, on by default.

### Who it is for

| Segment | Who | What they want | What we give them |
|---|---|---|---|
| **Primary** | Developers with portfolio and side projects, students, people job-hunting | A live URL that does not look dead, a custom domain, no card | Hobby: sleep-and-wake, custom domain, logs, firewall, blob, sandbox |
| **Secondary** | Small teams that outgrow free | Always-on, a few more services, analytics, a teammate or two | Pro: $12 per team, free viewer seats, always-on option |
| **Tertiary** | Agent builders and tool makers | Disposable, isolated runtimes with env vars and a shell | Sandboxes with env vars, extend, and "Copy Prompt for Agent" |

The marketing tilts **slightly** toward the free-plan buyer who wants basic Pro advantages. The headline is about free;
the second line is about being fast; Pro is mentioned honestly as the next step, never pushed.

---

## 2. What Vercel's site teaches (study of vercel.com, home, pricing and docs)

Observed on vercel.com, December 2026. We borrow structure and discipline, never copy, brand or customer claims.

### Home page
- **One bold headline, one motion.** A 64px, weight 400, tightly tracked H1 and a single animated visual in the hero.
  Everything else on the page is still. Emphasis comes from size and whitespace, not colour.
- **Rotating "for X" lines** speak to several audiences without splitting the page.
- **Two buttons only:** a white primary and a dark secondary. The same pair repeats at the bottom.
- **Logo wall** straight under the hero: proof before explanation.
- **Three proof sections.** Each pairs a big headline, a customer number and a feature list that links into the docs.
  The marketing page is a table of contents for the documentation.
- **"Recently shipped"** grid: the changelog is part of the pitch.
- **Mega footer** that maps every product to its docs page, with a live status line.

### Pricing
- Leads with **Hobby $0**, then **Pro** with a promotional hook, then Enterprise by contact.
- Pro is priced **per seat**, with usage on top. Free viewer seats are offered on the paid plan only.
- **"Cold start prevention" is a Pro feature.** On the free plan a sleeping app wakes slowly. This is the gap we use.

### Docs
- Organised by job, not by product: start, build, run, observe, secure, manage, reference.
- Every dashboard screen has a "Learn more" link into a docs page. Docs pages link back to the dashboard.
- A REST API reference, a CLI reference and templates sit in the same navigation.

### What we do differently
| Vercel's choice | Our choice | Why it fits us |
|---|---|---|
| Cold-start prevention gated to paid | Millisecond wake **on free**; always-on is the paid upgrade | The free plan is our marketing |
| Per-seat paid pricing | **Per team**, viewers free | Side projects have one owner and a few friends |
| Usage-based overage | **Hard spend limit**, on by default | Students must never see a surprise bill |
| Object storage as an add-on | **S3-compatible keys** on every plan with a store | Portability is a trust signal |
| Rebuild on every push | **Only changed services deploy** (content keys) | Saves the user's time and our build cost |

---

## 3. Differentiators and the proof for each

| Differentiator | Proof we show | Where it lives |
|---|---|---|
| **Wakes in milliseconds on free** | A live "median wake" stat and a wake-time chart (p50, p95) | Home page proof section 1; Observability |
| **Free custom domain** | Domains page, free on Hobby (3) | Dashboard, pricing table |
| **Pro basics on free** | A comparison table: Transform Hobby against a typical free tier | Home page proof section 3; `/pricing` |
| **Free viewer seats** | Members page shows viewers as free | Pricing, Members |
| **Predictable bills** | Spend limit with a pause switch, on by default | Billing, Spend management |
| **S3 keys, not lock-in** | Blob "Keys" page: key pair, read-write and read-only tokens, `.env.local` | Storage docs |
| **Monorepo-aware deploys** | Deployment list showing "Skipped: no watched changes" | Home page proof section 2 |
| **Agent-ready sandboxes** | Env vars, extend timeout, "Copy Prompt for Agent" | Sandboxes |

---

## 4. Plans and pricing (**DRAFT**)

Prices are proposals. Limits below are the ones the dashboard enforces today. Items marked ◇ are proposed here and are
**not yet modelled** in the mock or the API; they need a limit added before they can be sold.

| | **Hobby** | **Pro** (internal id `team`) | **Scale** |
|---|---|---|---|
| **Price** | **$0** | **$12 / month per team** ($10 / month billed yearly) | **$49 / month** ($40.83 / month billed yearly) |
| Seats | 1 member + free viewers ◇ | Unlimited members, viewers free ◇ | Same |
| Services | 3 | 25 | 200 |
| Instance sizes | nano | nano, small, medium | nano to large |
| Sleep when idle | Sleeps after 15 min (fixed), wakes in ms | Optional **always-on**; sleep after 5 to 60 min | Same as Pro |
| Custom domains | 3 | 25 | 200 |
| Disk per service | 1 GB | 20 GB | 200 GB |
| Service shell | No (a Pro basic) | Yes | Yes |
| Concurrent builds | 1 | 3 | 10 |
| Builds per day | 20 | 200 | 2,000 |
| Edge requests per second | 20 | 200 | 2,000 |
| Log retention | 3 days | 14 days | 30 days |
| Metrics retention | 3 days | 30 days | 90 days |
| Event retention | 7 days | 30 days | 90 days |
| Firewall rules / rate limits / IP blocks | 3 / 1 / 10 | 40 / 5 / 100 | 100 / 20 / 500 |
| Blob stores | 1 | 5 | 25 |
| Blob storage size ◇ | 1 GB | 100 GB | 1 TB |
| Sandboxes | 1 at a time, 60 min max | 10, 300 min max | 50, 300 min max |
| Observability Plus, notebooks, alerts | No | Yes (20 notebooks, 10 alerts) | Yes (100, 50) |
| Web Analytics, Speed Insights | No | Yes | Yes |
| Deployment protection | No | Yes | Yes |
| Spend limit | Fixed by plan | Configurable, on by default | Configurable, on by default |
| Support | Community | Email | Priority |

**Display name:** the internal plan id is `team`; the **display name is "Pro"** everywhere (dashboard, docs, invoices).

**Why $12 and $49:** the gap between free and the first paid step should feel smaller than a streaming subscription.
Pro is priced **per team, not per seat**, so a solo developer and a three-person studio pay the same. Scale exists so
Pro can stay cheap and honest: heavy users self-select upward. Both figures are **DRAFT**; revisit once we know cost
per sleeping app (§9).

**Annual billing:** two months free (Pro $120 a year, Scale $490 a year). The pricing page animates the number when the
toggle changes.

---

## 5. Pricing psychology and emphasis

- **Lead with free, show Pro as a reasonable step.** The Hobby card is the first card and has the primary button.
- **A comparison table, not a feature wall.** The first rows are the ones where we beat a typical free tier: custom
  domains, wake time, firewall, disk. A teal tick marks what is free here.
- **"No credit card"** sits under the primary button, in 13px muted text.
- **Name the limit before the user hits it.** Usage meters in the dashboard turn amber near a limit and then offer Pro.
  The upgrade prompt appears in context (a disabled control with "Upgrade"), never as a pop-up.
- **The sidebar promo card** is shown only on Hobby, says what Pro adds ("Keep services awake"), can be dismissed, and
  returns after 30 days.
- **No dark patterns:** no countdowns, no fake scarcity, cancel is one click, downgrade keeps data.

---

## 6. Funnel and metrics

```
visit → Deploy now → sign up with GitHub → import repo → first deploy (< 1 minute)
      → custom domain → second project → limit near → upgrade
```

| Stage | Event | What we watch |
|---|---|---|
| Visit | `home_view`, `pricing_view` | Visitors, source (UTM), scroll depth |
| Intent | `cta_click` (Deploy now, See pricing) | Click rate per section |
| Signup | `signup_complete` | Visit-to-signup rate, GitHub share |
| Activation | `first_deploy_succeeded` | **Time to first deploy** (target: under 1 minute from import) |
| Habit | `second_project`, `domain_added`, `deploy_7d` | Weekly active teams |
| Upgrade | `limit_near_shown`, `upgrade_click`, `checkout_success` | Free-to-Pro conversion |
| Health | `wake_ms` p50 and p95, `deploy_fail_rate` | The promise: ms wake |

**Activation matters more than signups.** A signup that never deploys is noise. The home page, the onboarding and the
docs all point at one outcome: a live URL.

---

## 7. Content and docs strategy

**Docs information architecture** (borrowed from Vercel's job-based layout):

| Group | Contents |
|---|---|
| **Start** | Getting started, deploy from GitHub, `transform.yaml` |
| **Run** | Sleep and wake, instances, disks, shell, env vars, domains |
| **Ship** | Deployments, monorepos and watched folders, rollbacks, CLI |
| **Observe** | Logs, metrics, traces, alerts, analytics, speed insights |
| **Secure** | Firewall, deployment protection, access tokens, webhooks |
| **Manage** | Teams, members and roles, billing, spend limit |
| **Reference** | REST API (from `control-plane/api/API_REFERENCE.md`), CLI, limits |

**Rules:** every dashboard "Learn more" link goes to a page here; every page ends with "Open in dashboard".

**First guides to write** (the ones that sell the free plan):
1. Deploy a portfolio for free
2. Sleep and wake, explained (what happens in the first 50 ms)
3. Deploy only what changed: monorepos
4. Use S3-compatible storage with your own tools
5. Give an AI agent a sandbox

**Changelog:** public, dated, one short entry per shipped feature. It feeds the home page's "Recently shipped" row.

---

## 8. Channels and growth loops

- **"Deployed on Transform" badge** for README files and site footers (links back to the home page).
- **Templates:** a starter per framework, each deployable in one click. Later.
- **Guides** on developer blogs and communities, written as real tutorials with the free plan.
- **Student and bootcamp program:** a verified email grants Pro-level always-on for a limited number of services. **DRAFT**.
- **Referral credit:** one free month of Pro for each team that gets a first deploy through your link. **DRAFT**.
- **Open source:** free Pro for maintainers of public projects with a published criterion. **DRAFT**.
- **Showcase:** a gallery of real portfolio sites, with permission.

---

## 9. Economics, abuse and risks

**Principle:** a sleeping app should cost almost nothing, so a generous free plan is affordable. That claim must be
measured before it is believed.

| Risk | Why it matters | Mitigation |
|---|---|---|
| **Cost per sleeping app** | The whole model depends on it being tiny | **MEASURE** disk, memory held for checkpoints, and edge cost per sleeping service; set Hobby limits from the result |
| **Wake latency promise** | We sell "milliseconds"; slow wakes break trust | **MEASURE** p50 and p95 under load; publish only measured numbers; show them live |
| **Free-tier abuse** (crypto miners, spam, proxies) | Costs money and gets IP ranges blocked | Edge rate limit per plan, nano instances on Hobby, sleep when idle, firewall defaults, abuse reporting, human review of flagged accounts |
| **Untrusted code** | Multi-tenant platform | Isolated builds and runtimes, per-org scoping (see `control-plane/PLAN.md`) |
| **Free users never convert** | Revenue | Accept it; free is marketing. Convert on genuine limits (always-on, retention, analytics, room) |
| **Pricing too low** | Cannot fund support | Revisit prices after 90 days of real cost data; grandfather early teams |
| **Dependence on GitHub** | One login path | Email login via transform-identity; GitLab later |

---

## 10. Open items: where the product and this document disagree

These are decisions for the owner. None is a bug; each needs a choice.

1. **Shell on Hobby: decided, stays gated.** The service shell is a Pro feature (`shell: false` on Hobby, as built). It is one of the "basic Pro advantages" the free plan points toward. Sandboxes still include a shell on every plan.
2. **Seats and free viewers.** The dashboard has roles (viewer, developer, admin, owner) but no seat count or seat price.
   The "1 member + free viewers" and "viewers free" lines need a member limit on the plan.
3. **Blob size limits.** Store counts exist; byte limits do not. Add `blob_max_gb` per plan.
4. **Sleep wording on Pro.** Today Pro can turn sleep off (always-on). Decide whether always-on is a per-service toggle
   with a cap (recommended: up to 3 always-on services on Pro) or unlimited.
5. **Student and referral programs** are ideas only; nothing exists in the product.
6. **Support tiers** are copy only; there is no support surface in the app besides Help.

---

## 11. Brand and voice

- **Voice:** plain, confident, short. Sentence-case labels. No exclamation marks. One sentence says what it does, the next
  says what to do. (Same rule as the dashboard's "Copy and tone".)
- **Look:** black and white, hairline borders, Geist for type, Geist Mono for labels and numbers. One accent for
  "awake" (teal) and one for links and "new" (blue). Dark theme first; light must be equally polished.
- **Motion:** one hero animation (a request wakes a sleeping server), gentle reveals on scroll, nothing that blocks
  reading. All motion stops under reduced-motion settings.
- **Words we use:** deploy, wake, sleep, changed, free. **Words we avoid:** "serverless" as a headline, "revolutionary",
  "unlimited", anything we cannot back with a limit.

### Home page copy (working)

| Slot | Copy |
|---|---|
| Announcement | New · S3-compatible storage is here · Read more |
| H1 | Ship it free. It wakes in milliseconds. |
| Lead | Deploy apps, APIs and portfolio projects. Your services sleep when idle and answer the next request before anyone notices. |
| Primary / secondary | Deploy now · See pricing |
| Under buttons | No credit card. Custom domain included. |
| Rotating lines | For portfolio projects · For side-project APIs · For small teams |
| Proof 1 | Sleeps for free. Wakes in milliseconds. |
| Proof 2 | Push a monorepo. Only what changed deploys. |
| Proof 3 | Pro features on the free plan. |
| Closing | Deploy your next idea for free. |

The page layout, type scale and animations are specified in the implementation plan (Phase 28) and measured against
vercel.com, then adjusted for this pitch.

---

## 12. How this document is used

- **Product** reads §4 and §10 before changing a plan limit.
- **Frontend** reads §11 for copy and the home page, and §4 for the pricing page.
- **Backend** reads §4 and §10 for the limits that must exist in `entitlements.Limits`.
- **Marketing** reads §1, §3 and §8, and publishes nothing marked **MEASURE** until it is measured.
- Review this document at each phase boundary and after the first 90 days of real usage data.
