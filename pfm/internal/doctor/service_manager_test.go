package doctor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

// TestPrintStatuslineServiceDoctorReportsThreeStates watches the three states
// the row must never collapse: manager present with healthy units, no
// service manager on this host (an expected container/unmanaged-host
// answer, never a failure), and "could not ask" carrying the probe's own
// error text (an error must never render as absence). It drives
// printStatuslineServiceDoctor through StatuslineProbeOverride so the
// assertions hold on every platform this suite runs on, independent of
// which systemd/launchd probe the build itself compiles.
func TestPrintStatuslineServiceDoctorReportsThreeStates(t *testing.T) {
	probeErr := errors.New("dial unix /run/user/1000/bus: connect: no such file or directory")
	cases := []struct {
		name   string
		report ServiceManagerReport
		want   string
	}{
		{"present and healthy", ServiceManagerReport{Manager: "systemd", Present: true, Unit: serviceManagerUnitState{
			Unit: "pfm-statusline.service", Present: true, Enabled: true, Active: true, State: "active",
		}}, "doctor: service-manager=systemd unit=pfm-statusline.service present=true enabled=true active=active\n"},
		{
			"no service manager on this host",
			ServiceManagerReport{Manager: "systemd", Unit: serviceManagerUnitState{Unit: "pfm-statusline.service"}},
			"doctor: service-manager=none manager=systemd unit=pfm-statusline.service state=unavailable — no systemd user manager on this host (container or unmanaged); a chat's status line starts the source daemon itself\n",
		},
		{"could not ask", ServiceManagerReport{Manager: "systemd", Present: true, Unit: serviceManagerUnitState{
			Unit: "pfm-statusline.service", Err: probeErr,
		}}, "doctor: service-manager=systemd unit=pfm-statusline.service could_not_ask error=dial unix /run/user/1000/bus: connect: no such file or directory\n"},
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
			StatuslineProbeOverride = func(context.Context, deps.Runner) ServiceManagerReport {
				return testCase.report
			}
			defer func() { StatuslineProbeOverride = nil }()

			var output strings.Builder
			printStatuslineServiceDoctor(context.Background(), &output, nil)
			if got := output.String(); got != testCase.want {
				t.Errorf("output = %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestPrintStatuslineServiceDoctorPresentButUnhealthyNamesTheRemedy proves each
// unhealthy shape names the manager's own state word and the one command that
// clears it: an unstaged unit is cleared by the installer, a staged one that is
// not enabled or not active by the manager's start command.
func TestPrintStatuslineServiceDoctorPresentButUnhealthyNamesTheRemedy(t *testing.T) {
	cases := []struct {
		name   string
		report ServiceManagerReport
		want   []string
	}{
		{
			name: "systemd unit activating",
			report: ServiceManagerReport{Manager: "systemd", Present: true, Unit: serviceManagerUnitState{
				Unit: "pfm-statusline.service", Present: true, Enabled: true, State: "activating",
			}},
			want: []string{
				"present=true enabled=true active=activating",
				"systemctl --user enable --now pfm-statusline.service",
			},
		},
		{
			name: "systemd unit never staged",
			report: ServiceManagerReport{Manager: "systemd", Present: true, Unit: serviceManagerUnitState{
				Unit: "pfm-statusline.service", State: "inactive",
			}},
			want: []string{"present=false enabled=false active=inactive", "— run pfm install --yes"},
		},
		{
			name: "launchd label not running",
			report: ServiceManagerReport{Manager: "launchd", Present: true, Unit: serviceManagerUnitState{
				Unit: "com.professor.pfm.statusline", Present: true, Enabled: true, State: "not running",
			}},
			want: []string{"active=not running", "launchctl kickstart -k gui/$(id -u)/com.professor.pfm.statusline"},
		},
		{
			name: "launchd label unknown",
			report: ServiceManagerReport{Manager: "launchd", Present: true, Unit: serviceManagerUnitState{
				Unit: "com.professor.pfm.statusline",
			}},
			want: []string{"present=false", "— run pfm install --yes"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			StatuslineProbeOverride = func(context.Context, deps.Runner) ServiceManagerReport {
				return testCase.report
			}
			defer func() { StatuslineProbeOverride = nil }()

			var output strings.Builder
			warnings := printStatuslineServiceDoctor(context.Background(), &output, nil)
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

// TestServiceManagerForPicksTheKindsRows: each kind reports its own manager
// word, binary and units, whichever OS runs the test.
func TestServiceManagerForPicksTheKindsRows(t *testing.T) {
	for kind, want := range map[servicemanager.Kind][4]string{
		servicemanager.KindSystemd: {
			"systemd", "systemctl", "pfm-schedule.timer", "pfm-statusline.service",
		},
		servicemanager.KindLaunchd: {
			"launchd", "launchctl", "com.professor.pfm.schedule", "com.professor.pfm.statusline",
		},
	} {
		probe := serviceManagerFor(kind)
		if got := [4]string{
			probe.manager,
			probe.binary,
			probe.scheduleUnit,
			probe.statuslineUnit,
		}; got != want {
			t.Fatalf("serviceManagerFor(%s) = %q, want %q", kind, got, want)
		}
	}
}
