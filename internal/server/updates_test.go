package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Soup9x/Riskwatch/internal/updater"
)

func TestUpdateRoutes(t *testing.T) {
	// No updater configured: the page explains, requests are refused.
	bare := newEnv(t, "")
	var st updateStatusResponse
	call(t, bare.asAdmin(), "GET", "/api/v1/system/update", "", 200, &st)
	if st.Available || st.Problem == "" || st.Running.GoVersion == "" {
		t.Fatalf("bare status = %+v", st)
	}
	call(t, bare.asAdmin(), "POST", "/api/v1/system/update", "", 503, nil)
	call(t, bare.asAdmin(), "POST", "/api/v1/system/update/check", "", 503, nil)

	dir := t.TempDir()
	for _, d := range []string{"inbox", "state"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "state", "updater.env"), []byte("enabled=1\nref=main\nrepo=https://github.com/x/y.git\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state", "update.log"), []byte("==> Building image\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := newEnvWith(t, "", func(o *Options) { o.Updater = updater.New(dir, nil) })
	admin := env.asAdmin()
	_, viewer := env.viewer(t, "vic", 0)

	call(t, viewer, "GET", "/api/v1/system/update", "", 403, nil)
	call(t, viewer, "POST", "/api/v1/system/update", "", 403, nil)
	call(t, viewer, "GET", "/api/v1/system/update/log", "", 403, nil)

	call(t, admin, "GET", "/api/v1/system/update", "", 200, &st)
	if !st.Available || st.Host == nil || st.Host.Ref != "main" {
		t.Fatalf("status = %+v", st)
	}
	call(t, admin, "POST", "/api/v1/system/update/check", "", 202, &st)
	if !st.Check.Pending {
		t.Fatalf("check not pending: %+v", st.Check)
	}
	var started struct{ ID string }
	call(t, admin, "POST", "/api/v1/system/update", "", 202, &started)
	body, err := os.ReadFile(filepath.Join(dir, "inbox", "update"))
	if err != nil || !strings.Contains(string(body), "id="+started.ID) || !strings.Contains(string(body), "requested_by=admin") {
		t.Fatalf("request file %q %v", body, err)
	}
	call(t, admin, "POST", "/api/v1/system/update", "", 409, nil)

	var chunk updater.LogChunk
	call(t, admin, "GET", "/api/v1/system/update/log?offset=0", "", 200, &chunk)
	if chunk.Text != "==> Building image\n" || chunk.Next != 19 {
		t.Fatalf("log = %+v", chunk)
	}
}
