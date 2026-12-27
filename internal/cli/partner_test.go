package cli

import (
	"strings"
	"testing"
)

const (
	subTenantJSON = `{"id":"t1","partner_id":"p1","partner_suspended_at":null,"slug":"acme","name":"Acme",` +
		`"billing_status":"comped","quotas":{"max_domains":5,"max_human_inboxes":20,"max_agent_inboxes":0,"max_disk_bytes":1024}}`
	suspendedJSON = `{"id":"t1","slug":"acme","name":"Acme","partner_suspended_at":"2026-12-27T10:00:00Z",` +
		`"billing_status":"revoked","quotas":{"max_domains":5,"max_human_inboxes":20,"max_agent_inboxes":0,"max_disk_bytes":1024}}`
	partnerKeyJSON = `{"id":"k1","name":"ci","prefix":"envl_abc","scopes":["partner:read","tenants:write"],` +
		`"expires_at":null,"revoked_at":null,"created_at":"2026-12-27T10:00:00Z"`

	subTenantHeader = "ID  SLUG  NAME  STATUS     DOMAINS  HUMAN  AGENT  BYTES"
	subTenantRow    = "t1  acme  Acme  comped     5        20     0      1024"
	suspendedRow    = "t1  acme  Acme  suspended  5        20     0      1024"
)

var subTenantTable = lines(
	"ID  SLUG  NAME  STATUS  DOMAINS  HUMAN  AGENT  BYTES",
	"t1  acme  Acme  comped  5        20     0      1024",
)

func TestPartnerShow(t *testing.T) {
	f := newFake(t, map[string][]reply{"GET /v1/partner": {{200, `{"id":"p1","name":"North","slug":"north","status":"active",` +
		`"dedicated_pool":{"name":"pool-north"},` +
		`"quotas":{"max_sub_tenants":9,"max_domains":50,"max_human_inboxes":500,"max_agent_inboxes":60,"max_disk_bytes":7000},` +
		`"usage":{"sub_tenants":2,"allocated":{"max_domains":10,"max_human_inboxes":40,"max_agent_inboxes":0,"max_disk_bytes":2048},` +
		`"domains":3,"human_inboxes":4,"agent_inboxes":5,"used_disk_bytes":600}}`}}})

	wantEqual(t, ok(t, "partner", "show"), lines(
		"ID  SLUG   NAME   STATUS  OUTBOUND POOL",
		"p1  north  North  active  pool-north",
		"",
		"QUOTA          LIMIT  ALLOCATED  IN USE",
		"sub-tenants    9      2          2",
		"domains        50     10         3",
		"human inboxes  500    40         4",
		"agent inboxes  60     0          5",
		"storage bytes  7000   2048       600",
	))
	wantEqual(t, f.only().Auth, "Bearer test-key")
}

func TestPartnerTenants(t *testing.T) {
	f := newFake(t, map[string][]reply{
		"GET /v1/partner/tenants?limit=25":          {{200, `{"data":[` + subTenantJSON + `,` + suspendedJSON + `],"pagination":{"has_more":false}}`}},
		"GET /v1/partner/tenants?cursor=c1&limit=5": {{200, `{"data":[],"pagination":{"has_more":true,"next_cursor":"c2"}}`}},
		"POST /v1/partner/tenants":                  {{201, subTenantJSON}},
		"GET /v1/partner/tenants/t1":                {{200, subTenantJSON}},
		"PATCH /v1/partner/tenants/t1":              {{200, subTenantJSON}},
		"DELETE /v1/partner/tenants/t1":             {{202, `{"operation_id":"tenant-delete-t1","status":"queued"}`}},
		"GET /v1/partner/tenants/t1/usage": {{200, `{"tenant_id":"t1","used_disk_bytes":7,"max_disk_bytes":1024,` +
			`"human_inboxes":2,"agent_inboxes":3,"outbound_sent_24h":4}`}},
		"POST /v1/partner/tenants/t1/suspend": {{200, suspendedJSON}},
		"POST /v1/partner/tenants/t1/resume":  {{200, subTenantJSON}},
		"POST /v1/partner/tenants/t1/detach":  {{200, subTenantJSON}},
	})

	wantEqual(t, ok(t, "partner", "tenants", "list"), lines(subTenantHeader, subTenantRow, suspendedRow))
	f.reset()

	page := run("partner", "tenants", "list", "--limit", "5", "--cursor", "c1")
	wantEqual(t, page.code, ExitOK)
	wantEqual(t, page.stderr, "more sub-tenants: --cursor c2\n")
	f.reset()

	wantEqual(t, ok(t, "partner", "tenants", "create", "Acme"), subTenantTable)
	wantBody(t, f.only().Body, `{"name":"Acme"}`)

	ok(t, "partner", "tenants", "create", "Acme", "--slug", "acme", "--max-domains", "5",
		"--max-human-inboxes", "20", "--max-agent-inboxes", "0", "--storage-quota-bytes", "1024")
	wantBody(t, f.only().Body, `{"name":"Acme","slug":"acme",
		"quotas":{"max_domains":5,"max_human_inboxes":20,"max_agent_inboxes":0,"max_disk_bytes":1024}}`)

	wantEqual(t, ok(t, "partner", "tenants", "show", "t1"), subTenantTable)
	wantEqual(t, f.only().Line, "GET /v1/partner/tenants/t1")

	wantEqual(t, ok(t, "partner", "tenants", "update", "t1", "--name", "Acme", "--max-domains", "0"), subTenantTable)
	wantBody(t, f.only().Body, `{"name":"Acme","quotas":{"max_domains":0}}`)

	wantEqual(t, ok(t, "partner", "tenants", "usage", "t1"), lines(
		"USED BYTES  MAX BYTES  HUMAN  AGENT  SENT 24H",
		"7           1024       2      3      4",
	))
	f.reset()

	wantEqual(t, ok(t, "partner", "tenants", "suspend", "t1"), lines(subTenantHeader, suspendedRow))
	wantEqual(t, f.only().Line, "POST /v1/partner/tenants/t1/suspend")
	wantEqual(t, ok(t, "partner", "tenants", "resume", "t1"), subTenantTable)
	wantEqual(t, f.only().Line, "POST /v1/partner/tenants/t1/resume")

	ok(t, "partner", "tenants", "detach", "t1")
	wantBody(t, f.only().Body, `{}`)
	ok(t, "partner", "tenants", "detach", "t1", "--owner-email", "owner@acme.example")
	wantBody(t, f.only().Body, `{"owner_email":"owner@acme.example"}`)

	wantEqual(t, ok(t, "partner", "tenants", "rm", "t1"), "removal of sub-tenant t1 queued\n")
	wantEqual(t, f.only().Line, "DELETE /v1/partner/tenants/t1")
}

func TestPartnerKeys(t *testing.T) {
	f := newFake(t, map[string][]reply{
		"GET /v1/partner/keys":       {{200, `{"data":[` + partnerKeyJSON + `}]}`}},
		"POST /v1/partner/keys":      {{201, partnerKeyJSON + `,"token":"envl_abc_secret"}`}},
		"DELETE /v1/partner/keys/k1": {{204, ""}},
	})
	list := ok(t, "partner", "keys", "list")
	if !strings.Contains(list, "k1  ci    envl_abc  partner:read,tenants:write") {
		t.Fatalf("unexpected table:\n%s", list)
	}
	f.reset()

	created := ok(t, "partner", "keys", "create", "ci", "--scopes", "partner:read, tenants:write")
	if !strings.HasSuffix(created, "\nAPI key (shown once): envl_abc_secret\n") {
		t.Fatalf("token missing:\n%s", created)
	}
	wantBody(t, f.only().Body, `{"name":"ci","scopes":["partner:read","tenants:write"]}`)
	ok(t, "partner", "keys", "create", "ci")
	wantBody(t, f.only().Body, `{"name":"ci"}`)

	wantEqual(t, ok(t, "partner", "keys", "revoke", "k1"), "revoked API key k1\n")
	wantEqual(t, f.only().Line, "DELETE /v1/partner/keys/k1")
}

func TestTenantHeader(t *testing.T) {
	f := newFake(t, map[string][]reply{
		"GET /v1/domains":            {{200, `{"data":[]}`}},
		"GET /v1/partner/keys":       {{200, `{"data":[]}`}},
		"GET /v1/partner/tenants/t1": {{200, subTenantJSON}},
	})
	ok(t, "domains", "list")
	wantEqual(t, f.only().Tenant, "")

	// The flag may stand anywhere, also between the words of a command.
	for _, args := range [][]string{
		{"--tenant", "t9", "domains", "list"},
		{"domains", "--tenant=t9", "list"},
		{"domains", "list", "--tenant", "t9"},
		{"partner", "keys", "--tenant", "t9", "list"},
		{"--tenant", "t9", "partner", "tenants", "--", "show", "t1"},
	} {
		ok(t, args...)
		wantEqual(t, f.only().Tenant, "t9")
	}

	t.Setenv("ENVELANE_TENANT", "t-env")
	ok(t, "domains", "list")
	wantEqual(t, f.only().Tenant, "t-env")
	ok(t, "domains", "list", "--tenant", "t9")
	wantEqual(t, f.only().Tenant, "t9")

	// An empty flag never falls back to another tenant.
	wantEqual(t, run("domains", "list", "--tenant", "").code, ExitUsage)
	wantEqual(t, f.count(), 0)
}

func TestTenantInMCPExport(t *testing.T) {
	newFake(t, nil)
	for client, want := range map[string]string{
		"claude": `"X-Envelane-Tenant:t9"`,
		"http":   `"X-Envelane-Tenant": "t9"`,
		"codex":  `http_headers = { "X-Envelane-Tenant" = "t9" }`,
	} {
		if got := ok(t, "mcp", "export", "--client", client, "--tenant", "t9"); !strings.Contains(got, want) {
			t.Errorf("%s export lacks %s:\n%s", client, want, got)
		}
		if got := ok(t, "mcp", "export", "--client", client); strings.Contains(got, "X-Envelane-Tenant") {
			t.Errorf("%s export names a tenant without --tenant:\n%s", client, got)
		}
	}
}

func TestPartnerUsageErrors(t *testing.T) {
	f := newFake(t, nil)
	for _, args := range [][]string{
		{"partner"},
		{"partner", "tenants"},
		{"partner", "tenants", "nope"},
		{"partner", "tenants", "create"},
		{"partner", "tenants", "create", "Acme", "--max-domains", "many"},
		{"partner", "tenants", "update", "t1"},
		{"partner", "tenants", "detach", "t1", "--owner-email", ""},
		{"partner", "keys", "create", "ci", "--scopes", ""},
		{"partner", "keys", "revoke"},
	} {
		if got := run(args...); got.code != ExitUsage {
			t.Errorf("%v: exit %d, want %d", args, got.code, ExitUsage)
		}
	}
	wantEqual(t, f.count(), 0)
	wantEqual(t, ok(t, "partner", "tenants", "detach", "--help"),
		"Usage: envelane partner tenants detach <tenant-id> [--owner-email <email>]\n")
}

func TestPartnerQuotaProblem(t *testing.T) {
	newFake(t, map[string][]reply{"POST /v1/partner/tenants": {{422, `{"title":"Unprocessable","status":422,` +
		`"detail":"The wholesale quota pool is exhausted.","errors":{"quotas.max_domains":["exceeds the wholesale limit of 5"]}}`}}})
	got := run("partner", "tenants", "create", "Acme")
	wantEqual(t, got.code, ExitInvalid)
	if !strings.Contains(got.stderr, "quotas.max_domains: exceeds the wholesale limit of 5") {
		t.Fatalf("stderr %q", got.stderr)
	}
}

func TestAuthWithPartnerKey(t *testing.T) {
	denied := reply{403, `{"title":"Forbidden","detail":"The tenant is not a sub-tenant of this partner."}`}
	listed := reply{200, `{"data":[]}`}

	for _, test := range []struct {
		name    string
		args    []string
		env     string
		replies []reply
		code    int
		tenants []string
	}{
		{"no tenant", nil, "", []reply{listed}, ExitOK, []string{""}},
		{"flag before environment", []string{"--tenant", "t1"}, "t2", []reply{listed}, ExitOK, []string{"t1"}},
		{"environment", nil, "t2", []reply{listed}, ExitOK, []string{"t2"}},
		{"a tenant that is not the partner's", []string{"--tenant", "t9"}, "", []reply{denied, listed}, ExitAuth, []string{"t9", ""}},
		{"a key without the scope to list tenants", []string{"--tenant", "t1"}, "", []reply{denied, denied}, ExitOK, []string{"t1", ""}},
	} {
		for _, command := range []string{"login", "status"} {
			t.Run(command+", "+test.name, func(t *testing.T) {
				f := newFake(t, map[string][]reply{"GET /v1/tenants": append([]reply{}, test.replies...)})
				t.Setenv("ENVELANE_TENANT", test.env)

				got := run(append([]string{"auth", command}, test.args...)...)
				wantEqual(t, got.code, test.code)

				var tenants []string
				for _, r := range f.requests {
					tenants = append(tenants, r.Tenant)
				}
				wantEqual(t, tenants, test.tenants)
			})
		}
	}
}
