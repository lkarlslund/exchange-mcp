# Exchange MCP

A small Model Context Protocol server for mail, calendars, and contacts on an on-premises Microsoft Exchange server through Exchange Web Services (EWS).

The server exposes four resource-oriented tools with an `action` argument:

- `exchange_mail`: `accounts`, `search`, `get`, `folders`, and `download`. Search returns compact metadata and previews. Scope it with `folder` (or its alias `parent`), using a canonical name, `folder_ref`, or mailbox-relative path such as `Archives/2020` or `Archives\2020`; omitted scope defaults to Inbox. Invalid or ambiguous paths fail instead of searching Inbox. Use `sort_by: "received"` (default) or `"subject"`, and `sort_order: "descending"` (default) or `"ascending"`. Continue with `page_token` from `next_page_token`; the token retains the resolved folder, filters, ordering, and page size. `get` includes attachment names, sizes, media types, and opaque `attachment_ref` values. `download` saves all attachments from a `message_ref`, or selected `attachment_refs`, into an absolute local directory. Date filters use inclusive `YYYY-MM-DD` values. Search and folder results use opaque `page_token` and `next_page_token` values.
- `exchange_events`: `calendars`, `search`, and `get`. `search` needs `start` and `end` and accepts `query` to filter occurrences by text: terms are ANDed and case-insensitive, a quoted value may contain spaces, and a `subject:`, `location:`, `body:`, `organizer:`, `attendee:`, or `all:` prefix restricts a term, as in `subject:pizza location:aarhus`. Results report `scanned`, the number of occurrences read from Exchange, so a small result set is evidence and not a silently truncated list; when `more_items` is true, pass `next_page_token` as `page_token` to continue. The `calendars` action hides Deleted Items by default; pass `include_deleted: true` to include recoverable calendars marked with `deleted: true`.
- `exchange_contacts`: `search`, `get`, and `get_photo`.
- `exchange_rules`: `list` and `get` for server-side Inbox rules, the rules Exchange runs on arrival whether or not a client is open. Each rule reports its `rule_id`, `priority`, `is_enabled`, and its `conditions`, `exceptions`, and `actions` in the EWS vocabulary (for example `contains_subject_strings`, `from_addresses`, `move_to_folder`, `forward_to_recipients`). Folder targets carry a `folder_ref` and display name, and the `folder_ref` works in `exchange_mail`. `outlook_rule_blob_exists` reports whether Outlook keeps its own copy of the rules, which matters for changes below. `preview` runs a rule against mail already in a folder (default `inbox`) without changing anything; see below.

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
mutable = ["mailbox", "calendar", "contacts", "rules"]
```

Use `mutable = ["all"]` as shorthand for all four capabilities. The setting applies to every configured account. Supported scopes and additional actions are:

- `mailbox` adds `send`, `set_read`, `move`, `delete`, `create_folder`, `rename_folder`, `move_folder`, and `delete_folder` to `exchange_mail`. Folder actions take `folder_ref` values from `folders`; `create_folder` takes `name` and an optional `parent` (default: the top of the mailbox), `rename_folder` takes `folder` and `name`, and `move_folder` takes `folder` and `destination`. Built-in folders such as `inbox` cannot be renamed, moved, or deleted. `delete_folder` moves the folder with its contents and subfolders to Deleted Items, where it can be recovered, and is refused while an Inbox rule files mail into it or one of its subfolders, because Exchange would keep that rule moving new mail into Deleted Items. `send` accepts an `attachments` array containing multiple absolute local file paths; the server reads and uploads those files directly so their contents do not pass through model tokens.
- `calendar` adds `create`, `update`, `move`, `delete`, `respond`, `create_calendar`, and `delete_calendar` to `exchange_events`. Event creation and updates support native Exchange reminder lead times. `update` is a patch: it writes only the fields supplied, so changing a location cannot blank the subject, times, body, or attendees. It reads the event first and reports `attendees` and `meeting_updates`, and sends meeting invitations only when the event has attendees, overridable with `send_meeting_updates`. The stored event is returned in the same result so a caller can verify the change without a second call.
- Recurring series: results report `is_recurring`, `is_occurrence`, and `is_series_master`, and a series master reports its `recurrence` pattern (frequency, interval, days, day of month, week number, month, range). `create` and `update` accept a `recurrence` pattern, and `all_occurrences: true` edits the whole series, which Exchange only allows through a series master; a `search` row is an expanded occurrence, so the tool reports that instead of sending a request Exchange would reject. `recurrence_timezone` takes a Windows name such as `W. Europe Standard Time`.
- `contacts` adds `create`, `update`, `delete`, `set_photo`, and `delete_photo` to `exchange_contacts`. Contacts support notes, birthdays, three email addresses, common phone numbers, and pictures; `get_photo` is always read-only and returns native MCP image content. `set_photo` takes an absolute local `path` so image data never passes through model tokens, and accepts only fully decodable JPEG, PNG, or GIF files up to 5 MiB and 25 megapixels.

- `rules` adds `create`, `update`, and `delete` to `exchange_rules`. `create` needs `display_name` and `actions`; it is enabled by default and placed after the last rule unless `priority` says otherwise, and it returns the stored rule with its new `rule_id`. Priorities are positions starting at 1; a value beyond the last position is compacted to the last position by Exchange. After create or update, the server reads the rule back and checks its priority, conditions, and exceptions. A mismatch is reported as an error even if Exchange acknowledged the write; the mailbox may already have changed, so inspect the rule with `get` or `list` before retrying. `update` is a patch: `display_name`, `priority`, and `is_enabled` change individually, while a supplied `conditions`, `exceptions`, or `actions` object replaces that whole section, and `{}` clears it. Folder targets take a canonical name such as `junkemail` or a `folder_ref`. When `outlook_rule_blob_exists` is true, Exchange refuses any change unless `remove_outlook_rule_blob: true` is passed, and removing the blob deletes rules that exist only in Outlook on the client; the tool reports this instead of removing it silently. Rules Exchange marks `is_not_supported`, or that report `unmodeled_elements`, are refused for editing because writing them back would drop what this server cannot represent; they can still be deleted. This scope is separate because a forwarding or redirect rule sends mail out of the mailbox indefinitely. It also adds `apply`, described next.

### Running a rule on existing mail

Exchange runs Inbox rules once, when a message arrives, and neither EWS nor OWA on Exchange 2019 has a call that runs one against mail already in a folder. Outlook's "Run Rules Now" evaluates the rule on the client, and so does this server, in two steps:

1. `preview` with `rule_id`, and optionally `folder`, `limit` (matching messages planned, default 400), and `scan_limit` (messages examined newest first, default 1000). Both preview limits cap at 50000; `truncated` reports that preview stopped before the folder was exhausted. It changes nothing and returns the actions, the matching messages, the skipped messages with reasons, and a `plan_token`.
2. `apply` with that `plan_token`. It refuses if any rule changed since the preview, re-reads every planned message, skips any that left the folder or no longer match, and then acts on exactly the rest. It reports `applied`, `skipped`, and `failed` per message.

To match what Exchange would have done, evaluation accepts only predicates with unambiguous server semantics: `contains_subject_strings` (case-insensitive substring, any listed string), `contains_header_strings` (the same test against the stored transport headers Exchange searches), `from_addresses` (the sender's SMTP address equals a listed one), `sent_to_addresses` (any To, Cc, or Bcc address equals a listed one), `importance`, and `within_date_range` (received strictly after start and before end; either bound may be omitted). Exceptions use the same predicates and exempt a matching message, limited to one kind of predicate, because how Exchange combines several kinds is not established. `preview` uses `limit` to cap matching messages planned (default 400, maximum 50000), and `scan_limit` to cap examined messages including nonmatches and skips (default 1000, maximum 50000). `preview` scans one folder, so mail already filed elsewhere needs `folder`: use a canonical name, `folder_ref`, or mailbox-relative path such as `Archives/2020`. Apply and its continuations use the resolved source folder saved in the preview plan, skipping messages that have left it. `mark_as_read` runs before a move, and a message whose earlier step fails is left in place and reported with the failing step. Replayed actions are `move_to_folder`, `delete` (to Deleted Items), `mark_as_read`, and `stop_processing_rules`; forwarding, redirecting, replies, and permanent deletion are never replayed on old mail. A message is skipped, not guessed, when an earlier enabled rule would have claimed it first, or when its sender and From address differ and only one is listed, since Exchange compares the sender. A rule using anything else, a rule with several kinds of exception, or a rule preceded by an enabled rule that cannot be evaluated, is refused with an error stating that this is a limitation of the server and that the rule itself is fine.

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

- Read-only EWS operations (`FindItem`, `GetItem`, `FindFolder`, `GetFolder`, and `GetInboxRules`) are always available.
- Mutation EWS operations are registered only for capabilities explicitly listed in `mutable`.
- HTTPS required unless the explicitly unsafe test flag is enabled.
- Response bodies are size-limited.
- MCP mail searches default to 10 results and are capped at 25 messages per call. The standalone PDF exporter can request up to 100.
- Mail-folder listings default to 25 results and are capped at 100 folders per call.
- Credentials are not logged.
- Each account uses up to four EWS connections. NTLM authenticates a connection, so a request keeps one connection to itself for its whole handshake; concurrent requests no longer fail with HTTP 401.

Each rule `apply` call attempts up to `limit` planned messages (default and maximum 400). If `next_plan_token` is returned, call `apply` again with that token until `remaining` is zero. Continuations retain the original approved message IDs and rule fingerprint; they do not expand the plan or require another preview. Counts describe the current call. A transport failure can leave the last batch outcome uncertain; preview again to re-evaluate the remaining mail before retrying.
