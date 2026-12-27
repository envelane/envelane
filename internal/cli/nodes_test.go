package cli

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

const (
	nodeJSON = `{"id":"n1","tenant_id":"t1","name":"office","kind":"custom","base_url":"https://mail.acme.example",` +
		`"mx_host":"mx.acme.example","imap_host":"imap.acme.example","smtp_host":null,"jmap_host":null,` +
		`"spf_policy":"mx -all","manage_outbound_pools":false,"has_credentials":true,"webhook_secret":"********",` +
		`"health_status":"untested","capabilities":{},"last_checked_at":null,"last_error":null,` +
		`"created_at":"2026-12-16T10:00:00Z","updated_at":"2026-12-16T10:00:00Z"}`
	nodePassword = "n0de-Adm1n pass "
)

// nodeProblem is the reply of a problem document; extra holds further
// members, each with its leading comma.
func nodeProblem(status int, title, detail, extra string) reply {
	return reply{status, fmt.Sprintf(`{"type":"https://api.envelane.dev/errors/x","title":%q,"status":%d,"detail":%q%s}`,
		title, status, detail, extra)}
}

func TestNodesListAndAdd(t *testing.T) {
	f := newFake(t, map[string][]reply{
		"GET /v1/nodes":  {{200, `{"data":[` + nodeJSON + `]}`}},
		"POST /v1/nodes": {{201, nodeJSON}},
	})
	table := lines(
		"ID  NAME    URL                        MX HOST          HEALTH",
		"n1  office  https://mail.acme.example  mx.acme.example  untested",
	)

	wantEqual(t, ok(t, "nodes", "list"), table)
	wantEqual(t, f.only().Auth, "Bearer test-key")
	wantEqual(t, ok(t, "nodes", "list", "--json"), `{"data":[`+nodeJSON+`]}`+"\n")

	add := []string{"nodes", "add", "--name", "office", "--url", "https://mail.acme.example",
		"--mx-host", "mx.acme.example", "--spf-policy", "mx -all", "--admin-user", "admin"}

	// Without a password nothing is sent, and the error names both sources.
	f.reset()
	got := run(add...)
	if got.code != ExitUsage || got.stdout != "" || !strings.HasPrefix(got.stderr,
		"envelane: no admin password: set ENVELANE_NODE_ADMIN_PASSWORD or pass --admin-password-stdin\n") {
		t.Fatalf("no password: %+v", got)
	}
	got = runWith(context.Background(), "\n", append(add, "--admin-password-stdin")...)
	if got.code != ExitUsage || got.stdout != "" || !strings.HasPrefix(got.stderr, "envelane: no admin password on stdin\n") {
		t.Fatalf("empty stdin: %+v", got)
	}
	// Every other required value is checked before a request, too.
	for i := 2; i < len(add); i += 2 {
		args := append(append([]string{}, add[:i]...), add[i+2:]...)
		got := runWith(context.Background(), nodePassword+"\n", append(args, "--admin-password-stdin")...)
		if got.code != ExitUsage || got.stdout != "" || !strings.HasPrefix(got.stderr, "envelane: --name, --url, ") {
			t.Errorf("without %s: %+v", add[i], got)
		}
	}
	wantEqual(t, f.count(), 0)

	// The password from stdin: its line end is cut, nothing else, and it is
	// printed nowhere.
	got = runWith(context.Background(), nodePassword+"\r\n", append(add, "--admin-password-stdin", "--imap-host", "imap.acme.example")...)
	wantEqual(t, got, result{ExitOK, table, ""})
	sent := f.only()
	wantEqual(t, sent.Line, "POST /v1/nodes")
	wantBody(t, sent.Body, `{"name":"office","base_url":"https://mail.acme.example","mx_host":"mx.acme.example",`+
		`"spf_policy":"mx -all","admin_username":"admin","admin_password":"n0de-Adm1n pass ","imap_host":"imap.acme.example"}`)

	// The password from the environment; stdin is not read then.
	t.Setenv("ENVELANE_NODE_ADMIN_PASSWORD", "from-env")
	got = runWith(context.Background(), "from-stdin\n", append(add, "--smtp-host", "smtp.acme.example", "--jmap-host", "jmap.acme.example", "--json")...)
	wantEqual(t, got, result{ExitOK, nodeJSON + "\n", ""})
	wantBody(t, f.only().Body, `{"name":"office","base_url":"https://mail.acme.example","mx_host":"mx.acme.example",`+
		`"spf_policy":"mx -all","admin_username":"admin","admin_password":"from-env",`+
		`"smtp_host":"smtp.acme.example","jmap_host":"jmap.acme.example"}`)

	// --admin-password-stdin wins over the environment.
	wantEqual(t, runWith(context.Background(), "from-stdin", append(add, "--admin-password-stdin")...).code, ExitOK)
	if body := f.only().Body; !strings.Contains(body, `"admin_password":"from-stdin"`) {
		t.Fatalf("sent %s", body)
	}

	// A rejected node: the problem is shown, the password is not.
	f.mu.Lock()
	f.routes["POST /v1/nodes"] = []reply{nodeProblem(422, "Unprocessable Content", "The node is not valid.",
		`,"errors":{"base_url":["must be an https origin"]}`)}
	f.mu.Unlock()
	got = run(append(add, "--json")...)
	wantEqual(t, got, result{ExitInvalid, "",
		"envelane: 422 Unprocessable Content: The node is not valid.\n  base_url: must be an https origin\n"})
}

func TestNodesTest(t *testing.T) {
	tested := strings.NewReplacer(
		`"health_status":"untested"`, `"health_status":"degraded"`,
		`"capabilities":{}`, `"capabilities":{"webhooks":false,"dkim":true,"accounts":true}`,
		`"last_checked_at":null`, `"last_checked_at":"2026-12-17T08:00:00Z"`,
		`"last_error":null`, `"last_error":"webhooks: 403 \u001b[31mforbidden"`,
	).Replace(nodeJSON)

	f := newFake(t, map[string][]reply{
		"POST /v1/nodes/n1/test":          {{200, tested}, {200, nodeJSON}},
		"POST /v1/nodes/odd%2Fid/test":    {{200, nodeJSON}},
		"POST /v1/nodes/missing/test":     {nodeProblem(404, "Not Found", "No such node.", "")},
		"POST /v1/nodes/unreachable/test": {nodeProblem(502, "Bad Gateway", "The node did not answer.", "")},
	})

	// Capabilities sorted by name; control characters of the remote error do
	// not reach the terminal.
	wantEqual(t, ok(t, "nodes", "test", "n1"), lines(
		"ID  NAME    URL                        MX HOST          HEALTH",
		"n1  office  https://mail.acme.example  mx.acme.example  degraded",
		"",
		"Last checked: 2026-12-17T08:00:00Z",
		"Last error: webhooks: 403  [31mforbidden",
		"",
		"CAPABILITY  SUPPORTED",
		"accounts    yes",
		"dkim        yes",
		"webhooks    no",
	))
	sent := f.only()
	wantEqual(t, sent.Line, "POST /v1/nodes/n1/test")
	wantEqual(t, sent.Body, "")

	// A node that was never checked.
	wantEqual(t, ok(t, "nodes", "test", "n1"), lines(
		"ID  NAME    URL                        MX HOST          HEALTH",
		"n1  office  https://mail.acme.example  mx.acme.example  untested",
		"",
		"Last checked: never",
		"Last error: none",
		"",
		"CAPABILITY  SUPPORTED",
	))
	wantEqual(t, ok(t, "nodes", "test", "n1", "--json"), nodeJSON+"\n")
	ok(t, "nodes", "test", "odd/id")

	wantEqual(t, run("nodes", "test", "missing"),
		result{ExitNotFound, "", "envelane: 404 Not Found: No such node.\n"})
	wantEqual(t, run("nodes", "test", "unreachable", "--json"),
		result{ExitError, "", "envelane: 502 Bad Gateway: The node did not answer.\n"})
}

func TestNodesDiscover(t *testing.T) {
	found := `{"domains":[` +
		`{"id":"sd1","name":"acme.example","tracked":true,"dkim":[` +
		`{"selector":"ed1","algorithm":"ed25519","public_key":"AAAA"},{"selector":"rsa1","algorithm":"rsa","public_key":"BBBB"}]},` +
		`{"id":"sd2","name":"old.example","tracked":false,"dkim":[]}],` +
		`"accounts":[` +
		`{"id":"sa1","name":"anna","domain_id":"sd1","email_address":"anna@acme.example","tracked":true,"storage_quota_bytes":1,"aliases":["a@acme.example"]},` +
		`{"id":"sa2","name":"service","domain_id":"sd2","email_address":null,"tracked":false,"storage_quota_bytes":0,"aliases":[]}]}`

	f := newFake(t, map[string][]reply{
		"GET /v1/nodes/n1/discover": {{200, found}},
		"GET /v1/nodes/n2/discover": {{200, `{"domains":[],"accounts":[]}`}},
		"GET /v1/nodes/n3/discover": {nodeProblem(502, "Bad Gateway", "The node answered 401.", `,"instance":"/v1/nodes/n3/discover"`)},
	})

	wantEqual(t, ok(t, "nodes", "discover", "n1"), lines(
		"Domains:",
		"ID   NAME          DKIM                       TRACKED",
		"sd1  acme.example  ed1 (ed25519), rsa1 (rsa)  yes",
		"sd2  old.example                              no",
		"",
		"Accounts:",
		"ID   ADDRESS            DOMAIN  TRACKED",
		"sa1  anna@acme.example  sd1     yes",
		"sa2  service            sd2     no",
	))
	sent := f.only()
	wantEqual(t, sent.Line, "GET /v1/nodes/n1/discover")
	wantEqual(t, sent.Body, "")

	wantEqual(t, ok(t, "nodes", "discover", "n1", "--json"), found+"\n")
	wantEqual(t, ok(t, "nodes", "discover", "n2"), lines(
		"Domains:",
		"ID  NAME  DKIM  TRACKED",
		"",
		"Accounts:",
		"ID  ADDRESS  DOMAIN  TRACKED",
	))

	// An upstream failure is a 502 problem: stderr only, with --json too.
	for _, args := range [][]string{{"nodes", "discover", "n3"}, {"nodes", "discover", "n3", "--json"}} {
		wantEqual(t, run(args...), result{ExitError, "", "envelane: 502 Bad Gateway: The node answered 401.\n"})
	}
}

func TestNodesAdopt(t *testing.T) {
	adoptedDomain := strings.Replace(domainJSON, `"status":"pending_dns"`,
		`"status":"pending_dns","mail_node_id":"n1","ownership":"adopted"`, 1)
	second := strings.Replace(strings.Replace(inboxJSON, "i1", "i2", 1), "bot@", "ops@", 1)
	both := `{"domain":` + adoptedDomain + `,"inboxes":[` + inboxJSON + `,` + second + `]}`
	domainOnly := `{"domain":` + adoptedDomain + `,"inboxes":[]}`
	inboxesOnly := `{"domain":null,"inboxes":[` + inboxJSON + `]}`

	f := newFake(t, map[string][]reply{
		"POST /v1/nodes/n1/adopt": {{201, both}, {201, domainOnly}, {201, inboxesOnly}},
		"POST /v1/nodes/n2/adopt": {nodeProblem(409, "Conflict", "The domain is already adopted.", "")},
	})

	// --account may be repeated and may hold a list.
	wantEqual(t, ok(t, "nodes", "adopt", "n1", "--domain", "sd1", "--purpose", "agent_custom",
		"--account", "sa1", "--account", "sa2, sa3", "--inbox-type", "agent"), lines(
		"ID  NAME          PURPOSE        STATUS",
		"d1  acme.example  human_primary  pending_dns",
		"",
		"ID  ADDRESS           TYPE   STATUS  SEND MODE",
		"i1  bot@acme.example  agent  active  inbound_only",
		"i2  ops@acme.example  agent  active  inbound_only",
	))
	sent := f.only()
	wantEqual(t, sent.Line, "POST /v1/nodes/n1/adopt")
	wantBody(t, sent.Body, `{"remote_domain_id":"sd1","purpose":"agent_custom",`+
		`"remote_account_ids":["sa1","sa2","sa3"],"inbox_type":"agent"}`)

	// Only what was given is sent: the API has the defaults.
	wantEqual(t, ok(t, "nodes", "adopt", "--domain", "sd1", "n1"), lines(
		"ID  NAME          PURPOSE        STATUS",
		"d1  acme.example  human_primary  pending_dns",
	))
	wantBody(t, f.only().Body, `{"remote_domain_id":"sd1"}`)

	wantEqual(t, ok(t, "nodes", "adopt", "n1", "--into", "d1", "--account", "sa1"), lines(
		"ID  ADDRESS           TYPE   STATUS  SEND MODE",
		"i1  bot@acme.example  agent  active  inbound_only",
	))
	wantBody(t, f.only().Body, `{"domain_id":"d1","remote_account_ids":["sa1"]}`)

	wantEqual(t, ok(t, "nodes", "adopt", "n1", "--into", "d1", "--account", "sa1", "--json"), inboxesOnly+"\n")

	// Neither a domain nor an account: nothing to adopt, nothing sent.
	f.reset()
	for _, args := range [][]string{
		{"nodes", "adopt", "n1"},
		{"nodes", "adopt", "n1", "--into", "d1", "--purpose", "agent_custom"},
		{"nodes", "adopt", "n1", "--account", " , "},
		{"nodes", "adopt", "--domain", "sd1"},
	} {
		got := run(args...)
		if got.code != ExitUsage || got.stdout != "" || !strings.HasPrefix(got.stderr, "envelane: ") {
			t.Errorf("%v: %+v", args, got)
		}
	}
	if got := run("nodes", "adopt", "n1"); !strings.HasPrefix(got.stderr, "envelane: --domain or --account is required\n") {
		t.Fatalf("adopt without a target: %+v", got)
	}
	wantEqual(t, f.count(), 0)

	wantEqual(t, run("nodes", "adopt", "n2", "--domain", "sd1"),
		result{ExitInvalid, "", "envelane: 409 Conflict: The domain is already adopted.\n"})
}

func TestNodesWebhook(t *testing.T) {
	descriptor := func(registered, secret string) string {
		return `{"registered":` + registered + `,"url":"https://api.envelane.dev/internal/mail-server/webhook/n1",` +
			`"events":["message.received","message.bounced"],"server_events":["message-ingest.ham","delivery.dsn-perm-fail"],` +
			`"headers":{"X-Envelane-Node":"n1","Content-Type":"application/json"},"secret":"` + secret + `",` +
			`"signature":"HMAC-SHA256 in X-Signature"}`
	}
	human := func(registered, secret string) string {
		return lines(
			"Registered: "+registered,
			"URL: https://api.envelane.dev/internal/mail-server/webhook/n1",
			"Header: Content-Type: application/json",
			"Header: X-Envelane-Node: n1",
			"Events: message.received, message.bounced",
			"Server events: message-ingest.ham, delivery.dsn-perm-fail",
			"Secret: "+secret,
			"Signature: HMAC-SHA256 in X-Signature",
		)
	}

	f := newFake(t, map[string][]reply{
		"POST /v1/nodes/n1/webhook": {
			{200, descriptor("false", "********")},
			{200, descriptor("true", "whsec_node")},
			{200, descriptor("false", "********")},
		},
		"POST /v1/nodes/n2/webhook": {nodeProblem(403, "Forbidden", "The API key lacks the scope nodes:write.", "")},
	})

	// Without flags: the manual setup, the secret masked.
	wantEqual(t, ok(t, "nodes", "webhook", "n1"), human("no", "********"))
	sent := f.only()
	wantEqual(t, sent.Line, "POST /v1/nodes/n1/webhook")
	wantBody(t, sent.Body, `{"register":false,"reveal_secret":false}`)

	wantEqual(t, ok(t, "nodes", "webhook", "--register", "n1", "--reveal-secret"), human("yes", "whsec_node"))
	wantBody(t, f.only().Body, `{"register":true,"reveal_secret":true}`)

	wantEqual(t, ok(t, "nodes", "webhook", "n1", "--json"), descriptor("false", "********")+"\n")
	f.reset()

	wantEqual(t, run("nodes", "webhook", "n2", "--register"),
		result{ExitAuth, "", "envelane: 403 Forbidden: The API key lacks the scope nodes:write.\n"})
	wantBody(t, f.only().Body, `{"register":true,"reveal_secret":false}`)
}

func TestNodesRemove(t *testing.T) {
	f := newFake(t, map[string][]reply{
		"DELETE /v1/nodes/n1": {{204, ""}},
		"DELETE /v1/nodes/n2": {nodeProblem(403, "Forbidden", "The API key lacks the scope nodes:write.",
			`,"instance":"/v1/nodes/n2","errors":{"scope":["nodes:write"]}`)},
	})

	wantEqual(t, ok(t, "nodes", "rm", "n1"),
		"unlinked node n1: only Envelane records were removed, the remote mail server was left untouched\n")
	sent := f.only()
	wantEqual(t, sent.Line, "DELETE /v1/nodes/n1")
	wantEqual(t, sent.Body, "")
	wantEqual(t, ok(t, "nodes", "rm", "n1", "--json"), `{"deleted":"n1"}`+"\n")

	// A key without nodes:write: nothing is reported as removed.
	for _, args := range [][]string{{"nodes", "rm", "n2"}, {"nodes", "rm", "n2", "--json"}} {
		wantEqual(t, run(args...), result{ExitAuth, "",
			"envelane: 403 Forbidden: The API key lacks the scope nodes:write.\n  scope: nodes:write\n"})
	}
}

func TestNodesUsage(t *testing.T) {
	f := newFake(t, nil)

	for _, args := range [][]string{
		{"nodes"},
		{"nodes", "explode"},
		{"nodes", "list", "extra"},
		{"nodes", "add", "extra"},
		{"nodes", "add", "--admin-password", "hunter2-value"},
		{"nodes", "test"},
		{"nodes", "test", "n1", "n2"},
		{"nodes", "discover"},
		{"nodes", "webhook"},
		{"nodes", "webhook", "n1", "--nope"},
		{"nodes", "rm"},
		{"nodes", "rm", "n1", "--yes"},
	} {
		got := run(args...)
		if got.code != ExitUsage || got.stdout != "" || !strings.HasPrefix(got.stderr, "envelane: ") {
			t.Errorf("%v: %+v", args, got)
		}
		// No error repeats a flag value.
		if strings.Contains(got.stderr, "hunter2-value") {
			t.Errorf("%v printed %q", args, got.stderr)
		}
	}
	wantEqual(t, f.count(), 0)

	wantEqual(t, run("nodes", "rm").stderr, "envelane: wrong number of arguments\nUsage: envelane nodes rm <node-id>\n")
	wantEqual(t, ok(t, "nodes", "webhook", "--help"),
		"Usage: envelane nodes webhook <node-id> [--register] [--reveal-secret]\n")
	if out := ok(t, "help"); !strings.Contains(out, "\n  nodes adopt <node-id> [--domain <remote-domain-id>] ") || !strings.Contains(out, "[--node <node-id>]") {
		t.Errorf("help printed %q", out)
	}
}

func TestDomainsAddNode(t *testing.T) {
	onNode := strings.Replace(strings.Replace(domainJSON, `"smb_standard"`, `"custom"`, 1), `"status":"pending_dns"`,
		`"status":"pending_dns","mail_node_id":"n1","ownership":"provisioned"`, 1)

	f := newFake(t, map[string][]reply{"POST /v1/domains": {
		{201, onNode},
		{201, onNode},
		{201, domainJSON},
		nodeProblem(422, "Unprocessable Content", "A sandbox domain cannot live on a mail node.",
			`,"instance":"/v1/domains","errors":{"mail_node_id":["is not allowed for agent_sandbox"]}`),
	}})

	out := ok(t, "domains", "add", "acme.example", "--node", "n1")
	if !strings.HasPrefix(out, lines(
		"ID  NAME          PURPOSE        STATUS",
		"d1  acme.example  human_primary  pending_dns",
		"",
		"DNS records to publish:",
	)) {
		t.Fatalf("add printed %q", out)
	}
	sent := f.only()
	wantEqual(t, sent.Line, "POST /v1/domains")
	wantBody(t, sent.Body, `{"name":"acme.example","purpose":"human_primary","mail_node_id":"n1"}`)

	wantEqual(t, ok(t, "domains", "add", "--node=n1", "acme.example", "--purpose", "agent_custom", "--json"), onNode+"\n")
	wantBody(t, f.only().Body, `{"name":"acme.example","purpose":"agent_custom","mail_node_id":"n1"}`)

	// Without --node the field is not sent at all.
	ok(t, "domains", "add", "acme.example")
	wantBody(t, f.only().Body, `{"name":"acme.example","purpose":"human_primary"}`)

	// An empty --node, as from an unset shell variable, must not create the
	// domain on the platform: nothing is sent.
	for _, args := range [][]string{
		{"domains", "add", "acme.example", "--node", ""},
		{"domains", "add", "acme.example", "--node", "  "},
		{"domains", "add", "acme.example", "--node="},
	} {
		got := run(args...)
		if got.code != ExitUsage || got.stdout != "" || !strings.HasPrefix(got.stderr, "envelane: --node is empty") {
			t.Errorf("%q: %+v", args, got)
		}
	}
	wantEqual(t, f.count(), 0)

	// A sandbox domain on a node is refused by the API.
	wantEqual(t, run("domains", "add", "--node", "n1", "--purpose", "agent_sandbox"), result{ExitInvalid, "",
		"envelane: 422 Unprocessable Content: A sandbox domain cannot live on a mail node.\n" +
			"  mail_node_id: is not allowed for agent_sandbox\n"})
	wantBody(t, f.only().Body, `{"purpose":"agent_sandbox","mail_node_id":"n1"}`)
}
