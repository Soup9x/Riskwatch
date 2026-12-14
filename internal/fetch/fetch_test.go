package fetch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			http.Error(w, "nope", http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, r.Header.Get("User-Agent"))
	}))
	defer srv.Close()
	c := NewClient()
	ctx := context.Background()

	body, err := Get(ctx, c, srv.URL+"/ok", "")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(body)
	_ = body.Close()
	if string(b) != DefaultUserAgent {
		t.Errorf("user agent = %q", b)
	}

	_, err = Get(ctx, c, srv.URL+"/bad?password=hunter2", "x")
	var se *StatusError
	if !errors.As(err, &se) || se.Code != 403 {
		t.Fatalf("err = %v", err)
	}

	_, err = Get(ctx, c, "http://127.0.0.1:1/get.php?username=alice&password=hunter2", "")
	if err == nil {
		t.Fatal("expected connection error")
	}
	if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "alice") {
		t.Errorf("error leaks credentials: %v", err)
	}
}
