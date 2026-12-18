package config_test

import (
	"strings"
	"testing"
)

func TestLimitDefaults(t *testing.T) {
	c, err := load(base())
	if err != nil {
		t.Fatal(err)
	}
	l := c.Limits
	if l.API.PerMinute != 1200 || l.API.Burst != 200 || l.Heavy.PerMinute != 60 || l.Anon.PerMinute != 120 || l.AuthFail.PerMinute != 30 {
		t.Errorf("rates: %+v", l)
	}
	if l.MaxOwnedOrgs != 10 || l.MaxDeployHooks != 20 {
		t.Errorf("caps: %+v", l)
	}
	if len(l.TrustedProxies) != 0 {
		t.Errorf("no proxy is trusted by default: %v", l.TrustedProxies)
	}
}

func TestARateClassCanBeTurnedOffOrTuned(t *testing.T) {
	m := base()
	m["CP_RATE_API_PER_MIN"] = "0"
	m["CP_RATE_HEAVY_PER_MIN"] = "10"
	m["CP_RATE_HEAVY_BURST"] = "3"
	c, err := load(m)
	if err != nil {
		t.Fatal(err)
	}
	if c.Limits.API.PerMinute != 0 || c.Limits.Heavy.PerMinute != 10 || c.Limits.Heavy.Burst != 3 {
		t.Errorf("%+v", c.Limits)
	}
}

func TestTrustedProxiesAcceptAddressesAndCIDRs(t *testing.T) {
	m := base()
	m["CP_TRUSTED_PROXIES"] = "10.0.0.0/8, 192.0.2.7 ,fd00::/8"
	c, err := load(m)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range c.Limits.TrustedProxies {
		got = append(got, p.String())
	}
	if strings.Join(got, " ") != "10.0.0.0/8 192.0.2.7/32 fd00::/8" {
		t.Errorf("%v", got)
	}
}

func TestBadLimitValuesAreReportedByName(t *testing.T) {
	for key, val := range map[string]string{
		"CP_RATE_API_PER_MIN": "-1", "CP_RATE_ANON_PER_MIN": "fast", "CP_RATE_API_BURST": "0",
		"CP_TRUSTED_PROXIES": "10.0.0.0/33", "CP_MAX_OWNED_ORGS": "0", "CP_MAX_DEPLOY_HOOKS": "many",
	} {
		m := base()
		m[key] = val
		if _, err := load(m); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%s=%q: %v", key, val, err)
		}
	}
}
