package deploy_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/deploy"
)

func names(ps []deploy.Placement) string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Host.Name)
	}
	return strings.Join(out, ",")
}

func TestInstancesAreSpreadAcrossHostsBeforeTheyShareOne(t *testing.T) {
	a := host("a", capacity(8, 16384))
	b := host("b", capacity(8, 16384))
	c := host("c", capacity(8, 16384))
	got, err := deploy.PlaceInstances([]deploy.Candidate{a, b, c}, nil, need(0.25, 256), []int{0, 1, 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if names(got) != "a,b,c" {
		t.Fatalf("three instances on three hosts: %s", names(got))
	}
	// With two hosts and four instances, no host takes a third before both have two.
	got, err = deploy.PlaceInstances([]deploy.Candidate{a, b}, nil, need(0.25, 256), []int{0, 1, 2, 3}, nil)
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, p := range got {
		count[p.Host.Name]++
	}
	if count["a"] != 2 || count["b"] != 2 {
		t.Fatalf("%v", count)
	}
}

func TestAnInstanceStaysWhereItRunsAndNewOnesGoElsewhere(t *testing.T) {
	a := host("a", capacity(8, 16384), reserved(0.25, 256, 1))
	b := host("b", capacity(8, 16384))
	a.OwnByInstance = map[int]deploy.Need{0: need(0.25, 256)}
	// Instance 0 runs on a. Even though a is the more loaded host, it stays; instance 1 is new and goes to b.
	got, err := deploy.PlaceInstances([]deploy.Candidate{a, b}, nil, need(0.25, 256), []int{0, 1}, map[int]uuid.UUID{0: a.ID})
	if err != nil {
		t.Fatal(err)
	}
	if names(got) != "a,b" {
		t.Fatalf("%s", names(got))
	}
	// Two that both run on a stay there (nothing is moved for the sake of spreading), a third goes to b.
	a.OwnByInstance = map[int]deploy.Need{0: need(0.25, 256), 1: need(0.25, 256)}
	a.ReservedCPU, a.ReservedMemory, a.Apps = 0.5, 512<<20, 2
	got, err = deploy.PlaceInstances([]deploy.Candidate{a, b}, nil, need(0.25, 256), []int{0, 1, 2}, map[int]uuid.UUID{0: a.ID, 1: a.ID})
	if err != nil {
		t.Fatal(err)
	}
	if names(got) != "a,a,b" {
		t.Fatalf("%s", names(got))
	}
}

func TestAnInstanceWhoseHostCanNoLongerTakeItMoves(t *testing.T) {
	a := host("a", capacity(8, 16384))
	a.Online = false
	b := host("b", capacity(8, 16384))
	got, err := deploy.PlaceInstances([]deploy.Candidate{a, b}, nil, need(0.25, 256), []int{0}, map[int]uuid.UUID{0: a.ID})
	if err != nil || names(got) != "b" {
		t.Fatalf("%v %v", names(got), err)
	}
}

func TestInstancesUseUpTheRoomOfTheHostTheyAreOn(t *testing.T) {
	// One host with room for exactly two 256 MiB instances (90% of 600 MiB is 540).
	a := host("a", capacity(8, 600))
	got, err := deploy.PlaceInstances([]deploy.Candidate{a}, nil, need(0.25, 256), []int{0, 1}, nil)
	if err != nil || names(got) != "a,a" {
		t.Fatalf("%s %v", names(got), err)
	}
	// A third does not fit: the answer says so, and nothing is half placed.
	got, err = deploy.PlaceInstances([]deploy.Candidate{a}, nil, need(0.25, 256), []int{0, 1, 2}, nil)
	var nh *deploy.NoHostError
	if !errors.As(err, &nh) || got != nil || !strings.Contains(err.Error(), "no memory left") {
		t.Fatalf("%v %v", got, err)
	}
	// What the service already holds on the host is replaced, not added to: redeploying two instances that
	// already fill the host works.
	a.ReservedCPU, a.ReservedMemory, a.Apps = 0.5, 512<<20, 2
	a.OwnByInstance = map[int]deploy.Need{0: need(0.25, 256), 1: need(0.25, 256)}
	got, err = deploy.PlaceInstances([]deploy.Candidate{a}, nil, need(0.25, 256), []int{0, 1}, map[int]uuid.UUID{0: a.ID, 1: a.ID})
	if err != nil || names(got) != "a,a" {
		t.Fatalf("%s %v", names(got), err)
	}
}

func TestPlacingOneInstanceIsPlacingTheService(t *testing.T) {
	cands := []deploy.Candidate{
		host("busy", capacity(4, 8192), reserved(3, 6000, 5)),
		host("idle", capacity(4, 8192), reserved(0.5, 512, 1)),
	}
	one, err := deploy.Place(cands, nil, need(0.5, 256))
	if err != nil {
		t.Fatal(err)
	}
	many, err := deploy.PlaceInstances(cands, nil, need(0.5, 256), []int{0}, nil)
	if err != nil || many[0].Host.ID != one.ID {
		t.Fatalf("%v %v", many, err)
	}
	// The host the service runs on wins, as it always did.
	sticky, err := deploy.PlaceInstances(cands, nil, need(0.5, 256), []int{0}, map[int]uuid.UUID{0: cands[0].ID})
	if err != nil || sticky[0].Host.Name != "busy" {
		t.Fatalf("%v %v", sticky, err)
	}
}

func TestInstancesRespectLabelsAndCapabilities(t *testing.T) {
	a := host("a", capacity(8, 16384), label("zone", "x"))
	b := host("b", capacity(8, 16384), label("zone", "y"))
	got, err := deploy.PlaceInstances([]deploy.Candidate{a, b}, map[string]string{"zone": "y"}, need(0.25, 256), []int{0, 1}, nil)
	if err != nil || names(got) != "b,b" {
		t.Fatalf("%s %v", names(got), err)
	}
	n := need(0.25, 256)
	n.Capabilities = []string{"command"}
	if _, err := deploy.PlaceInstances([]deploy.Candidate{a, b}, nil, n, []int{0}, nil); err == nil || !strings.Contains(err.Error(), "lacks the capabilities") {
		t.Fatalf("%v", err)
	}
}

func TestSpreadingBeatsLoadSoAHugeHostDoesNotTakeEveryInstance(t *testing.T) {
	huge := host("huge", capacity(64, 262144))
	small := host("small", capacity(4, 8192))
	got, err := deploy.PlaceInstances([]deploy.Candidate{huge, small}, nil, need(0.25, 256), []int{0, 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if names(got) != "huge,small" {
		t.Fatalf("both instances went to the idlest host: %s", names(got))
	}
}
