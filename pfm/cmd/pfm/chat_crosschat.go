package main

import (
	"os"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// chatVerbs is the verb layer a chat command calls: crosschat under the verbs that moved onto it.
func chatVerbs(runtime *commandRuntime) chatrouter.Verbs {
	return chatrouter.NewVerbs(runtime, commandRunner, paths.OSEnv{}, os.Stderr)
}
