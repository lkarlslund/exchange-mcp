# Exchange MCP

A small, read-only Model Context Protocol server for searching an on-premises Microsoft Exchange mailbox through Exchange Web Services (EWS).

The server exposes only three tools:

- `search_mail` searches mail and returns metadata and previews.
- `get_message` reads one message returned by a search.
- `list_mail_folders` lists mailbox folders.

Mutation tools are absent by default. They can be explicitly enabled at startup through the protected environment file.

## Requirements

- Go 1.26 or newer
- An on-premises Exchange server with EWS and NTLM enabled
- Network access to the EWS HTTPS endpoint

## Build

```sh
go build ./cmd/exchange-mcp
```

## Configuration

The configuration file follows the XDG Base Directory convention: `$XDG_CONFIG_HOME/exchange-mcp/config.toml`, or `~/.config/exchange-mcp/config.toml` when `XDG_CONFIG_HOME` is unset. Create it with owner-only permissions:

```sh
mkdir -p ~/.config/exchange-mcp
install -m 600 /dev/null ~/.config/exchange-mcp/config.toml
```

Then edit that file and add one or more named accounts:

```toml
default_account = "work"
enable_mutations = false
insecure_skip_verify = false

[accounts.work]
ews_url = "https://mail.example.com/EWS/Exchange.asmx"
username = "EXAMPLE\\work-user"
password = "replace-with-password"
mailbox = "work-user@example.com"

[accounts.personal]
ews_url = "https://other.example.com/EWS/Exchange.asmx"
username = "OTHER\\personal-user"
password = "replace-with-password"
mailbox = "personal-user@example.com"
```

`mailbox` is optional. The server refuses to read a Unix configuration file that is accessible by group or other users. Credentials are accepted only from this TOML file; environment-variable and URL-embedded credentials are intentionally unsupported.

### Optional mutation tools

The server is read-only by default. To advertise mutation tools, set this in the protected configuration file and restart the MCP server:

```toml
enable_mutations = true
```

This enables:

- `send_mail` sends a plain-text message and saves a copy in Sent Items.
- `set_message_read` marks a message read or unread.
- `move_message` moves a message to a named or opaque-ID folder.
- `delete_message` moves a message to Deleted Items; it does not hard-delete it.

When the value is absent or `false`, these tools are not registered and cannot be called.

Account names are passed to every mail tool through its optional `account` argument. `list_accounts` lists available names without exposing connection details. If no account is supplied, `default_account` is used.

TLS certificate validation is mandatory by default. `--insecure-skip-verify` exists only for isolated testing and should not be used in production.

## MCP client configuration

Configure the MCP client to launch the compiled binary over standard input/output and provide the environment variables above. Keep organization-specific values in the local MCP configuration, not in this repository.

## Security model

- Read-only EWS operations (`FindItem`, `GetItem`, and `FindFolder`) are always available.
- Mutation EWS operations are registered only when `EXCHANGE_MCP_ENABLE_MUTATIONS=true`.
- HTTPS required unless the explicitly unsafe test flag is enabled.
- Response bodies are size-limited.
- Search results are capped at 100 messages per call.
- Credentials are not logged.
