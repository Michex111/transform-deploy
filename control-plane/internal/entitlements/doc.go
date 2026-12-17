// Package entitlements decides what an organization's plan allows.
//
// A plan is data (the plans table), not code: limits and feature flags in one JSON
// document. Handlers ask a Checker before they write, and the dashboard reads the
// same document through GET /orgs/{org}/plan, so what the UI offers and what the
// server enforces cannot drift apart.
//
// Adding a limit: add a field to Limits and a case to Limit/Feature below, set it in a
// migration, and call the Checker where the thing is created.
package entitlements
