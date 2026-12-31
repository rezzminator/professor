package installer

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

// What a service runs is compared by what its record says; one that cannot be read never counts as unchanged.
func TestServiceStampTellsWhatChanged(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	installer := &engine{
		options:     Options{Home: home, Stdout: io.Discard},
		apply:       true,
		managedRoot: managedRootForHome(home),
	}
	binary := filepath.Join(home, ".local", "bin", "pfm")
	service := stampedService{unit: "x.service", record: "x.sha256", word: "the x service"}
	compare := func(name, definition string, stale, definitionStale bool) serviceStamp {
		t.Helper()
		stamp, err := installer.serviceStamp(service, []byte(definition))
		if err != nil || stamp.stale != stale || stamp.definitionStale != definitionStale {
			t.Fatalf(
				"%s: stale %t, definition %t, %v; want %t, %t",
				name,
				stamp.stale,
				stamp.definitionStale,
				err,
				stale,
				definitionStale,
			)
		}
		return stamp
	}
	compare("never recorded, no binary", "one", true, true)
	writeFixture(t, binary, "build one")
	must(t, installer.recordServiceStamp(service, compare("a binary came", "one", true, true)))
	compare("recorded", "one", false, false)
	compare("another definition", "two", true, true)
	writeFixture(t, binary, "build two")
	compare("another binary", "one", true, false)
	service.followsBuild = true
	compare("another binary, which the service follows by itself", "one", false, false)
	compare("another definition of a service that follows the build", "two", true, true)
	service.followsBuild = false

	record := filepath.Join(managedRootForHome(home), "x.sha256")
	must(t, installer.removeServiceStamp(service))
	must(t, installer.removeServiceStamp(service))
	must(t, os.Mkdir(record, 0o755))
	if _, err := installer.serviceStamp(
		service,
		nil,
	); err == nil ||
		err.Error() != "read the x service's record: read "+record+": is a directory" {
		t.Fatalf("an unreadable record = %v", err)
	}
	must(t, os.Remove(binary))
	must(t, os.Mkdir(binary, 0o755))
	if _, err := installer.serviceStamp(service, nil); err == nil ||
		err.Error() != "read the pfm binary "+binary+" the x service runs: read "+binary+": is a directory" {
		t.Fatalf("an unreadable binary = %v", err)
	}
}
