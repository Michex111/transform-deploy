package config_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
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

func TestRedisIsOffUnlessConfiguredAndTheURLIsChecked(t *testing.T) {
	c, err := load(base())
	if err != nil || c.Limits.RedisURL != "" || c.Limits.RedisTimeout != 50*time.Millisecond {
		t.Fatalf("defaults: %+v %v", c.Limits, err)
	}
	m := base()
	m["CP_REDIS_URL"] = "rediss://:s3cret@cache.internal:6380/2"
	m["CP_RATE_REDIS_TIMEOUT"] = "120ms"
	c, err = load(m)
	if err != nil || c.Limits.RedisURL != m["CP_REDIS_URL"] || c.Limits.RedisTimeout != 120*time.Millisecond {
		t.Fatalf("configured: %+v %v", c.Limits, err)
	}
	for _, bad := range []string{"http://cache:6379", "cache:6379", "redis://"} {
		m["CP_REDIS_URL"] = bad
		_, err := load(m)
		if err == nil || !strings.Contains(err.Error(), "CP_REDIS_URL") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	// A password in a rejected URL is not repeated in the error.
	m["CP_REDIS_URL"] = "mysql://user:hunter2@cache"
	if _, err := load(m); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("the error must not echo the URL: %v", err)
	}
}

func TestTheRedisURLIsNeverLogged(t *testing.T) {
	m := base()
	m["CP_REDIS_URL"] = "redis://:REDIS-PASSWORD@cache:6379/0"
	c, err := load(m)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("starting", "config", c)
	if strings.Contains(buf.String(), "REDIS-PASSWORD") {
		t.Errorf("the Redis password reached the log: %s", buf.String())
	}
}

func TestRetentionSettings(t *testing.T) {
	c, err := load(base())
	if err != nil || c.Limits.AuditRetention != 400*24*time.Hour || c.Limits.HostEventRetention != 90*24*time.Hour ||
		c.Limits.RetentionInterval != time.Hour || c.Limits.RetentionWithoutArchive {
		t.Fatalf("defaults: %v", err)
	}
	m := base()
	m["CP_AUDIT_RETENTION"], m["CP_HOST_EVENT_RETENTION"], m["CP_RETENTION_INTERVAL"], m["CP_RETENTION_WITHOUT_ARCHIVE"] = "0", "24h", "0", "true"
	if c, err := load(m); err != nil || c.Limits.AuditRetention != 0 || c.Limits.HostEventRetention != 24*time.Hour || c.Limits.RetentionInterval != 0 || !c.Limits.RetentionWithoutArchive {
		t.Fatalf("%v", err)
	}
	for name, v := range map[string]string{"CP_AUDIT_RETENTION": "-1h", "CP_HOST_EVENT_RETENTION": "-1s", "CP_RETENTION_INTERVAL": "10s"} {
		m := base()
		m[name] = v
		if _, err := load(m); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=%s accepted: %v", name, v, err)
		}
	}
}
