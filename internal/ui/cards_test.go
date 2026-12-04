package ui

import (
	"os"
	"strings"
	"testing"
)

// Each card draws its kind's recorded description whole, nothing cut.
func TestCards(t *testing.T) {
	for name, tc := range map[string]struct {
		card cardFunc
		want []string
	}{
		"machine": {machineCard, []string{"System", "NixOS 26.05 (Yarara)", "6.12.4 · x86_64 · kvm", "4 CPUs", "Usage", "22%", "/ 7.7 GiB", "Disks", "/mnt/media files", "97%", "Temperatures (Top 5 highest)", "Sensor 2", "88°C", "Processes (Top 5 highest)", "immich"}},
		"unit":    {unitCard, []string{"backup.service", "failed (failed)", "exit-code", "last exit status 2", "on-failure · 3 restarts", "36.0 MiB / 512.0 MiB", "Recent logs", "connection refused", "since 1h ago"}},
		"stack":   {stackCard, []string{"Containers, 0 of 2 fine", "demo-job-1", "exited", "demo-web-1", "6.9%", "1.73MiB", "127.0.0.1:18080->80/tcp"}},
		"container": {containerCard, []string{
			"demo-web-1", "alpine:latest", "demo · service web", "running · health unhealthy", "of a CPU, 8 here", "· 2h ago",
			"1.82MiB / 15.24GiB", "failed checks in a row", "probe failed", "127.0.0.1:18080 → 80/tcp", "/srv/demo/data → /data (rw)", "values hidden",
			"\n  DB_PASSWORD\n", // a variable per line
		}},
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile("../swarm/testdata/" + name + ".describe")
			if err != nil {
				t.Fatal(err)
			}

			out, err := tc.card(string(raw))
			if err != nil {
				t.Fatal(err)
			}

			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("missing %q in:\n%s", w, out)
				}
			}

			if strings.Contains(out, "…") {
				t.Errorf("cut:\n%s", out)
			}
		})
	}
}

func TestSize(t *testing.T) {
	for b, want := range map[uint64]string{1023: "1023 B", 1024: "1.0 KiB", 3 << 40: "3.0 TiB"} {
		t.Run(want, func(t *testing.T) {
			if got := size(b); got != want {
				t.Errorf("size(%d) = %q, want %q", b, got, want)
			}
		})
	}
}
