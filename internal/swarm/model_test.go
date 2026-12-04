package swarm

import (
	"errors"
	"testing"
)

// A container is fine running and not unhealthy, or done with exit code 0, as init
// containers are; a warning on its way or held; else broken. Its status text, as
// docker words it, plays no part.
func TestContainerCondition(t *testing.T) {
	for _, tt := range []struct {
		name, state, health string
		code                int
		want                Condition
	}{
		{"running", "running", "", 0, Fine},
		{"health starting", "running", "starting", 0, Warning},
		{"unhealthy", "running", "unhealthy", 0, Broken},
		{"init container done", "exited", "", 0, Fine},
		{"crashed", "exited", "", 137, Broken},
		{"crash loop", "restarting", "", 1, Broken},
		{"created", "created", "", 0, Warning},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := Container{State: tt.state, Health: tt.health, ExitCode: tt.code, Status: "Up 2 hours (unhealthy)"}
			if got := c.Condition(); got != tt.want {
				t.Errorf("%s, health %q, exit %d: %v, want %v", tt.state, tt.health, tt.code, got, tt.want)
			}
		})
	}
}

// A unit is broken failed, a warning changing, fine active, and else idle; a
// machine is broken down, a warning with problems, else fine.
func TestCondition(t *testing.T) {
	for active, want := range map[string]Condition{"failed": Broken, "activating": Warning, "active": Fine, "inactive": Idle} {
		t.Run("unit "+active, func(t *testing.T) {
			if got := (Unit{Active: active}).Condition(); got != want {
				t.Errorf("%v, want %v", got, want)
			}
		})
	}

	for _, tt := range []struct {
		name string
		r    Report
		want Condition
	}{
		{"machine down", Report{Err: errors.New("refused")}, Broken},
		{"machine with a failed command", Report{Errors: []string{"x: oops"}}, Warning},
		{"machine with a full disk", Report{Disk: new(float64(FullDisk))}, Warning},
		{"machine fine", Report{Disk: new(12.0)}, Fine},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.r.Condition(); got != tt.want {
				t.Errorf("%+v: %v, want %v", tt.r, got, tt.want)
			}
		})
	}
}
