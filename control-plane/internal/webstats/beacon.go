package webstats

import (
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/google/uuid"
)

// The beacon: the routers serve ScriptPath on a service's own hostnames (when Speed Insights is on) and take the
// reports it posts to BeaconPath.
const (
	ScriptPath = "/_transform/insights.js"
	BeaconPath = "/_transform/vitals"
	// MaxBeaconBytes bounds one report.
	MaxBeaconBytes = 2 << 10
)

// Vital is one report, as the routers send it to the control plane.
type Vital struct {
	ServiceEnvID uuid.UUID          `json:"service_env_id"`
	TS           int64              `json:"ts"` // Unix milliseconds
	Route        string             `json:"route"`
	Path         string             `json:"path"`
	Country      string             `json:"country"`
	Device       string             `json:"device"` // desktop or mobile
	Nav          string             `json:"nav"`    // hard or soft
	Values       map[string]float64 `json:"values"`
}

// Batch is what a router posts.
type Batch struct {
	Vitals []Vital `json:"vitals"`
}

// Beacon is what the script posts: the page's path, the navigation type and what it measured.
type Beacon struct {
	Path string   `json:"p"`
	Nav  string   `json:"n"`
	FCP  *float64 `json:"fcp"`
	LCP  *float64 `json:"lcp"`
	INP  *float64 `json:"inp"`
	CLS  *float64 `json:"cls"`
	TTFB *float64 `json:"ttfb"`
}

// limits are the largest believable values: anything above is a broken measurement, not a slow page.
var limits = map[string]float64{"fcp": 120_000, "lcp": 120_000, "inp": 60_000, "cls": 50, "ttfb": 120_000}

// ParseBeacon reads and checks a report; it returns the path, the navigation type and the measured values.
func ParseBeacon(body []byte) (string, string, map[string]float64, error) {
	var b Beacon
	if err := json.Unmarshal(body, &b); err != nil {
		return "", "", nil, err
	}
	if !strings.HasPrefix(b.Path, "/") || len(b.Path) > 512 {
		return "", "", nil, errors.New("webstats: bad path")
	}
	if i := strings.IndexAny(b.Path, "?#"); i >= 0 {
		b.Path = b.Path[:i]
	}
	if b.Nav != "soft" {
		b.Nav = "hard"
	}
	vals := map[string]float64{}
	for m, v := range map[string]*float64{"fcp": b.FCP, "lcp": b.LCP, "inp": b.INP, "cls": b.CLS, "ttfb": b.TTFB} {
		if v == nil || math.IsNaN(*v) || *v < 0 || *v > limits[m] {
			continue
		}
		vals[m] = *v
	}
	if len(vals) == 0 {
		return "", "", nil, errors.New("webstats: nothing measured")
	}
	return b.Path, b.Nav, vals, nil
}

// DeviceOf is desktop or mobile from a user agent, or "" for something that is not a browser.
func DeviceOf(ua string) string {
	has := func(s ...string) bool {
		for _, x := range s {
			if strings.Contains(ua, x) {
				return true
			}
		}
		return false
	}
	switch {
	case has("iPhone", "Mobile", "iPad", "Tablet") || (strings.Contains(ua, "Android") && strings.Contains(ua, "Mobile")):
		return "mobile"
	case has("Windows", "Mac OS X", "Linux", "Android", "CrOS"):
		return "desktop"
	}
	return ""
}

// Script is the beacon, written for the platform: it watches the page's paint, layout and interaction timings with
// PerformanceObserver and sends them once, when the page is hidden; a client-side navigation sends what it saw so far
// and starts a soft one.
const Script = `(function(){if(!("PerformanceObserver" in window)||!navigator.sendBeacon)return;
var v={},nav="hard",path=location.pathname,sent=false;
function obs(t,f,o){try{var p=new PerformanceObserver(function(l){l.getEntries().forEach(f)});o=o||{};o.type=t;o.buffered=true;p.observe(o)}catch(e){}}
try{var n=performance.getEntriesByType("navigation")[0];if(n&&n.responseStart>0)v.ttfb=n.responseStart}catch(e){}
obs("paint",function(e){if(e.name==="first-contentful-paint")v.fcp=e.startTime});
obs("largest-contentful-paint",function(e){v.lcp=e.startTime});
obs("layout-shift",function(e){if(!e.hadRecentInput)v.cls=(v.cls||0)+e.value});
obs("event",function(e){if(e.interactionId&&(v.inp===undefined||e.duration>v.inp))v.inp=e.duration},{durationThreshold:40});
function send(){if(sent)return;var b={p:path,n:nav};for(var k in v)b[k]=Math.round(v[k]*1000)/1000;
if(Object.keys(b).length>2){navigator.sendBeacon("` + BeaconPath + `",JSON.stringify(b))}sent=true}
addEventListener("visibilitychange",function(){if(document.visibilityState==="hidden")send()});
addEventListener("pagehide",send);
var push=history.pushState;history.pushState=function(){send();var r=push.apply(this,arguments);if(location.pathname!==path){path=location.pathname;nav="soft";v={};sent=false}return r};
})();`
