package deploy

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
)

// Reservation defaults for services that declare no limits, so that placement
// still spreads them. The limits themselves are not enforced by the host until
// the agent protocol carries them.
const (
	DefaultCPU    = 0.25
	DefaultMemory = 256 << 20
	// memoryHeadroom is the part of a host's memory that is never promised away.
	memoryHeadroom = 0.9
)

// Need is what a service environment asks of a host.
type Need struct {
	CPU    float64
	Memory int64
	// Capabilities the host's agent must have advertised in its Hello (for example "exec"
	// for a service that offers a shell). An older agent lacks newer ones, so a service that
	// needs one is placed only on hosts that have it, instead of being sent a command the
	// agent would answer with UNIMPLEMENTED.
	Capabilities []string
}

// Candidate is a host as placement sees it.
type Candidate struct {
	ID     uuid.UUID
	Name   string
	Labels map[string]string
	// Capabilities is what the agent advertised.
	Capabilities []string
	Online       bool
	// CPUs and Memory are the host's capacity; 0 means unknown, and unknown
	// dimensions are not enforced.
	CPUs   float64
	Memory int64
	// Reserved is what the apps already assigned to the host have asked for.
	ReservedCPU    float64
	ReservedMemory int64
	Apps           int
	// Own is what this service environment itself already reserves here, which
	// a redeploy replaces rather than adds to. Zero if it is not on this host.
	Own Need
	// Sticky marks the host the service environment already runs on.
	Sticky bool
}

// NoHostError explains why nothing could be placed, in words an operator can act on.
type NoHostError struct {
	Reasons []string
}

func (e *NoHostError) Error() string {
	return "no host can run this service: " + strings.Join(e.Reasons, "; ")
}

// Place chooses a host: online, labels matching the selector, with room; the host
// the service already runs on if it qualifies (so redeploys keep their port and
// containers are replaced in place), otherwise the least loaded, then the one
// with fewest apps, then by name so the choice is deterministic.
func Place(cands []Candidate, selector map[string]string, need Need) (Candidate, error) {
	var ok []Candidate
	var reasons []string
	for _, c := range cands {
		switch {
		case !c.Online:
			reasons = append(reasons, c.Name+" is offline")
		case !matches(c.Labels, selector):
			reasons = append(reasons, c.Name+" does not match the environment's host labels")
		case len(missingCapabilities(c.Capabilities, need.Capabilities)) > 0:
			reasons = append(reasons, c.Name+" lacks the capabilities this service needs: "+
				strings.Join(missingCapabilities(c.Capabilities, need.Capabilities), ", "))
		default:
			if why := noRoom(c, need); why != "" {
				reasons = append(reasons, c.Name+" "+why)
			} else {
				ok = append(ok, c)
			}
		}
	}
	if len(ok) == 0 {
		if len(cands) == 0 {
			reasons = []string{"no hosts are enrolled"}
		}
		sort.Strings(reasons)
		return Candidate{}, &NoHostError{Reasons: reasons}
	}
	sort.Slice(ok, func(i, j int) bool {
		a, b := ok[i], ok[j]
		if a.Sticky != b.Sticky {
			return a.Sticky
		}
		if sa, sb := score(a, need), score(b, need); sa != sb {
			return sa < sb
		}
		if a.Apps != b.Apps {
			return a.Apps < b.Apps
		}
		return a.Name < b.Name
	})
	return ok[0], nil
}

// missingCapabilities returns the required capabilities that have is without, in the order required.
func missingCapabilities(have, required []string) []string {
	var missing []string
	for _, r := range required {
		if !slices.Contains(have, r) {
			missing = append(missing, r)
		}
	}
	return missing
}

func matches(labels, selector map[string]string) bool {
	for k, v := range selector {
		if labels[k] != v {
			return false
		}
	}
	return true
}

func noRoom(c Candidate, need Need) string {
	if c.CPUs > 0 && c.ReservedCPU-c.Own.CPU+need.CPU > c.CPUs+1e-9 {
		return fmt.Sprintf("has no CPU left (%.2f of %.2f reserved, %.2f needed)", c.ReservedCPU-c.Own.CPU, c.CPUs, need.CPU)
	}
	if c.Memory > 0 && float64(c.ReservedMemory-c.Own.Memory+need.Memory) > float64(c.Memory)*memoryHeadroom {
		return fmt.Sprintf("has no memory left (%d of %d MiB reserved, %d MiB needed)",
			(c.ReservedMemory-c.Own.Memory)>>20, c.Memory>>20, need.Memory>>20)
	}
	return ""
}

// score is the larger of the host's CPU and memory utilization once the service is added.
func score(c Candidate, need Need) float64 {
	var s float64
	if c.CPUs > 0 {
		s = max(s, (c.ReservedCPU-c.Own.CPU+need.CPU)/c.CPUs)
	}
	if c.Memory > 0 {
		s = max(s, float64(c.ReservedMemory-c.Own.Memory+need.Memory)/float64(c.Memory))
	}
	if c.CPUs == 0 && c.Memory == 0 {
		// Nothing known: spread by count, but behind every host that is known to have room (those score at most 1).
		s = 2 + float64(c.Apps)*0.001
	}
	return s
}
