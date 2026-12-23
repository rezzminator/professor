package installer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// pluginService is a plugin whose binary keeps a service running past every
// chat: a new build on disk reaches nobody until that service is replaced.
type pluginService struct {
	// launcher, under the installed plugin, puts its released binary in place;
	// verify is the environment entry that makes it also replace a local build
	// of the same version.
	launcher, verify string
	// sums, under the installed plugin, lists the released binaries' checksums.
	sums string
	// replace hands a running service over to the binary run, hot, and prints
	// pluginServiceReplacement; status prints pluginServiceStatus.
	replace, status []string
	// proxy replaces an older service, run with an empty stdin: the route for a
	// release that lacks replace.
	proxy []string
	// stop ends the service, whose next use starts the installed build: the
	// repair where replace is lacking.
	stop []string
}

// pluginServices is one row per plugin of ours with a service. gpt-gateway has
// one too and stays out: pfm never touches it.
var pluginServices = map[string]pluginService{
	harvesterPlugin: {
		launcher: filepath.Join("libexec", harvesterPlugin),
		verify:   "HARVESTER_VERIFY_BINARY=1",
		sums:     filepath.Join("libexec", "SHA256SUMS"),
		replace:  []string{"replace-daemon", "--json"},
		status:   []string{"status", "--json"},
		proxy:    []string{"mcp"},
		stop:     []string{"stop"},
	},
}

// refreshPluginService makes the running service of an installed, enabled
// plugin of ours the build this pass installed, and reads its version back. A
// service that does not run is left so, unless the plugin's own rules want it.
func (installer *engine) refreshPluginService(
	ctx context.Context,
	run *claudePluginRun,
	target *ClaudePluginTarget,
) error {
	service, ok := pluginServices[target.Name]
	if !ok || target.InstallOnly || target.ID != target.Name+"@"+pfmconfig.ProfessorMarketplace {
		return nil
	}
	if !installer.apply {
		return installer.change(
			"replace a running "+target.Name+" daemon that is not the build this install puts in place",
			nil,
		)
	}
	document, err := claudeplugin.ReadSettings(run.settingsPath)
	if err != nil {
		return err
	}
	installs, err := claudeplugin.ReadInstalls(run.dir)
	if err != nil {
		return err
	}
	if !pluginEnabled(document, target.ID) || len(installs[target.ID]) == 0 {
		return nil
	}
	source := target.Checkout
	if !target.Local {
		source = installs[target.ID][0].InstallPath
		for _, install := range installs[target.ID] {
			if install.Scope == "user" {
				source = install.InstallPath
			}
		}
	}
	version, err := goPluginCheckoutVersion(source)
	if err != nil {
		return err
	}
	binary, err := goBinaryPlugins[target.Name].binaryPath(
		installer.goPluginEnvironment(target.Name), installer.options.Home, version)
	if err != nil {
		return err
	}
	command := pluginServiceCommand{installer: installer, ctx: ctx, name: target.Name, binary: binary, version: version}
	if !target.Local {
		if err := command.launch(source, service); err != nil {
			return err
		}
	}
	return command.swap(service)
}

// releasedSHA256 is asset's checksum in the SHA256SUMS file at path.
func releasedSHA256(path, asset string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(raw)) {
		if fields := strings.Fields(line); len(fields) == 2 && fields[1] == asset {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf("%s: no checksum for %s", path, asset)
}
