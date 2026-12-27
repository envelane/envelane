package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/envelane/envelane/internal/api"
	"github.com/envelane/envelane/internal/config"
)

type rawJSON = json.RawMessage

// Auth

// verify asks the API whether it knows the key. Only two answers say yes: a
// 200, and the 403 problem document of a key that lacks the scope of the
// probe. Everything else, a 403 page of some proxy included, is an error, and
// so is a tenant the key works without but not with.
func verify(e *env, settings config.Settings) error {
	tenant := e.tenantID()
	err := probe(e, settings, tenant)
	if !forbidden(err) || (tenant != "" && probe(e, settings, "") == nil) {
		return err
	}
	return nil
}

func probe(e *env, settings config.Settings, tenant string) error {
	client := &api.Client{BaseURL: settings.APIURL, APIKey: settings.APIKey, Tenant: tenant}
	_, err := client.Do(e.ctx, http.MethodGet, "/v1/tenants", nil, nil)
	return err
}

func forbidden(err error) bool {
	var p *api.Problem
	return errors.As(err, &p) && p.Status == http.StatusForbidden && p.Document
}

// authLogin stores the API key from --api-key, ENVELANE_API_KEY or a line on
// stdin, after the API accepted it, together with the API URL that accepted
// it: later commands send the key to that host and no other.
func authLogin(e *env) error {
	if _, err := e.parse(0, 0); err != nil {
		return err
	}
	key := e.apiKey
	if key == "" {
		key = os.Getenv("ENVELANE_API_KEY")
	}
	if key == "" {
		fmt.Fprint(e.io.Err, "API key: ")
		line, err := bufio.NewReader(e.io.In).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		key = strings.TrimSpace(line)
	}
	if key == "" {
		return usagef("no API key given")
	}
	settings, err := config.Resolve(key, e.apiURL)
	if err != nil {
		return err
	}
	if err := verify(e, settings); err != nil {
		return err
	}
	if err := config.Save(config.File{APIKey: key, APIURL: settings.APIURL}); err != nil {
		return err
	}
	path, _ := config.Path()
	return e.outputValue(map[string]string{"config": path, "api_url": settings.APIURL}, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "Logged in to %s; key saved to %s\n", settings.APIURL, path)
		return err
	})
}

func authStatus(e *env) error {
	if _, err := e.parse(0, 0); err != nil {
		return err
	}
	settings, err := config.Resolve(e.apiKey, e.apiURL)
	if err != nil {
		return err
	}
	if settings.APIKey == "" {
		return usagef("not logged in to %s: run `envelane auth login` or set ENVELANE_API_KEY", settings.APIURL)
	}
	if err := verify(e, settings); err != nil {
		return err
	}
	status := map[string]any{"api_url": settings.APIURL, "key_source": settings.KeySource, "authenticated": true}
	return e.outputValue(status, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "Logged in to %s with the API key from %s\n", settings.APIURL, settings.KeySource)
		return err
	})
}

func authLogout(e *env) error {
	if _, err := e.parse(0, 0); err != nil {
		return err
	}
	if err := config.Remove(); err != nil {
		return err
	}
	path, _ := config.Path()
	return e.outputValue(map[string]string{"removed": path}, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "Removed %s\n", path)
		return err
	})
}

// Events

// eventsTail prints the events of an inbox until the stream ends or the
// process is interrupted.
func eventsTail(e *env) error {
	inboxID := e.fs.String("inbox", "", "")
	types := e.fs.String("types", "", "")
	args, err := e.parse(0, 1)
	if err != nil {
		return err
	}
	if len(args) == 1 {
		*inboxID = args[0]
	}
	if *inboxID == "" {
		return usagef("an inbox id is required")
	}
	client, err := e.client()
	if err != nil {
		return err
	}
	query := url.Values{}
	if *types != "" {
		query.Set("types", *types)
	}

	err = client.Stream(e.ctx, "/v1/inboxes/"+url.PathEscape(*inboxID)+"/events", query, func(event api.Event) error {
		if e.json {
			_, err := fmt.Fprintf(e.io.Out, "%s\n", event.Data)
			return err
		}
		fields, err := decode[struct {
			OccurredAt string  `json:"occurred_at"`
			Data       rawJSON `json:"data"`
		}](event.Data)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(e.io.Out, "%s  %s  %s\n", clean(fields.OccurredAt), clean(event.Type), fields.Data)
		return err
	})
	if e.ctx.Err() != nil {
		return nil // interrupted: a clean end
	}
	return err
}

// MCP

// mcpExport prints the MCP client configuration the Developers page of the
// app shows. The key is referenced as ENVELANE_API_KEY, never written out.
func mcpExport(e *env) error {
	client := e.fs.String("client", "claude", "")
	if _, err := e.parse(0, 0); err != nil {
		return err
	}
	settings, err := config.Resolve(e.apiKey, e.apiURL)
	if err != nil {
		return err
	}
	// Credentials in the API URL do not belong in a config that is shared.
	base, err := url.Parse(settings.APIURL)
	if err != nil {
		return usagef("the API URL is not a URL")
	}
	base.User = nil
	endpoint := strings.TrimRight(base.String(), "/") + "/v1/mcp"

	tenant := e.tenantID()
	var value any
	switch *client {
	case "claude":
		args := []string{"-y", "mcp-remote", endpoint, "--header", "Authorization:Bearer ${ENVELANE_API_KEY}"}
		if tenant != "" {
			args = append(args, "--header", "X-Envelane-Tenant:"+tenant)
		}
		value = map[string]any{"mcpServers": map[string]any{"envelane": map[string]any{
			"command": "npx",
			"args":    args,
		}}}
	case "http":
		headers := map[string]string{"Authorization": "Bearer ${ENVELANE_API_KEY}"}
		if tenant != "" {
			headers["X-Envelane-Tenant"] = tenant
		}
		value = map[string]any{"type": "streamable-http", "url": endpoint, "headers": headers}
	case "codex":
		toml := fmt.Sprintf("[mcp_servers.envelane]\nurl = %q\nbearer_token_env_var = \"ENVELANE_API_KEY\"\n", endpoint)
		if tenant != "" {
			toml += fmt.Sprintf("http_headers = { \"X-Envelane-Tenant\" = %q }\n", tenant)
		}
		// The config is TOML: with --json it is wrapped, so that stdout is JSON.
		wrapped := map[string]string{"client": "codex", "format": "toml", "url": endpoint, "config": toml}
		return e.outputValue(wrapped, func(w io.Writer) error {
			_, err := io.WriteString(w, toml)
			return err
		})
	default:
		return usagef("unknown client %q", *client)
	}
	encoder := json.NewEncoder(e.io.Out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
