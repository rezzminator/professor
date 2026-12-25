package installer

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stageGlobalSource writes one recorded clone's machine-global sources: two
// commands (a file and a directory) and one template skill — exactly the
// three shapes wireGlobalCommands and wireGlobalSkills link in the store.
func stageGlobalSource(t *testing.T, repo string) {
	t.Helper()
	writeFixture(t, filepath.Join(repo, "templates", "global", "commands", "tokens.md"), "# tokens command\n")
	writeFixture(t, filepath.Join(repo, "templates", "global", "commands", "tools", "go.md"), "# go command\n")
	writeFixture(t, filepath.Join(repo, "templates", "global", "skills", "pcm", "SKILL.md"), "# pcm skill\n")
	writeFixture(t, filepath.Join(repo, "templates", "global", "rules", "careful.md"), "# careful rule\n")
	writeFixture(t, filepath.Join(repo, "templates", "global", "scripts", "worktree.sh"), "#!/bin/sh\n")
}

// TestUninstallRemovesEveryMachineGlobalCommandAndSkillLink checks store teardown, including a dead retired skill.
func TestUninstallRemovesEveryMachineGlobalCommandAndSkillLink(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	repo := filepath.Join(home, ".professor")
	stageGlobalSource(t, repo)
	accounts := []string{ClaudeStore(home)}

	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeApply, Home: home, Runner: &fakeRunner{}, CodexHomes: []string{},
	}); err != nil {
		t.Fatal(err)
	}
	for _, config := range accounts {
		assertLink(t,
			filepath.Join(config, "commands", "tokens.md"),
			filepath.Join(repo, "templates", "global", "commands", "tokens.md"))
		assertLink(t,
			filepath.Join(config, "commands", "tools"),
			filepath.Join(repo, "templates", "global", "commands", "tools"))
		assertLink(t,
			filepath.Join(config, "rules", "careful.md"),
			filepath.Join(repo, "templates", "global", "rules", "careful.md"))
		assertLink(t,
			filepath.Join(config, "scripts", "worktree.sh"),
			filepath.Join(repo, "templates", "global", "scripts", "worktree.sh"))
		assertLink(t,
			filepath.Join(config, "skills", "pcm"),
			filepath.Join(repo, "templates", "global", "skills", "pcm"))
	}

	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeUninstall, Home: home, Runner: &fakeRunner{}, CodexHomes: []string{},
	}); err != nil {
		t.Fatal(err)
	}
	for _, config := range accounts {
		for _, relative := range []string{
			filepath.Join("commands", "tokens.md"),
			filepath.Join("commands", "tools"),
			filepath.Join("rules", "careful.md"),
			filepath.Join("scripts", "worktree.sh"),
			filepath.Join("skills", "pcm"),
		} {
			path := filepath.Join(config, relative)
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("uninstall left the machine-global link %s: %v", path, err)
			}
		}
	}
}

func TestTemplateSkillCleanupInBothRegistries(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"unwire", "retire removed template"} {
		t.Run(action, func(t *testing.T) {
			// Removing SKILL.md while the directory remains exercises ORPHAN, not just DEAD.
			t.Parallel()
			home := t.TempDir()
			var output bytes.Buffer
			installer, store, _ := globalFanoutEngine(t, home, true, &output)
			source := filepath.Join(installer.options.SourceRepo, "templates", "global", "skills", "beta")
			registries := []string{filepath.Join(store, "skills"), filepath.Join(home, ".agents", "skills")}
			for _, registry := range registries {
				target := filepath.Join(registry, "beta")
				symlinkFixture(t, source, target)
				assertFanoutLink(t, target, source)
				writeFixture(t, filepath.Join(registry, "mine", "SKILL.md"), "user skill\n")
			}
			var err error
			if action == "unwire" {
				err = installer.unwireGlobalRegistries()
			} else {
				if err := os.Remove(filepath.Join(source, "SKILL.md")); err != nil {
					t.Fatal(err)
				}
				err = installer.retireDeadRegistryLinks()
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, registry := range registries {
				requireNoPath(t, filepath.Join(registry, "beta"), "cleanup left template link")
				if got := readFixture(t, filepath.Join(registry, "mine", "SKILL.md")); got != "user skill\n" {
					t.Fatalf("cleanup changed user skill: %q", got)
				}
			}
		})
	}
}

// TestUninstallRemovesGlobalAgentLinks checks store agent links are unwired.
func TestUninstallRemovesGlobalAgentLinks(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	repo := filepath.Join(home, ".professor")
	agentsSource := filepath.Join(repo, "templates", "global", "agents")
	for _, name := range []string{"collector", "tracer"} {
		body := "---\nname: " + name + "\ndescription: " + name + " role.\n---\n\nbody\n"
		writeFixture(t, filepath.Join(agentsSource, name+".md"), body)
	}
	accounts := []string{ClaudeStore(home)}
	codexHomes := []string{filepath.Join(home, ".codex")}

	// engine-sync global links the agents on install; the jail stages the
	// links it would write, so the uninstall below is pfm's own unwire.
	for _, config := range accounts {
		for _, name := range []string{"collector", "tracer"} {
			symlinkFixture(t, filepath.Join(agentsSource, name+".md"), filepath.Join(config, "agents", name+".md"))
		}
	}

	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeUninstall, Home: home, Runner: &fakeRunner{}, CodexHomes: codexHomes,
	}); err != nil {
		t.Fatal(err)
	}
	for _, config := range accounts {
		for _, name := range []string{"collector", "tracer"} {
			path := filepath.Join(config, "agents", name+".md")
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("uninstall left the machine-global agent link %s: %v", path, err)
			}
		}
	}
}

// TestUninstallKeepsAndNamesAForeignGlobalLink pins the boundary of the
// ownership-by-target rule the sibling unwireGeneratedCodexAgents holds to: a
// registry entry that is not a link into the recorded clone's
// templates/global tree is never this installer's to remove — not a regular
// file, and not a symlink of a SHIPPED name that resolves somewhere else.
// The foreign same-named link is also NAMED in the transcript, so a kept
// entry is a reported decision rather than a silent omission.
func TestUninstallKeepsAndNamesAForeignGlobalLink(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	repo := filepath.Join(home, ".professor")
	stageGlobalSource(t, repo)
	config := filepath.Join(home, ".claude")

	operator := filepath.Join(home, "elsewhere", "tokens.md")
	writeFixture(t, operator, "# my own tokens command\n")
	foreign := filepath.Join(config, "commands", "tokens.md")
	if err := os.MkdirAll(filepath.Dir(foreign), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(operator, foreign); err != nil {
		t.Fatal(err)
	}
	foreignRule := filepath.Join(config, "rules", "careful.md")
	if err := os.MkdirAll(filepath.Dir(foreignRule), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(operator, foreignRule); err != nil {
		t.Fatal(err)
	}
	regular := filepath.Join(config, "skills", "mine", "SKILL.md")
	writeFixture(t, regular, "# operator skill\n")

	var transcript bytes.Buffer
	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeUninstall, Home: home, Runner: &fakeRunner{}, CodexHomes: []string{}, Stdout: &transcript,
	}); err != nil {
		t.Fatal(err)
	}
	target, linked := resolvedLink(foreign)
	if !linked || target != filepath.Clean(operator) {
		t.Fatalf("uninstall removed a foreign global command link: target=%q linked=%v", target, linked)
	}
	if target, linked := resolvedLink(foreignRule); !linked || target != filepath.Clean(operator) {
		t.Fatalf("uninstall removed a foreign global rules link: target=%q linked=%v", target, linked)
	}
	if !strings.Contains(transcript.String(), foreignRule) {
		t.Fatalf("uninstall kept the foreign rules link %s without naming it:\n%s", foreignRule, transcript.String())
	}
	if got := readFixture(t, regular); got != "# operator skill\n" {
		t.Fatalf("uninstall touched an operator-owned skill file: %q", got)
	}
	if !strings.Contains(transcript.String(), foreign) {
		t.Fatalf("uninstall kept the foreign link %s without naming it:\n%s", foreign, transcript.String())
	}
}

// TestUninstallRemovesGlobalAgentVariantLinks: a variant's link resolves into
// the clone's templates/generated/agents, not templates/global/agents, so the
// ownership-by-target rule has to know that directory too — otherwise
// uninstall leaves a working super-* agent in the store.
func TestUninstallRemovesGlobalAgentVariantLinks(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	agentsSource := filepath.Join(home, ".professor", "templates", "global", "agents")
	writeFixture(t, filepath.Join(agentsSource, "lead.md"),
		"---\nname: lead\ndescription: lead role.\neffort: low\n---\n\nbody\n")
	writeFixture(
		t,
		filepath.Join(agentsSource, "super-lead.md"),
		"---\nname: super-lead\nfrom: lead\neffort: medium\n---\n",
	)
	accounts := []string{ClaudeStore(home)}
	codexHomes := []string{filepath.Join(home, ".codex")}
	generated := filepath.Join(home, ".professor", "templates", "generated", "agents")

	// engine-sync global renders the variant into the clone's generated
	// directory and links it on install, so the uninstall below is pfm's own
	// unwire.
	writeFixture(t, filepath.Join(generated, "super-lead.md"), "---\nname: super-lead\neffort: medium\n---\n\nbody\n")
	for _, config := range accounts {
		symlinkFixture(t, filepath.Join(generated, "super-lead.md"), filepath.Join(config, "agents", "super-lead.md"))
	}

	if _, err := Run(context.Background(), Options{
		MCPConfigPath: testConfigPath(t),
		Mode:          ModeUninstall, Home: home, Runner: &fakeRunner{}, CodexHomes: codexHomes,
	}); err != nil {
		t.Fatal(err)
	}
	for _, config := range accounts {
		path := filepath.Join(config, "agents", "super-lead.md")
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("uninstall left the variant agent link %s: %v", path, err)
		}
	}
}
