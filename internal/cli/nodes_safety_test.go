package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

// A redirect must never carry the API key or a request body, such as a node's
// admin password, to another server.
func TestRedirectsAreNotFollowed(t *testing.T) {
	var reached atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(nodeJSON))
	}))
	t.Cleanup(target.Close)

	var status atomic.Int32
	var asked atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.Redirect(w, r, target.URL+r.URL.RequestURI(), int(status.Load()))
	}))
	t.Cleanup(origin.Close)

	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ENVELANE_API_URL", origin.URL)
	t.Setenv("ENVELANE_API_KEY", "test-key")

	add := []string{"nodes", "add", "--name", "office", "--url", "https://mail.acme.example",
		"--mx-host", "mx.acme.example", "--spf-policy", "mx", "--admin-user", "admin", "--admin-password-stdin"}

	for _, code := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect, http.StatusFound} {
		status.Store(int32(code))
		for _, args := range [][]string{add, {"nodes", "list"}, {"nodes", "rm", "n1"}} {
			before := asked.Load()
			got := runWith(context.Background(), nodePassword+"\n", args...)
			if got.code == ExitOK || got.stdout != "" {
				t.Errorf("%d %v: a redirect was treated as success: %+v", code, args, got)
			}
			if !strings.Contains(got.stderr, "redirect, which is not followed") {
				t.Errorf("%d %v: stderr %q does not name the redirect", code, args, got.stderr)
			}
			if strings.Contains(got.stderr, nodePassword) || strings.Contains(got.stderr, "test-key") {
				t.Errorf("%d %v: stderr leaks a secret: %q", code, args, got.stderr)
			}
			if asked.Load() != before+1 {
				t.Errorf("%d %v: origin got %d requests, want 1", code, args, asked.Load()-before)
			}
		}
	}
	if n := reached.Load(); n != 0 {
		t.Fatalf("the redirect target received %d requests, want 0", n)
	}
}

func TestNodesAddRefusesPasswordFromTerminal(t *testing.T) {
	f := newFake(t, nil)
	device, err := os.Open(os.DevNull)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { device.Close() })
	if info, err := device.Stat(); err != nil || info.Mode()&os.ModeCharDevice == 0 {
		t.Skip("no character device to stand in for a terminal")
	}

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"nodes", "add", "--name", "office", "--url", "https://mail.acme.example",
		"--mx-host", "mx.acme.example", "--spf-policy", "mx", "--admin-user", "admin", "--admin-password-stdin"},
		IO{In: device, Out: &stdout, Err: &stderr})

	if code != ExitUsage || stdout.Len() != 0 ||
		!strings.HasPrefix(stderr.String(), "envelane: --admin-password-stdin needs a pipe or a file, not a terminal; or set ENVELANE_NODE_ADMIN_PASSWORD\n") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	wantEqual(t, f.count(), 0)
}

func TestNodesAdoptRefusesContradictoryTargets(t *testing.T) {
	f := newFake(t, nil)

	for want, args := range map[string][]string{
		"--domain or --account is required":      {"nodes", "adopt", "n1"},
		"--domain and --into exclude each other": {"nodes", "adopt", "n1", "--domain", "sd1", "--into", "d1", "--account", "sa1"},
		"--account needs --domain or --into":     {"nodes", "adopt", "n1", "--account", "sa1"},
		"--purpose applies to --domain only":     {"nodes", "adopt", "n1", "--into", "d1", "--account", "sa1", "--purpose", "agent_custom"},
		"--inbox-type applies to --account only": {"nodes", "adopt", "n1", "--domain", "sd1", "--inbox-type", "agent"},
	} {
		got := run(args...)
		if got.code != ExitUsage || got.stdout != "" || !strings.HasPrefix(got.stderr, "envelane: "+want) {
			t.Errorf("%v: %+v, want usage error %q", args, got, want)
		}
	}
	wantEqual(t, f.count(), 0)
}
