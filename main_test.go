package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cmdoret/sshwarm/internal/testutil"
)

// sshwarm runs sshwarm with args, in the environment env.
func sshwarm(t *testing.T, env map[string]string, args ...string) (code int, stdout, stderr string) {
	t.Helper()

	var out, errs strings.Builder
	code = run(t.Context(), args, &out, &errs, func(k string) string { return env[k] })

	return code, out.String(), errs.String()
}

// The help of sshwarm and of each command goes to stdout, and isn't an error.
func TestHelp(t *testing.T) {
	for args, want := range map[string]string{
		"--help":        "Usage: sshwarm [flags] [command]",
		"status --help": "Usage: sshwarm [flags] status",
		"probe -h":      "Usage: sshwarm [flags] probe",
	} {
		t.Run(args, func(t *testing.T) {
			if code, out, errs := sshwarm(t, nil, strings.Fields(args)...); code != 0 || !strings.HasPrefix(out, want) || errs != "" {
				t.Errorf("exit %d, stdout %.40q, stderr %q", code, out, errs)
			}
		})
	}
}

// Every flag is in its help, which is written by hand.
func TestHelpListsFlags(t *testing.T) {
	var global strings.Builder
	if err := usage(&global); err != nil {
		t.Fatal(err)
	}

	flags, err := globalFlags(&options{}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}

	status, _ := statusFlags()

	for help, fs := range map[string]*flag.FlagSet{global.String(): flags, statusHelp: status} {
		fs.VisitAll(func(f *flag.Flag) {
			if !strings.Contains(help, "--"+f.Name+" ") {
				t.Errorf("--%s isn't in the help of %s", f.Name, fs.Name())
			}
		})
	}
}

// A mistake says what's wrong on stderr, and exits 2: 1 is status's problems.
func TestErrors(t *testing.T) {
	for args, want := range map[string]string{
		"nope":                 `unknown command "nope"`,
		"--bogus":              "flag provided but not defined: -bogus",
		"status --format yaml": `unknown format "yaml"`,
	} {
		t.Run(args, func(t *testing.T) {
			if code, out, errs := sshwarm(t, nil, strings.Fields(args)...); code != 2 || out != "" || !strings.Contains(errs, want) {
				t.Errorf("exit %d, stdout %q, stderr %q", code, out, errs)
			}
		})
	}
}

// status prints the table or JSON of the machines in the hosts file, and exits 1 when
// one has a problem, without saying more than its output.
func TestStatus(t *testing.T) {
	probe, err := filepath.Abs("internal/swarm/testdata/argiope.probe") // a machine with problems
	if err != nil {
		t.Fatal(err)
	}

	testutil.FakeBin(t, "ssh", `cat >/dev/null; cat "`+probe+`"`)

	hosts := filepath.Join(t.TempDir(), "hosts.toml")
	if err := os.WriteFile(hosts, []byte("[[host]]\nname = \"web\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{"SSHWARM_HOSTS": hosts}

	if code, out, errs := sshwarm(t, env, "status"); code != 1 || !strings.Contains(out, "degraded") || !strings.Contains(out, "web disk 93% full") || errs != "" {
		t.Errorf("status: exit %d, stderr %q, stdout:\n%s", code, errs, out)
	}

	code, out, errs := sshwarm(t, env, "status", "--format", "json")

	var machines []struct{ Name, State string }
	if err := json.Unmarshal([]byte(out), &machines); err != nil || code != 1 || errs != "" {
		t.Fatalf("status --format json: exit %d, %v, stderr %q, stdout:\n%s", code, err, errs, out)
	}

	if len(machines) != 1 || machines[0].Name != "web" || machines[0].State != "degraded" {
		t.Errorf("status --format json: %+v", machines)
	}
}

// The machines come from a flag, which beats both variables, else a variable, else
// the default hosts file. A hosts file and a flake given together are a mistake.
func TestHostSource(t *testing.T) {
	probe, err := filepath.Abs("internal/swarm/testdata/argiope.probe")
	if err != nil {
		t.Fatal(err)
	}

	testutil.FakeBin(t, "ssh", `cat >/dev/null; cat "`+probe+`"`)
	testutil.FakeBin(t, "nix", "echo the flake >&2; exit 1")

	home, empty := t.TempDir(), t.TempDir()
	config := filepath.Join(home, ".config")

	hosts := filepath.Join(config, "sshwarm", "hosts.toml")
	if err := os.MkdirAll(filepath.Dir(hosts), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(hosts, []byte("[[host]]\nname = \"web\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name       string
		env        map[string]string
		args, want string // want is in stdout or stderr
	}{
		{"default file in home", map[string]string{"HOME": home}, "status", "web disk"},
		{"default file in xdg config home", map[string]string{"XDG_CONFIG_HOME": config}, "status", "web disk"},
		{"relative xdg config home ignored", map[string]string{"XDG_CONFIG_HOME": "relative", "HOME": home}, "status", "web disk"},
		{"no default file names its path", map[string]string{"HOME": empty}, "status", "or write " + filepath.Join(empty, ".config", "sshwarm", "hosts.toml")},
		{"no home names the variable", nil, "status", "or write $XDG_CONFIG_HOME/sshwarm/hosts.toml"},
		{"flake flag beats hosts variable", map[string]string{"SSHWARM_HOSTS": hosts}, "--flake . status", "the flake"},
		{"hosts flag beats flake variable", map[string]string{"SSHWARM_FLAKE": "."}, "--hosts " + hosts + " status", "web disk"},
		{"both variables", map[string]string{"SSHWARM_HOSTS": hosts, "SSHWARM_FLAKE": "."}, "status", "choose one"},
		{"both flags", nil, "--hosts " + hosts + " --flake . status", "choose one"},
		{"invalid timeout variable", map[string]string{"SSHWARM_TIMEOUT": "soon"}, "status", `SSHWARM_TIMEOUT: time: invalid duration "soon"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, out, errs := sshwarm(t, tt.env, strings.Fields(tt.args)...); !strings.Contains(out+errs, tt.want) {
				t.Errorf("%v sshwarm %s: no %q in stdout %q, stderr %q", tt.env, tt.args, tt.want, out, errs)
			}
		})
	}
}

// SSHWARM_TIMEOUT is --timeout's default.
func TestEnvDuration(t *testing.T) {
	var opts options

	if _, err := globalFlags(&opts, func(k string) string { return map[string]string{"SSHWARM_TIMEOUT": "5s"}[k] }); err != nil {
		t.Fatal(err)
	}

	if opts.timeout != 5*time.Second {
		t.Errorf("timeout %v, want 5s", opts.timeout)
	}
}

// The version line has what the build stamped, before what Go records.
func TestVersion(t *testing.T) {
	saved := [2]string{version, commit}
	t.Cleanup(func() { version, commit = saved[0], saved[1] })
	version, commit = "v1.2.0", "abc1234"

	if code, out, _ := sshwarm(t, nil, "--version"); code != 0 || out != "sshwarm 1.2.0 (abc1234)\n" {
		t.Errorf("--version: exit %d, %q", code, out)
	}
}

// SSHWARM_READ_ONLY is on when set, but to a false value: a typo errs on the safe side.
func TestEnvOn(t *testing.T) {
	for v, want := range map[string]bool{"": false, "false": false, "true": true, "yes": true} {
		t.Run(fmt.Sprintf("%q", v), func(t *testing.T) {
			if got := envOn(v); got != want {
				t.Errorf("SSHWARM_READ_ONLY=%q: on %v, want %v", v, got, want)
			}
		})
	}
}
