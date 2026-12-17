// Package auth authenticates requests and answers "may this user do that".
//
// Credentials, in the order they are tried:
//
//  1. Authorization: Bearer <JWT>        an access token from transform-identity,
//     verified locally against its JWKS.
//  2. Authorization: Bearer tr_...       an identity API key (also X-API-Key),
//     checked by introspection with a short cache.
//  3. the session cookie                 set after an OIDC login; unsafe methods
//     also need the CSRF token.
//
// A request that carries an Authorization header never falls back to the cookie,
// so cookie-based CSRF cannot reach a bearer-authenticated route.
//
// Authorization is organization-scoped: see Role. A user who is not a member of an
// organization is told it does not exist, never that access is denied.
package auth
