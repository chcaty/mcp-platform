package mcpconformance

import (
	"reflect"
	"testing"
)

func TestSkillFrontmatterYAML(t *testing.T) {
	got := skillFrontmatter("\ufeff---\r\nname: pdf-processing\r\ndescription: 'Extract: PDF'\r\nmetadata:\r\n  category: documents\r\n  weight: 2\r\n---\r\nbody")
	want := map[string]any{"name": "pdf-processing", "description": "Extract: PDF", "metadata": map[string]any{"category": "documents", "weight": float64(2)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("frontmatter = %#v, want %#v", got, want)
	}
	if skillFrontmatter("name: missing-fence") != nil {
		t.Fatal("accepted a manifest without YAML fence")
	}
}
