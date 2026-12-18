-- +goose Up
-- How many requests a second the routers together serve for one organization, by plan. Past it a
-- request is answered 429, so one tenant's traffic cannot crowd the others out of a shared router.
-- Unlike the other limits, a plan that lacks the key (or says 0 or -1) is not limited here: a router
-- that refused every request of a plan written before this existed would be an outage, not a limit.
update plans set limits = limits || '{"edge_requests_per_sec": 50}'::jsonb   where id = 'free';
update plans set limits = limits || '{"edge_requests_per_sec": 500}'::jsonb  where id = 'starter';
update plans set limits = limits || '{"edge_requests_per_sec": 5000}'::jsonb where id = 'pro';

-- +goose Down
update plans set limits = limits - 'edge_requests_per_sec';
