package server

import (
	"testing"

	"github.com/Soup9x/Riskwatch/internal/verify"
)

func TestStreamChecksAPI(t *testing.T) {
	env := newEnv(t, "test-key")
	admin := env.asAdmin()

	var page struct {
		Items    []verify.Check  `json:"items"`
		Total    int             `json:"total"`
		Running  []int64         `json:"running"`
		Settings verify.Settings `json:"settings"`
	}
	call(t, admin, "GET", "/api/v1/stream-checks?verdict=wrong&current=true", "", 200, &page)
	if page.Total != 0 || page.Items == nil || page.Running == nil || !page.Settings.Enabled || !page.Settings.OpenStreams {
		t.Fatalf("page = %+v", page)
	}
	call(t, admin, "GET", "/api/v1/stream-checks?verdict=nope", "", 400, nil)

	var set verify.Settings
	call(t, admin, "PATCH", "/api/v1/stream-checks/settings", `{"open_streams":false}`, 200, &set)
	if !set.Enabled || set.OpenStreams {
		t.Fatalf("settings = %+v", set)
	}
	call(t, admin, "GET", "/api/v1/stream-checks/settings", "", 200, &set)
	if set.OpenStreams {
		t.Fatalf("settings not kept: %+v", set)
	}

	// A stream that isn't on an event channel with a game on can't be checked.
	call(t, admin, "POST", "/api/v1/stream-checks/5/recheck", "", 409, nil)
	call(t, admin, "PUT", "/api/v1/stream-checks/5/ignored", `{"ignored":true}`, 404, nil)

	// Admins only.
	_, viewer := env.viewer(t, "watcher", 0)
	call(t, viewer, "GET", "/api/v1/stream-checks", "", 403, nil)
}
