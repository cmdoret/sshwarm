package ui

import (
	"slices"
	"testing"

	"github.com/cmdoret/sshwarm/internal/inventory"
	"github.com/cmdoret/sshwarm/internal/swarm"
)

func TestTones(t *testing.T) {
	r := fixture(t)

	// A machine that's up but has problems: only the fields needing attention are colored.
	m := machineRow(r)
	if m.tone != inherit {
		t.Errorf("degraded machine row tone = %v", m.tone)
	}
	for i, want := range map[int]tone{1: warn, 2: inherit, 3: inherit, 4: warn, 5: bad, 6: bad, 7: inherit, 8: warn, 9: bad, 10: inherit, 11: bad} {
		if m.cells[i].tone != want {
			t.Errorf("machine cell %d %q: tone %v, want %v", i, m.cells[i].text, m.cells[i].tone, want)
		}
	}
	if down := machineRow(swarm.Report{Host: inventory.Host{Name: "x"}, Err: errTest}); down.tone != bad {
		t.Error("down machine not red")
	}

	units := map[string]swarm.Unit{}
	for _, u := range r.Units {
		units[u.Name] = u
	}
	if u := unitRow(r, units["broken.service"]); u.tone != bad || u.cells[3].tone != bad {
		t.Errorf("failed unit: %+v", u)
	}
	if u := unitRow(r, units["glances.service"]); u.tone != inherit || u.cells[0].tone != good {
		t.Errorf("running unit: %+v", u)
	}
	if u := unitRow(r, swarm.Unit{Name: "x", Active: "activating"}); u.tone != inherit || u.cells[0].tone != warn {
		t.Errorf("starting unit: %+v", u)
	}
	if u := unitRow(r, swarm.Unit{Name: "x", Active: "inactive", Result: "success"}); u.tone != dim {
		t.Errorf("inactive unit: %+v", u)
	}

	stacks := map[string]row{}
	for _, s := range r.Stacks {
		stacks[s.Name] = stackRow(r, s)
	}
	if s := stacks["immich"]; s.tone != bad || s.cells[0].tone != bad {
		t.Errorf("unhealthy stack: %+v", s)
	}
	if s := stacks["utils"]; s.tone != inherit || s.cells[0].tone != good {
		t.Errorf("healthy stack (init container done): %+v", s)
	}
	starting := swarm.Stack{Name: "s", Containers: []swarm.Container{{State: "running", Status: "Up 3 seconds (health: starting)", Health: "starting"}}}
	if s := stackRow(r, starting); s.tone != inherit || s.cells[0].tone != warn {
		t.Errorf("starting stack: %+v", s)
	}
	looping := swarm.Stack{Name: "s", Containers: []swarm.Container{{Name: "app", State: "running", Status: "Up 40 seconds", Restarts: 7, RecentRestart: true}}}
	if s := stackRow(r, looping); s.cells[0].tone != warn || s.cells[3].text != "app restarted ×7" {
		t.Errorf("crash-looping stack: %+v", s)
	}
}

// Units list failed first, then by name ignoring case.
func TestServiceOrder(t *testing.T) {
	units := []swarm.Unit{{Name: "zed.service"}, {Name: "NetworkManager.service"}, {Name: "avahi.service"}, {Name: "x.service", Active: "failed"}}
	var got []string
	for _, r := range serviceRows(swarm.Report{Units: units}, true) {
		got = append(got, r.key)
	}

	if want := []string{"x.service", "avahi.service", "NetworkManager.service", "zed.service"}; !slices.Equal(got, want) {
		t.Errorf("order %q, want %q", got, want)
	}
}
