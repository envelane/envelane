package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type list[T any] struct {
	Data       []T `json:"data"`
	Pagination struct {
		NextCursor string `json:"next_cursor"`
		HasMore    bool   `json:"has_more"`
	} `json:"pagination"`
}

// call sends a request with the resolved credentials.
func (e *env) call(method, path string, query url.Values, body any) ([]byte, error) {
	client, err := e.client()
	if err != nil {
		return nil, err
	}
	return client.Do(e.ctx, method, path, query, body)
}

// hintMore tells on stderr how to read the next page of a table.
func (e *env) hintMore(kind string, more bool, cursor string) {
	if more {
		fmt.Fprintf(e.io.Err, "more %s: --cursor %s\n", kind, clean(cursor))
	}
}

// remove deletes the resource at path and confirms it.
func (e *env) remove(kind, path, id string) error {
	if _, err := e.call(http.MethodDelete, path+"/"+url.PathEscape(id), nil, nil); err != nil {
		return err
	}
	return e.outputValue(map[string]string{"deleted": id}, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "deleted %s %s\n", kind, id)
		return err
	})
}

// Domains

type dnsRecord struct {
	Kind       string `json:"kind"`
	RecordType string `json:"record_type"`
	Host       string `json:"host"`
	Priority   *int   `json:"priority"`
	Value      string `json:"value"`
	Status     string `json:"status"`
}

type domain struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Purpose    string      `json:"purpose"`
	Status     string      `json:"status"`
	DNSRecords []dnsRecord `json:"dns_records"`
}

func domainTable(w io.Writer, domains []domain) error {
	rows := make([][]string, len(domains))
	for i, d := range domains {
		rows[i] = []string{d.ID, d.Name, d.Purpose, d.Status}
	}
	return table(w, []string{"ID", "NAME", "PURPOSE", "STATUS"}, rows)
}

func domainsList(e *env) error {
	if _, err := e.parse(0, 0); err != nil {
		return err
	}
	raw, err := e.call(http.MethodGet, "/v1/domains", nil, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		domains, err := decode[list[domain]](raw)
		if err != nil {
			return err
		}
		return domainTable(w, domains.Data)
	})
}

func domainsAdd(e *env) error {
	purpose := e.fs.String("purpose", "human_primary", "")
	nodeID := e.fs.String("node", "", "")
	args, err := e.parse(0, 1)
	if err != nil {
		return err
	}
	body := map[string]any{"purpose": *purpose}
	if len(args) == 1 {
		body["name"] = args[0]
	}
	// An --node that was given but is empty, as from an unset shell variable,
	// must not turn into a domain on the Envelane platform.
	var nodeGiven bool
	e.fs.Visit(func(f *flag.Flag) { nodeGiven = nodeGiven || f.Name == "node" })
	if nodeGiven {
		if strings.TrimSpace(*nodeID) == "" {
			return usagef("--node is empty; leave it out to add the domain to the Envelane platform")
		}
		body["mail_node_id"] = strings.TrimSpace(*nodeID)
	}
	raw, err := e.call(http.MethodPost, "/v1/domains", nil, body)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		created, err := decode[domain](raw)
		if err != nil {
			return err
		}
		if err := domainTable(w, []domain{created}); err != nil {
			return err
		}
		rows := make([][]string, len(created.DNSRecords))
		for i, r := range created.DNSRecords {
			priority := ""
			if r.Priority != nil {
				priority = strconv.Itoa(*r.Priority)
			}
			rows[i] = []string{r.Kind, r.RecordType, r.Host, priority, r.Value, r.Status}
		}
		fmt.Fprintln(w, "\nDNS records to publish:")
		return table(w, []string{"KIND", "TYPE", "HOST", "PRIORITY", "VALUE", "STATUS"}, rows)
	})
}

func domainsVerify(e *env) error {
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	raw, err := e.call(http.MethodPost, "/v1/domains/"+url.PathEscape(args[0])+"/verify", nil, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		operation, err := decode[struct {
			OperationID string `json:"operation_id"`
			Status      string `json:"status"`
		}](raw)
		if err != nil {
			return err
		}
		return table(w, []string{"OPERATION", "STATUS"}, [][]string{{operation.OperationID, operation.Status}})
	})
}

func domainsRemove(e *env) error {
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	return e.remove("domain", "/v1/domains", args[0])
}

// Inboxes

type inbox struct {
	ID              string `json:"id"`
	EmailAddress    string `json:"email_address"`
	InboxType       string `json:"inbox_type"`
	Status          string `json:"status"`
	InitialPassword string `json:"initial_password"`
	SendPolicy      struct {
		Mode string `json:"mode"`
	} `json:"send_policy"`
}

func inboxTable(w io.Writer, inboxes []inbox) error {
	rows := make([][]string, len(inboxes))
	for i, b := range inboxes {
		rows[i] = []string{b.ID, b.EmailAddress, b.InboxType, b.Status, b.SendPolicy.Mode}
	}
	return table(w, []string{"ID", "ADDRESS", "TYPE", "STATUS", "SEND MODE"}, rows)
}

// outputInbox prints the inbox an action returned.
func (e *env) outputInbox(raw []byte) error {
	return e.output(raw, func(w io.Writer) error {
		b, err := decode[inbox](raw)
		if err != nil {
			return err
		}
		if err := inboxTable(w, []inbox{b}); err != nil {
			return err
		}
		if b.InitialPassword != "" {
			fmt.Fprintf(w, "\nInitial password (shown once): %s\n", clean(b.InitialPassword))
		}
		return nil
	})
}

func inboxesList(e *env) error {
	inboxType := e.fs.String("type", "", "")
	limit := e.fs.Int("limit", 25, "")
	cursor := e.fs.String("cursor", "", "")
	if _, err := e.parse(0, 0); err != nil {
		return err
	}
	query := url.Values{"limit": {strconv.Itoa(*limit)}}
	if *inboxType != "" {
		query.Set("inbox_type", *inboxType)
	}
	if *cursor != "" {
		query.Set("cursor", *cursor)
	}
	raw, err := e.call(http.MethodGet, "/v1/inboxes", query, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		inboxes, err := decode[list[inbox]](raw)
		if err != nil {
			return err
		}
		if err := inboxTable(w, inboxes.Data); err != nil {
			return err
		}
		e.hintMore("inboxes", inboxes.Pagination.HasMore, inboxes.Pagination.NextCursor)
		return nil
	})
}

func inboxesCreate(e *env) error {
	domainID := e.fs.String("domain", "", "")
	inboxType := e.fs.String("type", "agent", "")
	name := e.fs.String("name", "", "")
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	if *domainID == "" {
		return usagef("--domain is required")
	}
	body := map[string]any{"domain_id": *domainID, "local_part": args[0], "inbox_type": *inboxType}
	if *name != "" {
		body["display_name"] = *name
	}
	raw, err := e.call(http.MethodPost, "/v1/inboxes", nil, body)
	if err != nil {
		return err
	}
	return e.outputInbox(raw)
}

func inboxesUpdate(e *env) error {
	name := e.fs.String("name", "", "")
	aliases := e.fs.String("aliases", "", "")
	quota := e.fs.String("quota-bytes", "", "")
	policy := e.fs.String("send-policy", "", "")
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}

	// Explicit empty values clear fields. Omitted flags leave them unchanged.
	given := map[string]bool{}
	e.fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	body := map[string]any{}
	if given["name"] {
		body["display_name"] = *name
	}
	if given["aliases"] {
		body["aliases"] = append([]string{}, splitList(*aliases)...)
	}
	if given["quota-bytes"] {
		bytes, err := strconv.ParseInt(*quota, 10, 64)
		if err != nil || bytes < 0 {
			return usagef("--quota-bytes must be a non-negative integer")
		}
		body["quota_bytes"] = bytes
	}
	if given["send-policy"] {
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(*policy), &fields) != nil || fields == nil {
			return usagef("--send-policy must be a JSON object")
		}
		body["send_policy"] = fields
	}
	if len(body) == 0 {
		return usagef("provide at least one inbox change")
	}
	raw, err := e.call(http.MethodPatch, "/v1/inboxes/"+url.PathEscape(args[0]), nil, body)
	if err != nil {
		return err
	}
	return e.outputInbox(raw)
}

func inboxesSuspend(e *env) error {
	reason := e.fs.String("reason", "", "")
	scope := e.fs.String("scope", "outbound_only", "")
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	if *reason == "" {
		return usagef("--reason is required")
	}
	body := map[string]any{"scope": *scope, "reason": *reason}
	raw, err := e.call(http.MethodPost, "/v1/inboxes/"+url.PathEscape(args[0])+"/suspend", nil, body)
	if err != nil {
		return err
	}
	return e.outputInbox(raw)
}

func inboxesResume(e *env) error {
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	raw, err := e.call(http.MethodPost, "/v1/inboxes/"+url.PathEscape(args[0])+"/resume", nil, nil)
	if err != nil {
		return err
	}
	return e.outputInbox(raw)
}

// Approvals

type approval struct {
	ID      string `json:"id"`
	InboxID string `json:"inbox_id"`
	Status  string `json:"status"`
	Message struct {
		To      []string `json:"to"`
		CC      []string `json:"cc"`
		Subject string   `json:"subject"`
	} `json:"message"`
	CreatedAt string `json:"created_at"`
}

func approvalTable(w io.Writer, approvals []approval) error {
	rows := make([][]string, len(approvals))
	for i, a := range approvals {
		// A cc recipient can be the one whose domain needs the approval.
		to := strings.Join(a.Message.To, ", ")
		if len(a.Message.CC) > 0 {
			to += " (cc: " + strings.Join(a.Message.CC, ", ") + ")"
		}
		rows[i] = []string{a.ID, a.Status, a.InboxID, to, a.Message.Subject, a.CreatedAt}
	}
	return table(w, []string{"ID", "STATUS", "INBOX", "TO", "SUBJECT", "CREATED"}, rows)
}

func approvalsList(e *env) error {
	status := e.fs.String("status", "", "")
	if _, err := e.parse(0, 0); err != nil {
		return err
	}
	query := url.Values{}
	if *status != "" {
		query.Set("status", *status)
	}
	raw, err := e.call(http.MethodGet, "/v1/approvals", query, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		approvals, err := decode[list[approval]](raw)
		if err != nil {
			return err
		}
		return approvalTable(w, approvals.Data)
	})
}

func approvalsApprove(e *env) error { return e.decide("approve") }
func approvalsReject(e *env) error  { return e.decide("reject") }

func (e *env) decide(action string) error {
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	raw, err := e.call(http.MethodPost, "/v1/approvals/"+url.PathEscape(args[0])+"/"+action, nil, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		decided, err := decode[approval](raw)
		if err != nil {
			return err
		}
		return approvalTable(w, []approval{decided})
	})
}

// Mail

type message struct {
	ID         string `json:"id"`
	From       string `json:"from"`
	Subject    string `json:"subject"`
	ReceivedAt string `json:"received_at"`
	IsUnread   bool   `json:"is_unread"`
}

func mailList(e *env) error {
	unread := e.fs.Bool("unread", false, "")
	limit := e.fs.Int("limit", 25, "")
	cursor := e.fs.String("cursor", "", "")
	search := e.fs.String("query", "", "")
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	query := url.Values{"limit": {strconv.Itoa(*limit)}}
	if *unread {
		query.Set("unread_only", "true")
	}
	if *search != "" {
		query.Set("query", *search)
	}
	if *cursor != "" {
		query.Set("cursor", *cursor)
	}
	raw, err := e.call(http.MethodGet, "/v1/inboxes/"+url.PathEscape(args[0])+"/messages", query, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		messages, err := decode[list[message]](raw)
		if err != nil {
			return err
		}
		rows := make([][]string, len(messages.Data))
		for i, m := range messages.Data {
			rows[i] = []string{m.ID, m.From, m.Subject, m.ReceivedAt, strconv.FormatBool(m.IsUnread)}
		}
		if err := table(w, []string{"ID", "FROM", "SUBJECT", "RECEIVED", "UNREAD"}, rows); err != nil {
			return err
		}
		e.hintMore("messages", messages.Pagination.HasMore, messages.Pagination.NextCursor)
		return nil
	})
}

func mailSend(e *env) error {
	to := e.fs.String("to", "", "")
	cc := e.fs.String("cc", "", "")
	subject := e.fs.String("subject", "", "")
	text := e.fs.String("body", "", "")
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	if *to == "" || *subject == "" || *text == "" {
		return usagef("--to, --subject and --body are required")
	}
	body := map[string]any{"to": splitList(*to), "subject": *subject, "body_text": *text}
	if *cc != "" {
		body["cc"] = splitList(*cc)
	}
	raw, err := e.call(http.MethodPost, "/v1/inboxes/"+url.PathEscape(args[0])+"/messages", nil, body)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		sent, err := decode[struct {
			SubmissionID string `json:"submission_id"`
			Status       string `json:"status"`
		}](raw)
		if err != nil {
			return err
		}
		return table(w, []string{"SUBMISSION", "STATUS"}, [][]string{{sent.SubmissionID, sent.Status}})
	})
}

// Webhooks

type webhook struct {
	ID            string   `json:"id"`
	URL           string   `json:"url"`
	Events        []string `json:"events"`
	Enabled       bool     `json:"enabled"`
	SigningSecret string   `json:"signing_secret"`
}

func webhookTable(w io.Writer, webhooks []webhook) error {
	rows := make([][]string, len(webhooks))
	for i, h := range webhooks {
		rows[i] = []string{h.ID, h.URL, strings.Join(h.Events, ","), strconv.FormatBool(h.Enabled)}
	}
	return table(w, []string{"ID", "URL", "EVENTS", "ENABLED"}, rows)
}

func webhooksList(e *env) error {
	if _, err := e.parse(0, 0); err != nil {
		return err
	}
	raw, err := e.call(http.MethodGet, "/v1/webhooks", nil, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		webhooks, err := decode[list[webhook]](raw)
		if err != nil {
			return err
		}
		return webhookTable(w, webhooks.Data)
	})
}

func webhooksAdd(e *env) error {
	events := e.fs.String("events", "", "")
	inboxID := e.fs.String("inbox", "", "")
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	if *events == "" {
		return usagef("--events is required")
	}
	body := map[string]any{"url": args[0], "events": splitList(*events)}
	// An --inbox that was given but is empty, as from an unset shell variable,
	// must not turn into a subscription for the whole tenant.
	var inboxGiven bool
	e.fs.Visit(func(f *flag.Flag) { inboxGiven = inboxGiven || f.Name == "inbox" })
	if inboxGiven {
		if strings.TrimSpace(*inboxID) == "" {
			return usagef("--inbox is empty; leave it out to subscribe to all inboxes")
		}
		body["inbox_id"] = strings.TrimSpace(*inboxID)
	}
	raw, err := e.call(http.MethodPost, "/v1/webhooks", nil, body)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		created, err := decode[webhook](raw)
		if err != nil {
			return err
		}
		if err := webhookTable(w, []webhook{created}); err != nil {
			return err
		}
		fmt.Fprintf(w, "\nSigning secret (shown once): %s\n", clean(created.SigningSecret))
		return nil
	})
}

func webhooksRemove(e *env) error {
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	return e.remove("webhook", "/v1/webhooks", args[0])
}
