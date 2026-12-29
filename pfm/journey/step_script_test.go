//go:build journey

package journey

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/rezzminator/professor/pfm/journey/harness"
)

// chatScriptSource drives pfm.py as `/pfm` documents it and prints what each verb answered, one per line.
const chatScriptSource = `import sys
import pfm

step, name, other = sys.argv[1:4]
if step == "new":
    born = pfm.new(name, "ping", engine="cc", cwd=other)
    print("new", born.name, bool(born.address))
    print("list", sum(chat.name == name for chat in pfm.list(all=True)))
else:
    chat = next(chat for chat in pfm.list(all=True) if chat.name == name)
    print("status", pfm.status(chat).state)
    print("last", pfm.last(chat))
    print("call", pfm.call(chat, "ping").live)
    print("dead", pfm.call(other, "later").live)
    print("kill", bool(pfm.kill(chat)))
`

// chatScript: the owner has the branch's chat run a Python script over pfm.py, by the run line `/pfm` gives:
// it starts a chat and lists it, then reads it, sends to it and to the ended child, and kills it.
func chatScript(c *harness.Ctx, s State) State {
	owner := c.Terminal(meshOwner)
	name, script := c.Unique("scripted"), s.Home+"/"+c.Unique("script")+".py"
	if err := os.WriteFile(script, []byte(chatScriptSource), 0o600); err != nil {
		c.Failf("write %s: %v", script, err)
	}
	c.Cleanup(func() {
		r := c.Read("pfm", "chat", "status", name, "--json")
		if r.Code == 0 {
			if r = c.Read("pfm", "chat", "end", name); r.Code != 0 {
				c.Logf("teardown: pfm chat end %s exited %d: %s%s", name, r.Code, r.Stderr, r.Stdout)
			}
		}
	})
	run := func(step, other, want string) {
		out := script + "." + step
		command := `PYTHONPATH="$(dirname "$(readlink -f ~/.claude/commands/pfm.md)")/../../../pfm/python" python3 ` +
			script + " " + step + " " + name + " " + other + " >" + out + " 2>" + out + ".err; echo done >>" + out
		message := directive(cli(command), turnStep("scripted"))
		said, errs, code := typedRun(c, owner, "script-"+step,
			"pfm chat call --allow-unsigned "+s.Name+" "+shellQuote(message))
		if code != 0 || errs != unsignedFromOwner {
			c.Failf("pfm chat call %s: exit %d, stdout %q, stderr %q; want exit 0, stderr %q", s.Name, code, said,
				errs, unsignedFromOwner)
		}
		var got string
		c.Poll("the "+step+" script's end", func() (bool, string) {
			r := c.Read("cat", out)
			got = r.Stdout
			return strings.HasSuffix(got, "done\n"), r.Stdout + r.Stderr
		})
		if got != want+"done\n" {
			c.Failf("the %s script printed %q, want %q; its stderr:\n%s", step, got, want, read(c, "cat", out+".err"))
		}
	}
	run("new", s.Project, "new "+name+" True\nlist 1\n")
	c.Poll(name+" idle", func() (bool, string) {
		r := c.Read("pfm", "chat", "status", name, "--json")
		var status struct {
			State string `json:"state"`
		}
		if r.Code != 0 {
			return false, r.Stdout + r.Stderr
		}
		if err := json.Unmarshal([]byte(r.Stdout), &status); err != nil {
			return false, "status --json is no JSON: " + err.Error() + ": " + r.Stdout
		}
		return status.State == "idle", r.Stdout
	})
	run("use", s.Mesh.ChildName, "status idle\nlast ok\ncall True\ndead False\nkill True\n")
	return s
}
