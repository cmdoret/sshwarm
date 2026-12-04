package swarm

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cmdoret/sshwarm/internal/inventory"
	"github.com/cmdoret/sshwarm/internal/testutil"
)

func fixture(t *testing.T) Report {
	t.Helper()

	raw, err := os.ReadFile("testdata/argiope.probe")
	if err != nil {
		t.Fatal(err)
	}

	r, err := Parse(string(raw))
	if err != nil {
		t.Fatal(err)
	}

	r.Host = inventory.Host{Name: "app-node-argiope", Address: "argiope"}

	return r
}

func TestParse(t *testing.T) {
	r := fixture(t)
	if r.OS != "NixOS 26.05 (Yarara)" || !r.RebootPending || r.Docker != "sudo -n docker" || len(r.Errors) != 0 {
		t.Errorf("meta: %+v", r)
	}

	if r.Deployed != time.Unix(1794292800, 0) || r.Uptime != 90061520*time.Millisecond {
		t.Errorf("deployed %v, uptime %v", r.Deployed, r.Uptime)
	}

	if r.Load == nil || r.Memory == nil || r.Disk == nil || *r.Load != 12.5 || *r.Memory != 74.2 || *r.Disk != 93.1 {
		t.Errorf("load %v, memory %v, disk %v", r.Load, r.Memory, r.Disk)
	}

	if r.Temp == nil || *r.Temp != 71.5 {
		t.Errorf("temp %v", r.Temp)
	}

	if r.Revision != "0123456789abcdef0123456789abcdef01234567-dirty" {
		t.Errorf("rev = %s", r.Revision)
	}

	want := Unit{
		Name: "compose-immich.service", Active: "active", Sub: "exited", Description: "compose stack immich",
		Result: "success", UnitFileState: "enabled", Since: time.Unix(1794296400, 0),
	}
	if len(r.Units) != 3 || r.Units[0] != want {
		t.Errorf("units: %+v", r.Units)
	}

	if f := r.Failed(); len(f) != 1 || f[0].Name != "broken.service" {
		t.Errorf("failed: %+v", f)
	}

	// immich: unhealthy server; utils: init container exited 0 is fine; cook: exited 1.
	if len(r.Stacks) != 3 || r.StacksUp() != 1 {
		t.Errorf("stacks: %d, up %d: %+v", len(r.Stacks), r.StacksUp(), r.Stacks)
	}

	// Since their last start or stop, whichever is later; a stack's, its youngest's.
	cook, utils := r.Stacks[0], r.Stacks[2]
	if since := cook.Containers[0].Since; !since.Equal(time.Unix(r.Now.Unix()-301, 5e8)) {
		t.Errorf("exited 5 minutes ago, since %v", since)
	}

	if since := utils.Since(); !since.Equal(r.Now.Add(-7300 * time.Second)) {
		t.Errorf("utils since %v, want its init container's stop, the latest", since)
	}
}

// An installed unit that systemd unloaded, stopped with nothing referring to it, is
// still a unit: inactive. Templates and aliases aren't.
func TestUnloadedUnits(t *testing.T) {
	r, err := Parse("### meta\nnow=1\n### units\nId=web.service\nActiveState=active\nUnitFileState=enabled\n" +
		"### unit-files\nweb.service enabled enabled\nbackup.service enabled enabled\nfsck.service static\n" +
		"getty@.service enabled enabled\ndbus-org.x.service alias -\n")
	if err != nil {
		t.Fatal(err)
	}

	want := []Unit{
		{Name: "web.service", Active: "active", UnitFileState: "enabled"},
		{Name: "backup.service", Active: "inactive", Sub: "dead", UnitFileState: "enabled"},
		{Name: "fsck.service", Active: "inactive", Sub: "dead", UnitFileState: "static"},
	}
	if !slices.Equal(r.Units, want) {
		t.Errorf("units:\n%+v\nwant:\n%+v", r.Units, want)
	}
}

// The probe asks docker inspect for its containers' states in stateFormat, as
// parseStates reads them: probe.sh's placeholder is filled in.
func TestStateFormat(t *testing.T) {
	if !strings.Contains(probeScript, "inspect --format '"+stateFormat+"'") {
		t.Errorf("probe.sh's docker inspect format isn't stateFormat:\n%s", probeScript)
	}
}

// Lines that don't read are a problem, not a silent gap: a format changed. Blank
// lines aren't.
func TestMisread(t *testing.T) {
	r, err := Parse("### meta\nnow=1\n### units\nId=web.service\n\nnot a unit\n\n" +
		"### containers\nweb\tweb-1\trunning\tUp\nweb web-2 running\n\n" +
		"### states\n/web-1 0001-01-01T00:00:00Z 0001-01-01T00:00:00Z 0 0 -\n/web-2 yesterday\n")
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"containers: 1 unreadable lines", "states: 1 unreadable lines", "units: 1 unreadable lines"}
	if !slices.Equal(r.Errors, want) || len(r.Units) != 1 || len(r.Stacks) != 1 {
		t.Errorf("errors %q, want %q; units %v, stacks %v", r.Errors, want, r.Units, r.Stacks)
	}
}

// Automatic restarts are counted; the last one, if recent on the host's clock, is a
// warning and a problem, as a crash loop between its crashes. A failed unit is
// failed, whatever its restarts. now is 10000, 5 minutes after 9700.
func TestRestarts(t *testing.T) {
	r, err := Parse("### meta\nnow=10000\n### units\n" +
		"Id=web.service\nActiveState=active\nUnitFileState=static\nNRestarts=3\nActiveEnterTimestamp=@9700\n\n" +
		"Id=db.service\nActiveState=active\nNRestarts=1\nActiveEnterTimestamp=@1000\n\n" +
		"Id=cron.service\nActiveState=failed\nNRestarts=5\nActiveEnterTimestamp=@9900\n" +
		"### containers\napp\tapp-1\trunning\tUp 40 seconds\napp\tapp-2\trunning\tUp 3 hours\n" +
		"### states\n/app-1 1970-01-01T02:46:00Z 0001-01-01T00:00:00Z 0 7 -\n/app-2 1970-01-01T00:16:40Z 0001-01-01T00:00:00Z 0 1 -\n")
	if err != nil {
		t.Fatal(err)
	}

	for _, u := range r.Units {
		want := map[string]Condition{"web.service": Warning, "db.service": Fine, "cron.service": Broken}[u.Name]
		if u.Condition() != want {
			t.Errorf("%s, %d restarts, recent %v: %v, want %v", u.Name, u.Restarts, u.RecentRestart, u.Condition(), want)
		}
	}

	if !r.Units[0].Interesting() {
		t.Error("a static unit that just restarted isn't listed")
	}

	for _, c := range r.Stacks[0].Containers {
		want := map[string]Condition{"app-1": Warning, "app-2": Fine}[c.Name]
		if c.Condition() != want {
			t.Errorf("%s, %d restarts, recent %v: %v, want %v", c.Name, c.Restarts, c.RecentRestart, c.Condition(), want)
		}
	}

	want := []string{"failed: cron.service", "restarted: web.service ×3", "stack app: app-1 restarted ×7"}
	if got := r.Problems(); !slices.Equal(got, want) {
		t.Errorf("problems %q, want %q", got, want)
	}
}

// Elsewhere than NixOS, there is no deploy time or revision, and nothing's wrong.
func TestParseNotNixOS(t *testing.T) {
	raw, err := os.ReadFile("testdata/debian.probe")
	if err != nil {
		t.Fatal(err)
	}

	r, err := Parse(string(raw))
	if err != nil {
		t.Fatal(err)
	}

	if r.OS != "Debian GNU/Linux 12 (bookworm)" || !r.RebootPending || r.Docker != "" || len(r.Units) != 2 {
		t.Errorf("%+v", r)
	}

	if !r.Deployed.IsZero() || r.Revision != "" || len(r.Problems()) != 0 {
		t.Errorf("deployed %v, revision %q, problems %q", r.Deployed, r.Revision, r.Problems())
	}
}

// A command that fails on the host is a problem, not a silent gap.
func TestProbeErrors(t *testing.T) {
	out := "### meta\nnow=1\ndocker=sudo -n docker\nload=+inf\nmemory=-nan\n" + // awk dividing by zero
		"### error containers\nCannot connect to the Docker daemon\n" +
		"### error units\nFailed to connect\n  to bus\n"

	r, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}

	if r.Docker == "" {
		t.Error("docker that fails must still count as present")
	}

	if r.Load != nil || r.Memory != nil || r.Disk != nil || r.Temp != nil {
		t.Errorf("usage not measured must be unknown, not 0: load %v, memory %v, disk %v, temp %v", r.Load, r.Memory, r.Disk, r.Temp)
	}

	want := []string{"containers: Cannot connect to the Docker daemon", "units: Failed to connect to bus"}
	if !slices.Equal(r.Problems(), want) {
		t.Errorf("problems = %q, want %q", r.Problems(), want)
	}

	if _, err := Parse("nothing ran"); err == nil {
		t.Error("output without a meta section must be an error")
	}
}

// TestDockerCmd runs the probe here, against a fake docker that answers one way only:
// the probe must find that way, and keep sudo's error when there's none.
func TestDockerCmd(t *testing.T) {
	testutil.FakeBin(t, "sudo", `shift; SUDO=1 exec "$@"`) // sudo -n docker …: docker, as root

	for _, tt := range []struct{ name, answers, want string }{
		{"docker", `exit 0`, "docker"},
		{"rootless docker", `[ "$1" = -H ]`, fmt.Sprintf("docker -H unix:///run/user/%d/docker.sock", os.Getuid())},
		{"docker through sudo", `[ -n "$SUDO" ]`, "sudo -n docker"},
		{"no docker answers", `exit 1`, "sudo -n docker"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testutil.FakeBin(t, "docker", tt.answers)

			cmd := exec.CommandContext(t.Context(), "bash", "-s")
			cmd.Stdin = strings.NewReader(probeScript)

			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}

			r, err := Parse(string(out))
			if err != nil {
				t.Fatal(err)
			}

			if string(r.Docker) != tt.want {
				t.Errorf("docker answering %s: got %q, want %q", tt.answers, r.Docker, tt.want)
			}
		})
	}
}

// TestProbeAll runs the ssh path against a fake ssh: one good host, one refusing,
// one hanging, one whose probe stopped half-way.
func TestProbeAll(t *testing.T) {
	// Like real ssh: destination right after --, then the remote command.
	testutil.FakeBin(t, "ssh", `
while [ $# -gt 0 ] && [ "$1" != -- ]; do shift; done
case "$3" in "timeout "*" bash -s") ;; *) echo "ssh: bad destination or command: $2 $3" >&2; exit 255 ;; esac
cat >/dev/null
case "$2" in
  slow) sleep 5 ;;
  down) printf 'ssh: connect to host down port 22:\n Connection refused\n' >&2; exit 255 ;;
  half) printf '### meta\nnow=1\nreboot=true\n### error containers\nno \033]52;c;aGk=\007docker\n'; exit 124 ;;
esac
cat testdata/argiope.probe
`)

	start := time.Now()
	hosts := []inventory.Host{{Address: "ok"}, {Address: "down"}, {Address: "slow"}, {Address: "half"}}
	r := ProbeAll(t.Context(), hosts, time.Second)

	if took := time.Since(start); took > 4*time.Second {
		t.Errorf("a hanging host blocked for %s", took)
	}

	if r[0].Err != nil || len(r[0].Units) != 3 || r[0].Host.Address != "ok" {
		t.Errorf("ok host: %v %+v", r[0].Err, r[0])
	}

	if r[1].Err == nil || r[1].Err.Error() != "ssh: connect to host down port 22: Connection refused" {
		t.Errorf("down host: %v", r[1].Err)
	}

	if r[2].Err == nil || r[2].Err.Error() != "timed out after 1s" {
		t.Errorf("slow host: %v", r[2].Err)
	}

	// What the host sends is stripped of control characters (here, a clipboard write).
	want := []string{"containers: no docker", "probe: timed out on the host"}
	if r[3].Err != nil || !r[3].RebootPending || !slices.Equal(r[3].Errors, want) {
		t.Errorf("half host: %v %q", r[3].Err, r[3].Errors)
	}
}
