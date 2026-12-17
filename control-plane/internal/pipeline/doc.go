// Package pipeline turns a push into decisions. For one push it reads
// transform.yaml at the pushed commit, evaluates every service against its
// watched folders (content keys, see internal/watch), records what to do for
// each service in each environment, queues builds that are needed, and reports
// the outcome as a check run on the commit.
//
// It never deploys. Deploying is a later step that consumes the decisions.
//
// Resolving is idempotent: running it twice for the same push (a retried job)
// produces the same rows, reuses queued builds and the same check run.
package pipeline
