package architecture

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Package boundaries protect responsibilities, independently of how a package's
// implementation and behavioral tests are divided into files.
func TestManagerPackageBoundaries(t *testing.T) {
	root := repoRoot(t)
	const manager = "github.com/mcp-platform/manager/internal/"
	boundaries := map[string][]string{
		"control":              {"net/http", manager + "adminapi", manager + "server", manager + "app"},
		"adminapi":             {manager + "server", manager + "app"},
		"deploy":               {manager + "runtime/docker", manager + "runtime/kubernetes", "github.com/moby", "k8s.io"},
		"runtime":              {manager + "deploy", manager + "runtime/docker", manager + "runtime/kubernetes", manager + "storage", "github.com/moby", "k8s.io"},
		"runtime/docker":       {manager + "deploy", manager + "runtime/kubernetes", manager + "lifecycle", "k8s.io"},
		"runtime/kubernetes":   {manager + "deploy", manager + "runtime/docker", manager + "lifecycle", "github.com/moby"},
		"foundation/ctxwait":   {"github.com/mcp-platform/manager", "github.com/mcp-platform/contracts"},
		"platform":             {"net/http", "sync", manager + "work", manager + "foundation/keylock", manager + "foundation/ports"},
		"work":                 {manager + "platform", manager + "control", manager + "adminapi", manager + "app"},
		"foundation/keylock":   {manager + "platform", manager + "deploy", manager + "source/catalog"},
		"foundation/jsonvalue": {manager + "platform", manager + "storage", manager + "mcp/client"},
		"source/catalog":       {manager + "control", manager + "adminapi"},
		"source":               {"github.com/go-git", "github.com/jackc", manager + "storage", manager + "source/catalog", manager + "source/gitrepo", manager + "source/sshkeys", manager + "control", manager + "adminapi", manager + "app"},
		"source/gitrepo":       {manager + "source", manager + "storage", manager + "control", manager + "adminapi"},
		"hosting/local":        {manager + "source/catalog", manager + "source/gitrepo"},
		"mcp/registry":         {manager + "gateway/nodes", manager + "control", manager + "adminapi"},
		"mcp/state":            {manager + "mcp/registry", manager + "control", manager + "adminapi"},
		"storage/state":        {"github.com/jackc", manager + "storage", manager + "control", manager + "adminapi", manager + "app"},
		"storage/document":     {manager + "storage/postgres", manager + "storage/config", manager + "storage/audit", manager + "storage/resources", manager + "control", manager + "adminapi", manager + "app"},
		"storage/config":       {manager + "storage/postgres", manager + "control", manager + "adminapi", manager + "app"},
		"storage/audit":        {manager + "storage/postgres", manager + "control", manager + "adminapi", manager + "app"},
		"storage/resources":    {manager + "storage/postgres", manager + "control", manager + "adminapi", manager + "app"},
	}
	for _, domain := range []string{"build", "pipeline", "deploy", "source/catalog", "servicecatalog", "hosting/local/process", "toolpublication", "work", "changes"} {
		boundaries[domain] = append(boundaries[domain], manager+"storage/document", manager+"storage/postgres")
	}
	boundaries["build"] = append(boundaries["build"], manager+"build/buildkit", "github.com/moby/buildkit")
	boundaries["build/buildkit"] = []string{manager + "build", manager + "deploy", manager + "pipeline", manager + "control", manager + "adminapi", manager + "app"}
	boundaries["runtime"] = append(boundaries["runtime"], manager+"runtime/agent", manager+"runtime/dockerconfig")
	boundaries["runtime/agent"] = []string{manager + "build", manager + "deploy", manager + "pipeline", manager + "storage", manager + "control", manager + "adminapi", manager + "app"}
	boundaries["hosting/local/process"] = append(boundaries["hosting/local/process"], manager+"hosting/local", manager+"source/catalog", manager+"source/gitrepo", manager+"mcp/registry")
	boundaries["mcp/client"] = []string{manager + "mcp/registry", manager + "mcp/state", manager + "mcp/checks", manager + "mcp/playground", manager + "control", manager + "adminapi", manager + "app"}
	boundaries["mcp/registry"] = append(boundaries["mcp/registry"], manager+"mcp/checks", manager+"mcp/playground")
	boundaries["mcp/checks"] = []string{manager + "mcp/registry", manager + "control", manager + "adminapi", manager + "app"}
	boundaries["mcp/playground"] = []string{manager + "mcp/registry", manager + "control", manager + "adminapi", manager + "app"}
	for _, helper := range []string{"configvalue", "ctxwait", "history", "httpx", "imageref", "jsonvalue", "keylock", "logreader", "ports"} {
		for _, domain := range []string{"app", "adminapi", "bootstrap", "control", "build", "pipeline", "deploy", "runtime", "source", "storage", "hosting", "mcp", "gateway", "platform", "accounts", "toolpublication", "servicecatalog", "serviceorigin", "work", "changes", "ownership"} {
			key := "foundation/" + helper
			boundaries[key] = append(boundaries[key], manager+domain)
		}
	}
	for directory, forbidden := range boundaries {
		files, err := filepath.Glob(filepath.Join(root, "apps/manager-go/internal", directory, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			t.Errorf("missing package %s", directory)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			checkImports(t, root, file, forbidden)
		}
	}
	err := filepath.WalkDir(filepath.Join(root, "apps/manager-go/internal"), func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") || strings.Contains(filepath.ToSlash(file), "/testfixture/") {
			return nil
		}
		checkImports(t, root, file, []string{manager + "testfixture"})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGoProductionDoesNotImportTesting(t *testing.T) {
	root := repoRoot(t)
	for _, directory := range []string{"apps/manager-go", "apps/gateway-go", "packages"} {
		err := filepath.WalkDir(filepath.Join(root, directory), func(file string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				switch entry.Name() {
				case "testdata", "testfixture", "node_modules", "vendor", "dist":
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, "_test.go") {
				checkImports(t, root, file, []string{"testing"})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestGatewayTokenAndDownloadBoundaries(t *testing.T) {
	root := repoRoot(t)
	const gateway = "github.com/mcp-platform/gateway/internal/"
	boundaries := map[string][]string{
		"tasktoken": {"net/http", gateway + "download", gateway + "node", gateway + "gateway"},
		"download":  {gateway + "tasktoken", gateway + "node", gateway + "gateway"},
	}
	for directory, forbidden := range boundaries {
		files, err := filepath.Glob(filepath.Join(root, "apps/gateway-go/internal", directory, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			t.Errorf("missing package %s", directory)
		}
		for _, file := range files {
			if !strings.HasSuffix(file, "_test.go") {
				checkImports(t, root, file, forbidden)
			}
		}
	}
}

func TestGatewayStorageBoundaries(t *testing.T) {
	root := repoRoot(t)
	const gateway = "github.com/mcp-platform/gateway/internal/"
	for _, directory := range []string{"taskstore", "resourcestore"} {
		files, err := filepath.Glob(filepath.Join(root, "apps/gateway-go/internal", directory, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			t.Errorf("missing package %s", directory)
		}
		other := "taskstore"
		if directory == other {
			other = "resourcestore"
		}
		for _, file := range files {
			if !strings.HasSuffix(file, "_test.go") {
				checkImports(t, root, file, []string{gateway + other, gateway + "node", gateway + "gateway", gateway + "registry"})
			}
		}
	}
}

func checkImports(t *testing.T, root, file string, forbidden []string) {
	t.Helper()
	tree, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range tree.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			t.Fatal(err)
		}
		for _, dependency := range forbidden {
			if imported == dependency || strings.HasPrefix(imported, dependency+"/") {
				relative, _ := filepath.Rel(root, file)
				t.Errorf("%s imports %s across its package boundary", filepath.ToSlash(relative), imported)
			}
		}
	}
}
