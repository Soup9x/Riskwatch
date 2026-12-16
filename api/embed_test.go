package api

import (
	"encoding/json"
	"testing"
)

func TestJSON(t *testing.T) {
	b, err := JSON()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		OpenAPI string         `json:"openapi"`
		Paths   map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.OpenAPI == "" || doc.Paths["/openapi.json"] == nil {
		t.Fatalf("spec = %s ... (%d paths)", doc.OpenAPI, len(doc.Paths))
	}
}
