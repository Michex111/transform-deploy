-- +goose Up
-- Hosts describe themselves in Hello (CPUs, memory, private address, labels). An administrator can
-- still set any of these by hand; `overridden` names the fields they set, and a Hello never
-- replaces those.
alter table hosts add column overridden text[] not null default '{}'
    check (overridden <@ array['cpus', 'mem_total', 'private_ip', 'labels']);

-- +goose Down
alter table hosts drop column overridden;
