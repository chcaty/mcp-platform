package architecture

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"gopkg.in/yaml.v3"
)

// Wire records may grow independently of their handwritten OpenAPI schemas.
// Every emitted field must be declared before strict clients can accept it.
func TestRuntimeWireFieldsAreDeclaredInOpenAPI(t *testing.T) {
	path := filepath.Join(repoRoot(t), "contracts", "openapi", "manager", "v1", "schemas", "runtime.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var schemas map[string]struct {
		Properties map[string]any `yaml:"properties"`
	}
	if err := yaml.Unmarshal(data, &schemas); err != nil {
		t.Fatal(err)
	}
	for _, sample := range []any{
		contracts.BuildJob{}, contracts.Deployment{}, contracts.DeploymentPod{}, contracts.DeploymentRevision{}, contracts.Pipeline{},
		contracts.ActionAvailability{}, contracts.BuildActions{}, contracts.DeploymentActions{}, contracts.PipelineActions{},
	} {
		typeOf := reflect.TypeOf(sample)
		t.Run(typeOf.Name(), func(t *testing.T) {
			schema, ok := schemas[typeOf.Name()]
			if !ok {
				t.Fatalf("OpenAPI is missing %s", typeOf.Name())
			}
			for i := range typeOf.NumField() {
				field := typeOf.Field(i)
				name := strings.Split(field.Tag.Get("json"), ",")[0]
				if name == "-" || !field.IsExported() {
					continue
				}
				if name == "" {
					name = field.Name
				}
				if _, ok := schema.Properties[name]; !ok {
					t.Errorf("%s.%s emits undeclared JSON property %q", typeOf.Name(), field.Name, name)
				}
			}
		})
	}
}
