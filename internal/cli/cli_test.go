package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"
)

type reply struct {
	status int
	body   string
}

type request struct {
	Line   string // "METHOD /path?query"
	Auth   string
	Tenant string // X-Envelane-Tenant
	Body   string
}

// fake is an API server that answers the given routes, keyed by request
// line, and records what it was asked. A route may hold several replies, used
// in order; the last one stays. A body that starts with "<" is served as an
// HTML page, every other error as a problem document.
type fake struct {
	t        *testing.T
	server   *httptest.Server
	mu       sync.Mutex
	routes   map[string][]reply
	requests []request
}

// newFake starts the server and points the CLI at it: an empty config home,
// ENVELANE_API_URL and the key "test-key" in ENVELANE_API_KEY.
func newFake(t *testing.T, routes map[string][]reply) *fake {
	t.Helper()
	f := &fake{t: t, routes: routes}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ENVELANE_API_URL", f.server.URL)
	t.Setenv("ENVELANE_API_KEY", "test-key")
	t.Setenv("ENVELANE_TENANT", "")
	return f
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	line := r.Method + " " + r.URL.RequestURI()

	f.mu.Lock()
	f.requests = append(f.requests, request{line, r.Header.Get("Authorization"), r.Header.Get("X-Envelane-Tenant"), string(body)})
	replies := f.routes[line]
	if len(replies) > 1 {
		f.routes[line] = replies[1:]
	}
	f.mu.Unlock()

	if len(replies) == 0 {
		f.t.Errorf("unexpected request %s", line)
		w.WriteHeader(http.StatusNotImplemented)
		return
	}
	switch {
	case strings.HasPrefix(replies[0].body, "<"): // an error page, not of the API
		w.Header().Set("Content-Type", "text/html")
	case replies[0].status >= 400:
		w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
	default:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	w.WriteHeader(replies[0].status)
	io.WriteString(w, replies[0].body)
}

func (f *fake) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

// only returns the single request the server got since the last call, or
// since reset.
func (f *fake) only() request {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) != 1 {
		f.t.Fatalf("got %d requests, want 1: %+v", len(f.requests), f.requests)
	}
	got := f.requests[0]
	f.requests = nil
	return got
}

func (f *fake) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = nil
}

type result struct {
	code           int
	stdout, stderr string
}

func runWith(ctx context.Context, stdin string, args ...string) result {
	var stdout, stderr bytes.Buffer
	code := Run(ctx, args, IO{In: strings.NewReader(stdin), Out: &stdout, Err: &stderr})
	return result{code, stdout.String(), stderr.String()}
}

func run(args ...string) result { return runWith(context.Background(), "", args...) }

// ok runs a command that must succeed and returns its stdout.
func ok(t *testing.T, args ...string) string {
	t.Helper()
	got := run(args...)
	if got.code != ExitOK || got.stderr != "" {
		t.Fatalf("%v: exit %d, stderr %q", args, got.code, got.stderr)
	}
	return got.stdout
}

func wantEqual(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got:\n%v\nwant:\n%v", got, want)
	}
}

func wantBody(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("request body %q: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	wantEqual(t, g, w)
}

func lines(text ...string) string { return strings.Join(text, "\n") + "\n" }

const (
	domainJSON = `{"id":"d1","tenant_id":"t1","name":"acme.example","purpose":"human_primary","status":"pending_dns",` +
		`"outbound_ip_pool":"smb_standard","dns_records":[` +
		`{"kind":"mx","record_type":"MX","host":"acme.example","priority":10,"value":"mx.envelane.dev","status":"pending"},` +
		`{"kind":"spf","record_type":"TXT","host":"acme.example","priority":null,"value":"v=spf1 -all","status":"pending"}],` +
		`"created_at":"2026-12-16T10:00:00Z"}`
	inboxJSON = `{"id":"i1","tenant_id":"t1","domain_id":"d1","email_address":"bot@acme.example","inbox_type":"agent",` +
		`"status":"active","quota_bytes":1,"used_bytes":0,"send_policy":{"mode":"inbound_only"},"created_at":"2026-12-16T10:00:00Z"}`
	approvalJSON = `{"id":"a1","tenant_id":"t1","inbox_id":"i1","submission_id":"approval_x","status":"pending",` +
		`"message":{"to":["vendor@new.example","second@new.example"],"cc":[],"subject":"Offer","body_text":"Hi","body_html":null},` +
		`"message_id":null,"thread_id":null,"decided_at":null,"created_at":"2026-12-16T10:00:00Z"}`
	webhookJSON = `{"id":"w1","tenant_id":"t1","inbox_id":null,"url":"https://hooks.example/in",` +
		`"events":["message.received","message.bounced"],"signing_secret_preview":"whsec_...8f2a","enabled":true,` +
		`"created_at":"2026-12-16T10:00:00Z"}`
)

func TestDomains(t *testing.T) {
	f := newFake(t, map[string][]reply{
		"GET /v1/domains":            {{200, `{"data":[` + domainJSON + `]}`}},
		"POST /v1/domains":           {{201, domainJSON}},
		"POST /v1/domains/d1/verify": {{202, `{"operation_id":"dns-verify-7","status":"queued"}`}},
		"DELETE /v1/domains/d1":      {{204, ""}},
	})

	wantEqual(t, ok(t, "domains", "list"), lines(
		"ID  NAME          PURPOSE        STATUS",
		"d1  acme.example  human_primary  pending_dns",
	))
	wantEqual(t, f.only().Auth, "Bearer test-key")

	// --json passes the response through, wherever the flag stands.
	for _, args := range [][]string{{"domains", "list", "--json"}, {"--json", "domains", "list"}} {
		wantEqual(t, ok(t, args...), `{"data":[`+domainJSON+`]}`+"\n")
	}

	f.reset()
	wantEqual(t, ok(t, "domains", "add", "acme.example", "--purpose", "agent_custom"), lines(
		"ID  NAME          PURPOSE        STATUS",
		"d1  acme.example  human_primary  pending_dns",
		"",
		"DNS records to publish:",
		"KIND  TYPE  HOST          PRIORITY  VALUE            STATUS",
		"mx    MX    acme.example  10        mx.envelane.dev  pending",
		"spf   TXT   acme.example            v=spf1 -all      pending",
	))
	wantBody(t, f.only().Body, `{"name":"acme.example","purpose":"agent_custom"}`)

	f.reset()
	ok(t, "domains", "add", "--purpose", "agent_sandbox")
	wantBody(t, f.only().Body, `{"purpose":"agent_sandbox"}`)

	wantEqual(t, ok(t, "domains", "verify", "d1"), lines(
		"OPERATION     STATUS",
		"dns-verify-7  queued",
	))
	wantEqual(t, ok(t, "domains", "rm", "d1"), "deleted domain d1\n")
	wantEqual(t, ok(t, "domains", "rm", "d1", "--json"), `{"deleted":"d1"}`+"\n")
}

func TestInboxes(t *testing.T) {
	second := strings.Replace(strings.Replace(inboxJSON, "i1", "i2", 1), "bot@", "ops@", 1)
	created := strings.Replace(inboxJSON, `"status"`, `"initial_password":"s3cret-once","status"`, 1)
	suspended := strings.Replace(inboxJSON, `"active"`, `"outbound_suspended"`, 1)

	firstPage := `{"data":[` + inboxJSON + `],"pagination":{"has_more":true,"next_cursor":"25"}}`
	lastPage := `{"data":[` + second + `],"pagination":{"has_more":false,"next_cursor":null}}`

	f := newFake(t, map[string][]reply{
		"GET /v1/inboxes?limit=25":                            {{200, firstPage}},
		"GET /v1/inboxes?cursor=25&inbox_type=agent&limit=10": {{200, lastPage}},
		"POST /v1/inboxes":                                    {{201, created}},
		"POST /v1/inboxes/i1/suspend":                         {{200, suspended}},
		"POST /v1/inboxes/i1/resume":                          {{200, inboxJSON}},
	})

	// One page per call, as `mail list`: the cursor of the next is named.
	wantEqual(t, run("inboxes", "list"), result{ExitOK, lines(
		"ID  ADDRESS           TYPE   STATUS  SEND MODE",
		"i1  bot@acme.example  agent  active  inbound_only",
	), "more inboxes: --cursor 25\n"})
	wantEqual(t, ok(t, "inboxes", "list", "--type", "agent", "--limit", "10", "--cursor", "25"), lines(
		"ID  ADDRESS           TYPE   STATUS  SEND MODE",
		"i2  ops@acme.example  agent  active  inbound_only",
	))
	// --json keeps the InboxList envelope, pagination included.
	wantEqual(t, ok(t, "inboxes", "list", "--json"), firstPage+"\n")

	f.reset()
	wantEqual(t, ok(t, "inboxes", "create", "bot", "--domain", "d1", "--name", "Support Bot"), lines(
		"ID  ADDRESS           TYPE   STATUS  SEND MODE",
		"i1  bot@acme.example  agent  active  inbound_only",
		"",
		"Initial password (shown once): s3cret-once",
	))
	wantBody(t, f.only().Body,
		`{"domain_id":"d1","local_part":"bot","inbox_type":"agent","display_name":"Support Bot"}`)

	f.reset()
	wantEqual(t, ok(t, "inboxes", "suspend", "--reason", "spam run", "i1", "--scope", "full_lockout"), lines(
		"ID  ADDRESS           TYPE   STATUS              SEND MODE",
		"i1  bot@acme.example  agent  outbound_suspended  inbound_only",
	))
	wantBody(t, f.only().Body, `{"scope":"full_lockout","reason":"spam run"}`)

	f.reset()
	ok(t, "inboxes", "suspend", "i1", "--reason", "spam run")
	wantBody(t, f.only().Body, `{"scope":"outbound_only","reason":"spam run"}`)

	if out := ok(t, "inboxes", "resume", "i1"); strings.Contains(out, "password") || !strings.Contains(out, "active") {
		t.Fatalf("resume printed %q", out)
	}
}

func TestInboxesUpdate(t *testing.T) {
	f := newFake(t, map[string][]reply{
		"PATCH /v1/inboxes/i%2F1": {{200, inboxJSON}},
	})
	wantEqual(t, ok(t, "inboxes", "update", "i/1", "--name", "Support", "--quota-bytes", "4294967296",
		"--aliases", "help, ops", "--send-policy", `{"mode":"inbound_only","max_per_minute":0}`, "--json"),
		inboxJSON+"\n")
	wantBody(t, f.only().Body, `{"display_name":"Support","quota_bytes":4294967296,
		"aliases":["help","ops"],"send_policy":{"mode":"inbound_only","max_per_minute":0}}`)

	f.reset()
	wantEqual(t, ok(t, "inboxes", "update", "i/1", "--name=", "--aliases", "", "--quota-bytes", "0"), lines(
		"ID  ADDRESS           TYPE   STATUS  SEND MODE",
		"i1  bot@acme.example  agent  active  inbound_only",
	))
	wantBody(t, f.only().Body, `{"display_name":"","aliases":[],"quota_bytes":0}`)

	f.reset()
	ok(t, "inboxes", "update", "i/1", "--name", "Bot")
	wantBody(t, f.only().Body, `{"display_name":"Bot"}`)
}

func TestApprovals(t *testing.T) {
	approved := strings.Replace(approvalJSON, `"pending"`, `"approved"`, 1)
	rejected := strings.Replace(approvalJSON, `"pending"`, `"rejected"`, 1)
	// A held reply has no subject.
	heldReply := `{"id":"a2","tenant_id":"t1","inbox_id":"i1","submission_id":"approval_y","status":"pending",` +
		`"message":{"to":["known@acme.example"],"cc":["new@unknown.example","b@x.example"],"subject":null,` +
		`"body_text":"Yes.","body_html":null},"message_id":"m1","thread_id":"th1","decided_at":null,` +
		`"created_at":"2026-12-16T10:00:00Z"}`

	newFake(t, map[string][]reply{
		"GET /v1/approvals":                {{200, `{"data":[` + approvalJSON + `,` + heldReply + `]}`}},
		"GET /v1/approvals?status=pending": {{200, `{"data":[]}`}},
		"POST /v1/approvals/a1/approve":    {{200, approved}},
		"POST /v1/approvals/a1/reject":     {{200, rejected}},
	})

	// The cc recipients are shown: one of them may be why approval is needed.
	wantEqual(t, ok(t, "approvals", "list"), lines(
		"ID  STATUS   INBOX  TO                                                         SUBJECT  CREATED",
		"a1  pending  i1     vendor@new.example, second@new.example                     Offer    2026-12-16T10:00:00Z",
		"a2  pending  i1     known@acme.example (cc: new@unknown.example, b@x.example)           2026-12-16T10:00:00Z",
	))
	wantEqual(t, ok(t, "approvals", "list", "--status", "pending"),
		"ID  STATUS  INBOX  TO  SUBJECT  CREATED\n")

	if out := ok(t, "approvals", "approve", "a1"); !strings.Contains(out, "a1  approved  i1") {
		t.Fatalf("approve printed %q", out)
	}
	wantEqual(t, ok(t, "approvals", "reject", "a1", "--json"), rejected+"\n")
}

func TestMail(t *testing.T) {
	messages := `{"data":[{"id":"m1","thread_id":"th1","from":"vendor@partner.example","to":["bot@acme.example"],` +
		`"subject":"Invoice \u001b[31m7\tdue","snippet":"Hi","received_at":"2026-12-16T09:00:00Z","is_unread":true}],` +
		`"pagination":{"has_more":true,"next_cursor":"25"}}`

	f := newFake(t, map[string][]reply{
		"GET /v1/inboxes/i1/messages?limit=25":                           {{200, messages}},
		"GET /v1/inboxes/i1/messages?cursor=25&limit=5&unread_only=true": {{200, `{"data":[],"pagination":{"has_more":false}}`}},
		"POST /v1/inboxes/i1/messages":                                   {{202, `{"submission_id":"sub-1","status":"pending_human_approval","thread_id":null}`}},
		"GET /v1/inboxes/inbox%2Fwith%20odd%20chars/messages?limit=25":   {{200, `{"data":[],"pagination":{"has_more":false}}`}},
		"GET /v1/inboxes/i1/messages?limit=25&query=overdue+invoice":     {{200, `{"data":[],"pagination":{"has_more":false}}`}},
	})

	// Control characters of a received subject do not reach the terminal.
	got := run("mail", "list", "i1")
	wantEqual(t, got.code, ExitOK)
	wantEqual(t, got.stdout, lines(
		"ID  FROM                    SUBJECT             RECEIVED              UNREAD",
		"m1  vendor@partner.example  Invoice  [31m7 due  2026-12-16T09:00:00Z  true",
	))
	wantEqual(t, got.stderr, "more messages: --cursor 25\n")

	wantEqual(t, ok(t, "mail", "list", "i1", "--json"), messages+"\n")
	ok(t, "mail", "list", "i1", "--unread", "--limit", "5", "--cursor", "25")
	ok(t, "mail", "list", "inbox/with odd chars")
	wantEqual(t, ok(t, "mail", "list", "i1", "--query", "overdue invoice"), "ID  FROM  SUBJECT  RECEIVED  UNREAD\n")

	f.reset()
	wantEqual(t, ok(t, "mail", "send", "i1", "--to", "a@x.example, b@x.example", "--cc", "c@x.example",
		"--subject", "Offer", "--body", "Hello"), lines(
		"SUBMISSION  STATUS",
		"sub-1       pending_human_approval",
	))
	wantBody(t, f.only().Body,
		`{"to":["a@x.example","b@x.example"],"cc":["c@x.example"],"subject":"Offer","body_text":"Hello"}`)
}

func TestWebhooks(t *testing.T) {
	created := strings.Replace(webhookJSON, `"enabled"`, `"signing_secret":"whsec_full8f2a","enabled"`, 1)

	f := newFake(t, map[string][]reply{
		"GET /v1/webhooks":       {{200, `{"data":[` + webhookJSON + `]}`}},
		"POST /v1/webhooks":      {{201, created}},
		"DELETE /v1/webhooks/w1": {{204, ""}},
	})

	wantEqual(t, ok(t, "webhooks", "list"), lines(
		"ID  URL                       EVENTS                            ENABLED",
		"w1  https://hooks.example/in  message.received,message.bounced  true",
	))

	f.reset()
	out := ok(t, "webhooks", "add", "https://hooks.example/in", "--events", "message.received,message.bounced",
		"--inbox", "i1")
	if !strings.HasSuffix(out, "\nSigning secret (shown once): whsec_full8f2a\n") {
		t.Fatalf("add printed %q", out)
	}
	wantBody(t, f.only().Body,
		`{"url":"https://hooks.example/in","events":["message.received","message.bounced"],"inbox_id":"i1"}`)

	wantEqual(t, ok(t, "webhooks", "rm", "w1"), "deleted webhook w1\n")

	// An empty --inbox, as from an unset shell variable, is no tenant-wide
	// subscription: nothing is sent.
	f.reset()
	for _, empty := range []string{"", "  ", "--inbox="} {
		args := []string{"webhooks", "add", "https://hooks.example/in", "--events", "message.received", "--inbox", empty}
		if empty == "--inbox=" {
			args = append(args[:len(args)-2], empty)
		}
		got := run(args...)
		if got.code != ExitUsage || got.stdout != "" || !strings.HasPrefix(got.stderr, "envelane: --inbox is empty") {
			t.Errorf("%q: %+v", args, got)
		}
	}
	wantEqual(t, f.count(), 0)

	// Without --inbox the subscription is tenant-wide.
	ok(t, "webhooks", "add", "https://hooks.example/in", "--events", "message.received")
	wantBody(t, f.only().Body, `{"url":"https://hooks.example/in","events":["message.received"]}`)
}

func TestProblemDetailsAndExitCodes(t *testing.T) {
	problem := func(status int, title string) reply {
		return reply{status, fmt.Sprintf(
			`{"type":"https://api.envelane.dev/errors/x","title":%q,"status":%d,"detail":"Because.","instance":"/v1/domains"}`,
			title, status)}
	}
	f := newFake(t, map[string][]reply{"GET /v1/domains": {
		problem(401, "Unauthorized"),
		problem(403, "Forbidden"),
		problem(404, "Not Found"),
		problem(429, "Too Many Requests"),
		problem(400, "Bad Request"),
		problem(409, "Conflict"),
		problem(502, "Bad Gateway"),
		{403, `{"type":"https://api.envelane.dev/errors/guardrail-blocked","title":"Forbidden","status":403,` +
			`"detail":"Sandbox inboxes are inbound-only.","errors":{"guardrail":["sandbox_inbound_only"],"a":["x","y"]}}`},
	}})

	for _, want := range []struct {
		code   int
		stderr string
	}{
		{ExitAuth, "envelane: 401 Unauthorized: Because.\n"},
		{ExitAuth, "envelane: 403 Forbidden: Because.\n"},
		{ExitNotFound, "envelane: 404 Not Found: Because.\n"},
		{ExitRateLimit, "envelane: 429 Too Many Requests: Because.\n"},
		{ExitInvalid, "envelane: 400 Bad Request: Because.\n"},
		{ExitInvalid, "envelane: 409 Conflict: Because.\n"},
		{ExitError, "envelane: 502 Bad Gateway: Because.\n"},
		{ExitAuth, "envelane: 403 Forbidden: Sandbox inboxes are inbound-only.\n  a: x; y\n  guardrail: sandbox_inbound_only\n"},
	} {
		// The error goes to stderr only, with --json too.
		wantEqual(t, run("domains", "list", "--json"), result{want.code, "", want.stderr})
	}

	// An error response without a problem document still has its status.
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "<html>gateway down</html>", http.StatusServiceUnavailable)
	}))
	defer plain.Close()
	wantEqual(t, run("domains", "list", "--api-url", plain.URL),
		result{ExitError, "", "envelane: 503 Service Unavailable\n"})

	// Nothing listens here any more.
	f.server.Close()
	got := run("domains", "list")
	if got.code != ExitError || got.stdout != "" || !strings.HasPrefix(got.stderr, "envelane: Get ") {
		t.Fatalf("network failure: %+v", got)
	}
}

func TestUsageErrors(t *testing.T) {
	newFake(t, nil)

	for _, args := range [][]string{
		{"nope"},
		{"domains"},
		{"domains", "explode"},
		{"domains", "list", "extra"},
		{"domains", "list", "--nope"},
		{"domains", "verify"},
		{"inboxes", "create", "bot"},
		{"inboxes", "update", "--name", "Bot"},
		{"inboxes", "update", "i1", "--json"},
		{"inboxes", "update", "i1", "--quota-bytes", "-1"},
		{"inboxes", "update", "i1", "--send-policy", "null"},
		{"inboxes", "update", "i1", "--send-policy", "{"},
		{"inboxes", "suspend", "i1"},
		{"mail", "send", "i1", "--to", "a@x.example"},
		{"webhooks", "add", "https://hooks.example/in"},
		{"events", "tail"},
		{"mcp", "export", "--client", "cursor"},
		{"--nope"},
	} {
		got := run(args...)
		if got.code != ExitUsage || got.stdout != "" || !strings.HasPrefix(got.stderr, "envelane: ") {
			t.Errorf("%v: %+v", args, got)
		}
	}

	got := run("domains", "verify")
	wantEqual(t, got.stderr, "envelane: wrong number of arguments\nUsage: envelane domains verify <domain-id>\n")

	for _, args := range [][]string{{}, {"help"}, {"--help"}} {
		if out := ok(t, args...); !strings.HasPrefix(out, "Usage: envelane ") || !strings.Contains(out, "\n  events tail ") ||
			!strings.Contains(out, "envelane auth login") || !strings.Contains(out, "--version, -v") {
			t.Errorf("%v printed %q", args, out)
		}
	}
	wantEqual(t, ok(t, "domains", "verify", "--help"), "Usage: envelane domains verify <domain-id>\n")

	// Without a key no request is made.
	t.Setenv("ENVELANE_API_KEY", "")
	wantEqual(t, run("domains", "list"), result{ExitUsage, "",
		"envelane: no API key: run `envelane auth login` or set ENVELANE_API_KEY\nUsage: envelane domains list\n"})
}

func TestAuth(t *testing.T) {
	problem := func(status int) reply {
		return reply{status, fmt.Sprintf(`{"type":"https://api.envelane.dev/errors/x","title":%q,"status":%d}`,
			http.StatusText(status), status)}
	}
	f := newFake(t, map[string][]reply{"GET /v1/tenants": {
		problem(401),               // login with an unknown key
		problem(403),               // login with a key that lacks tenants:read
		{200, `{"data":[]}`},       // status
		problem(404), problem(404), // login and status against something that is no Envelane API
		problem(429), problem(429), // rate limited
		problem(500), problem(500), // broken
		{403, "<html>blocked</html>"}, // a 403 that is no problem document
		{403, "<html>blocked</html>"}, //
		{200, `{"data":[]}`},          // login with --api-key, then status
	}})
	t.Setenv("ENVELANE_API_KEY", "")
	configPath := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "envelane", "config.json")
	readConfig := func() string {
		t.Helper()
		raw, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}

	got := run("auth", "status")
	if got.code != ExitUsage || !strings.Contains(got.stderr, "not logged in to "+f.server.URL) {
		t.Fatalf("status without a key: %+v", got)
	}

	// A key the API does not know is not saved.
	got = runWith(context.Background(), "bad-key\n", "auth", "login", "--with-token")
	wantEqual(t, got, result{ExitAuth, "", "envelane: 401 Unauthorized\n"})
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("a rejected key was saved: %v", err)
	}

	// A key that only lacks the scope of the probe is a good key. It is saved
	// with the API URL that accepted it, here the one from ENVELANE_API_URL.
	f.reset()
	got = runWith(context.Background(), "  envl_live_key \n", "auth", "login", "--with-token")
	wantEqual(t, got, result{ExitOK, "Logged in to " + f.server.URL + "; key saved to " + configPath + "\n", ""})
	wantEqual(t, f.only().Auth, "Bearer envl_live_key")

	info, err := os.Stat(configPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config file: %v, %v", info, err)
	}
	saved := readConfig()
	wantBody(t, saved, fmt.Sprintf(`{"api_key":"envl_live_key","api_url":%q}`, f.server.URL))

	// Without ENVELANE_API_URL the key goes to the saved host, not to production.
	t.Setenv("ENVELANE_API_URL", "")
	wantEqual(t, ok(t, "auth", "status"), "Logged in to "+f.server.URL+" with the API key from config\n")
	wantEqual(t, f.only().Auth, "Bearer envl_live_key")

	// Nothing but a 200 or a 403 problem document is a login: every other
	// answer fails with its exit code and leaves the saved config alone.
	for _, want := range []struct {
		code   int
		stderr string
	}{
		{ExitNotFound, "envelane: 404 Not Found\n"},
		{ExitRateLimit, "envelane: 429 Too Many Requests\n"},
		{ExitError, "envelane: 500 Internal Server Error\n"},
		{ExitAuth, "envelane: 403 Forbidden\n"},
	} {
		wantEqual(t, run("auth", "login", "--api-key", "other-key"), result{want.code, "", want.stderr})
		wantEqual(t, readConfig(), saved)
		wantEqual(t, run("auth", "status"), result{want.code, "", want.stderr})
	}

	// The flag wins over the stored key; a 200 is a login.
	other := httptest.NewServer(http.HandlerFunc(f.serve))
	defer other.Close()
	f.reset()
	wantEqual(t, ok(t, "auth", "login", "--api-key", "flag-key", "--api-url", other.URL, "--json"),
		fmt.Sprintf(`{"api_url":%q,"config":%q}`+"\n", other.URL, configPath))
	wantEqual(t, f.only().Auth, "Bearer flag-key")
	wantBody(t, readConfig(), fmt.Sprintf(`{"api_key":"flag-key","api_url":%q}`, other.URL))

	wantEqual(t, ok(t, "auth", "status", "--json"),
		fmt.Sprintf(`{"api_url":%q,"authenticated":true,"key_source":"config"}`+"\n", other.URL))

	wantEqual(t, ok(t, "auth", "logout"), "Removed "+configPath+"\n")
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("logout kept the config: %v", err)
	}
	ok(t, "auth", "logout")
}

// Global flags may stand anywhere, and no error repeats the API key.
func TestGlobalFlagsAnywhere(t *testing.T) {
	f := newFake(t, map[string][]reply{
		"GET /v1/domains":                  {{200, `{"data":[]}`}},
		"GET /v1/approvals":                {{200, `{"data":[]}`}},
		"POST /v1/domains/--json/verify":   {{202, `{"operation_id":"dns-verify-7","status":"queued"}`}},
		"POST /v1/domains/-odd--id/verify": {{202, `{"operation_id":"dns-verify-8","status":"queued"}`}},
	})
	t.Setenv("ENVELANE_API_KEY", "")

	for _, args := range [][]string{
		{"--api-key=SECRET", "domains", "list"},
		{"--api-key", "SECRET", "domains", "list"},
		{"domains", "--api-key=SECRET", "list"},
		{"domains", "--api-key", "SECRET", "list"},
		{"domains", "list", "--api-key=SECRET"},
		{"domains", "list", "-api-key", "SECRET"},
	} {
		wantEqual(t, ok(t, args...), "ID  NAME  PURPOSE  STATUS\n")
		wantEqual(t, f.only().Auth, "Bearer SECRET")
	}

	t.Setenv("ENVELANE_API_KEY", "test-key")
	for _, args := range [][]string{
		{"--json", "approvals", "list"},
		{"approvals", "--json", "list"},
		{"approvals", "list", "--json"},
		{"approvals", "list", "--json=true"},
	} {
		wantEqual(t, ok(t, args...), `{"data":[]}`+"\n")
	}
	wantEqual(t, ok(t, "approvals", "--json=false", "list"), "ID  STATUS  INBOX  TO  SUBJECT  CREATED\n")

	// After "--" nothing is a flag.
	wantEqual(t, ok(t, "domains", "verify", "--json", "--", "--json"),
		`{"operation_id":"dns-verify-7","status":"queued"}`+"\n")
	if out := ok(t, "--", "domains", "verify", "-odd--id"); !strings.Contains(out, "dns-verify-8") {
		t.Fatalf("printed %q", out)
	}

	f.reset()
	for _, args := range [][]string{
		{"domains", "--api-key=SECRET", "explode"},
		{"domains", "--api-key", "SECRET", "explode"},
		{"--api-key=SECRET", "domains", "explode"},
		{"domains", "explode", "--api-key=SECRET"},
		{"--api-key=SECRET"},
		{"--api-key=SECRET", "domains"},
		{"domains", "list", "--api-key=SECRET", "extra"},
		{"domains", "list", "--api-key=SECRET", "--nope"},
		{"domains", "list", "--nope=SECRET"},
		{"--nope=SECRET", "domains", "list"},
		{"domains", "---api-key=SECRET", "explode"},
		{"domains", "verify", "--api-key=SECRET"},
	} {
		got := run(args...)
		if strings.Contains(got.stdout+got.stderr, "SECRET") {
			t.Errorf("%v printed the key: %+v", args, got)
		}
		if got.code != ExitUsage && len(args) > 1 {
			t.Errorf("%v: %+v", args, got)
		}
	}
	wantEqual(t, run("--api-key"), result{ExitUsage, "", "envelane: flag --api-key needs a value\n"})
	wantEqual(t, f.count(), 0)
}

func TestMCPExport(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ENVELANE_API_URL", "")
	t.Setenv("ENVELANE_API_KEY", "envl_live_secret")

	// The texts Dashboard -> Developers shows, byte for byte.
	claude := `{
  "mcpServers": {
    "envelane": {
      "args": [
        "-y",
        "mcp-remote",
        "https://api.envelane.dev/v1/mcp",
        "--header",
        "Authorization:Bearer ${ENVELANE_API_KEY}"
      ],
      "command": "npx"
    }
  }
}
`
	codex := `[mcp_servers.envelane]
url = "https://api.envelane.dev/v1/mcp"
bearer_token_env_var = "ENVELANE_API_KEY"
`
	generic := `{
  "headers": {
    "Authorization": "Bearer ${ENVELANE_API_KEY}"
  },
  "type": "streamable-http",
  "url": "https://api.envelane.dev/v1/mcp"
}
`
	wantEqual(t, ok(t, "mcp", "export"), claude)
	wantEqual(t, ok(t, "mcp", "export", "--client", "claude"), claude)
	wantEqual(t, ok(t, "mcp", "export", "--client", "codex"), codex)
	wantEqual(t, ok(t, "mcp", "export", "--client", "http"), generic)

	// With --json the TOML of Codex is wrapped, so that stdout is JSON.
	var wrapped map[string]string
	if err := json.Unmarshal([]byte(ok(t, "mcp", "export", "--client", "codex", "--json")), &wrapped); err != nil {
		t.Fatal(err)
	}
	wantEqual(t, wrapped, map[string]string{
		"client": "codex", "format": "toml", "url": "https://api.envelane.dev/v1/mcp", "config": codex,
	})

	// Credentials in the API URL are left out.
	for _, client := range []string{"claude", "codex", "http"} {
		for _, format := range []string{"--json", "--json=false"} {
			out := ok(t, "mcp", "export", "--client", client, format, "--api-url", "https://user:hunter2@mail.example:8443/")
			if !strings.Contains(out, `"https://mail.example:8443/v1/mcp"`) || strings.Contains(out, "hunter2") ||
				strings.Contains(out, "user") {
				t.Errorf("%s %s: %q", client, format, out)
			}
		}
	}

	// The endpoint follows the API URL; the key is never written out.
	for _, client := range []string{"claude", "codex", "http"} {
		out := ok(t, "mcp", "export", "--client", client, "--api-url", "http://localhost:4040/", "--api-key", "flag-secret")
		if !strings.Contains(out, `"http://localhost:4040/v1/mcp"`) || strings.Contains(out, "secret") {
			t.Errorf("%s: %q", client, out)
		}
	}
}

// streamServer answers the events request with the frames, then keeps the
// stream open until the test ends when hold is set.
func streamServer(t *testing.T, wantURI string, hold bool, frames ...string) (url string, sent <-chan struct{}) {
	t.Helper()
	done := make(chan struct{})
	written := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != wantURI || r.Header.Get("Authorization") != "Bearer test-key" ||
			r.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("unexpected stream request %s %v", r.URL.RequestURI(), r.Header)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, frame := range frames {
			io.WriteString(w, frame)
			w.(http.Flusher).Flush()
		}
		close(written)
		if hold {
			select {
			case <-done:
			case <-r.Context().Done():
			}
		}
	}))
	t.Cleanup(func() { close(done); server.Close() })
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ENVELANE_API_URL", server.URL)
	t.Setenv("ENVELANE_API_KEY", "test-key")
	return server.URL, written
}

const (
	receivedEvent = `{"event_id":"e1","type":"message.received","tenant_id":"t1","inbox_id":"i1",` +
		`"occurred_at":"2026-12-16T10:00:00Z","data":{"message_id":"m1","subject":"Hi"}}`
	suspendedEvent = `{"event_id":"e2","type":"guardrail.suspended","tenant_id":"t1","inbox_id":"i1",` +
		`"occurred_at":"2026-12-16T10:00:05Z","data":{"reason":"kill_switch_triggered"}}`
)

func TestEventsTail(t *testing.T) {
	frames := []string{
		": keepalive\n\n",
		"event: message.received\ndata: " + receivedEvent + "\n\n",
		": keepalive\n\n",
		": keepalive\n\n",
		// A frame may arrive in pieces and with CRLF line ends.
		"event: guardrail.suspended\r\n",
		"data: " + suspendedEvent + "\r\n\r\n",
	}

	t.Run("prints one line per event until the server ends the stream", func(t *testing.T) {
		streamServer(t, "/v1/inboxes/i1/events", false, frames...)
		wantEqual(t, ok(t, "events", "tail", "i1"), lines(
			`2026-12-16T10:00:00Z  message.received  {"message_id":"m1","subject":"Hi"}`,
			`2026-12-16T10:00:05Z  guardrail.suspended  {"reason":"kill_switch_triggered"}`,
		))
	})

	t.Run("--json prints the events as NDJSON, --inbox and --types select them", func(t *testing.T) {
		streamServer(t, "/v1/inboxes/i1/events?types=message.received%2Cguardrail.suspended", false, frames...)
		out := ok(t, "events", "tail", "--inbox", "i1", "--types", "message.received,guardrail.suspended", "--json")
		wantEqual(t, out, lines(receivedEvent, suspendedEvent))
	})

	t.Run("ends cleanly when interrupted", func(t *testing.T) {
		_, written := streamServer(t, "/v1/inboxes/i1/events", true, frames[:2]...)
		ctx, cancel := context.WithCancel(context.Background())
		finished := make(chan result, 1)
		pr, pw := io.Pipe()
		go func() {
			var stderr bytes.Buffer
			code := Run(ctx, []string{"events", "tail", "i1", "--json"}, IO{In: strings.NewReader(""), Out: pw, Err: &stderr})
			pw.Close()
			finished <- result{code: code, stderr: stderr.String()}
		}()

		// The event is printed while the stream is still open.
		<-written
		line := make([]byte, len(receivedEvent)+1)
		if _, err := io.ReadFull(pr, line); err != nil || string(line) != receivedEvent+"\n" {
			t.Fatalf("first event: %q, %v", line, err)
		}
		select {
		case got := <-finished:
			t.Fatalf("tail ended on its own: %+v", got)
		default:
		}

		cancel() // what SIGINT and SIGTERM do in main
		go io.Copy(io.Discard, pr)
		select {
		case got := <-finished:
			wantEqual(t, got, result{code: ExitOK})
		case <-time.After(5 * time.Second):
			t.Fatal("tail did not end after the interrupt")
		}
	})

	t.Run("an error response is a problem with its exit code", func(t *testing.T) {
		newFake(t, map[string][]reply{"GET /v1/inboxes/gone/events": {
			{404, `{"type":"https://api.envelane.dev/errors/not-found","title":"Not Found","status":404,` +
				`"detail":"The resource does not exist."}`},
			{403, `{"type":"https://api.envelane.dev/errors/forbidden","title":"Forbidden","status":403,` +
				`"detail":"The API key lacks the scope inboxes:read or messages:read."}`},
		}})
		wantEqual(t, run("events", "tail", "gone"),
			result{ExitNotFound, "", "envelane: 404 Not Found: The resource does not exist.\n"})
		wantEqual(t, run("events", "tail", "gone"),
			result{ExitAuth, "", "envelane: 403 Forbidden: The API key lacks the scope inboxes:read or messages:read.\n"})
	})
}

func TestVersion(t *testing.T) {
	t.Setenv("ENVELANE_API_KEY", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	oldVersion, oldCommit, oldDate := version, commit, date
	defer func() { version, commit, date = oldVersion, oldCommit, oldDate }()
	version, commit, date = "v0.2.2", "abc1234", "2026-12-28T00:00:00Z"
	for _, name := range []string{"version", "--version", "-v"} {
		wantEqual(t, ok(t, name), "envelane v0.2.2 (commit abc1234, date 2026-12-28T00:00:00Z)\n")
		for _, args := range [][]string{{name, "--json"}, {"--json", name}} {
			wantBody(t, ok(t, args...), `{"version":"v0.2.2","commit":"abc1234","date":"2026-12-28T00:00:00Z"}`)
		}
		wantEqual(t, run(name, "extra").code, ExitUsage)
	}
}

func TestVersionFromBuildInfo(t *testing.T) {
	revision := debug.BuildSetting{Key: "vcs.revision", Value: "1234567890abcdef"}
	stamp := debug.BuildSetting{Key: "vcs.time", Value: "2026-12-28T00:00:00Z"}
	for _, tc := range []struct {
		build *debug.BuildInfo
		want  string
	}{
		{nil, "envelane dev"},
		{&debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, "envelane dev"},
		{&debug.BuildInfo{Main: debug.Module{Version: "v0.2.2"}}, "envelane v0.2.2"},
		{&debug.BuildInfo{Settings: []debug.BuildSetting{revision}}, "envelane dev (commit 1234567890abcdef)"},
		{&debug.BuildInfo{Settings: []debug.BuildSetting{stamp}}, "envelane dev (date 2026-12-28T00:00:00Z)"},
		{&debug.BuildInfo{Settings: []debug.BuildSetting{revision, stamp}}, "envelane dev (commit 1234567890abcdef, date 2026-12-28T00:00:00Z)"},
	} {
		var out bytes.Buffer
		e := env{io: IO{Out: &out}}
		if err := e.printVersion(tc.build); err != nil {
			t.Fatal(err)
		}
		wantEqual(t, out.String(), tc.want+"\n")
	}
}
