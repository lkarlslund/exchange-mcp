# Exchange MCP

A small Model Context Protocol server for mail, calendars, and contacts on an on-premises Microsoft Exchange server through Exchange Web Services (EWS).

The server exposes three resource-oriented tools with an `action` argument:

- `exchange_mail`: `accounts`, `search`, `get`, `folders`, and `download`. Search is newest-first and returns compact metadata and previews. `get` includes attachment names, sizes, media types, and opaque `attachment_ref` values. `download` saves all attachments from a `message_ref`, or selected `attachment_refs`, into an absolute local directory. Date filters use inclusive `YYYY-MM-DD` values. Search and folder results use opaque `page_token` and `next_page_token` values.
- `exchange_events`: `calendars`, `search`, and `get`. `search` needs `start` and `end` and accepts `query` to filter occurrences by text: terms are ANDed and case-insensitive, a quoted value may contain spaces, and a `subject:`, `location:`, `body:`, `organizer:`, `attendee:`, or `all:` prefix restricts a term, as in `subject:pizza location:aarhus`. Results report `scanned`, the number of occurrences read from Exchange, so a small result set is evidence and not a silently truncated list; when `more_items` is true, pass `next_page_token` as `page_token` to continue. The `calendars` action hides Deleted Items by default; pass `include_deleted: true` to include recoverable calendars marked with `deleted: true`.
- `exchange_contacts`: `search`, `get`, and `get_photo`.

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

Use `mutable = ["all"]` as shorthand for all three capabilities. The setting applies to every configured account. Supported scopes and additional actions are:

- `mailbox` adds `send`, `set_read`, `move`, and `delete` to `exchange_mail`. `send` accepts an `attachments` array containing multiple absolute local file paths; the server reads and uploads those files directly so their contents do not pass through model tokens.
- `calendar` adds `create`, `update`, `move`, `delete`, `respond`, `create_calendar`, and `delete_calendar` to `exchange_events`. Event creation and updates support native Exchange reminder lead times. `update` is a patch: it writes only the fields supplied, so changing a location cannot blank the subject, times, body, or attendees. It reads the event first and reports `attendees` and `meeting_updates`, and sends meeting invitations only when the event has attendees, overridable with `send_meeting_updates`. The stored event is returned in the same result so a caller can verify the change without a second call.
- Recurring series: results report `is_recurring`, `is_occurrence`, and `is_series_master`, and a series master reports its `recurrence` pattern (frequency, interval, days, day of month, week number, month, range). `create` and `update` accept a `recurrence` pattern, and `all_occurrences: true` edits the whole series, which Exchange only allows through a series master; a `search` row is an expanded occurrence, so the tool reports that instead of sending a request Exchange would reject. `recurrence_timezone` takes a Windows name such as `W. Europe Standard Time`.
- `contacts` adds `create`, `update`, `delete`, `set_photo`, and `delete_photo` to `exchange_contacts`. Contacts support notes, birthdays, three email addresses, common phone numbers, and pictures; `get_photo` is always read-only and returns native MCP image content. `set_photo` takes an absolute local `path` so image data never passes through model tokens, and accepts only fully decodable JPEG, PNG, or GIF files up to 5 MiB and 25 megapixels.

When `mutable` is absent or empty, mutation tools are not registered and cannot be called.

Account names are passed to every account-specific tool through its optional `account` argument. If no account is supplied, `default_account` is used.

Mail tools expose compact `msg_...` and `folder_...` references instead of raw EWS IDs. Pass these references to subsequent mail tools. References and page tokens are scoped to an account and to the lifetime of the MCP server process; repeat the search or folder listing if a reference has expired after a restart.

Mail search date filters take a `YYYY-MM-DD` date or an RFC3339 timestamp, so `after: "2026-10-28T08:00:00+01:00"` narrows to a time of day. A date-only `before` names a whole day and is inclusive of it: the tool sends the next midnight with an exclusive `<`, because Exchange reads `received:<=2026-02-01` as midnight at the start of that date. A date-only value is sent unqualified and Exchange reads it in the mailbox timezone; a timestamp keeps the offset given.

Calendar tools follow the same rules with `evt_...` and `cal_...` references, which are returned alongside the raw EWS IDs so a call can keep working after a restart, and are accepted anywhere an event `id`, a `calendar`, or a move `destination` is taken. Pass `timezone` with an IANA name such as `Europe/Copenhagen` to `search`, `get`, `create`, and `update` to receive `start_local` and `end_local` rendered in that zone, for example `Thu 2026-11-05 16:00 CET`; `start` and `end` stay UTC, as EWS returns them.

Attachment metadata uses compact `attachment_...` references under the same lifetime and account rules. Downloads create owner-only files, preserve the Exchange filename safely, choose a numbered filename rather than overwriting an existing file, and return the exact saved paths. A call supports up to 20 files, 25 MiB per file, and 50 MiB in total.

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
