package edge

import (
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

// Facts are what the router knows about who sent a request, worked out once per request and used by the firewall,
// deployment protection and the request log.
type Facts struct {
	IP       netip.Addr // the client; invalid when it cannot be told
	Country  string     // two letters, or "" when unknown
	ASN      int
	ASName   string
	Bot      Bot
	Scheme   string // http or https, as the client used it
	Protocol string // HTTP/1.1, HTTP/2 or HTTP/3
}

// IPText is the client address as text ("" when unknown).
func (f Facts) IPText() string {
	if !f.IP.IsValid() {
		return ""
	}
	return f.IP.String()
}

// Bot is what a user agent says it is.
type Bot struct {
	Name     string // "" for a person's browser
	Category string // search_engine, ai_crawler, preview, monitor, automation
	// Verified is true only when the address is one the bot's operator publishes, so a crawler cannot be faked by its
	// user agent alone.
	Verified bool
}

// GeoInfo is where an address is.
type GeoInfo struct {
	Country string
	ASN     int
	ASName  string
}

// Geo says where a client is. The router has no address database of its own: the default reads what a fronting proxy
// that looked it up wrote in headers (only when that proxy is trusted), and an empty answer means unknown.
type Geo interface {
	Lookup(r *http.Request, ip netip.Addr) GeoInfo
}

// HeaderGeo reads the location a trusted fronting proxy put in request headers (CP_EDGE_GEO_*_HEADER). Empty names
// read nothing.
type HeaderGeo struct {
	Country, ASN, ASName string
}

// Lookup implements Geo.
func (g HeaderGeo) Lookup(r *http.Request, _ netip.Addr) GeoInfo {
	var out GeoInfo
	if g.Country != "" {
		if c := strings.ToUpper(strings.TrimSpace(r.Header.Get(g.Country))); len(c) == 2 && c[0] >= 'A' && c[0] <= 'Z' && c[1] >= 'A' && c[1] <= 'Z' {
			out.Country = c
		}
	}
	if g.ASN != "" {
		if n, err := strconv.Atoi(strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(r.Header.Get(g.ASN))), "AS")); err == nil && n > 0 {
			out.ASN = n
		}
	}
	if g.ASName != "" {
		out.ASName = clip(strings.TrimSpace(r.Header.Get(g.ASName)), 120)
	}
	return out
}

// Bots says whether a request comes from a bot.
type Bots interface {
	Classify(ua string, ip netip.Addr) Bot
}

// KnownBots classifies by user agent from a table built into the router, and verifies the crawlers whose address
// ranges are published and built in. A crawler whose ranges are not built in is never verified, so Attack Mode
// challenges it.
type KnownBots struct{}

type botPattern struct {
	re       *regexp.Regexp
	name     string
	category string
	ranges   []netip.Prefix
}

func prefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(cidrs))
	for i, c := range cidrs {
		out[i] = netip.MustParsePrefix(c)
	}
	return out
}

// botTable is checked in order; the first match names the bot.
var botTable = []botPattern{
	{regexp.MustCompile(`(?i)googlebot|google-inspectiontool|googleother`), "Googlebot", "search_engine", prefixes("66.249.64.0/19")},
	{regexp.MustCompile(`(?i)bingbot|msnbot`), "Bingbot", "search_engine", prefixes("157.55.39.0/24", "207.46.13.0/24", "40.77.167.0/24")},
	{regexp.MustCompile(`(?i)duckduckbot`), "DuckDuckBot", "search_engine", nil},
	{regexp.MustCompile(`(?i)applebot`), "Applebot", "search_engine", prefixes("17.0.0.0/8")},
	{regexp.MustCompile(`(?i)yandexbot`), "YandexBot", "search_engine", nil},
	{regexp.MustCompile(`(?i)baiduspider`), "Baiduspider", "search_engine", nil},
	{regexp.MustCompile(`(?i)gptbot`), "GPTBot", "ai_crawler", nil},
	{regexp.MustCompile(`(?i)chatgpt-user|oai-searchbot`), "ChatGPT", "ai_crawler", nil},
	{regexp.MustCompile(`(?i)claudebot|claude-web|anthropic-ai`), "ClaudeBot", "ai_crawler", nil},
	{regexp.MustCompile(`(?i)ccbot`), "CCBot", "ai_crawler", nil},
	{regexp.MustCompile(`(?i)perplexitybot`), "PerplexityBot", "ai_crawler", nil},
	{regexp.MustCompile(`(?i)bytespider`), "Bytespider", "ai_crawler", nil},
	{regexp.MustCompile(`(?i)google-extended`), "Google-Extended", "ai_crawler", nil},
	{regexp.MustCompile(`(?i)ai_scraper|amazonbot|meta-externalagent|cohere-ai|diffbot`), "AI crawler", "ai_crawler", nil},
	{regexp.MustCompile(`(?i)facebookexternalhit|facebot`), "Facebook", "preview", nil},
	{regexp.MustCompile(`(?i)twitterbot`), "Twitterbot", "preview", nil},
	{regexp.MustCompile(`(?i)slackbot|slack-imgproxy`), "Slackbot", "preview", nil},
	{regexp.MustCompile(`(?i)linkedinbot`), "LinkedInBot", "preview", nil},
	{regexp.MustCompile(`(?i)discordbot`), "Discordbot", "preview", nil},
	{regexp.MustCompile(`(?i)uptimerobot|pingdom|statuscake|betteruptime`), "Uptime monitor", "monitor", nil},
	{regexp.MustCompile(`(?i)headlesschrome|puppeteer|playwright|phantomjs|selenium`), "headless_chrome", "automation", nil},
	{regexp.MustCompile(`(?i)python-requests|python-urllib|aiohttp|go-http-client|okhttp|axios|node-fetch|wget|libwww-perl|scrapy`), "script", "automation", nil},
	{regexp.MustCompile(`(?i)\bbot\b|crawler|spider`), "unknown_bot", "automation", nil},
}

// Classify implements Bots.
func (KnownBots) Classify(ua string, ip netip.Addr) Bot {
	for _, b := range botTable {
		if !b.re.MatchString(ua) {
			continue
		}
		v := false
		if ip.IsValid() {
			for _, p := range b.ranges {
				if p.Contains(ip.Unmap()) {
					v = true
					break
				}
			}
		}
		return Bot{Name: b.name, Category: b.category, Verified: v}
	}
	return Bot{}
}

// ClientIP is the address a request came from. Behind a balancer we trust it is the last entry of X-Forwarded-For
// (what the balancer saw), never the first (what the client claims).
func ClientIP(r *http.Request, trustForwarded bool) netip.Addr {
	if trustForwarded {
		parts := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		if a, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1])); err == nil {
			return a.Unmap()
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return a.Unmap()
	}
	return netip.Addr{}
}

// scheme is what the client used: the connection itself, or what a load balancer we trust says it terminated.
func scheme(r *http.Request, trustForwarded bool) string {
	if r.TLS != nil {
		return "https"
	}
	if p := r.Header.Get("X-Forwarded-Proto"); trustForwarded && (p == "https" || p == "http") {
		return p
	}
	return "http"
}

func protocol(r *http.Request) string {
	switch r.ProtoMajor {
	case 2:
		return "HTTP/2"
	case 3:
		return "HTTP/3"
	}
	return "HTTP/1.1"
}

// facts works out who sent r.
func (h *Handler) facts(r *http.Request) Facts {
	f := Facts{IP: ClientIP(r, h.TrustForwarded), Scheme: scheme(r, h.TrustForwarded), Protocol: protocol(r)}
	if h.Geo != nil {
		g := h.Geo.Lookup(r, f.IP)
		f.Country, f.ASN, f.ASName = g.Country, g.ASN, g.ASName
	}
	bots := h.Bots
	if bots == nil {
		bots = KnownBots{}
	}
	f.Bot = bots.Classify(r.UserAgent(), f.IP)
	return f
}

var (
	reNumeric = regexp.MustCompile(`^[0-9]+$`)
	reUUID    = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	reHexID   = regexp.MustCompile(`^[0-9a-fA-F]{16,}$`)
	reMixedID = regexp.MustCompile(`^[A-Za-z0-9_-]{20,}$`)
	reDigit   = regexp.MustCompile(`[0-9]`)
)

// RoutePattern is the route a path most likely belongs to when the service does not say: segments that look like
// identifiers (numbers, UUIDs, long hex or random strings) become `:id`, so /v1/orders/8812 and /v1/orders/9034 are one
// route, /v1/orders/:id.
func RoutePattern(path string) string {
	if path == "" {
		return "/"
	}
	segs := strings.Split(path, "/")
	for i, s := range segs {
		switch {
		case s == "":
		case reNumeric.MatchString(s), reUUID.MatchString(s), reHexID.MatchString(s),
			reMixedID.MatchString(s) && reDigit.MatchString(s):
			segs[i] = ":id"
		}
	}
	return clip(strings.Join(segs, "/"), 512)
}
