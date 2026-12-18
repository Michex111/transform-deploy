-- +goose Up
-- A platform administrator can suspend an organization: its sites answer 503, nothing in it can be changed
-- or started, and its running containers are left alone so that resuming is instant. The reason is shown
-- to the organization's members; who did it is kept for the audit trail.
alter table orgs
    add column suspended_at     timestamptz,
    add column suspended_reason text,
    add column suspended_by     uuid references users (id) on delete set null,
    add constraint orgs_suspended_reason_len check (suspended_reason is null or char_length(suspended_reason) <= 500);

-- The routers learn of a suspension (and of a new plan, which sets the organization's request limit) at once.
create trigger orgs_notify after update of suspended_at, plan_id on orgs
    for each statement execute function notify_routes();

-- +goose Down
drop trigger orgs_notify on orgs;
alter table orgs drop constraint orgs_suspended_reason_len,
    drop column suspended_by, drop column suspended_reason, drop column suspended_at;
