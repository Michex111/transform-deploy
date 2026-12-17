// Package gitprovider talks to the Git hosting service. Today that is a GitHub
// App; the Provider interface keeps the rest of the control plane (pipeline,
// API) independent of it.
//
// Credentials, from most to least powerful:
//
//   - the app's private key signs short-lived JWTs that identify the app itself;
//   - an installation token (one hour, cached) acts inside one organization's
//     installation, and is requested with only the permissions its purpose needs
//     (ScopeResolve can write check runs; ScopeBuild can only read code, because
//     builds run untrusted code);
//   - a user token proves what one person can access, is used once during
//     connecting a repository, and is never stored.
//
// Nothing in this package logs a token, a key or a response body.
package gitprovider
