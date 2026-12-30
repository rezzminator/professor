// Package call reads and drives a live chat's pane through one socket-scoped door.
//
// Entry points: New builds the Engine (engine.go), Screen presses keys in,
// types into and reads it (screen.go), and Engine.OutgoingSender says who this process sends as (signature.go).
// Messages are sent by crosschat, not here.
//
// Files, one line each:
//   - engine.go is the Engine and this process's sender identity.
//   - signature.go reports the sender a message carried to another machine signs as.
//   - types.go declares the Request, Result, Target, Sender and Dependencies types and the receipt codes.
//   - refusal.go words each refusal of a chat function once, as both its CLI and its MCP door answer it.
//   - guards.go reads a captured screen: busy footer, composer draft, selector and exit dialog.
//   - busy_omp.go reads omp's working row off a captured screen.
//   - composer_wait.go says whether a capture draws a composer row yet.
//   - composer_box.go reads Claude's input box: ComposerBoxed tells it from a shell line, a named chat's labelled top
//     rule included, and ComposerBoxText and ComposerBoxEmpty read the draft rows it bounds.
//   - start_hold.go names the dialog a fresh Codex or OpenCode chat is held at, and its cure.
//   - screen.go is the Screen door other packages press keys in, type into and read a pane through.
//   - settled.go judges a footer as busy.
//   - tmux.go invokes tmux against an explicit socket path.
//   - herdr.go, herdr_input.go and herdr_keys.go read a Herdr pane and press its keys.
//   - herdr_proof.go proves a Herdr target's durable owner; herdr_bridge.go proves a pfm tmux chat client in a
//     Herdr pane's foreground.
//   - herdr_opencode.go reads OpenCode's composer there; herdr_opencode_window.go names the chat an OpenCode window
//     shows, herdr_opencode_evidence.go telling chats of one title apart by the screen, and herdr_opencode_proof.go
//     refuses a window that shows another chat.
package call
