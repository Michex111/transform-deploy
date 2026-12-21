-- +goose Up
-- Deleting a project or an organization is marked first, so that it is gone for the API and the routers at once;
-- the "deletions" task then stops its containers, removes its disks from their hosts, deletes its files from object
-- storage and its rows that have no foreign keys (logs, metrics, request log, spans, vitals), and last its rows.
alter table projects add column deleting_at timestamptz, add column deletion_stopped_at timestamptz;
alter table orgs add column deleting_at timestamptz, add column deletion_stopped_at timestamptz;
create index projects_deleting on projects (deleting_at) where deleting_at is not null;
create index orgs_deleting on orgs (deleting_at) where deleting_at is not null;

-- +goose Down
drop index orgs_deleting;
drop index projects_deleting;
alter table orgs drop column deletion_stopped_at, drop column deleting_at;
alter table projects drop column deletion_stopped_at, drop column deleting_at;
