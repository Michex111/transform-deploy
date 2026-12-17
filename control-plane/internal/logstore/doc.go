// Package logstore keeps what running containers wrote: one row per line, in a table partitioned by
// day, searchable by substring, expired by the plan's retention and archived to object storage on its
// way out.
//
// Lines arrive from the agent gateway (Append) and are read by the API (Query). Maintain is the
// janitor: it makes tomorrow's partition before anyone needs it, and archives and drops the days that
// every organization's retention has passed.
package logstore
