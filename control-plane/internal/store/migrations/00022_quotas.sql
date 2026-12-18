-- +goose Up
-- Two more plan limits, for what one organization can cost the platform beyond what it runs:
--   builds_per_day  builds started in the last 24 hours (a build is minutes of a builder's CPU);
--   max_domains     custom domains in the whole organization (each one asks a certificate
--                   authority for a certificate, and those have rate limits of their own).
-- A plan written before a limit existed reads it as zero (nothing allowed), so these are set here.
update plans set limits = limits || '{"builds_per_day": 50,   "max_domains": 10}'::jsonb  where id = 'free';
update plans set limits = limits || '{"builds_per_day": 300,  "max_domains": 50}'::jsonb  where id = 'starter';
update plans set limits = limits || '{"builds_per_day": 2000, "max_domains": 200}'::jsonb where id = 'pro';

-- +goose Down
update plans set limits = limits - 'builds_per_day' - 'max_domains';
