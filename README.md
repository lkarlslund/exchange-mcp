# Exchange MCP

A small Model Context Protocol server for mail, calendars, and contacts on an on-premises Microsoft Exchange server through Exchange Web Services (EWS).

Read tools are always available:

- `search_mail` searches mail newest-first and returns compact metadata and previews. Date filters use inclusive `YYYY-MM-DD` values. Results are paginated with opaque `page_token` and `next_page_token` values.
- `get_message` reads one message returned by a search.
- `list_mail_folders` lists immediate mailbox-folder children by default. Set `recursive` to list descendants and use `page_token` and `next_page_token` for pagination.
- `list_calendars`, `search_events`, and `get_event` read calendars and events. `list_calendars` hides Deleted Items by default; pass `include_deleted: true` to include recoverable calendars marked with `deleted: true`.
- `search_contacts` and `get_contact` read contacts.
- `list_accounts` lists configured account aliases without exposing connection details.

Mutation tools are absent by default and can be enabled by capability in the protected configuration file.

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
mutable = []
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
mutable = ["mailbox", "calendar", "contacts"]
```

Use `mutable = ["all"]` as shorthand for all three capabilities. The setting applies to every configured account. Supported scopes and tools are:

- `mailbox`: `send_mail`, `set_message_read`, `move_message`, and `delete_message`.
- `calendar`: `create_event`, `update_event`, `move_event`, `delete_event`, `respond_to_invitation`, `create_calendar`, and `delete_calendar`. Event creation and updates support native Exchange reminder lead times.
- `contacts`: `create_contact`, `update_contact`, `delete_contact`, `set_contact_photo`, and `delete_contact_photo`. Contacts support notes, birthdays, three email addresses, common phone numbers, and pictures; `get_contact_photo` is always read-only.

When `mutable` is absent or empty, mutation tools are not registered and cannot be called.

Account names are passed to every account-specific tool through its optional `account` argument. If no account is supplied, `default_account` is used.

Mail tools expose compact `msg_...` and `folder_...` references instead of raw EWS IDs. Pass these references to subsequent mail tools. References and page tokens are scoped to an account and to the lifetime of the MCP server process; repeat the search or folder listing if a reference has expired after a restart.

TLS certificate validation is mandatory by default. `--insecure-skip-verify` exists only for isolated testing and should not be used in production.

## MCP client configuration

Configure the MCP client to launch the compiled binary over standard input/output. Keep organization-specific values in the local TOML configuration, not in this repository.

## Security model

- Read-only EWS operations (`FindItem`, `GetItem`, and `FindFolder`) are always available.
- Mutation EWS operations are registered only for capabilities explicitly listed in `mutable`.
- HTTPS required unless the explicitly unsafe test flag is enabled.
- Response bodies are size-limited.
- MCP mail searches default to 10 results and are capped at 25 messages per call. The standalone PDF exporter can request up to 100.
- Mail-folder listings default to 25 results and are capped at 100 folders per call.
- Credentials are not logged.
