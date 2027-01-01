package httpapi

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestAnswerRequestMatchesOpenAPI(t *testing.T) {
	data, err := os.ReadFile("../../docs/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Components struct {
			Schemas map[string]struct {
				Required   []string
				Properties map[string]any
			}
		}
	}
	if err := yaml.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	schema := spec.Components.Schemas["AnswerRequest"]
	zero := 0
	data, err = json.Marshal(saveAnswerRequest{SelectedOption: &zero, ExpectedRevision: &zero})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]int
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if len(schema.Required) != 2 || len(schema.Properties) != 2 {
		t.Fatal("expected two required answer fields")
	}
	for _, key := range []string{"selected_option", "expected_revision"} {
		_, documented := schema.Properties[key]
		_, implemented := fields[key]
		if !documented || !implemented || !slices.Contains(schema.Required, key) {
			t.Errorf("missing required answer field %q", key)
		}
	}
}
