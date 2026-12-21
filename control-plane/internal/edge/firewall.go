package edge

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"html"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/firewall"
	"transform-deploy/control-plane/internal/protection"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// The firewall at the router: each service environment's live configuration (internal/firewall), Attack Mode, and
// the clients kept out by persistent actions, enforced in the dashboard's Execution Order. A challenge is a browser
// check: a page whose script finds a proof of work, after which a signed cookie lets the visitor through for an hour.

// FirewallPolicy is part "firewall" of a service environment's configuration.
type FirewallPolicy struct {
	Engine      *firewall.Engine
	Attack      bool
	AttackUntil time.Time // zero: until turned off
	Persistent  []PersistentEntry
	Keys        protection.Keys
}

// PersistentEntry is a client a persistent action keeps out.
type PersistentEntry struct {
	IP     netip.Addr
	Host   string
	Action string // deny or challenge
	Rule   string
	Ends   time.Time
	start  time.Time // when this router started it (its own copies only)
}

// FirewallSource loads every service environment's firewall. Compiled configurations are kept across reloads by
// version, so a reload caused by another tenant's change does not recompile them.
type FirewallSource struct {
	mu    sync.Mutex
	cache map[uuid.UUID]compiledFirewall
}

type compiledFirewall struct {
	version int64
	engine  *firewall.Engine
}

// Name implements ConfigSource.
func (*FirewallSource) Name() string { return "firewall" }

// Load implements ConfigSource.
func (s *FirewallSource) Load(ctx context.Context, st *store.Store) (map[uuid.UUID]any, error) {
	rows, err := st.ListLiveFirewalls(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	key, err := st.EnsurePlatformKey(ctx, db.EnsurePlatformKeyParams{Name: "edge", Key: protection.NewLinkKey()})
	if err != nil {
		return nil, err
	}
	keys := protection.NewKeys(key)
	pers, err := st.ListActivePersistent(ctx)
	if err != nil {
		return nil, err
	}
	byEnv := map[uuid.UUID][]PersistentEntry{}
	for _, p := range pers {
		byEnv[p.ServiceEnvID] = append(byEnv[p.ServiceEnvID], PersistentEntry{
			IP: p.Ip.Unmap(), Host: p.Host, Action: p.Action, Rule: p.RuleName, Ends: p.EndsAt,
		})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache == nil {
		s.cache = map[uuid.UUID]compiledFirewall{}
	}
	next := make(map[uuid.UUID]compiledFirewall, len(rows))
	out := make(map[uuid.UUID]any, len(rows))
	for _, r := range rows {
		c, ok := s.cache[r.ServiceEnvID]
		if !ok || c.version != r.Version {
			var cfg firewall.Config
			if err := json.Unmarshal(r.Live, &cfg); err != nil {
				return nil, err
			}
			eng, err := firewall.Compile(cfg)
			if err != nil {
				return nil, err
			}
			c = compiledFirewall{version: r.Version, engine: eng}
		}
		next[r.ServiceEnvID] = c
		p := &FirewallPolicy{Engine: c.engine, Attack: r.AttackEnabled, Persistent: byEnv[r.ServiceEnvID], Keys: keys}
		if r.AttackUntil != nil {
			p.AttackUntil = *r.AttackUntil
		}
		out[r.ServiceEnvID] = p
	}
	s.cache = next
	return out, nil
}

// PersistentReport is a persistent action a router started, for the control plane to record (and every router to
// enforce).
type PersistentReport struct {
	ServiceEnvID uuid.UUID `json:"service_env_id"`
	RuleID       string    `json:"rule_id"`
	RuleName     string    `json:"rule_name"`
	Type         string    `json:"type"`
	Action       string    `json:"action"`
	Host         string    `json:"host"`
	IP           string    `json:"ip"`
	Start        time.Time `json:"start"`
	End          time.Time `json:"end"`
}

// FirewallStage enforces the policies FirewallSource loads.
type FirewallStage struct {
	// Report sends a persistent action this router started to the control plane; nil keeps it on this router only.
	Report func(PersistentReport)
	// Live is how many routers share the traffic (rate limits are split between them); nil is one.
	Live func() int
	// Now is the clock (tests); nil is time.Now.
	Now func() time.Time

	mu       sync.Mutex
	counts   map[string]*window
	local    map[string]PersistentEntry // started here, until the control plane's copy arrives
	localEnv map[string]uuid.UUID
}

type window struct {
	start time.Time
	n     int
}

const (
	maxCounters        = 200_000
	challengeBits      = 16 // leading zero bits of the proof of work (about 65,000 tries)
	challengeTTL       = time.Hour
	challengeAskTTL    = 5 * time.Minute
	challengeCookie    = "__transform_check"
	challengePath      = "/_transform/challenge"
	purposeChallenge   = "challenge"
	purposeChallengeOK = "challenge-passed"
	localPersistGrace  = 30 * time.Second
)

func (f *FirewallStage) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

// envName is what the firewall's env attribute calls a deployment.
func envName(rt *Route) string {
	switch {
	case rt.IsDefault:
		return "production"
	case strings.EqualFold(rt.Environment, "staging"):
		return "staging"
	}
	return "preview"
}

func firewallRequest(x *Exchange) firewall.Request {
	r := x.R
	q := r.URL.Query()
	return firewall.Request{
		Path: r.URL.Path, RawPath: r.URL.EscapedPath(), Method: r.Method, UA: r.UserAgent(), Host: x.Route.Host,
		Env: envName(x.Route), Protocol: x.Facts.Protocol, Scheme: x.Facts.Scheme, Country: x.Facts.Country,
		BotName: x.Facts.Bot.Name, BotCategory: x.Facts.Bot.Category, BotVerified: x.Facts.Bot.Verified, IP: x.Facts.IP,
		Header: r.Header.Get, Query: q.Get,
		Cookie: func(name string) string {
			if c, err := r.Cookie(name); err == nil {
				return c.Value
			}
			return ""
		},
	}
}

// Serve implements Stage.
func (f *FirewallStage) Serve(x *Exchange) bool {
	pol, _ := x.Route.Env.Part("firewall").(*FirewallPolicy)
	if pol == nil || pol.Engine == nil {
		return false
	}
	now := f.now()
	attack := pol.Attack && (pol.AttackUntil.IsZero() || now.Before(pol.AttackUntil))
	se := x.Route.ServiceEnvID
	persisted := func(ip netip.Addr, host string) (string, string, bool) {
		for _, p := range pol.Persistent {
			if p.IP == ip.Unmap() && now.Before(p.Ends) && (p.Host == "" || strings.EqualFold(p.Host, host)) {
				return p.Action, p.Rule, true
			}
		}
		return f.localPersisted(se, ip, now)
	}
	d := pol.Engine.Decide(firewallRequest(x), attack, persisted, func(ruleID, key string, limit int, win time.Duration) bool {
		return f.over(se.String()+"|"+ruleID+"|"+key, limit, win, now)
	})
	x.FirewallAction, x.FirewallRule = d.Action, d.Rule
	x.SkipClientLimit = d.SystemBypass
	switch d.Action {
	case firewall.Denied:
		blockPage(x.W, http.StatusForbidden, "Access denied", "This request was blocked by the site's firewall.")
		return true
	case firewall.RateLimited:
		if d.Persist > 0 {
			f.persist(x, d, now)
		}
		x.W.Header().Set("Retry-After", "60")
		blockPage(x.W, http.StatusTooManyRequests, "Too many requests", "Slow down and try again in a moment.")
		return true
	case firewall.Challenged:
		if passedCheck(x, pol.Keys, now) {
			x.FirewallAction = firewall.Allowed
			return false
		}
		challengePage(x, pol.Keys, now)
		return true
	case firewall.Allowed:
		if d.Redirect != "" {
			to := strings.ReplaceAll(d.Redirect, ":path", strings.TrimPrefix(x.R.URL.Path, "/"))
			status := d.Status
			if status == 0 {
				status = http.StatusFound
			}
			http.Redirect(x.W, x.R, to, status)
			return true
		}
	}
	return false
}

// over counts one request against a fixed window and reports whether it went past the router's share of limit.
func (f *FirewallStage) over(key string, limit int, win time.Duration, now time.Time) bool {
	live := 1
	if f.Live != nil {
		live = max(f.Live(), 1)
	}
	share := (limit + live - 1) / live
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.counts == nil || len(f.counts) > maxCounters {
		f.counts = map[string]*window{}
	}
	w := f.counts[key]
	if w == nil || now.Sub(w.start) >= win {
		w = &window{start: now}
		f.counts[key] = w
	}
	w.n++
	return w.n > share
}

func (f *FirewallStage) localPersisted(se uuid.UUID, ip netip.Addr, now time.Time) (string, string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, p := range f.local {
		// After the grace the control plane's copy has reached every router, and only that copy counts (so removing
		// it in the dashboard ends it here too).
		if now.After(p.Ends) || now.Sub(p.start) > localPersistGrace {
			delete(f.local, k)
			delete(f.localEnv, k)
			continue
		}
		if f.localEnv[k] == se && p.IP == ip.Unmap() {
			return p.Action, p.Rule, true
		}
	}
	return "", "", false
}

// persist keeps a client a rate limit stopped out for the rule's time, here at once and on every router once the
// control plane has it.
func (f *FirewallStage) persist(x *Exchange, d firewall.Decision, now time.Time) {
	ip := x.Facts.IP
	if !ip.IsValid() {
		return
	}
	key := x.Route.ServiceEnvID.String() + "|" + ip.String() + "|" + d.RuleID
	f.mu.Lock()
	if f.local == nil {
		f.local, f.localEnv = map[string]PersistentEntry{}, map[string]uuid.UUID{}
	}
	_, known := f.local[key]
	if !known {
		f.local[key] = PersistentEntry{IP: ip.Unmap(), Host: x.Route.Host, Action: "deny", Rule: d.Rule, Ends: now.Add(d.Persist), start: now}
		f.localEnv[key] = x.Route.ServiceEnvID
	}
	f.mu.Unlock()
	if !known && f.Report != nil {
		f.Report(PersistentReport{ServiceEnvID: x.Route.ServiceEnvID, RuleID: d.RuleID, RuleName: d.Rule, Type: "rate_limit", Action: "deny",
			Host: x.Route.Host, IP: ip.String(), Start: now.UTC(), End: now.Add(d.Persist).UTC()})
	}
}

// ------------------------------------------------------------------------------------------------ browser check

func clientTag(x *Exchange) string {
	if x.Facts.IP.IsValid() {
		return x.Facts.IP.String()
	}
	return "-"
}

// passedCheck reports whether the visitor solved a browser check for this hostname from this address recently.
func passedCheck(x *Exchange, keys protection.Keys, now time.Time) bool {
	c, err := x.R.Cookie(challengeCookie)
	if err != nil {
		return false
	}
	claims, err := keys.Verify(purposeChallengeOK, c.Value, x.Route.Host, now)
	return err == nil && claims.Tag == clientTag(x)
}

// powOK reports whether sha256(token ":" answer) starts with challengeBits zero bits.
func powOK(token, answer string) bool {
	if len(answer) == 0 || len(answer) > 20 {
		return false
	}
	sum := sha256.Sum256([]byte(token + ":" + answer))
	h := hex.EncodeToString(sum[:])
	return strings.HasPrefix(h, strings.Repeat("0", challengeBits/4))
}

// ChallengeStage answers the browser check's form (the Reserved stage: it must work before the firewall, which
// would challenge it again).
type ChallengeStage struct {
	Now func() time.Time
}

// Serve implements Stage.
func (c *ChallengeStage) Serve(x *Exchange) bool {
	if x.R.URL.Path != challengePath {
		return false
	}
	pol, _ := x.Route.Env.Part("firewall").(*FirewallPolicy)
	if pol == nil || !pol.Keys.Valid() {
		return false
	}
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	w, r := x.W, x.R
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return true
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		blockPage(w, http.StatusBadRequest, "Browser check failed", "Reload the page to try again.")
		return true
	}
	tok, answer, back := r.PostForm.Get("token"), r.PostForm.Get("answer"), protection.SafeBack(r.PostForm.Get("back"))
	claims, err := pol.Keys.Verify(purposeChallenge, tok, x.Route.Host, now)
	if err != nil || claims.Tag != clientTag(x) || !powOK(tok, answer) {
		x.FirewallAction = firewall.Challenged
		blockPage(w, http.StatusForbidden, "Browser check failed", "Reload the page to try again.")
		return true
	}
	v, err := pol.Keys.Sign(purposeChallengeOK, protection.Claims{Host: x.Route.Host, Expires: now.Add(challengeTTL).Unix(), Mode: "check", Tag: clientTag(x)})
	if err != nil {
		blockPage(w, http.StatusInternalServerError, "Something went wrong", "Reload the page to try again.")
		return true
	}
	noStore(w)
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure whenever the visitor came over https; a router without TLS cannot set it
		Name: challengeCookie, Value: v, Path: "/", Expires: now.Add(challengeTTL), HttpOnly: true,
		Secure: x.Facts.Scheme == "https", SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, back, http.StatusSeeOther)
	return true
}

func blockPage(w http.ResponseWriter, status int, title, text string) {
	edgePage(w, status, title, text)
}

// challengePage serves the browser check: a script finds an answer whose hash with the signed token starts with
// zero bits, and posts it.
func challengePage(x *Exchange, keys protection.Keys, now time.Time) {
	w := x.W
	tok, err := keys.Sign(purposeChallenge, protection.Claims{Host: x.Route.Host, Expires: now.Add(challengeAskTTL).Unix(), Tag: clientTag(x)})
	if err != nil {
		blockPage(w, http.StatusInternalServerError, "Something went wrong", "Reload the page to try again.")
		return
	}
	if x.R.Method != http.MethodGet && x.R.Method != http.MethodHead {
		blockPage(w, http.StatusForbidden, "Browser check required", "Open this address in a browser to continue.")
		return
	}
	nb := make([]byte, 12)
	_, _ = rand.Read(nb)
	nonce := base64.RawStdEncoding.EncodeToString(nb)
	noStore(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-"+nonce+"'; form-action 'self'")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte(pageHead + `<title>Checking your browser</title></head><body><h1>Checking your browser</h1>` +
		`<p id="s">This takes a moment. It needs JavaScript.</p>` +
		`<form id="f" method="post" action="` + challengePath + `">` +
		`<input type="hidden" name="token" value="` + html.EscapeString(tok) + `">` +
		`<input type="hidden" name="answer" value="">` +
		`<input type="hidden" name="back" value="` + html.EscapeString(protection.SafeBack(x.R.URL.RequestURI())) + `"></form>` +
		`<script nonce="` + nonce + `">` + challengeScript + `</script></body></html>`))
}

// challengeScript is SHA-256 and the search for an answer, written for this page (no outside code is loaded).
const challengeScript = `(function(){
var K=[],H=[],n=2,c=0;function prime(p){for(var d=2;d*d<=p;d++)if(p%d===0)return false;return true}
function frac(x){return (x-Math.floor(x))*4294967296|0}
while(c<64){if(prime(n)){if(c<8)H[c]=frac(Math.pow(n,1/2));K[c]=frac(Math.pow(n,1/3));c++}n++}
function rr(x,b){return (x>>>b)|(x<<(32-b))}
function sha(s){var b=[],i,j,l=s.length;for(i=0;i<l;i++)b.push(s.charCodeAt(i)&255);b.push(128);while(b.length%64!==56)b.push(0);
var bits=l*8;for(i=7;i>=0;i--)b.push(i>=4?0:(bits>>>(i*8))&255);var h=H.slice(),w=new Array(64);
for(var o=0;o<b.length;o+=64){for(i=0;i<16;i++)w[i]=(b[o+i*4]<<24)|(b[o+i*4+1]<<16)|(b[o+i*4+2]<<8)|b[o+i*4+3];
for(i=16;i<64;i++){var s0=rr(w[i-15],7)^rr(w[i-15],18)^(w[i-15]>>>3),s1=rr(w[i-2],17)^rr(w[i-2],19)^(w[i-2]>>>10);w[i]=(w[i-16]+s0+w[i-7]+s1)|0}
var a=h[0],bb=h[1],cc=h[2],d=h[3],e=h[4],f=h[5],g=h[6],hh=h[7];
for(i=0;i<64;i++){var t1=(hh+(rr(e,6)^rr(e,11)^rr(e,25))+((e&f)^(~e&g))+K[i]+w[i])|0,t2=((rr(a,2)^rr(a,13)^rr(a,22))+((a&bb)^(a&cc)^(bb&cc)))|0;
hh=g;g=f;f=e;e=(d+t1)|0;d=cc;cc=bb;bb=a;a=(t1+t2)|0}
h[0]=(h[0]+a)|0;h[1]=(h[1]+bb)|0;h[2]=(h[2]+cc)|0;h[3]=(h[3]+d)|0;h[4]=(h[4]+e)|0;h[5]=(h[5]+f)|0;h[6]=(h[6]+g)|0;h[7]=(h[7]+hh)|0}
var out="";for(i=0;i<8;i++)out+=("00000000"+(h[i]>>>0).toString(16)).slice(-8);return out}
var f=document.getElementById("f"),t=f.token.value,z="` + "0000" + `",k=0;
function step(){for(var m=0;m<4000;m++,k++){if(sha(t+":"+k).slice(0,z.length)===z){f.answer.value=String(k);f.submit();return}}setTimeout(step,0)}
step()})();`

// PostPersistent is Report's usual implementation: it posts to the control plane through the router's telemetry.
func (t *Telemetry) PostPersistent(r PersistentReport) {
	body, err := json.Marshal(r)
	if err != nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := t.post(ctx, "/internal/edge/firewall", body, false); err != nil && t.Log != nil {
			t.Log.Warn("report persistent action", "service_env_id", r.ServiceEnvID, "err", err)
		}
	}()
}
