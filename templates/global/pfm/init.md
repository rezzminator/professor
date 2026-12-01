# `/pfm init [dir]` — set Professor up in a new project

`{dir}`: the argument, else the working directory. `{clone}`: as `/pfm` defines it. Work only in `{dir}`; the clone is read-only input. Set up = `{dir}/.professor/manifest.json` holds an `interview` object (SETUP.md § Install interview step 2 writes it).

1. Set up, with `{dir}/.professor/baseline.json`: run the project-tier update (`/pfm` § Adopter update flow) instead; never re-run the setup.
2. Set up, without `baseline.json`: the install predates scaffolding; run `pfm update adopt` per `/pfm` § Adopter update flow step 1 instead.
3. Not set up, with `baseline.json`: `pfm init` already ran; skip to step 5.
4. Neither file: run `pfm init {dir}`.
5. Read `{clone}/docs/SETUP.md` and `{clone}/docs/PLACEHOLDERS.md`, then follow SETUP.md § Install interview end to end: the Phase 1 interview, the user's "go", Phase 2, the Phase 3 smoke test.
6. Done when the interview's closing pins are written and `pfm doctor --project-updates --root {dir}` ends `clean`, exit 0.
