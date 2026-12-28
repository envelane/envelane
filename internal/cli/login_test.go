package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/envelane/envelane/internal/api"
	"github.com/envelane/envelane/internal/config"
)

const (
	deviceStart        = "POST /v1/cli/device"
	devicePoll         = "POST /v1/cli/device/token"
	deviceURL          = "https://envelane.com/app/cli/authorize?code=ABCD-EFGH"
	challengeJSON      = `{"device_code":"private","user_code":"ABCD-EFGH","verification_uri_complete":"` + deviceURL + `","interval":1,"expires_in":600}`
	deviceApprovalJSON = `{"status":"approved","tenant_id":"id","tenant_name":"Acme","api_key":"envl_prefix_secret","key_prefix":"envl_prefix"}`
)

func TestDeviceLogin(t *testing.T) {
	f := newFake(t, map[string][]reply{
		deviceStart: {{201, challengeJSON}},
		devicePoll:  {{202, `{"status":"authorization_pending","interval":1}`}, {200, deviceApprovalJSON}},
	})
	t.Setenv("ENVELANE_API_KEY", "")
	t.Setenv("ENVELANE_TENANT", "other")
	if err := config.Save(config.File{APIKey: "old-key"}); err != nil {
		t.Fatal(err)
	}
	marker := mockBrowser(t)
	start := time.Now()
	got := run("auth", "login", "--no-browser", "--name", " my\n device ", "--json")
	if time.Since(start) < 2*time.Second {
		t.Fatal("did not wait for both poll intervals")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("unexpected browser launch: %v", err)
	}
	wantEqual(t, got.code, ExitOK)
	wantEqual(t, got.stderr, "Code: ABCD-EFGH\nURL: "+deviceURL+"\n")
	path, _ := config.Path()
	wantBody(t, got.stdout, `{"api_url":"`+f.server.URL+`","config":"`+path+`","key_prefix":"envl_prefix","tenant_name":"Acme","tenant_id":"id"}`)
	file, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	wantEqual(t, file, config.File{APIKey: "envl_prefix_secret", APIURL: f.server.URL})
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("config permissions: %v, %v", info, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	wantEqual(t, f.requests, []request{
		{Line: deviceStart, Body: `{"client_name":"my device"}`},
		{Line: devicePoll, Body: `{"device_code":"private"}`},
		{Line: devicePoll, Body: `{"device_code":"private"}`},
	})
}

func TestDeviceLoginRejected(t *testing.T) {
	for _, tc := range []struct {
		response reply
		exit     int
		message  string
	}{
		{reply{403, `{"title":"Access denied"}`}, ExitAuth, "Access denied"},
		{reply{400, `{"title":"Expired token"}`}, ExitInvalid, "Expired token"},
		{reply{400, `{"title":"Invalid grant"}`}, ExitInvalid, "Invalid grant"},
		{reply{200, `{"status":"approved","api_key":"secret"}`}, ExitError, "incomplete device approval"},
	} {
		t.Run(tc.message, func(t *testing.T) {
			newFake(t, map[string][]reply{
				deviceStart: {{201, challengeJSON}},
				devicePoll:  {tc.response, {200, deviceApprovalJSON}},
			})
			t.Setenv("ENVELANE_API_KEY", "")
			got := run("auth", "login", "--no-browser")
			wantEqual(t, got.code, tc.exit)
			if got.stdout != "" || !strings.Contains(got.stderr, tc.message) || strings.Contains(got.stderr, "secret") {
				t.Fatalf("unexpected error %+v", got)
			}
			file, err := config.Load()
			if err != nil || file != (config.File{}) {
				t.Fatalf("unexpected config: %v, %v", file, err)
			}
		})
	}
}

func TestLoginNonInteractive(t *testing.T) {
	f := newFake(t, map[string][]reply{"GET /v1/tenants": {{200, `{"data":[]}`}}})
	ok(t, "auth", "login")
	wantEqual(t, f.only().Auth, "Bearer test-key")
	t.Setenv("ENVELANE_API_KEY", "")
	got := runWith(context.Background(), "token\n", "auth", "login")
	if got.code != ExitUsage || !strings.Contains(got.stderr, "--with-token") || !strings.Contains(got.stderr, "--no-browser") {
		t.Fatalf("unexpected usage %+v", got)
	}
	wantEqual(t, f.count(), 0)
	got = runWith(context.Background(), "piped-key\nignored\n", "auth", "login", "--with-token")
	wantEqual(t, got.code, ExitOK)
	wantEqual(t, got.stderr, "")
	wantEqual(t, f.only().Auth, "Bearer piped-key")
}

func mockBrowser(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("DISPLAY", ":1")
	marker := filepath.Join(dir, "opened")
	t.Setenv("MARKER", marker)
	for _, opener := range []string{"open", "xdg-open"} {
		if err := os.WriteFile(filepath.Join(dir, opener), []byte("#!/bin/sh\nprintf '%s' \"$1\" > \"$MARKER\"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	return marker
}

func TestDevicePollRetries(t *testing.T) {
	var polls atomic.Int32
	var limitedAt atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case deviceStart:
			w.WriteHeader(201)
			w.Write([]byte(challengeJSON))
		case devicePoll:
			switch polls.Add(1) {
			case 1:
				w.Header().Set("Retry-After", "2")
				limitedAt.Store(time.Now().UnixNano())
				w.WriteHeader(429)
			case 2:
				if time.Since(time.Unix(0, limitedAt.Load())) < 2*time.Second {
					t.Error("polled before Retry-After elapsed")
				}
				w.WriteHeader(503)
			case 3:
				panic(http.ErrAbortHandler) // transient disconnect before response headers
			default:
				w.Write([]byte(deviceApprovalJSON))
			}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	t.Setenv("ENVELANE_API_URL", server.URL)
	t.Setenv("ENVELANE_API_KEY", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	got := runWith(ctx, "", "auth", "login", "--no-browser")
	wantEqual(t, got.code, ExitOK)
	wantEqual(t, polls.Load(), int32(4))
	wantEqual(t, got.stderr, "Code: ABCD-EFGH\nURL: "+deviceURL+"\n")
	saved, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	wantEqual(t, saved.APIKey, "envl_prefix_secret")
}

func TestDevicePollMinimumInterval(t *testing.T) {
	delay, retry := pollRetry(&api.Problem{Status: 429, RetryAfter: time.Second}, 5*time.Second)
	if !retry || delay != 5*time.Second {
		t.Fatalf("expected a retry after five seconds, got %v, %v", delay, retry)
	}
}
