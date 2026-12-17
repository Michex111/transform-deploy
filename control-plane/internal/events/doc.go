// Package events is the timeline of what happens to an organization's projects and services.
//
// Writing: call Record with the transaction's queries, in the same transaction as the change
// being described, so the timeline can never claim something that was rolled back or miss
// something that committed. Reading: the API lists events newest first and follows them live
// (Bus wakes streams; the table is the source of truth, and a cursor is just an event id).
//
// Adding an event kind: add a constant and an entry in kinds below, and add it to the Kind enum
// in api/openapi.yaml. A test fails until the two agree, so clients can rely on the enum.
package events
