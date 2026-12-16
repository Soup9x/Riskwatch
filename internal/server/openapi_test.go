package server

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOpenAPIDocument(t *testing.T) {
	env := newEnv(t, "")
	if rec := send(env.h, "GET", "/api/v1/openapi.json", "", nil); rec.Code != 401 {
		t.Fatalf("anonymous = %d", rec.Code)
	}
	_, vh := env.viewer(t, "reader", 0)
	rec := send(vh, "GET", "/api/v1/openapi.json", "", nil)
	var doc map[string]any
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &doc) != nil || doc["paths"] == nil {
		t.Fatalf("json = %d %.200s", rec.Code, rec.Body.String())
	}
	rec = send(vh, "GET", "/api/v1/openapi.yaml", "", nil)
	if rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), "openapi: 3.1") {
		t.Fatalf("yaml = %d %.80s", rec.Code, rec.Body.String())
	}
}
