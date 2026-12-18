// Package retention keeps the tables that only grow from growing for ever: the timeline and deployment
// history (kept as long as the organization's plan says), the audit log and hosts' own events (kept as
// long as the platform's settings say).
//
// An expired row is first written, in batches, to object storage as gzipped newline-delimited JSON, with an
// index row in archive_batches, and only then deleted, by the ids that were written. A run that stops between
// the two repeats the batch at the next run and replaces the same object, so nothing is lost; the one thing a
// crash can cost is a row stored twice. With no object storage, nothing is deleted unless the operator says
// so (CP_RETENTION_WITHOUT_ARCHIVE).
package retention
