# envelane CLI

A thin client for the Envelane `/v1` REST API. Go standard library only.

## Installation

**Prebuilt binary (macOS & Linux, no Go required)**

```sh
curl -fsSL https://raw.githubusercontent.com/envelane/envelane/main/install.sh | sh
```

The installer verifies the [release](https://github.com/envelane/envelane/releases) against `SHA256SUMS` and installs `~/.local/bin/envelane`. Set `ENVELANE_INSTALL_DIR` to choose another directory. Run the printed `export PATH` command if prompted.

**From source with Go 1.24+**

```sh
GOBIN="$HOME/.local/bin" go install github.com/envelane/envelane/cmd/envelane@latest
export PATH="$HOME/.local/bin:$PATH"
```

Run `envelane --version` to check the installation. To keep the PATH change in new terminals, add the export line to your shell profile.

## Build and test

Run these commands from the CLI root (the directory containing `go.mod`).

```sh
go build -o envelane ./cmd/envelane   # ./envelane is gitignored
go vet ./... && go test -race ./...
```

## Version and release builds

`envelane version`, `envelane --version` and `envelane -v` work without credentials.
Add `--json` to print `version`, `commit` and `date`. Builds without release flags
use the module version and Git metadata embedded by Go when available.

From the CLI root, build `linux-arm64`, `linux-amd64`, `darwin-arm64` and
`darwin-amd64` binaries with CGO disabled and check their SHA-256 hashes.

```sh
VERSION=v0.2.3 ./scripts/build-release.sh
(cd dist && sha256sum -c SHA256SUMS)
```

On macOS use `shasum -a 256 -c SHA256SUMS`. Set `DIST_DIR` to change the
output directory (relative to the directory containing `go.mod`). Files are named
`envelane-<os>-<arch>`.

The script injects `VERSION` (default `dev`), the Git commit hash and its
committer date via Go linker flags. Without Git metadata, the hash and date
default to `dev`. For identical binaries, use the same clean checkout, Go
toolchain, build environment and version. The build strips local paths and
uses no wall-clock timestamp.

## Credentials

| Setting | Order of precedence |
|---------|---------------------|
| API key | `--api-key`, `ENVELANE_API_KEY`, config file |
| API URL | `--api-url`, `ENVELANE_API_URL`, config file, `https://api.envelane.dev` |

The global `--tenant <tenant-id>` flag, or `ENVELANE_TENANT`, names the
sub-tenant a partner API key works in. See [Partners](#partners).

The config file is `$XDG_CONFIG_HOME/envelane/config.json` (default
`~/.config/envelane/config.json`), mode `0600` in a `0700` directory.

```sh
envelane auth login                     # open the browser
envelane auth login --no-browser        # print a link to open on another device
envelane auth login --name "Work Mac"   # label the device instead of using its hostname
envelane auth login --with-token        # enter an existing key with input hidden
envelane auth status                    # check the active key and API URL
envelane auth logout                    # remove the local config file
```

For browser login, compare the code in the terminal with the one in the browser.
Choose a workspace and click **Authorize CLI** within 10 minutes. Only an owner
or admin can approve. Approval creates a key with your full workspace permissions.
Revoke it under **Dashboard → Developers → API Keys**. Logging out only removes
the local copy.

The browser login key can list held messages. Like any key with `messages:send`,
it cannot approve or reject them. Use the web dashboard or pass a dedicated
reviewer key via `ENVELANE_API_KEY` or `--api-key`. Grant it `messages:read`
and `inboxes:write` and omit `messages:send`.

For a partner or limited-scope key, use `--with-token`. It reads one line from
a pipe or hides input in a terminal. For CI, set `ENVELANE_API_KEY` and run
commands directly. If `--api-key` or `ENVELANE_API_KEY` is set, `auth login`
verifies and saves that key without opening a browser or prompting. Avoid
putting secrets in shell history.

With `--json`, login writes the result to stdout and browser instructions to
stderr. The result never includes the secret key.

## Commands

```sh
envelane domains list
envelane domains add acme.example [--purpose human_primary|agent_custom|agent_sandbox] [--node <node-id>]
envelane domains verify <domain-id>
envelane domains rm <domain-id>

envelane nodes list
envelane nodes add --name office --url https://mail.acme.example --mx-host mx.acme.example \
  --spf-policy "mx -all" --admin-user admin [--admin-password-stdin] \
  [--imap-host <host>] [--smtp-host <host>] [--jmap-host <host>]
envelane nodes test <node-id>
envelane nodes discover <node-id>
envelane nodes adopt <node-id> [--domain <remote-domain-id>] [--purpose human_primary|agent_custom] \
  [--into <domain-id>] [--account <remote-account-id>]... [--inbox-type human|agent]
envelane nodes webhook <node-id> [--register] [--reveal-secret]
envelane nodes rm <node-id>

envelane inboxes list [--type human|agent] [--limit 25] [--cursor <cursor>]
envelane inboxes create support --domain <domain-id> [--type agent|human] [--name "Support"]
envelane inboxes update <inbox-id> [--name "Support"] [--aliases help,ops] \
  [--quota-bytes 1073741824] [--send-policy '{"mode":"inbound_only"}']
envelane inboxes suspend <inbox-id> --reason "spam run" [--scope outbound_only|full_lockout]
envelane inboxes resume <inbox-id>

envelane approvals list [--status pending|delivering|approved|rejected]
ENVELANE_API_KEY="$REVIEWER_KEY" envelane approvals approve <approval-id>
ENVELANE_API_KEY="$REVIEWER_KEY" envelane approvals reject <approval-id>

envelane mail list <inbox-id> [--unread] [--limit 25] [--cursor <cursor>]
envelane mail send <inbox-id> --to a@x.example,b@x.example --subject "Hi" --body "Hello" [--cc c@x.example]

envelane webhooks list
envelane webhooks add https://example.com/hook --events message.received,message.bounced [--inbox <inbox-id>]
envelane webhooks rm <webhook-id>

envelane events tail <inbox-id> [--types message.received,guardrail.suspended]
envelane mcp export [--client claude|codex|http]
```

`domains add` without a name needs `--purpose agent_sandbox`. `inboxes create`
and `webhooks add` print the initial password and the signing secret; the API
shows each only once.

`inboxes update` leaves omitted top-level fields unchanged. Pass aliases as
comma-separated local parts without the domain, such as `--aliases help,ops`.
Use `--name ""` to clear the display name or `--aliases ""` to remove all aliases.

**`--send-policy` replaces the entire send policy object.** Omitted policy fields
revert to their schema defaults. Include any allowlists, approval requirements
and rate limits you want to keep.

`events tail` streams `GET /v1/inboxes/:inbox_id/events` until the server ends
the stream or the process gets `SIGINT` or `SIGTERM`.

`mcp export` prints the MCP client configuration for `<api-url>/v1/mcp`. It
refers to the key as `ENVELANE_API_KEY` and never contains the key itself.
With `--json`, the TOML for Codex is wrapped as
`{"client","format","url","config"}`.

## Partners

A partner API key manages sub-tenants that share the partner's wholesale quota
pool.

```sh
envelane partner show                          # profile, quota pool and usage
envelane partner tenants list [--limit 25] [--cursor <cursor>]
envelane partner tenants create "Acme Inc" [--slug acme] [--max-domains 5] \
  [--max-human-inboxes 20] [--max-agent-inboxes 10] [--storage-quota-bytes 107374182400]
envelane partner tenants show <tenant-id>
envelane partner tenants update <tenant-id> [--name "Acme"] [--max-domains 10] \
  [--max-human-inboxes 20] [--max-agent-inboxes 10] [--storage-quota-bytes 107374182400]
envelane partner tenants usage <tenant-id>
envelane partner tenants suspend <tenant-id>   # holds outbound mail and sign-in, deletes nothing
envelane partner tenants resume <tenant-id>
envelane partner tenants detach <tenant-id> [--owner-email owner@acme.example]
envelane partner tenants rm <tenant-id>

envelane partner keys list
envelane partner keys create provisioning [--scopes partner:read,tenants:write]
envelane partner keys revoke <key-id>
```

Every other command works inside one sub-tenant. Name it with `--tenant` or
`ENVELANE_TENANT`, which the CLI sends as the `X-Envelane-Tenant` header:

```sh
envelane --tenant <tenant-id> domains add acme.example
ENVELANE_TENANT=<tenant-id> envelane inboxes list
envelane --tenant <tenant-id> mcp export --client http   # adds the header to the MCP config
```

Quotas left out on `create` are those of the Enterprise plan. `detach` hands the
tenant over to bill directly: it keeps its mail, the partner loses access at
once, and `--owner-email` invites its first owner. `keys create` prints the key
once; without `--scopes` it holds the scopes of the calling key.

## Custom mail servers

If your workspace has custom mail servers enabled, you can connect your own
mail server as a node. Discovery requires the `nodes:write` scope.

```sh
printf '%s\n' "$ENVELANE_NODE_ADMIN_PASSWORD" | envelane nodes add --name office \
  --url https://mail.acme.example --mx-host mx.acme.example --spf-policy "mx -all" \
  --admin-user admin --admin-password-stdin
envelane nodes test <node-id>                       # health, last error, capability matrix
envelane nodes discover <node-id>                   # domains and accounts on the server
envelane nodes adopt <node-id> --domain <remote-domain-id> --account <id> --account <id>
envelane nodes adopt <node-id> --into <domain-id> --account <id>   # more accounts, later
envelane domains add new.example --node <node-id>   # a new domain on the node
envelane nodes webhook <node-id> [--register]       # event delivery from the node to Envelane
```

- The CLI never follows an HTTP redirect: a request carries the API key, and
  some a password, and neither is sent on to another address. A redirect is an
  error that says to check the API URL.
- `nodes add` takes the admin password from `ENVELANE_NODE_ADMIN_PASSWORD` or,
  with `--admin-password-stdin`, from the first line of stdin; stdin wins when
  both are given. There is no password flag, and the password is never printed
  or returned by the API. `--admin-password-stdin` needs a pipe or a file: on a
  terminal, where typing would be echoed, it is refused.
- `nodes test` and `nodes discover` only read from the server.
- `nodes adopt` needs `--domain`, `--account` or both. `--account` may be
  repeated or hold a comma-separated list. `--into` names an already adopted
  Envelane domain; it excludes `--domain`, and accounts need one of the two.
  `--purpose` belongs to `--domain`, `--inbox-type` to `--account`. Combinations
  that cannot work are refused before anything is sent. Adopting changes
  nothing on the server.
- `nodes webhook` prints the URL, headers and events to configure on the
  server; `--register` configures them there. The secret is masked unless
  `--reveal-secret` is given, which works once per secret: after that the API
  answers `409` (exit code 6) until the secret is replaced.
- `nodes rm` unlinks the node: Envelane removes its own records (the node, its
  domains, inboxes and webhook subscriptions) and deletes nothing on the
  server. It needs an API key with the scope `nodes:write`.
- `domains add --node` does not combine with `--purpose agent_sandbox`; the
  API answers 422.

## Output

Tables by default. `--json` prints the API response as one line of JSON on
stdout; `events tail --json` prints one event per line. Lists show one page;
when there are more rows, stderr names the `--cursor` of the next. Global
flags (`--api-key`, `--api-url`, `--json`) may stand anywhere on the command
line; after `--` nothing is a flag.

Errors go to stderr. An RFC 9457 problem document is printed as
`envelane: <status> <title>: <detail>`, followed by its field errors.

| Exit code | Meaning |
|-----------|---------|
| 0 | success |
| 1 | network failure, 5xx, anything else |
| 2 | wrong usage or missing configuration |
| 3 | 401 or 403 |
| 4 | 404 |
| 5 | 429 |
| 6 | 400, 409 or 422 |
