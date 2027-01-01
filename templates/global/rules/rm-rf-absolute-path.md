---
omp: true
---

- In a shell command you run (not code you write), `rm` takes a literal path, no variable or substitution, `rm -rf` an absolute one, no glob: `rm -f /tmp/a/*.rc`, `rm -rf /tmp/a/build`, not `rm -f $L/*.rc`, `rm -rf "$DIR"`, `rm -rf ./build`. A script a prompt file hands you runs as written.
