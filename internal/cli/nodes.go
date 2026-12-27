package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
)

// nodePasswordEnv holds the admin password of the mail server that `nodes add`
// links, so that it is neither typed on the command line nor kept in the
// shell history.
const nodePasswordEnv = "ENVELANE_NODE_ADMIN_PASSWORD"

type node struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	BaseURL       string          `json:"base_url"`
	MXHost        string          `json:"mx_host"`
	HealthStatus  string          `json:"health_status"`
	Capabilities  map[string]bool `json:"capabilities"`
	LastCheckedAt *string         `json:"last_checked_at"`
	LastError     *string         `json:"last_error"`
}

// listFlag collects a flag that may be given several times, each time with
// one value or a comma-separated list.
type listFlag []string

func (l *listFlag) String() string {
	if l == nil {
		return ""
	}
	return strings.Join(*l, ",")
}

func (l *listFlag) Set(value string) error {
	*l = append(*l, splitList(value)...)
	return nil
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func orElse(value *string, fallback string) string {
	if value == nil || *value == "" {
		return fallback
	}
	return *value
}

func nodeTable(w io.Writer, nodes []node) error {
	rows := make([][]string, len(nodes))
	for i, n := range nodes {
		rows[i] = []string{n.ID, n.Name, n.BaseURL, n.MXHost, n.HealthStatus}
	}
	return table(w, []string{"ID", "NAME", "URL", "MX HOST", "HEALTH"}, rows)
}

func nodesList(e *env) error {
	if _, err := e.parse(0, 0); err != nil {
		return err
	}
	raw, err := e.call(http.MethodGet, "/v1/nodes", nil, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		nodes, err := decode[list[node]](raw)
		if err != nil {
			return err
		}
		return nodeTable(w, nodes.Data)
	})
}

// nodesAdd links a custom mail server. Its admin password comes from the
// environment or from stdin, never from a flag, and is not printed.
func nodesAdd(e *env) error {
	name := e.fs.String("name", "", "")
	baseURL := e.fs.String("url", "", "")
	mxHost := e.fs.String("mx-host", "", "")
	spfPolicy := e.fs.String("spf-policy", "", "")
	adminUser := e.fs.String("admin-user", "", "")
	passwordStdin := e.fs.Bool("admin-password-stdin", false, "")
	imapHost := e.fs.String("imap-host", "", "")
	smtpHost := e.fs.String("smtp-host", "", "")
	jmapHost := e.fs.String("jmap-host", "", "")
	if _, err := e.parse(0, 0); err != nil {
		return err
	}
	if *name == "" || *baseURL == "" || *mxHost == "" || *spfPolicy == "" || *adminUser == "" {
		return usagef("--name, --url, --mx-host, --spf-policy and --admin-user are required")
	}

	password := os.Getenv(nodePasswordEnv)
	switch {
	case *passwordStdin:
		// A terminal would echo the password as it is typed.
		if terminal(e.io.In) {
			return usagef("--admin-password-stdin needs a pipe or a file, not a terminal; or set %s", nodePasswordEnv)
		}
		line, err := bufio.NewReader(e.io.In).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		// Only the line end is cut: a password may start or end with a space.
		password = strings.TrimRight(line, "\r\n")
		if password == "" {
			return usagef("no admin password on stdin")
		}
	case password == "":
		return usagef("no admin password: set %s or pass --admin-password-stdin", nodePasswordEnv)
	}

	body := map[string]any{
		"name":           *name,
		"base_url":       *baseURL,
		"mx_host":        *mxHost,
		"spf_policy":     *spfPolicy,
		"admin_username": *adminUser,
		"admin_password": password,
	}
	for field, value := range map[string]string{"imap_host": *imapHost, "smtp_host": *smtpHost, "jmap_host": *jmapHost} {
		if value != "" {
			body[field] = value
		}
	}
	raw, err := e.call(http.MethodPost, "/v1/nodes", nil, body)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		created, err := decode[node](raw)
		if err != nil {
			return err
		}
		return nodeTable(w, []node{created})
	})
}

// nodesTest runs the read-only preflight on the remote server and prints the
// refreshed health and the capability matrix.
func nodesTest(e *env) error {
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	raw, err := e.call(http.MethodPost, "/v1/nodes/"+url.PathEscape(args[0])+"/test", nil, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		tested, err := decode[node](raw)
		if err != nil {
			return err
		}
		if err := nodeTable(w, []node{tested}); err != nil {
			return err
		}
		fmt.Fprintf(w, "\nLast checked: %s\n", clean(orElse(tested.LastCheckedAt, "never")))
		fmt.Fprintf(w, "Last error: %s\n\n", clean(orElse(tested.LastError, "none")))

		names := make([]string, 0, len(tested.Capabilities))
		for name := range tested.Capabilities {
			names = append(names, name)
		}
		sort.Strings(names)
		rows := make([][]string, len(names))
		for i, name := range names {
			rows[i] = []string{name, yesNo(tested.Capabilities[name])}
		}
		return table(w, []string{"CAPABILITY", "SUPPORTED"}, rows)
	})
}

// nodesDiscover lists the domains and accounts that exist on the remote
// server, and which of them Envelane already tracks.
func nodesDiscover(e *env) error {
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	raw, err := e.call(http.MethodGet, "/v1/nodes/"+url.PathEscape(args[0])+"/discover", nil, nil)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		found, err := decode[struct {
			Domains []struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Tracked bool   `json:"tracked"`
				DKIM    []struct {
					Selector  string `json:"selector"`
					Algorithm string `json:"algorithm"`
				} `json:"dkim"`
			} `json:"domains"`
			Accounts []struct {
				ID           string  `json:"id"`
				Name         string  `json:"name"`
				DomainID     string  `json:"domain_id"`
				EmailAddress *string `json:"email_address"`
				Tracked      bool    `json:"tracked"`
			} `json:"accounts"`
		}](raw)
		if err != nil {
			return err
		}

		rows := make([][]string, len(found.Domains))
		for i, d := range found.Domains {
			keys := make([]string, len(d.DKIM))
			for j, k := range d.DKIM {
				keys[j] = k.Selector + " (" + k.Algorithm + ")"
			}
			rows[i] = []string{d.ID, d.Name, strings.Join(keys, ", "), yesNo(d.Tracked)}
		}
		fmt.Fprintln(w, "Domains:")
		if err := table(w, []string{"ID", "NAME", "DKIM", "TRACKED"}, rows); err != nil {
			return err
		}

		rows = make([][]string, len(found.Accounts))
		for i, a := range found.Accounts {
			// An account without an address is shown by its login name.
			rows[i] = []string{a.ID, orElse(a.EmailAddress, a.Name), a.DomainID, yesNo(a.Tracked)}
		}
		fmt.Fprintln(w, "\nAccounts:")
		return table(w, []string{"ID", "ADDRESS", "DOMAIN", "TRACKED"}, rows)
	})
}

// nodesAdopt takes a domain, accounts or both of the remote server under
// management. Nothing is changed on the remote server.
func nodesAdopt(e *env) error {
	remoteDomain := e.fs.String("domain", "", "")
	purpose := e.fs.String("purpose", "", "")
	into := e.fs.String("into", "", "")
	inboxType := e.fs.String("inbox-type", "", "")
	var accounts listFlag
	e.fs.Var(&accounts, "account", "")
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	switch {
	case *remoteDomain == "" && len(accounts) == 0:
		return usagef("--domain or --account is required")
	case *remoteDomain != "" && *into != "":
		return usagef("--domain and --into exclude each other: accounts join the domain adopted by --domain")
	case len(accounts) > 0 && *remoteDomain == "" && *into == "":
		return usagef("--account needs --domain or --into to name the domain the accounts join")
	case *purpose != "" && *remoteDomain == "":
		return usagef("--purpose applies to --domain only")
	case *inboxType != "" && len(accounts) == 0:
		return usagef("--inbox-type applies to --account only")
	}
	body := map[string]any{}
	for field, value := range map[string]string{
		"remote_domain_id": *remoteDomain,
		"purpose":          *purpose,
		"domain_id":        *into,
		"inbox_type":       *inboxType,
	} {
		if value != "" {
			body[field] = value
		}
	}
	if len(accounts) > 0 {
		body["remote_account_ids"] = []string(accounts)
	}
	raw, err := e.call(http.MethodPost, "/v1/nodes/"+url.PathEscape(args[0])+"/adopt", nil, body)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		adopted, err := decode[struct {
			Domain  *domain `json:"domain"`
			Inboxes []inbox `json:"inboxes"`
		}](raw)
		if err != nil {
			return err
		}
		if adopted.Domain != nil {
			if err := domainTable(w, []domain{*adopted.Domain}); err != nil {
				return err
			}
		}
		if len(adopted.Inboxes) == 0 {
			return nil
		}
		if adopted.Domain != nil {
			fmt.Fprintln(w)
		}
		return inboxTable(w, adopted.Inboxes)
	})
}

// nodesWebhook prints how the remote server must be set up to report its
// events to Envelane and, with --register, sets it up.
func nodesWebhook(e *env) error {
	register := e.fs.Bool("register", false, "")
	reveal := e.fs.Bool("reveal-secret", false, "")
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	body := map[string]any{"register": *register, "reveal_secret": *reveal}
	raw, err := e.call(http.MethodPost, "/v1/nodes/"+url.PathEscape(args[0])+"/webhook", nil, body)
	if err != nil {
		return err
	}
	return e.output(raw, func(w io.Writer) error {
		hook, err := decode[struct {
			Registered   bool              `json:"registered"`
			URL          string            `json:"url"`
			Events       []string          `json:"events"`
			ServerEvents []string          `json:"server_events"`
			Headers      map[string]string `json:"headers"`
			Secret       string            `json:"secret"`
			Signature    string            `json:"signature"`
		}](raw)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "Registered: %s\n", yesNo(hook.Registered))
		fmt.Fprintf(w, "URL: %s\n", clean(hook.URL))
		names := make([]string, 0, len(hook.Headers))
		for name := range hook.Headers {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			fmt.Fprintf(w, "Header: %s: %s\n", clean(name), clean(hook.Headers[name]))
		}
		fmt.Fprintf(w, "Events: %s\n", clean(strings.Join(hook.Events, ", ")))
		fmt.Fprintf(w, "Server events: %s\n", clean(strings.Join(hook.ServerEvents, ", ")))
		fmt.Fprintf(w, "Secret: %s\n", clean(hook.Secret))
		fmt.Fprintf(w, "Signature: %s\n", clean(hook.Signature))
		return nil
	})
}

// nodesRemove unlinks a node: Envelane forgets it, the remote server keeps
// everything.
func nodesRemove(e *env) error {
	args, err := e.parse(1, 1)
	if err != nil {
		return err
	}
	id := args[0]
	if _, err := e.call(http.MethodDelete, "/v1/nodes/"+url.PathEscape(id), nil, nil); err != nil {
		return err
	}
	return e.outputValue(map[string]string{"deleted": id}, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "unlinked node %s: only Envelane records were removed, the remote mail server was left untouched\n", clean(id))
		return err
	})
}

// terminal reports whether r is an interactive terminal.
func terminal(r io.Reader) bool {
	file, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
