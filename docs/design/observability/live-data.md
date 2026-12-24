# Reading live data

Binds every query, file read, output and reply of `/design:observability`. Raw data stands in `/tmp/<project>/observability/<target>/work/` alone, `<project>` the target repository's directory name minus any leading dot, and is deleted at the end of the run, after its checks; a `dashboard` run keeps it until the owner accepts or drops the mock, since each correction reruns the checks.

- Read-only is held by the connection: a read-only role, transaction or open, on a replica where one exists. Production is read only through access the project already grants for reading.
- Every query on a live store has a time limit: `statement_timeout` or its like on a server, `timeout 60 <client>` on a local file (a busy timeout limits only the wait for a lock).
- A large or busy local store is read through one snapshot in `work/`, taken by the store's own command in one read transaction and one step (SQLite: `VACUUM INTO`, or a backup of all pages at once); a file copy can be corrupt.
- What leaves a source, for an output or your context, is counts, or single rows masked inside the query: a length, a presence flag or a stand-in (`customer 3`) in place of anything that names a person, a customer or their words.
- A source that could not be read stays on the map as failed, with its error.
- The product is run and timed with the environment its real runs have, read from the service definition or the owner's shell and launcher, never assumed; a test copy changes only which stores and channels it points at: an unset variable can switch off the very source that is slow or broken.
- A figure in the design carries the command that gave it and its span.
