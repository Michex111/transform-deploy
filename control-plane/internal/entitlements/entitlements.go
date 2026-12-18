package entitlements

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
)

// Unlimited is the value of a numeric limit that has no cap.
const Unlimited = -1

// Limits is the content of plans.limits. Missing keys read as zero, which means
// "none allowed", so a plan written before a limit existed never grants it by accident.
type Limits struct {
	MaxServices          int      `json:"max_services"`
	MaxInstances         int      `json:"max_instances"`
	InstanceTypes        []string `json:"instance_types"`
	Shell                bool     `json:"shell"`
	DiskMaxGB            int      `json:"disk_max_gb"`
	LogRetentionDays     int      `json:"log_retention_days"`
	MetricsRetentionDays int      `json:"metrics_retention_days"`
	ConcurrentBuilds     int      `json:"concurrent_builds"`
	BuildsPerDay         int      `json:"builds_per_day"`
	MaxDomains           int      `json:"max_domains"`
	// EdgeRequestsPerSec is how many requests a second the routers serve for the organization together; 0 or
	// Unlimited means no limit (the one limit where a missing key must not mean "none allowed").
	EdgeRequestsPerSec int `json:"edge_requests_per_sec"`
	// EventRetentionDays is how long the timeline and deployment history are kept; 0 or Unlimited keeps them all.
	EventRetentionDays int `json:"event_retention_days"`
}

// Plan is one row of the plans table.
type Plan struct {
	ID     string
	Name   string
	Rank   int
	Limits Limits
}

// Feature is something a plan switches on or off.
type Feature string

// Features. The strings are part of the API (402 responses and /plan).
const (
	FeatureShell Feature = "shell"
	FeatureDisk  Feature = "disk"
)

// Features lists every Feature, in the order the API reports them.
var Features = []Feature{FeatureShell, FeatureDisk}

// Allows reports whether the plan includes the feature.
func (l Limits) Allows(f Feature) bool {
	switch f {
	case FeatureShell:
		return l.Shell
	case FeatureDisk:
		return l.DiskMaxGB != 0
	}
	return false
}

// Limit is a numeric cap checked against a count.
type Limit string

// Limits that Checker.Limit understands.
const (
	LimitServices         Limit = "services"
	LimitInstances        Limit = "instances"
	LimitDiskGB           Limit = "disk_gb"
	LimitConcurrentBuilds Limit = "concurrent_builds"
	LimitBuildsPerDay     Limit = "builds_per_day"
	LimitDomains          Limit = "domains"
)

// Cap returns the cap for a limit; Unlimited means no cap.
func (l Limits) Cap(x Limit) int {
	switch x {
	case LimitServices:
		return l.MaxServices
	case LimitInstances:
		return l.MaxInstances
	case LimitDiskGB:
		return l.DiskMaxGB
	case LimitConcurrentBuilds:
		return l.ConcurrentBuilds
	case LimitBuildsPerDay:
		return l.BuildsPerDay
	case LimitDomains:
		return l.MaxDomains
	}
	return 0
}

// AllowsInstanceType reports whether the plan may run services of that size.
func (l Limits) AllowsInstanceType(t string) bool { return slices.Contains(l.InstanceTypes, t) }

// within reports whether n fits under a cap.
func within(n, limit int) bool { return limit == Unlimited || n <= limit }

// RequiredError is what a Checker returns when the plan does not allow something.
// The API turns it into 402 plan_required.
type RequiredError struct {
	// What is the feature or limit name.
	What string
	// Current is the plan the organization is on.
	Current string
	// Required is the lowest plan that allows it; empty if no plan does.
	Required string
	// Detail is a sentence for the user.
	Detail string
}

func (e *RequiredError) Error() string { return "plan required: " + e.Detail }

// IsRequired reports whether err is a *RequiredError and returns it.
func IsRequired(err error) (*RequiredError, bool) {
	var re *RequiredError
	if errors.As(err, &re) {
		return re, true
	}
	return nil, false
}

// Source is where plans come from. The store implements it; tests use a map.
type Source interface {
	// OrgPlan returns the plan the organization is on.
	OrgPlan(ctx context.Context, org uuid.UUID) (Plan, error)
	// Plans returns every plan, smallest first.
	Plans(ctx context.Context) ([]Plan, error)
}

// Checker answers "may this organization do this?". Every method returns nil when
// the answer is yes, a *RequiredError when a bigger plan would allow it, and any
// other error for a failure to find out (callers must treat that as a refusal).
type Checker interface {
	// PlanOf returns the organization's plan.
	PlanOf(ctx context.Context, org uuid.UUID) (Plan, error)
	// Require checks a feature flag.
	Require(ctx context.Context, org uuid.UUID, f Feature) error
	// Limit checks that wanted units of a limit fit: wanted is the total after the
	// change, not the increment.
	Limit(ctx context.Context, org uuid.UUID, x Limit, wanted int) error
	// InstanceType checks that the plan may use an instance type.
	InstanceType(ctx context.Context, org uuid.UUID, typ string) error
}

// New returns the Checker over a Source.
func New(src Source) Checker { return &checker{src: src} }

type checker struct{ src Source }

func (c *checker) PlanOf(ctx context.Context, org uuid.UUID) (Plan, error) {
	return c.src.OrgPlan(ctx, org)
}

func (c *checker) Require(ctx context.Context, org uuid.UUID, f Feature) error {
	p, err := c.src.OrgPlan(ctx, org)
	if err != nil {
		return err
	}
	if p.Limits.Allows(f) {
		return nil
	}
	return c.deny(ctx, p, string(f), fmt.Sprintf("%s is not part of the %s plan", f, p.Name),
		func(l Limits) bool { return l.Allows(f) })
}

func (c *checker) Limit(ctx context.Context, org uuid.UUID, x Limit, wanted int) error {
	p, err := c.src.OrgPlan(ctx, org)
	if err != nil {
		return err
	}
	if within(wanted, p.Limits.Cap(x)) {
		return nil
	}
	return c.deny(ctx, p, string(x),
		fmt.Sprintf("the %s plan allows %d %s, and this needs %d", p.Name, p.Limits.Cap(x), x, wanted),
		func(l Limits) bool { return within(wanted, l.Cap(x)) })
}

func (c *checker) InstanceType(ctx context.Context, org uuid.UUID, typ string) error {
	p, err := c.src.OrgPlan(ctx, org)
	if err != nil {
		return err
	}
	if p.Limits.AllowsInstanceType(typ) {
		return nil
	}
	return c.deny(ctx, p, "instance_type:"+typ, fmt.Sprintf("the %s plan cannot use the %s instance type", p.Name, typ),
		func(l Limits) bool { return l.AllowsInstanceType(typ) })
}

// deny builds the refusal, naming the smallest plan for which ok holds. Looking the
// plans up only on refusal keeps the allowed path to one query.
func (c *checker) deny(ctx context.Context, cur Plan, what, detail string, ok func(Limits) bool) error {
	all, err := c.src.Plans(ctx)
	if err != nil {
		return err
	}
	e := &RequiredError{What: what, Current: cur.ID, Detail: detail}
	for _, p := range all { // smallest first
		if p.Rank > cur.Rank && ok(p.Limits) {
			e.Required = p.ID
			break
		}
	}
	return e
}
