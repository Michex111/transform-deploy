package agentgw_test

import (
	"testing"

	"transform-deploy/control-plane/internal/agentgw"
)

func TestADiskIsNearlyFullFrom80PercentFullAt100AndForgivesOnlyWellBelow(t *testing.T) {
	const size = 1000
	type step struct {
		used int64
		want int
	}
	// Each case is a sequence of readings: the level after each, starting from fine.
	for name, steps := range map[string][]step{
		"empty":           {{0, 0}, {500, 0}, {799, 0}},
		"nearly full":     {{800, 1}, {900, 1}, {999, 1}},
		"full":            {{1000, 2}, {5000, 2}},
		"jumps to full":   {{100, 0}, {1000, 2}},
		"hovering at 80":  {{800, 1}, {790, 1}, {800, 1}, {760, 1}, {751, 1}},
		"recovers":        {{900, 1}, {749, 0}, {700, 0}},
		"hovering at 100": {{1000, 2}, {990, 2}, {960, 2}, {1000, 2}},
		"full then less":  {{1000, 2}, {949, 1}, {800, 1}, {700, 0}},
		"back up":         {{1000, 2}, {500, 0}, {820, 1}},
	} {
		level := 0
		for i, s := range steps {
			level = agentgw.VolumeLevel(s.used, size, level)
			if level != s.want {
				t.Errorf("%s, reading %d (%d of %d): level %d, want %d", name, i, s.used, size, level, s.want)
			}
		}
	}
	// A disk of no size cannot be judged: what it was stays.
	if got := agentgw.VolumeLevel(5, 0, 1); got != 1 {
		t.Fatalf("%d", got)
	}
	// Huge sizes do not overflow.
	if got := agentgw.VolumeLevel(15<<40, 16<<40, 0); got != 1 {
		t.Fatalf("%d", got)
	}
}
