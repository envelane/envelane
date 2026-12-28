// Package cli implements the envelane commands on top of the /v1 REST API.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/envelane/envelane/internal/api"
	"github.com/envelane/envelane/internal/config"
)

// Exit codes.
const (
	ExitOK        = 0
	ExitError     = 1 // network failure, 5xx and anything else
	ExitUsage     = 2 // wrong usage or missing configuration
	ExitAuth      = 3 // 401, 403
	ExitNotFound  = 4 // 404
	ExitRateLimit = 5 // 429
	ExitInvalid   = 6 // 400, 409, 422
)

// IO are the streams of one invocation.
type IO struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
}

type usageError struct{ message string }

func (e *usageError) Error() string { return e.message }

func usagef(format string, args ...any) error {
	return &usageError{fmt.Sprintf(format, args...)}
}

type command struct {
	name  string // groups and verb, e.g. "domains add" or "partner keys list"
	usage string // arguments and flags after the name
	run   func(*env) error
}

func (c command) line() string { return strings.TrimSpace(c.name + " " + c.usage) }

var commands = []command{
	{"auth login", "[--no-browser] [--name <device-label>] [--with-token]", authLogin},
	{"auth status", "", authStatus},
	{"auth logout", "", authLogout},
	{"domains list", "", domainsList},
	{"domains add", "[<name>] [--purpose human_primary|agent_custom|agent_sandbox] [--node <node-id>]", domainsAdd},
	{"domains verify", "<domain-id>", domainsVerify},
	{"domains rm", "<domain-id>", domainsRemove},
	{"nodes list", "", nodesList},
	{"nodes add", "--name <name> --url <https-origin> --mx-host <host> --spf-policy <mechanisms> --admin-user <user> [--admin-password-stdin] [--imap-host <host>] [--smtp-host <host>] [--jmap-host <host>]", nodesAdd},
	{"nodes test", "<node-id>", nodesTest},
	{"nodes discover", "<node-id>", nodesDiscover},
	{"nodes adopt", "<node-id> [--domain <remote-domain-id>] [--purpose human_primary|agent_custom] [--into <domain-id>] [--account <remote-account-id>]... [--inbox-type human|agent]", nodesAdopt},
	{"nodes webhook", "<node-id> [--register] [--reveal-secret]", nodesWebhook},
	{"nodes rm", "<node-id>", nodesRemove},
	{"inboxes list", "[--type human|agent] [--limit <n>] [--cursor <cursor>]", inboxesList},
	{"inboxes create", "<local-part> --domain <domain-id> [--type agent|human] [--name <display-name>]", inboxesCreate},
	{"inboxes update", "<inbox-id> [--name <display-name>] [--aliases <local-part,...>] [--quota-bytes <n>] [--send-policy <json>]\n    --send-policy replaces the entire policy. Omitted fields revert to defaults.", inboxesUpdate},
	{"inboxes suspend", "<inbox-id> --reason <text> [--scope outbound_only|full_lockout]", inboxesSuspend},
	{"inboxes resume", "<inbox-id>", inboxesResume},
	{"approvals list", "[--status pending|delivering|approved|rejected]", approvalsList},
	{"approvals approve", "<approval-id>", approvalsApprove},
	{"approvals reject", "<approval-id>", approvalsReject},
	{"mail list", "<inbox-id> [--unread] [--query <text>] [--limit <n>] [--cursor <cursor>]", mailList},
	{"mail send", "<inbox-id> --to <addr,...> --subject <text> --body <text> [--cc <addr,...>]", mailSend},
	{"webhooks list", "", webhooksList},
	{"webhooks add", "<url> --events <type,...> [--inbox <inbox-id>]", webhooksAdd},
	{"webhooks rm", "<webhook-id>", webhooksRemove},
	{"events tail", "<inbox-id>|--inbox <inbox-id> [--types <type,...>]", eventsTail},
	{"mcp export", "[--client claude|codex|http]", mcpExport},
	{"partner show", "", partnerShow},
	{"partner tenants list", "[--limit <n>] [--cursor <cursor>]", partnerTenantsList},
	{"partner tenants create", "<name> [--slug <slug>] " + quotaUsage, partnerTenantsCreate},
	{"partner tenants show", "<tenant-id>", partnerTenantCommand(http.MethodGet, "")},
	{"partner tenants update", "<tenant-id> [--name <name>] " + quotaUsage, partnerTenantsUpdate},
	{"partner tenants usage", "<tenant-id>", partnerTenantsUsage},
	{"partner tenants suspend", "<tenant-id>", partnerTenantCommand(http.MethodPost, "/suspend")},
	{"partner tenants resume", "<tenant-id>", partnerTenantCommand(http.MethodPost, "/resume")},
	{"partner tenants detach", "<tenant-id> [--owner-email <email>]", partnerTenantsDetach},
	{"partner tenants rm", "<tenant-id>", partnerTenantsRemove},
	{"partner keys list", "", partnerKeysList},
	{"partner keys create", "<name> [--scopes <scope,...>]", partnerKeysCreate},
	{"partner keys revoke", "<key-id>", partnerKeysRevoke},
}

// env is the state of one invocation: its streams, the global flags and the
// flag set of the command that runs.
type env struct {
	ctx    context.Context
	io     IO
	fs     *flag.FlagSet
	args   []string
	json   bool
	apiKey string
	apiURL string
	tenant string
}

// Release builds set these strings with -ldflags -X.
var (
	version = "dev"
	commit  = "dev"
	date    = "dev"
)

func (e *env) printVersion(build *debug.BuildInfo) error {
	v, revision, timestamp := version, commit, date
	if v == "dev" && build != nil {
		if build.Main.Version != "" && build.Main.Version != "(devel)" {
			v = build.Main.Version
		}
		for _, setting := range build.Settings {
			switch setting.Key {
			case "vcs.revision":
				revision = setting.Value
			case "vcs.time":
				timestamp = setting.Value
			}
		}
	}
	info := map[string]string{"version": v, "commit": revision, "date": timestamp}
	return e.outputValue(info, func(w io.Writer) error {
		var details []string
		if revision != "" && revision != "dev" {
			details = append(details, "commit "+revision)
		}
		if timestamp != "" && timestamp != "dev" {
			details = append(details, "date "+timestamp)
		}
		if len(details) > 0 {
			v += " (" + strings.Join(details, ", ") + ")"
		}
		_, err := fmt.Fprintln(w, "envelane", v)
		return err
	})
}

// Run executes the command line and returns the exit code.
func Run(ctx context.Context, args []string, streams IO) int {
	e := &env{ctx: ctx, io: streams}

	// Global flags may stand before the group, between group and verb and,
	// with the command's own flags, anywhere after the verb.
	root := e.flagSet("envelane")
	showVersion := root.Bool("version", false, "")
	root.BoolVar(showVersion, "v", false, "")
	words, rest, err := e.take(root, args, 2)
	if errors.Is(err, flag.ErrHelp) {
		usage(streams.Out)
		return ExitOK
	}
	if err != nil {
		return e.fail(err)
	}
	// A "--" before the command is complete: the next words are still its name.
	for len(words) < 2 && len(rest) > 1 && rest[0] == "--" {
		words = append(words, rest[1])
		rest = append([]string{"--"}, rest[2:]...)
	}
	if *showVersion || (len(words) > 0 && words[0] == "version") {
		if len(words) > 1 || (*showVersion && len(words) != 0) || len(rest) > 1 {
			return e.fail(usagef("Usage: envelane version [--json]"))
		}
		build, _ := debug.ReadBuildInfo()
		return e.fail(e.printVersion(build))
	}
	if len(words) == 0 || words[0] == "help" {
		usage(streams.Out)
		return ExitOK
	}

	name := strings.Join(words, " ")
	if name == "partner tenants" || name == "partner keys" {
		verb, after, err := e.take(root, rest, 1)
		if errors.Is(err, flag.ErrHelp) {
			usage(streams.Out)
			return ExitOK
		}
		if err != nil {
			return e.fail(err)
		}
		if len(verb) == 0 && len(after) > 1 {
			verb, after = after[1:2], append([]string{"--"}, after[2:]...)
		}
		name, rest = strings.Join(append(words, verb...), " "), after
	}
	for _, cmd := range commands {
		if cmd.name != name {
			continue
		}
		e.fs = e.flagSet(cmd.name)
		e.args = rest
		err := cmd.run(e)
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(streams.Out, "Usage: envelane %s\n", cmd.line())
			return ExitOK
		}
		var wrong *usageError
		if errors.As(err, &wrong) {
			err = usagef("%s\nUsage: envelane %s", wrong.message, cmd.line())
		}
		return e.fail(err)
	}
	return e.fail(usagef("unknown command %q; run `envelane help`", name))
}

func (e *env) flagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	fs.StringVar(&e.apiKey, "api-key", e.apiKey, "")
	fs.StringVar(&e.apiURL, "api-url", e.apiURL, "")
	fs.BoolVar(&e.json, "json", e.json, "")
	// An empty --tenant, as from an unset shell variable, must not fall back to
	// the tenant in the environment.
	fs.Func("tenant", "", func(id string) error {
		if strings.TrimSpace(id) == "" {
			return errors.New("name a tenant or leave --tenant out")
		}
		e.tenant = strings.TrimSpace(id)
		return nil
	})
	return fs
}

// take sets the flags of fs found in args and returns the words between them.
// It stops at "--" and, when limit is not 0, after limit words: what follows
// is returned as rest.
//
// A flag is handed to fs as "--name=value" built here, never as typed, and an
// unknown flag is reported by its name alone: no error repeats a flag value,
// which may be the API key.
func (e *env) take(fs *flag.FlagSet, args []string, limit int) (words, rest []string, err error) {
	var flags []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" || (limit != 0 && len(words) == limit) {
			rest = args[i:]
			break
		}
		if len(arg) < 2 || arg[0] != '-' {
			words = append(words, arg)
			continue
		}
		name, value, valued := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if name == "h" || name == "help" {
			return nil, nil, flag.ErrHelp
		}
		known := fs.Lookup(name)
		if known == nil {
			return nil, nil, usagef("unknown flag --%s", clean(name))
		}
		boolean, _ := known.Value.(interface{ IsBoolFlag() bool })
		switch {
		case valued:
			flags = append(flags, "--"+name+"="+value)
		case boolean != nil && boolean.IsBoolFlag():
			flags = append(flags, "--"+name)
		case i+1 < len(args):
			i++
			flags = append(flags, "--"+name+"="+args[i])
		default:
			return nil, nil, usagef("flag --%s needs a value", name)
		}
	}
	if err := fs.Parse(flags); err != nil {
		return nil, nil, usagef("%v", err)
	}
	return words, rest, nil
}

// parse sets the command's flags, which may stand before, between and after
// its positional arguments, and returns the positional arguments. Everything
// after "--" is positional.
func (e *env) parse(least, most int) ([]string, error) {
	positional, rest, err := e.take(e.fs, e.args, 0)
	if err != nil {
		return nil, err
	}
	if len(rest) > 0 {
		positional = append(positional, rest[1:]...)
	}
	if len(positional) < least || len(positional) > most {
		return nil, usagef("wrong number of arguments")
	}
	return positional, nil
}

// client is the API client with the resolved API key and URL.
func (e *env) client() (*api.Client, error) {
	settings, err := config.Resolve(e.apiKey, e.apiURL)
	if err != nil {
		return nil, err
	}
	if settings.APIKey == "" {
		return nil, usagef("no API key: run `envelane auth login` or set ENVELANE_API_KEY")
	}
	return &api.Client{BaseURL: settings.APIURL, APIKey: settings.APIKey, Tenant: e.tenantID()}, nil
}

// tenantID is the sub-tenant a partner API key acts in, from --tenant or
// ENVELANE_TENANT.
func (e *env) tenantID() string {
	if e.tenant != "" {
		return e.tenant
	}
	return strings.TrimSpace(os.Getenv("ENVELANE_TENANT"))
}

// fail reports err on stderr and returns its exit code.
func (e *env) fail(err error) int {
	if err == nil {
		return ExitOK
	}
	var wrong *usageError
	if errors.As(err, &wrong) {
		fmt.Fprintf(e.io.Err, "envelane: %s\n", wrong.message)
		return ExitUsage
	}
	fmt.Fprintf(e.io.Err, "envelane: %s\n", clean(err.Error()))

	var p *api.Problem
	if !errors.As(err, &p) {
		return ExitError
	}

	fields := make([]string, 0, len(p.Errors))
	for field := range p.Errors {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	for _, field := range fields {
		fmt.Fprintf(e.io.Err, "  %s: %s\n", clean(field), clean(strings.Join(p.Errors[field], "; ")))
	}

	switch p.Status {
	case 401, 403:
		return ExitAuth
	case 404:
		return ExitNotFound
	case 429:
		return ExitRateLimit
	case 400, 409, 422:
		return ExitInvalid
	default:
		return ExitError
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, "Usage: envelane [--api-key <key>] [--api-url <url>] [--tenant <tenant-id>] [--json] <command>\n\n"+
		"Get started with `envelane auth login`, then check your key with `envelane auth status`.\n"+
		"Run `envelane <command> --help` for command details.\n\nCommands:\n  version (aliases --version, -v)\n")
	for _, cmd := range commands {
		fmt.Fprintf(w, "  %s\n", cmd.line())
	}
	fmt.Fprint(w, "\nThe API key comes from --api-key, ENVELANE_API_KEY or `envelane auth login`.\n"+
		"With a partner API key, --tenant or ENVELANE_TENANT names the sub-tenant to work in.\n")
}
