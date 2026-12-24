package workbench

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

//go:embed opencode_herdr_plugin.mjs
var openCodeHerdrPlugin string

//go:embed opencode_engine_guard_plugin.js
var openCodeEngineGuardPlugin string

//go:embed opencode_plugin_log_dir_plugin.js
var openCodePluginLogDirPlugin string

// herdrPluginBinaryToken is the placeholder an embedded plugin holds where
// the staged copy carries the pfm binary's absolute path.
const herdrPluginBinaryToken = `"__PFM_BINARY__"`

// openCodePluginTemplate is an embedded plugin and the one absolute path, what
// it names and the placeholder it replaces, its staged copy carries.
type openCodePluginTemplate struct {
	label, body, pathName, token string
}

var (
	herdrPluginTemplate = openCodePluginTemplate{
		"OpenCode Herdr plugin", openCodeHerdrPlugin, "pfm binary", herdrPluginBinaryToken,
	}
	engineGuardPluginTemplate = openCodePluginTemplate{
		"OpenCode engine-guard plugin", openCodeEngineGuardPlugin, "pfm binary", herdrPluginBinaryToken,
	}
	pluginLogDirPluginTemplate = openCodePluginTemplate{
		"OpenCode plugin-log-dir plugin", openCodePluginLogDirPlugin, "plugin log folder", `"__PLUGIN_LOG_DIR__"`,
	}
)

// StageOpenCodeHerdrPlugin atomically replaces an absent or stale Herdr
// reporter plugin with the embedded one, carrying pfmBinary — the absolute
// path the plugin spawns for every report, never a bare PATH name.
func StageOpenCodeHerdrPlugin(path, pfmBinary string) error {
	return herdrPluginTemplate.stage(path, pfmBinary)
}

// OpenCodeHerdrPluginBody is the Herdr reporter plugin as staged with
// pfmBinary, for a caller judging whether a staged copy is current.
func OpenCodeHerdrPluginBody(pfmBinary string) (string, error) {
	return herdrPluginTemplate.render(pfmBinary)
}

// StageOpenCodeEngineGuardPlugin atomically replaces an absent or stale
// engine-guard plugin with the embedded one, carrying pfmBinary, the guard
// it runs before every OpenCode write tool.
func StageOpenCodeEngineGuardPlugin(path, pfmBinary string) error {
	return engineGuardPluginTemplate.stage(path, pfmBinary)
}

// OpenCodeEngineGuardPluginBody is the engine-guard plugin as staged with
// pfmBinary, for a caller judging whether a staged copy is current.
func OpenCodeEngineGuardPluginBody(pfmBinary string) (string, error) {
	return engineGuardPluginTemplate.render(pfmBinary)
}

// StageOpenCodePluginLogDirPlugin atomically replaces an absent or stale
// plugin-log-dir plugin with the embedded one, carrying logDir, the
// PLUGIN_LOG_DIR it gives an OpenCode chat started without one.
func StageOpenCodePluginLogDirPlugin(path, logDir string) error {
	return pluginLogDirPluginTemplate.stage(path, logDir)
}

// OpenCodePluginLogDirPluginBody is the plugin-log-dir plugin as staged with
// logDir, for a caller judging whether a staged copy is current.
func OpenCodePluginLogDirPluginBody(logDir string) (string, error) {
	return pluginLogDirPluginTemplate.render(logDir)
}

func (template openCodePluginTemplate) stage(path, carried string) error {
	label := template.label
	body, err := template.render(carried)
	if err != nil {
		obs.Logger(context.Background()).Error(label, "path", path, obs.FieldErr, err)
		return err
	}
	current, err := os.ReadFile(path)
	if err == nil && string(current) == body {
		return nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		wrapped := fmt.Errorf("read %s %s: %w", label, path, err)
		obs.Logger(context.Background()).Error(label, "path", path, obs.FieldErr, wrapped)
		return wrapped
	}
	if err := atomicfile.Write(path, []byte(body), 0o600); err != nil {
		wrapped := fmt.Errorf("write %s %s: %w", label, path, err)
		obs.Logger(context.Background()).Error(label, "path", path, obs.FieldErr, wrapped)
		return wrapped
	}
	return nil
}

func (template openCodePluginTemplate) render(carried string) (string, error) {
	if !strings.HasPrefix(carried, "/") {
		return "", fmt.Errorf("%s needs an absolute %s path, got %q", template.label, template.pathName, carried)
	}
	encoded, err := json.Marshal(carried)
	if err != nil {
		return "", fmt.Errorf("encode %s path %q: %w", template.pathName, carried, err)
	}
	if strings.Count(template.body, template.token) != 1 {
		return "", fmt.Errorf("embedded %s lacks its %s placeholder", template.label, template.token)
	}
	return strings.Replace(template.body, template.token, string(encoded), 1), nil
}
