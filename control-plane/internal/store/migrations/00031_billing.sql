-- +goose Up
-- What each plan costs, in cents per month: paid monthly, or the monthly figure when paid yearly (two months free).
alter table plans
    add column price_cents        integer not null default 0 check (price_cents >= 0),
    add column annual_price_cents integer not null default 0 check (annual_price_cents >= 0);
update plans set price_cents = 1200, annual_price_cents = 1000 where id = 'team';
update plans set price_cents = 4900, annual_price_cents = 4083 where id = 'scale';

-- One row per organization that has billing details. A team without one is on its plan with the defaults.
create table billing_accounts (
    org_id            uuid primary key references orgs (id) on delete cascade,
    billing_email     text not null default '',
    interval          text not null default 'month' check (interval in ('month', 'year')),
    renews_at         timestamptz,
    provider          text not null default 'manual',
    provider_customer text,
    -- The card on file, as the payment provider describes it (never the number).
    card_brand        text,
    card_last4        text check (card_last4 ~ '^[0-9]{4}$'),
    card_exp_month    integer,
    card_exp_year     integer,
    -- Spend management: a monthly cap on usage beyond the plan, the percentages that send an alert, and whether
    -- reaching the cap pauses the team's sites. spend_alerted holds the percentages already sent this period.
    spend_limit_cents integer check (spend_limit_cents is null or spend_limit_cents >= 100),
    spend_alerts      integer[] not null default '{75,100}',
    pause_at_limit    boolean not null default false,
    spend_alerted     integer[] not null default '{}',
    period_start      timestamptz not null default date_trunc('month', now()),
    -- Set while the team is paused for reaching its spend limit: its sites answer 503 until the limit is raised,
    -- removed, or a new period starts. Not an operator's suspension: the team can still change its billing.
    paused_at         timestamptz,
    updated_at        timestamptz not null default now()
);
create trigger billing_accounts_notify after insert or update of paused_at or delete on billing_accounts
    for each statement execute function notify_routes();

create sequence invoice_number_seq;
create table invoices (
    id           uuid primary key default gen_random_uuid(),
    org_id       uuid not null references orgs (id) on delete cascade,
    number       text not null unique,
    issued_at    timestamptz not null default now(),
    amount_cents integer not null check (amount_cents >= 0),
    status       text not null default 'paid' check (status in ('paid', 'open', 'void')),
    plan_id      text not null,
    plan_name    text not null,
    interval     text not null check (interval in ('month', 'year')),
    period_start timestamptz not null,
    period_end   timestamptz not null,
    billed_to    text not null default ''
);
create index invoices_org on invoices (org_id, issued_at desc);

-- Usage thresholds already announced (usage.threshold), so each is sent once per day.
create table usage_alerts (
    org_id  uuid not null references orgs (id) on delete cascade,
    what    text not null,
    day     date not null,
    primary key (org_id, what, day)
);

-- +goose Down
drop table usage_alerts;
drop table invoices;
drop sequence invoice_number_seq;
drop table billing_accounts;
alter table plans drop column annual_price_cents, drop column price_cents;
