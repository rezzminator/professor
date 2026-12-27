package deps

// chatMemoryCommands are what the per-chat memory limit asks the systemd user manager through.
var chatMemoryCommands = []Entry{
	{
		Name:        "busctl",
		Purpose:     "the per-chat memory limit's calls to the systemd user manager",
		Platforms:   []string{platformLinux},
		VersionArgs: []string{versionFlag},
		Parse:       firstVersion,
		InstallHint: "install systemd to limit a chat's memory",
	},
	{
		Name:        "loginctl",
		Purpose:     "whether the systemd user manager outlives a logout",
		Platforms:   []string{platformLinux},
		VersionArgs: []string{versionFlag},
		Parse:       firstVersion,
		InstallHint: "install systemd to limit a chat's memory",
	},
}

// chatMemory is those commands where options asks for them. OptionalCommands never does: they are systemd's own,
// and nothing is wired when they appear after an install.
func chatMemory(options Options) []Entry {
	if options.OmitChatMemory {
		return nil
	}
	return chatMemoryCommands
}
