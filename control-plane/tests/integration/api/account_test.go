package api_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/auth"
)

var rePATValue = regexp.MustCompile(`^trf_pat_[A-Za-z0-9]{32}$`)

type tokenCreated struct {
	Token struct {
		ID, Name, Scope, Hint string
		LastUsedAt            *string `json:"last_used_at"`
		ExpiresAt             *string `json:"expires_at"`
	}
	Value string
}

func createToken(t *testing.T, by *actor, body map[string]any) tokenCreated {
	t.Helper()
	r := by.Do("POST", "/api/v1/me/tokens", body)
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var tc tokenCreated
	r.JSON(&tc)
	return tc
}

// A personal access token is shown once, stands for its owner like an API key, and when scoped to one team sees no
// other; it cannot mint more tokens, and revoking it stops it at once.
func TestPersonalAccessTokensStandForTheirOwnerWithinTheirScope(t *testing.T) {
	w := newWorld(t)
	createOrg(t, w.owner, "charlie")
	full := createToken(t, w.owner, map[string]any{"name": "laptop"})
	if !rePATValue.MatchString(full.Value) || full.Token.Scope != "full" || full.Token.Hint != full.Value[len(full.Value)-4:] || full.Token.ExpiresAt != nil {
		t.Fatalf("%+v", full)
	}
	scoped := createToken(t, w.owner, map[string]any{"name": "ci", "scope": "charlie", "expires_in_days": 30})
	if scoped.Token.Scope != "charlie" || scoped.Token.ExpiresAt == nil {
		t.Fatalf("%+v", scoped)
	}
	// The value is in no list, log or audit entry.
	if r := w.owner.Do("GET", "/api/v1/me/tokens", nil); r.Status != 200 || strings.Contains(r.Body, full.Value) || !strings.Contains(r.Body, `"laptop"`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if strings.Contains(w.app.Logs.String(), full.Value) || w.count(`select count(*) from audit_log where metadata::text like '%trf_pat_%'`) != 0 {
		t.Fatal("a token's value was logged or audited")
	}

	asFull := w.app.Bearer(full.Value)
	r := asFull.Do("GET", "/api/v1/me", nil)
	if r.Status != 200 || !strings.Contains(r.Body, `"auth_method":"api_key"`) || !strings.Contains(r.Body, `"alpha"`) || !strings.Contains(r.Body, `"charlie"`) {
		t.Fatalf("full: %d %s", r.Status, r.Body)
	}
	if r := asFull.Do("GET", "/api/v1/orgs/alpha/plan", nil); r.Status != 200 {
		t.Fatalf("full token in alpha: %d", r.Status)
	}
	asScoped := w.app.Bearer(scoped.Value)
	if r := asScoped.Do("GET", "/api/v1/orgs/charlie/plan", nil); r.Status != 200 {
		t.Fatalf("scoped token in its team: %d %s", r.Status, r.Body)
	}
	if r := asScoped.Do("GET", "/api/v1/orgs/alpha/plan", nil); r.Status != 404 {
		t.Fatalf("scoped token outside its team: %d", r.Status)
	}
	if r := asScoped.Do("GET", "/api/v1/me", nil); strings.Contains(r.Body, `"alpha"`) || !strings.Contains(r.Body, `"charlie"`) {
		t.Fatalf("scoped /me: %s", r.Body)
	}
	if r := asScoped.Do("POST", "/api/v1/orgs", map[string]string{"slug": "delta", "name": "D"}); r.Status != 403 {
		t.Fatalf("a scoped token created a team: %d", r.Status)
	}
	// Tokens are minted with a sign-in, not with a token.
	if r := asFull.Do("POST", "/api/v1/me/tokens", map[string]any{"name": "more"}); r.Status != 403 {
		t.Fatalf("a token minted a token: %d", r.Status)
	}
	if n := w.count(`select count(*) from personal_tokens where last_used_at is not null`); n != 2 {
		t.Fatalf("last used recorded for %d tokens", n)
	}

	// Bad input, in the dashboard's words.
	for _, c := range []struct {
		body map[string]any
		want string
	}{
		{map[string]any{"name": "   "}, "Give the token a name"},
		{map[string]any{"name": "x", "scope": "bravo"}, "A token covers every team you belong to"},
		{map[string]any{"name": "x", "expires_in_days": 0}, "A token lasts 1 to 365 days"},
	} {
		if r := w.owner.Do("POST", "/api/v1/me/tokens", c.body); (r.Status != 422 || !strings.Contains(r.Body, c.want)) && r.Status != 400 {
			t.Errorf("%v: %d %s", c.body, r.Status, r.Body)
		}
	}

	// An expired token is refused; a revoked one too, at once.
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update personal_tokens set expires_at = now() - interval '1 minute' where id = $1::uuid`, scoped.Token.ID); err != nil {
		t.Fatal(err)
	}
	if r := asScoped.Do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("expired: %d", r.Status)
	}
	if r := w.owner.Do("DELETE", "/api/v1/me/tokens/"+full.Token.ID, nil); r.Status != 204 {
		t.Fatalf("revoke: %d %s", r.Status, r.Body)
	}
	if r := asFull.Do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("revoked: %d", r.Status)
	}
	// Somebody else's token cannot be revoked by guessing its id.
	other := createToken(t, w.admin, map[string]any{"name": "adam's"})
	if r := w.owner.Do("DELETE", "/api/v1/me/tokens/"+other.Token.ID, nil); r.Status != 404 {
		t.Fatalf("another person's token: %d", r.Status)
	}
	if r := w.app.Bearer(other.Value).Do("GET", "/api/v1/me", nil); r.Status != 200 {
		t.Fatalf("the other token stopped working: %d", r.Status)
	}
	// A malformed or unknown token is a bad credential, not a server error.
	if r := w.app.Bearer(auth.PATPrefix+"short").Do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("malformed: %d", r.Status)
	}
}

// Adding somebody who has never signed in leaves an invitation (and a mail) for them; once they sign in they see it,
// and accepting makes them a member with the role they were invited as.
func TestAnInvitationWaitsForSomebodyWhoHasNotSignedInYet(t *testing.T) {
	w := newWorld(t)
	r := w.owner.Do("POST", "/api/v1/orgs/alpha/members", map[string]string{"email": "Nina@Example.test", "role": "developer"})
	if r.Status != 404 || !strings.Contains(r.Body, "An invitation is waiting for them") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if n := w.count(`select count(*) from mail_outbox where kind = 'invite' and to_addr = 'Nina@Example.test'`); n != 1 {
		t.Fatalf("%d invitation mails", n)
	}
	// Inviting again changes the role of the open invitation rather than adding a second.
	_ = w.owner.Do("POST", "/api/v1/orgs/alpha/members", map[string]string{"email": "nina@example.test", "role": "viewer"})
	if n := w.count(`select count(*) from invites where answered_at is null`); n != 1 {
		t.Fatalf("%d open invitations", n)
	}
	nina := newActor(t, w.app, "nina")
	var inv struct {
		Items []struct {
			ID   string
			Role string
			Org  struct{ Slug, Name string }
			By   string `json:"invited_by"`
		}
	}
	r = nina.Do("GET", "/api/v1/me/invites", nil)
	r.JSON(&inv)
	if r.Status != 200 || len(inv.Items) != 1 || inv.Items[0].Org.Slug != "alpha" || inv.Items[0].Role != "viewer" || inv.Items[0].By != "alice" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// Somebody else cannot take it.
	if r := w.outsider.Do("POST", "/api/v1/invites/"+inv.Items[0].ID+"/accept", nil); r.Status != 404 {
		t.Fatalf("an outsider accepted: %d", r.Status)
	}
	if r := nina.Do("POST", "/api/v1/invites/"+inv.Items[0].ID+"/accept", nil); r.Status != 200 || !strings.Contains(r.Body, `"slug":"alpha"`) {
		t.Fatalf("accept: %d %s", r.Status, r.Body)
	}
	if r := nina.Do("GET", "/api/v1/orgs/alpha/plan", nil); r.Status != 200 {
		t.Fatalf("not a member after accepting: %d", r.Status)
	}
	if role := w.count(`select count(*) from members m join users u on u.id = m.user_id where u.username = 'nina' and m.role = 'viewer'`); role != 1 {
		t.Fatal("wrong role")
	}
	if r := nina.Do("POST", "/api/v1/invites/"+inv.Items[0].ID+"/accept", nil); r.Status != 404 {
		t.Fatalf("accepted twice: %d", r.Status)
	}
	if n := w.count(`select count(*) from webhook_outbox where kind = 'member.added'`); n < 1 {
		t.Fatal("no member.added event for webhooks")
	}

	// Declining closes it without joining.
	_ = w.otherOwner.Do("POST", "/api/v1/orgs/bravo/members", map[string]string{"email": "olga@example.test", "role": "admin"})
	olga := newActor(t, w.app, "olga")
	r = olga.Do("GET", "/api/v1/me/invites", nil)
	r.JSON(&inv)
	if len(inv.Items) != 1 || inv.Items[0].Org.Slug != "bravo" {
		t.Fatalf("%s", r.Body)
	}
	if r := olga.Do("POST", "/api/v1/invites/"+inv.Items[0].ID+"/decline", nil); r.Status != 204 {
		t.Fatalf("decline: %d", r.Status)
	}
	if r := olga.Do("GET", "/api/v1/orgs/bravo/plan", nil); r.Status != 404 {
		t.Fatal("joined by declining")
	}
	if r := olga.Do("GET", "/api/v1/me/invites", nil); !strings.Contains(r.Body, `"items":[]`) {
		t.Fatalf("%s", r.Body)
	}
	// Somebody who has signed in is added at once, as before.
	if r := w.otherOwner.Do("POST", "/api/v1/orgs/bravo/members", map[string]string{"email": "nina@example.test", "role": "viewer"}); r.Status != 201 {
		t.Fatalf("an existing person: %d %s", r.Status, r.Body)
	}
}

func TestTheDefaultTeamIsOneOfYourTeams(t *testing.T) {
	w := newWorld(t)
	if r := w.viewer.Do("PATCH", "/api/v1/me", map[string]any{"default_org": "alpha"}); r.Status != 200 || !strings.Contains(r.Body, `"default_org":"alpha"`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := w.viewer.Do("PATCH", "/api/v1/me", map[string]any{"default_org": "bravo"}); r.Status != 422 || !strings.Contains(r.Body, "Pick one of the teams you belong to.") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// Leaving the team forgets it as the default.
	if r := w.owner.Do("DELETE", "/api/v1/orgs/alpha/members/"+w.viewer.ID.String(), nil); r.Status != 204 {
		t.Fatalf("remove: %d %s", r.Status, r.Body)
	}
	if r := w.viewer.Do("GET", "/api/v1/me", nil); !strings.Contains(r.Body, `"default_org":null`) {
		t.Fatalf("%s", r.Body)
	}
	if r := w.viewer.Do("PATCH", "/api/v1/me", map[string]any{"default_org": nil}); r.Status != 200 {
		t.Fatalf("clear: %d", r.Status)
	}
}

func TestSignInMethodsAndNotificationPreferences(t *testing.T) {
	w := newWorld(t)
	var ids struct {
		Items []struct {
			Provider, Label string
		}
		Available []string
	}
	r := w.owner.Do("GET", "/api/v1/me/identities", nil)
	r.JSON(&ids)
	if len(ids.Items) != 1 || ids.Items[0].Provider != "email" || ids.Items[0].Label != "alice@example.test" || strings.Join(ids.Available, ",") != "github,google" {
		t.Fatalf("%s", r.Body)
	}
	if r := w.owner.Do("POST", "/api/v1/me/identities/google", nil); r.Status != 200 || !strings.Contains(r.Body, w.app.IDP.Issuer()) {
		t.Fatalf("google: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("POST", "/api/v1/me/identities/github", nil); r.Status != 503 {
		t.Fatalf("github without the integration: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("POST", "/api/v1/me/identities/email", nil); r.Status != 409 {
		t.Fatalf("already linked: %d", r.Status)
	}
	if r := w.owner.Do("POST", "/api/v1/me/identities/myspace", nil); r.Status != 404 {
		t.Fatalf("unknown: %d", r.Status)
	}
	if r := w.owner.Do("DELETE", "/api/v1/me/identities/email", nil); r.Status != 409 || !strings.Contains(r.Body, "This is the only way you can sign in.") {
		t.Fatalf("last: %d %s", r.Status, r.Body)
	}
	// With GitHub linked, GitHub can be unlinked; the identity provider's method cannot be removed here.
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update users set github_user_id = 7, github_login = 'alice-gh', github_linked_at = now() where username = 'alice'`); err != nil {
		t.Fatal(err)
	}
	if r := w.owner.Do("DELETE", "/api/v1/me/identities/email", nil); r.Status != 409 || !strings.Contains(r.Body, "Transform ID") {
		t.Fatalf("identity's own: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("DELETE", "/api/v1/me/identities/github", nil); r.Status != 204 {
		t.Fatalf("unlink github: %d %s", r.Status, r.Body)
	}
	if n := w.count(`select count(*) from users where username = 'alice' and github_user_id is null`); n != 1 {
		t.Fatal("still linked")
	}

	// Preferences: the defaults, then what was saved.
	r = w.owner.Do("GET", "/api/v1/me/notification-prefs", nil)
	if r.Status != 200 || !strings.Contains(r.Body, `"invite":{"email":false,"in_app":true}`) {
		t.Fatalf("defaults: %s", r.Body)
	}
	on := map[string]bool{"in_app": true, "email": true}
	off := map[string]bool{"in_app": false, "email": false}
	prefs := map[string]any{"prefs": map[string]any{"deploy_failed": off, "alert_fired": on, "usage_80": on, "invite": on}}
	if r := w.owner.Do("PUT", "/api/v1/me/notification-prefs", prefs); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("GET", "/api/v1/me/notification-prefs", nil); !strings.Contains(r.Body, `"deploy_failed":{"email":false,"in_app":false}`) {
		t.Fatalf("saved: %s", r.Body)
	}
	if r := w.owner.Do("PUT", "/api/v1/me/notification-prefs", map[string]any{"prefs": map[string]any{"invite": on}}); r.Status != 400 {
		t.Fatalf("incomplete: %d", r.Status)
	}
	// Each person has their own.
	if r := w.dev.Do("GET", "/api/v1/me/notification-prefs", nil); !strings.Contains(r.Body, `"deploy_failed":{"email":true,"in_app":true}`) {
		t.Fatalf("another person's: %s", r.Body)
	}
}

// Deleting an account disables it here for good (the login belongs to transform-identity): it cannot sign in again,
// its tokens stop working, and a team it alone owns with other members has to be handed over first.
func TestDeletingYourAccount(t *testing.T) {
	w := newWorld(t)
	if r := w.dev.Do("DELETE", "/api/v1/me", map[string]string{"confirm": "nope"}); r.Status != 400 || !strings.Contains(r.Body, "Type your username, dana, to confirm.") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("DELETE", "/api/v1/me", map[string]string{"confirm": "alice"}); r.Status != 409 || !strings.Contains(r.Body, "Hand it over or delete it first.") {
		t.Fatalf("sole owner: %d %s", r.Status, r.Body)
	}
	tok := createToken(t, w.dev, map[string]any{"name": "script"})
	if r := w.app.Bearer(tok.Value).Do("DELETE", "/api/v1/me", map[string]string{"confirm": "dana"}); r.Status != 403 {
		t.Fatalf("a token deleted the account: %d", r.Status)
	}
	if r := w.dev.Do("DELETE", "/api/v1/me", map[string]string{"confirm": "dana"}); r.Status != 204 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("GET", "/api/v1/me", nil); r.Status == 200 {
		t.Fatal("a deleted account still signs in")
	}
	if r := w.app.Bearer(tok.Value).Do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("its token still works: %d", r.Status)
	}
	if n := w.count(`select count(*) from members m join users u on u.id = m.user_id where u.username = 'dana'`); n != 0 {
		t.Fatalf("still a member of %d teams", n)
	}
}
