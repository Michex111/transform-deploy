-- +goose Up
-- A project's own name and whether commits get a check run; and two ways past deployment protection for machines.
alter table projects add column display_name text check (char_length(display_name) between 1 and 64),
    add column commit_checks boolean not null default true;
alter table project_protection add column bypass_hash text, add column trusted_ips text[] not null default '{}';

-- +goose Down
alter table project_protection drop column trusted_ips, drop column bypass_hash;
alter table projects drop column commit_checks, drop column display_name;
