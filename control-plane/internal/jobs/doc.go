// Package jobs is the background job runner (River, on the same Postgres).
//
// Jobs are inserted in the same transaction that records why they exist, so a
// push is never stored without its resolve job or a build row without its build
// job. Queues are per role: the api role runs "resolve"; the worker role (later)
// runs "build".
package jobs
