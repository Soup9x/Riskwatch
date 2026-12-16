// Package api embeds the OpenAPI description of /api/v1, the source of truth
// for the REST API and its generated TypeScript client.
package api

import (
	"encoding/json"
	"fmt"
	"sync"

	"go.yaml.in/yaml/v3"

	_ "embed"
)

//go:embed openapi.yaml
var specYAML []byte

var (
	jsonOnce sync.Once
	specJSON []byte
	specErr  error
)

// YAML returns the OpenAPI document as written.
func YAML() []byte { return specYAML }

// JSON returns the OpenAPI document as JSON, converted once.
func JSON() ([]byte, error) {
	jsonOnce.Do(func() {
		var doc any
		if specErr = yaml.Unmarshal(specYAML, &doc); specErr != nil {
			specErr = fmt.Errorf("openapi.yaml: %w", specErr)
			return
		}
		specJSON, specErr = json.Marshal(doc)
	})
	return specJSON, specErr
}
