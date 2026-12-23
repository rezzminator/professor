# What speaks up

What `/design:observability` step 4 designs.

## Three reaches

- Interrupt: pushed to a person who must act now.
- Surface: a mark where its reader already looks: a status line, the head of a report, the daily report.
- Ask: answered by a command.

A condition gets the weakest reach that still leaves time to act. What people feel (work failed, late, missing, wrong) interrupts; a cause inside the machine is surfaced, and interrupts only where it foretells a loss nobody can undo in time: a full disk, a missing backup, an expiring certificate, a cap about to be hit.

## The registry

Every alarm, a condition that interrupts or surfaces, is a row of one registry in code, thresholds there and nowhere else. A row as the design writes it, every field filled, for an invented invoicing product:

```markdown
### invoices-stopped

- who learns: owner, by phone
- in their words: "customers are not getting invoices"
- how soon: 15 min
- signal: `invoice.send`, outcome
- condition: no `done` in 15 min while orders arrive
- told once: one message per cause until it ends, then "ended after 40 min, 212 invoices late"
- quiet when: no order arrived; a release is running
- first act: `billing trace --last-failed invoice.send`
- if this signal dies: the outside watcher reports the missing heartbeat within 10 min
```

- Threshold: from the project's own history, not from habit: the value the last quiet weeks never crossed, tried on the bad days the store remembers; both counts stand beside it. With no history: a promise the owner states, marked to be set again after a month.
- A figure that could not be read is an alarm of its own, never a pass.
- A row with no first act is no interrupt: it is surfaced, the field reading `none`.

## Quiet cases

They look like failures and are recorded as outcomes; only a burst of them speaks:

- the person's own refused input
- the client that left
- a retry still allowed
- an optional part that fell back
- one missed beat of the monitor itself

A caller of ours asking for what cannot exist is a defect, not a quiet case. An alarm that cried for nothing is a defect too: its condition is repaired and the case added to its row, never muted.

## The daily report

One message a day at a fixed hour, short enough to be read each time: what people did, what failed and the newest causes, spend, what grows towards a limit, what waits on a person, and first of all whatever makes the report incomplete. It is sent on a quiet day too: its absence is the sign that the reporter is dead. A tool on people's own machines shows this on its surface or in its state command instead.

## The outside watcher

Runs where the project does not: another machine, the code host's scheduler. It checks from outside that the public address answers and the certificate is not near its end, that the deep health check (every part it needs, the alarm path included) is good, and that the heartbeat, a proof of life the project writes at a fixed interval, is fresh. Its own failure is seen by the owner, since the service that runs it reports a failed run. The design says how long a total death stays unknown. With no second machine, the state command at the next use is the watcher, and the design says so.
