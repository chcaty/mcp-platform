package ownership

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

func TestFailedPostgresAcquisitionReleasesFilesAndRedactsInvalidURL(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	for _, url := range []string{
		"postgres://user:must-not-appear@[::bad",
		"postgres://user:must-not-appear@" + address + "/test?sslmode=disable&connect_timeout=1",
	} {
		path := filepath.Join(t.TempDir(), ".manager.lock")
		guard, err := Acquire(context.Background(), Options{Files: []string{path}, DatabaseURL: url})
		if guard != nil {
			_ = guard.Close()
		}
		if err == nil {
			t.Fatal("invalid or unreachable PostgreSQL must fail startup")
		}
		if strings.Contains(err.Error(), "must-not-appear") {
			t.Fatalf("ownership error exposed the database password: %v", err)
		}
		guard, err = Acquire(context.Background(), Options{Files: []string{path}})
		if err != nil {
			t.Fatalf("failed database acquisition leaked file ownership: %v", err)
		}
		_ = guard.Close()
	}
}
