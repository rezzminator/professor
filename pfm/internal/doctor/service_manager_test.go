package doctor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

// mcpEnabledRuntime is a runtime whose config serves one MCP server, so the
// service-manager row probes instead of reporting disabled-in-config.
func mcpEnabledRuntime() config.Runtime {
	return config.Runtime{
		Config: config.Config{MCPServers: map[string]config.MCPServer{config.MCPServerChat: {Enabled: true}}},
	}
}

// TestPrintServiceManagerDoctorReportsThreeStates watches the three states
// the row must never collapse: manager present with healthy units, no
// service manager on this host (an expected container/unmanaged-host
// answer, never a failure), and "could not ask" carrying the probe's own
// error text (an error must never render as absence). It drives
// printServiceManagerDoctor through ServiceManagerProbeOverride so the
// assertions hold on every platform this suite runs on, independent of
// which systemd/launchd probe the build itself compiles.
func TestPrintServiceManagerDoctorReportsThreeStates(t *testing.T) {
	probeErr := errors.New("dial unix /run/user/1000/bus: connect: no such file or directory")
	cases := []struct {
		name   string
		report ServiceManagerReport
		want   string
	}{
		{"present and healthy", ServiceManagerReport{Manager: "systemd", Present: true, Unit: serviceManagerUnitState{
			Unit: "pfm-mcp.service", Present: true, Enabled: true, Active: true, State: "active",
		}}, "doctor: service-manager=systemd unit=pfm-mcp.service present=true enabled=true active=active\n"},
		{
			"no service manager on this host",
			ServiceManagerReport{Manager: "systemd", Unit: serviceManagerUnitState{Unit: "pfm-mcp.service"}},
			"doctor: service-manager=none manager=systemd unit=pfm-mcp.service state=unavailable — no systemd user manager on this host (container or unmanaged); the pfm daemon must be started by hand\n",
		},
		{"could not ask", ServiceManagerReport{Manager: "systemd", Present: true, Unit: serviceManagerUnitState{
			Unit: "pfm-mcp.service", Err: probeErr,
		}}, "doctor: service-manager=systemd unit=pfm-mcp.service could_not_ask error=dial unix /run/user/1000/bus: connect: no such file or directory\n"},
		{
			"status-line daemon healthy",
			ServiceManagerReport{Manager: "systemd", Present: true, Unit: serviceManagerUnitState{
				Unit: "pfm-statusline.service", Present: true, Enabled: true, Active: true, State: "active",
			}},
			"doctor: service-manager=systemd unit=pfm-statusline.service present=true enabled=true active=active\n",
		},
		{
			"status-line daemon, no service manager",
			ServiceManagerReport{
				Manager: "launchd",
				Unit:    serviceManagerUnitState{Unit: "com.professor.pfm.statusline"},
			},
			"doctor: service-manager=none manager=launchd unit=com.professor.pfm.statusline state=unavailable — no launchd user manager on this host (container or unmanaged); a chat's status line starts the source daemon itself\n",
		},
		{
			"status-line daemon down",
			ServiceManagerReport{Manager: "launchd", Present: true, Unit: serviceManagerUnitState{
				Unit: "com.professor.pfm.statusline", Present: true, Enabled: true, State: "not running",
			}},
			"doctor: service-manager=launchd unit=com.professor.pfm.statusline present=true enabled=true active=not running — start with: launchctl kickstart -k gui/$(id -u)/com.professor.pfm.statusline\n",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			ServiceManagerProbeOverride = func(context.Context, deps.Runner) ServiceManagerReport {
				return testCase.report
			}
			defer func() { ServiceManagerProbeOverride = nil }()

			StatuslineProbeOverride = ServiceManagerProbeOverride
			defer func() { StatuslineProbeOverride = nil }()

			var output strings.Builder
			if strings.HasPrefix(testCase.name, "status-line") {
				printStatuslineServiceDoctor(context.Background(), &output, nil)
			} else {
				printServiceManagerDoctor(context.Background(), &output, nil, mcpEnabledRuntime())
			}
			if got := output.String(); got != testCase.want {
				t.Errorf("output = %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestPrintServiceManagerDoctorPresentButUnhealthyNamesTheRemedy proves each
// unhealthy shape names the manager's own state word and the one command that
// clears it: an unstaged unit is cleared by the installer, a staged one that is
// not enabled or not active by the manager's start command.
func TestPrintServiceManagerDoctorPresentButUnhealthyNamesTheRemedy(t *testing.T) {
	cases := []struct {
		name   string
		report ServiceManagerReport
		want   []string
	}{
		{
			name: "systemd unit activating",
			report: ServiceManagerReport{Manager: "systemd", Present: true, Unit: serviceManagerUnitState{
				Unit: "pfm-mcp.service", Present: true, Enabled: true, State: "activating",
			}},
			want: []string{
				"present=true enabled=true active=activating",
				"systemctl --user enable --now pfm-mcp.service",
			},
		},
		{
			name: "systemd unit never staged",
			report: ServiceManagerReport{Manager: "systemd", Present: true, Unit: serviceManagerUnitState{
				Unit: "pfm-mcp.service", State: "inactive",
			}},
			want: []string{"present=false enabled=false active=inactive", "— run pfm install --yes"},
		},
		{
			name: "launchd label not running",
			report: ServiceManagerReport{Manager: "launchd", Present: true, Unit: serviceManagerUnitState{
				Unit: "com.professor.pfm.mcp", Present: true, Enabled: true, State: "not running",
			}},
			want: []string{"active=not running", "launchctl kickstart -k gui/$(id -u)/com.professor.pfm.mcp"},
		},
		{
			name: "launchd label unknown",
			report: ServiceManagerReport{Manager: "launchd", Present: true, Unit: serviceManagerUnitState{
				Unit: "com.professor.pfm.mcp",
			}},
			want: []string{"present=false", "— run pfm install --yes"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			ServiceManagerProbeOverride = func(context.Context, deps.Runner) ServiceManagerReport {
				return testCase.report
			}
			defer func() { ServiceManagerProbeOverride = nil }()

			var output strings.Builder
			warnings := printServiceManagerDoctor(context.Background(), &output, nil, mcpEnabledRuntime())
			if warnings != 1 {
				t.Fatalf("unhealthy unit reported %d warnings, want 1, output=%q", warnings, output.String())
			}
			got := output.String()
			for _, want := range testCase.want {
				if !strings.Contains(got, want) {
					t.Fatalf("output %q missing %q", got, want)
				}
			}
			if strings.Contains(got, "active=false") || strings.Contains(got, "active=true") {
				t.Fatalf("output %q renders the manager's state as a boolean", got)
			}
		})
	}
}

// TestPrintServiceManagerDoctorDisabledInConfigNeverProbes: with every MCP
// server disabled there is no daemon to supervise — the row says so, asks the
// manager nothing and warns nothing.
func TestPrintServiceManagerDoctorDisabledInConfigNeverProbes(t *testing.T) {
	ServiceManagerProbeOverride = func(context.Context, deps.Runner) ServiceManagerReport {
		t.Fatal("a disabled MCP config must not probe the service manager")
		return ServiceManagerReport{}
	}
	defer func() { ServiceManagerProbeOverride = nil }()

	runtime := config.Runtime{
		Config: config.Config{MCPServers: map[string]config.MCPServer{config.MCPServerChat: {Enabled: false}}},
	}
	var output strings.Builder
	if warnings := printServiceManagerDoctor(context.Background(), &output, nil, runtime); warnings != 0 {
		t.Fatalf("disabled-in-config reported %d warnings, output=%q", warnings, output.String())
	}
	manager, unit := serviceManagerIdentity()
	want := "doctor: service-manager=" + manager + " unit=" + unit + " disabled-in-config\n"
	if output.String() != want {
		t.Fatalf("output = %q, want %q", output.String(), want)
	}
}

// TestServiceManagerForPicksTheKindsRows: each kind reports its own manager
// word, binary and units, whichever OS runs the test.
func TestServiceManagerForPicksTheKindsRows(t *testing.T) {
	for kind, want := range map[servicemanager.Kind][5]string{
		servicemanager.KindSystemd: {
			"systemd", "systemctl", "pfm-mcp.service", "pfm-schedule.timer", "pfm-statusline.service",
		},
		servicemanager.KindLaunchd: {
			"launchd", "launchctl", "com.professor.pfm.mcp", "com.professor.pfm.schedule", "com.professor.pfm.statusline",
		},
	} {
		probe := serviceManagerFor(kind)
		if got := [5]string{
			probe.manager,
			probe.binary,
			probe.mcpUnit,
			probe.scheduleUnit,
			probe.statuslineUnit,
		}; got != want {
			t.Fatalf("serviceManagerFor(%s) = %q, want %q", kind, got, want)
		}
	}
}
