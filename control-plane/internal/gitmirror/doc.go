// Package gitmirror reads trees, diffs and files from git repositories using
// the git binary, and keeps blobless bare mirrors of remote repositories.
//
// Why the git binary and why blobless: the control plane only needs file
// names, modes and blob ids to decide what changed, never file contents, so a
// mirror fetched with --filter=blob:none stays small even for large monorepos.
// The one file it does read, transform.yaml, is fetched on demand.
//
// Every git call runs with a fixed, minimal environment, no user or system
// config, no hooks, no prompts, and a restricted set of transport protocols.
// Credentials never appear in argv: a token is handed to a credential helper
// through the child's environment.
package gitmirror
