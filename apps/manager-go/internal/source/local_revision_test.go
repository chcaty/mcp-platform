package source

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

func TestDiscoverLocalSourceRevisionTracksContentPerService(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"first", "second"} {
		writeReloadableService(t, root, id, "")
		testfiles.Write(t, root, id+"/main.go", "before")
	}
	before := localRevisions(t, root)
	if before["first"] == "" || before["second"] == "" {
		t.Fatal("default local development must fingerprint source content")
	}
	// Same-size edits with the same timestamp still change content identity.
	file := filepath.Join(root, "first/main.go")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	testfiles.Write(t, root, "first/main.go", "change")
	if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	after := localRevisions(t, root)
	if before["first"] == after["first"] || before["second"] != after["second"] {
		t.Fatalf("source edit must change only first service: before=%v, after=%v", before, after)
	}
	// Saving identical bytes must not restart the process despite a new mtime.
	testfiles.Write(t, root, "first/main.go", "change")
	stamp := time.Now().Add(time.Hour)
	if err := os.Chtimes(file, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if rewritten := localRevisions(t, root); rewritten["first"] != after["first"] {
		t.Fatal("rewriting identical source changed the content revision")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if deleted := localRevisions(t, root); deleted["first"] == after["first"] {
		t.Fatal("deleting source did not change the revision")
	}
}

func TestDiscoverLocalWithOptionsSelectsChanges(t *testing.T) {
	for _, test := range []struct {
		name, file, development string
		options                 LocalWatchOptions
		wantChange              bool
	}{
		{name: "custom file", file: "version.txt", options: LocalWatchOptions{Files: []string{"version.txt"}}, wantChange: true},
		{name: "normalized extension", file: "config.CUSTOM", options: LocalWatchOptions{Extensions: []string{"CUSTOM"}}, wantChange: true},
		{name: "extensions replace defaults", file: "main.go", options: LocalWatchOptions{Extensions: []string{".custom"}}},
		{name: "files replace Dockerfile default", file: "Dockerfile", options: LocalWatchOptions{Files: []string{"version.txt"}, Extensions: []string{".custom"}}},
		{name: "files replace env prefix default", file: ".env.local", options: LocalWatchOptions{Files: []string{"version.txt"}, Extensions: []string{".custom"}}},
		{name: "ignored directories replace defaults", file: "node_modules/config.go", options: LocalWatchOptions{Ignore: []string{"scratch"}}, wantChange: true},
		{name: "custom ignored directory", file: "scratch/config.go", options: LocalWatchOptions{Ignore: []string{"scratch"}}},
		{name: "declared env bypasses selection", file: ".cache/settings.conf", development: "  envFile: .cache/settings.conf\n", options: LocalWatchOptions{Ignore: []string{".cache"}, Files: []string{"version.txt"}, Extensions: []string{".custom"}}, wantChange: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			writeReloadableService(t, root, "service", test.development)
			// The Dockerfile remains valid so discovery still reaches fingerprinting.
			testfiles.Write(t, root, "service/"+test.file, "FROM scratch\n# before\n")
			revision := func() string {
				t.Helper()
				services, err := DiscoverLocalWithOptions(t.Context(), root, test.options)
				if err != nil || len(services) != 1 {
					t.Fatalf("discovery = %+v, error = %v", services, err)
				}
				return services[0].SourceRevision
			}
			before := revision()
			testfiles.Write(t, root, "service/"+test.file, "FROM scratch\n# changed\n")
			if changed := revision() != before; changed != test.wantChange {
				t.Fatalf("revision changed = %v, want %v", changed, test.wantChange)
			}
		})
	}
}

func TestDiscoverLocalSourceRevisionIgnoresGeneratedFiles(t *testing.T) {
	root := t.TempDir()
	writeReloadableService(t, root, "service", "")
	before := localRevisions(t, root)["service"]
	for _, path := range []string{"session.log", ".cache/runtime.py", ".venv-app/lib/module.py", "node_modules/dependency/index.js", "outputs/result.json"} {
		testfiles.Write(t, root, "service/"+path, "generated")
	}
	if after := localRevisions(t, root)["service"]; before != after {
		t.Fatal("generated output changed the local source revision")
	}
}

func TestDiscoverLocalSourceRevisionIncludesDeclaredEnvFile(t *testing.T) {
	root := t.TempDir()
	writeReloadableService(t, root, "service", "  envFile: .cache/settings.conf\n")
	before := localRevisions(t, root)["service"]
	testfiles.Write(t, root, "service/.cache/settings.conf", "VALUE=one\n")
	after := localRevisions(t, root)["service"]
	if before == after {
		t.Fatal("explicit env file with a custom extension was not fingerprinted")
	}
	testfiles.Write(t, root, "service/.cache/settings.conf", "VALUE=two\n")
	if changed := localRevisions(t, root)["service"]; changed == after {
		t.Fatal("explicit env file changes must update the source revision")
	}
}

func TestDiscoverLocalSourceRevisionDoesNotFollowSymlinks(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeReloadableService(t, root, "service", "  envFile: settings.conf\n")
	testfiles.Write(t, outside, "main.go", "outside")
	testfiles.Write(t, outside, "settings.conf", "VALUE=outside\n")
	for _, name := range []string{"main.go", "settings.conf"} {
		if err := os.Symlink(filepath.Join(outside, name), filepath.Join(root, "service", name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	before := localRevisions(t, root)["service"]
	testfiles.Write(t, outside, "main.go", "outside changed")
	testfiles.Write(t, outside, "settings.conf", "VALUE=outside changed\n")
	if after := localRevisions(t, root)["service"]; after != before {
		t.Fatal("out-of-bound symlink targets affected the local source revision")
	}
}

func TestLocalSourceChangesDoNotReadExternalEnvFile(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeReloadableService(t, root, "service", "  envFile: "+filepath.Join(outside, "settings.conf")+"\n")
	testfiles.Write(t, outside, "settings.conf", "VALUE=outside\n")
	before := localRevisions(t, root)["service"]
	watchBefore, err := sourceTreeSignature(root)
	if err != nil {
		t.Fatal(err)
	}
	testfiles.Write(t, outside, "settings.conf", "VALUE=outside changed\n")
	if after := localRevisions(t, root)["service"]; after != before {
		t.Fatal("external env file affected the local content revision")
	}
	if watchAfter, err := sourceTreeSignature(root); err != nil || watchAfter != watchBefore {
		t.Fatalf("external env file affected the source watcher: error=%v", err)
	}
}

func TestDiscoverLocalAutoRestartDefaultsAndOptOut(t *testing.T) {
	for _, value := range []string{"", "true", "false"} {
		t.Run(value, func(t *testing.T) {
			root := t.TempDir()
			setting := ""
			if value != "" {
				setting = "  autoRestart: " + value + "\n"
			}
			writeReloadableService(t, root, "service", setting)
			services, err := DiscoverLocal(root)
			if err != nil || len(services) != 1 {
				t.Fatalf("DiscoverLocal = %v, %v", services, err)
			}
			service := services[0]
			want := value != "false"
			if service.Deployment.AutoRestart != want || (service.SourceRevision != "") != want {
				t.Fatalf("autoRestart=%q: service=%+v", value, service)
			}
			encoded, err := json.Marshal(service)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), "autoRestart") || strings.Contains(string(encoded), "sourceRevision") {
				t.Fatal("internal restart bookkeeping leaked into the local API")
			}
		})
	}
}

func TestDiscoverLocalContextStopsBeforeTouchingCancelledRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "not-created")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := DiscoverLocalContext(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatalf("DiscoverLocalContext error = %v, want context cancellation", err)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled discovery touched the source directory: %v", err)
	}
}

func TestLocalSourceReaderStopsStreamingAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const size = 128 * 1024
	reader := localSourceReader{
		ctx: ctx,
		reader: cancelOnSourceRead{
			Reader: strings.NewReader(strings.Repeat("a", size)),
			cancel: cancel,
		},
	}
	n, err := io.Copy(io.Discard, reader)
	if !errors.Is(err, context.Canceled) || n == 0 || n >= size {
		t.Fatalf("cancelled copy read %d/%d bytes with error %v", n, size, err)
	}
}

type cancelOnSourceRead struct {
	io.Reader
	cancel context.CancelFunc
}

func (reader cancelOnSourceRead) Read(buffer []byte) (int, error) {
	n, err := reader.Reader.Read(buffer)
	reader.cancel()
	return n, err
}

func writeReloadableService(t *testing.T, root, id, development string) {
	t.Helper()
	testfiles.Write(t, root, id+"/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, id+"/mcp.yaml", "id: "+id+"\ndevelopment:\n  startCommand: [run]\n"+development)
}

func localRevisions(t *testing.T, root string) map[string]string {
	t.Helper()
	services, err := DiscoverLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	result := make(map[string]string, len(services))
	for _, service := range services {
		result[service.ID] = service.SourceRevision
	}
	return result
}
