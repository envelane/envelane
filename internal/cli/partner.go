package cli

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const quotaUsage = "[--max-domains <n>] [--max-human-inboxes <n>] [--max-agent-inboxes <n>] [--storage-quota-bytes <n>]"

// quotaFlags maps the quota flags to the names of the API.
var quotaFlags = map[string]string{
	"max-domains":         "max_domains",
	"max-human-inboxes":   "max_human_inboxes",
	"max-agent-inboxes":   "max_agent_inboxes",
	"storage-quota-bytes": "max_disk_bytes",
}

type quotas struct {
	MaxDomains      *int64 `json:"max_domains"`
	MaxHumanInboxes *int64 `json:"max_human_inboxes"`
	MaxAgentInboxes *int64 `json:"max_agent_inboxes"`
	MaxDiskBytes    *int64 `json:"max_disk_bytes"`
}

type partnerTenant struct {
	ID            string `json:"id"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	BillingStatus string `json:"billing_status"`
	SuspendedAt   string `json:"partner_suspended_at"`
	Quotas        quotas `json:"quotas"`
}

func number(n *int64) string {
	if n == nil {
		return ""
	}
	return strconv.FormatInt(*n, 10)
}

func partnerTenantTable(w io.Writer, tenants []partnerTenant) error {
	rows := make([][]string, len(tenants))
	for i, t := range tenants {
		status := t.BillingStatus
		if t.SuspendedAt != "" {
			status = "suspended"
		}
		q := t.Quotas
		rows[i] = []string{t.ID, t.Slug, t.Name, status, number(q.MaxDomains),
			number(q.MaxHumanInboxes), number(q.MaxAgentInboxes), number(q.MaxDiskBytes)}
	}
	return table(w, []string{"ID", "SLUG", "NAME", "STATUS", "DOMAINS", "HUMAN", "AGENT", "BYTES"}, rows)
}

// partnerTenantCall sends a request that answers with one sub-tenant.
func (e *env) partnerTenantCall(method, path string, body any) error {
	raw, err := e.call(method, path, nil, body)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		tenant, err := decode[partnerTenant](raw)
		if err != nil {
			return err
		}
		return partnerTenantTable(w, []partnerTenant{tenant})
	})
}

func partnerTenantPath(id string) string { return "/v1/partner/tenants/" + url.PathEscape(id) }

func (e *env) defineQuotaFlags() {
	for name := range quotaFlags {
		e.fs.Int64(name, 0, "")
	}
}

// givenQuotas are the quotas set on the command line, by their API names.
func (e *env) givenQuotas() map[string]any {
	given := map[string]any{}
	e.fs.Visit(func(f *flag.Flag) {
		if name, known := quotaFlags[f.Name]; known {
			given[name] = f.Value.(flag.Getter).Get()
		}
	})
	return given
}

func partnerShow(e *env) error {
	if _, err := e.parse(0, 0); err != nil {
		return err
	}
	raw, err := e.call(http.MethodGet, "/v1/partner", nil, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		p, err := decode[struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Slug   string `json:"slug"`
			Status string `json:"status"`
			Pool   *struct {
				Name string `json:"name"`
			} `json:"dedicated_pool"`
			Quotas struct {
				quotas
				MaxSubTenants *int64 `json:"max_sub_tenants"`
			} `json:"quotas"`
			Usage struct {
				SubTenants    *int64 `json:"sub_tenants"`
				Allocated     quotas `json:"allocated"`
				Domains       *int64 `json:"domains"`
				HumanInboxes  *int64 `json:"human_inboxes"`
				AgentInboxes  *int64 `json:"agent_inboxes"`
				UsedDiskBytes *int64 `json:"used_disk_bytes"`
			} `json:"usage"`
		}](raw)
		if err != nil {
			return err
		}
		pool := "shared"
		if p.Pool != nil {
			pool = p.Pool.Name
		}
		if err := table(w, []string{"ID", "SLUG", "NAME", "STATUS", "OUTBOUND POOL"},
			[][]string{{p.ID, p.Slug, p.Name, p.Status, pool}}); err != nil {
			return err
		}
		fmt.Fprintln(w)
		limit, allocated, used := p.Quotas, p.Usage.Allocated, p.Usage
		return table(w, []string{"QUOTA", "LIMIT", "ALLOCATED", "IN USE"}, [][]string{
			{"sub-tenants", number(limit.MaxSubTenants), number(used.SubTenants), number(used.SubTenants)},
			{"domains", number(limit.MaxDomains), number(allocated.MaxDomains), number(used.Domains)},
			{"human inboxes", number(limit.MaxHumanInboxes), number(allocated.MaxHumanInboxes), number(used.HumanInboxes)},
			{"agent inboxes", number(limit.MaxAgentInboxes), number(allocated.MaxAgentInboxes), number(used.AgentInboxes)},
			{"storage bytes", number(limit.MaxDiskBytes), number(allocated.MaxDiskBytes), number(used.UsedDiskBytes)},
		})
	})
}

func partnerTenantsList(e *env) error {
	limit := e.fs.Int("limit", 25, "")
	cursor := e.fs.String("cursor", "", "")
	if _, err := e.parse(0, 0); err != nil {
		return err
	}
	query := url.Values{"limit": {strconv.Itoa(*limit)}}
	if *cursor != "" {
		query.Set("cursor", *cursor)
	}
	raw, err := e.call(http.MethodGet, "/v1/partner/tenants", query, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		tenants, err := decode[list[partnerTenant]](raw)
		if err != nil {
			return err
		}
		if err := partnerTenantTable(w, tenants.Data); err != nil {
			return err
		}
		e.hintMore("sub-tenants", tenants.Pagination.HasMore, tenants.Pagination.NextCursor)
		return nil
	})
}

func partnerTenantsCreate(e *env) error {
	slug := e.fs.String("slug", "", "")
	e.defineQuotaFlags()
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	body := map[string]any{"name": args[0]}
	if *slug != "" {
		body["slug"] = *slug
	}
	if given := e.givenQuotas(); len(given) > 0 {
		body["quotas"] = given
	}
	return e.partnerTenantCall(http.MethodPost, "/v1/partner/tenants", body)
}

func partnerTenantCommand(method, suffix string) func(*env) error {
	return func(e *env) error {
		args, err := e.parse(1, 1)
		if err != nil {
			return err
		}
		return e.partnerTenantCall(method, partnerTenantPath(args[0])+suffix, nil)
	}
}

func partnerTenantsUpdate(e *env) error {
	name := e.fs.String("name", "", "")
	e.defineQuotaFlags()
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	body := map[string]any{}
	if *name != "" {
		body["name"] = *name
	}
	if given := e.givenQuotas(); len(given) > 0 {
		body["quotas"] = given
	}
	if len(body) == 0 {
		return usagef("provide a new name or at least one quota")
	}
	return e.partnerTenantCall(http.MethodPatch, partnerTenantPath(args[0]), body)
}

func partnerTenantsUsage(e *env) error {
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	raw, err := e.call(http.MethodGet, partnerTenantPath(args[0])+"/usage", nil, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		usage, err := decode[struct {
			UsedDiskBytes   *int64 `json:"used_disk_bytes"`
			MaxDiskBytes    *int64 `json:"max_disk_bytes"`
			HumanInboxes    *int64 `json:"human_inboxes"`
			AgentInboxes    *int64 `json:"agent_inboxes"`
			OutboundSent24h *int64 `json:"outbound_sent_24h"`
		}](raw)
		if err != nil {
			return err
		}
		return table(w, []string{"USED BYTES", "MAX BYTES", "HUMAN", "AGENT", "SENT 24H"}, [][]string{{
			number(usage.UsedDiskBytes), number(usage.MaxDiskBytes), number(usage.HumanInboxes),
			number(usage.AgentInboxes), number(usage.OutboundSent24h),
		}})
	})
}

func partnerTenantsDetach(e *env) error {
	ownerEmail := e.fs.String("owner-email", "", "")
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	body := map[string]any{}
	// Detaching cannot be undone: an empty address, as from an unset shell
	// variable, must not leave the tenant without an owner.
	var ownerGiven bool
	e.fs.Visit(func(f *flag.Flag) { ownerGiven = ownerGiven || f.Name == "owner-email" })
	if ownerGiven {
		if strings.TrimSpace(*ownerEmail) == "" {
			return usagef("--owner-email is empty; leave it out to detach without inviting an owner")
		}
		body["owner_email"] = strings.TrimSpace(*ownerEmail)
	}
	return e.partnerTenantCall(http.MethodPost, partnerTenantPath(args[0])+"/detach", body)
}

func partnerTenantsRemove(e *env) error {
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	raw, err := e.call(http.MethodDelete, partnerTenantPath(args[0]), nil, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "removal of sub-tenant %s queued\n", args[0])
		return err
	})
}

type partnerKey struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Prefix    string   `json:"prefix"`
	Scopes    []string `json:"scopes"`
	ExpiresAt string   `json:"expires_at"`
	RevokedAt string   `json:"revoked_at"`
	Token     string   `json:"token"`
}

func partnerKeyTable(w io.Writer, keys []partnerKey) error {
	rows := make([][]string, len(keys))
	for i, k := range keys {
		rows[i] = []string{k.ID, k.Name, k.Prefix, strings.Join(k.Scopes, ","), k.ExpiresAt, k.RevokedAt}
	}
	return table(w, []string{"ID", "NAME", "PREFIX", "SCOPES", "EXPIRES", "REVOKED"}, rows)
}

func partnerKeysList(e *env) error {
	if _, err := e.parse(0, 0); err != nil {
		return err
	}
	raw, err := e.call(http.MethodGet, "/v1/partner/keys", nil, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		keys, err := decode[list[partnerKey]](raw)
		if err != nil {
			return err
		}
		return partnerKeyTable(w, keys.Data)
	})
}

func partnerKeysCreate(e *env) error {
	scopes := e.fs.String("scopes", "", "")
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	body := map[string]any{"name": args[0]}
	// Without --scopes the key gets all scopes of the calling key, which an
	// empty value must not do.
	var scopesGiven bool
	e.fs.Visit(func(f *flag.Flag) { scopesGiven = scopesGiven || f.Name == "scopes" })
	if scopesGiven {
		wanted := splitList(*scopes)
		if len(wanted) == 0 {
			return usagef("--scopes is empty; leave it out to grant every scope of the calling key")
		}
		body["scopes"] = wanted
	}
	raw, err := e.call(http.MethodPost, "/v1/partner/keys", nil, body)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		key, err := decode[partnerKey](raw)
		if err != nil {
			return err
		}
		if err := partnerKeyTable(w, []partnerKey{key}); err != nil {
			return err
		}
		_, err = fmt.Fprintf(w, "\nAPI key (shown once): %s\n", clean(key.Token))
		return err
	})
}

func partnerKeysRevoke(e *env) error {
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	if _, err := e.call(http.MethodDelete, "/v1/partner/keys/"+url.PathEscape(args[0]), nil, nil); err != nil {
		return err
	}
	return e.outputValue(map[string]string{"revoked": args[0]}, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "revoked API key %s\n", args[0])
		return err
	})
}
