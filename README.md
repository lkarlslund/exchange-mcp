# Exchange MCP

A small Model Context Protocol server for mail, calendars, and contacts on an on-premises Microsoft Exchange server through Exchange Web Services (EWS).

The tools are named by what they do, and take a `type`: `mail` (the default), `event`, `contact`, `folder`, or `calendar`.

- `exchange_accounts` lists the configured accounts.
- `exchange_search` searches one type. `deleted` picks where to look: `no` (default) searches live items, `yes` only deleted ones, and `both` live items first, then deleted ones (see [Deleted items](#deleted-items)). `start` and `end` are the date range for mail (received) and events (occurrences overlapping it), as `YYYY-MM-DD` or RFC3339. Fields that do not apply to the chosen type, such as `sender` on an event search, are refused rather than ignored. When `more_items` is true, pass `next_page_token` as `page_token`; the token keeps the filters, the resolved folder, the ordering, and the position across folders.
  - mail: `query` takes Exchange AQS terms, plus `sender`, `sort_by` (`received` or `subject`), and `sort_order`. `folder` takes a canonical name such as `sentitems`, a ref, or a mailbox-relative path such as `Archives/2020`, and defaults to the Inbox. Invalid or ambiguous paths fail instead of searching the Inbox. Meeting requests and cancellations count as mail.
  - event: live searches need `start` and `end`, list expanded occurrences, and report `scanned`, the occurrences read from Exchange, so a small result set is evidence and not a silently truncated list. `query` terms are ANDed and case-insensitive, a quoted value may contain spaces, and a `subject:`, `location:`, `body:`, `organizer:`, `attendee:`, or `all:` prefix restricts a term, as in `subject:pizza location:aarhus`. `folder` takes a calendar ref. With `timezone`, an IANA name such as `Europe/Copenhagen`, dates in `start` and `end` are read in that zone and results also carry `start_local` and `end_local`.
  - contact: `query` matches names, company, email addresses, and the street, city, and postal code of postal addresses.
  - folder: lists the children of `folder` (default: the top of the mailbox), or all descendants with `recursive`.
  - calendar: lists the calendars; `deleted` works as for items.
- `exchange_get` reads one message, event, or contact by `ref`. A message comes with its body and attachment metadata with `attachment_ref` values. Each attachment has a `kind`: `file`, or `item` for an attached email, event, or contact. Pictures embedded in the body are files with `is_inline`. A meeting invitation, response, or cancellation also has a `meeting` with its `kind`, the `response` on a reply, and the meeting's `start`, `end`, and `location`, plus `start_local` and `end_local` when `timezone` is given, and an `event_ref` for the calendar entry. Mail search results show the same meeting times. `type=event` on a meeting message's ref reads the calendar entry it belongs to. Some servers store an invitation as a plain message with its calendar data inside, as a `text/calendar` part or an `.ics` file. `exchange_get` then reads the meeting from that data and marks it `source: "icalendar"`; such a meeting has no calendar entry and no `event_ref`. Windows time zone names such as `Romance Standard Time` and the invitation's own `VTIMEZONE` rules are both understood. An event comes with attendees and recurrence. A series master also lists `deleted_occurrences`, the original start times of occurrences removed from the series. With `include_photo`, a contact also returns its picture as native MCP image content.
- `exchange_download` saves all attachments of a message `ref`, or the chosen `attachment_refs`, into an absolute local directory. An attached email is saved as an `.eml` file, an attached event as `.ics`, and an attached contact as `.vcf`.
- `exchange_rules` works with server-side Inbox rules; see below.

The change tools are `exchange_create`, `exchange_update`, `exchange_delete`, `exchange_move`, `exchange_send`, and `exchange_respond`, described under [Optional mutation tools](#optional-mutation-tools).

`exchange_rules` has the actions `list` and `get` for server-side Inbox rules, the rules Exchange runs on arrival whether or not a client is open. Each rule reports its `rule_id`, `priority`, `is_enabled`, and its `conditions`, `exceptions`, and `actions` in the EWS vocabulary (for example `contains_subject_strings`, `from_addresses`, `move_to_folder`, `forward_to_recipients`). Folder targets carry a `folder_ref` and display name, and the `folder_ref` works as a ref in the other tools. `outlook_rule_blob_exists` reports whether Outlook keeps its own copy of the rules, which matters for changes below. `preview` runs a rule against mail already in a folder (default `inbox`) without changing anything; see below.

### Deleted items

Deleting something in Outlook, OWA, or through this server moves it to Deleted Items. When Deleted Items is emptied, or an item is deleted from it, the item moves to Recoverable Items, where Exchange keeps it for the deleted-item retention period (14 days by default) before purging it. `deleted: "yes"` searches both folders in that order, and each result reports `deleted_in`: `deleted_items` or `recoverable_items`. Event and contact searches ask Exchange to filter by item class, so a few calendar items among thousands of deleted messages come back in one call. A server or mailbox without a Recoverable Items folder, or without a calendar when searching events in the default calendar, is skipped and the result's `notes` say so.

- `exchange_move` restores a deleted item, for example a deleted event to `calendar`, a message to `inbox`, or a contact to `contacts`. Restoring notifies no one. A meeting cancelled by its organizer stays cancelled for the attendees.
- `exchange_delete` on an item in Deleted Items moves it to Recoverable Items without notifying anyone. It refuses items already in Recoverable Items, since this server never purges.
- A deleted single occurrence of a recurring series is not an item anywhere. Exchange keeps only its original start time on the series master, which `exchange_get` reports as `deleted_occurrences`; it comes back by recreating it.
- `exchange_search type: "folder"` with `deleted: "yes"` lists folders inside Deleted Items, and `type: "calendar"` with `deleted: "yes"` lists deleted calendars, both of which `exchange_move` can restore.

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

Use `mutable = ["all"]` as shorthand for all four capabilities. The setting applies to every configured account. The `mailbox` scope covers mail and folders, `calendar` covers events and calendars, and `contacts` covers contacts. With any of them, `exchange_create`, `exchange_update`, `exchange_delete`, and `exchange_move` are registered, and refuse types whose scope is off; `exchange_send` needs `mailbox`, and `exchange_respond` needs `calendar`.

- `exchange_create` makes an `event`, `contact`, `folder` (`name`, optional `parent`, default the top of the mailbox), or `calendar` (`name`). Only the fields of the chosen type are accepted. An event with attendees sends invitations. A contact can get its photo from `photo_path`.
- `exchange_update` changes the item a `ref` names, and is a patch: only the supplied fields are written. On a contact, an empty string `""` clears that field; `display_name` cannot be cleared.
  - mail: `is_read`.
  - event: the event fields. The tool reads the event first and reports `attendees` and `meeting_updates`, and sends updates only when the event has attendees, overridable with `send_meeting_updates`. The stored event is returned for verification. `all_occurrences: true` edits the whole series, which Exchange only allows through a series master. A search row is an expanded occurrence, so the tool says so instead of sending a request Exchange would reject.
  - contact: any contact field, and `photo_path` or `remove_photo`. The postal addresses `business_address`, `home_address`, and `other_address` take `street`, `city`, `state`, `postal_code`, and `country`, and are patched part by part: `{"city": "Aarhus C"}` changes only the city, `""` clears a part, and clearing every part removes the address. Only the supplied fields are written, and an empty value clears that field. `notes` are stored as the contact's body, the only place Exchange keeps them. Photos must be fully decodable JPEG, PNG, or GIF files up to 5 MiB and 25 megapixels, read straight from the absolute path so image data never passes through model tokens.
  - folder: `name` renames it.
- `exchange_delete` moves a message, event, contact, folder, or calendar to Deleted Items. Deleting a meeting sends cancellations to its attendees. Deleting a folder is refused while an Inbox rule files mail into it or one of its subfolders, because Exchange would keep that rule moving new mail into Deleted Items. Built-in folders such as `inbox` cannot be renamed, moved, or deleted.
- `exchange_move` moves an item, folder, or calendar to `destination`, which can be a ref, a canonical name such as `inbox`, `calendar`, `contacts`, or `msgfolderroot`, or a mail folder path. The moved item gets a new ref.
- `exchange_send` sends plain-text mail. Without `ref` it sends a new message, which needs `to` and `subject`. With `ref` it answers that message: `mode` is `reply` (the default, to the sender), `reply_all`, or `forward`, which also needs `to`. Exchange builds the answer from the original, so it stays in the same conversation, quotes the original, and takes its `RE:`/`FW:` subject and recipients from it; `to` and `cc` add recipients, and `subject` is refused. `draft: true` saves the message in Drafts instead of sending it, for the user to review. The `attachments` array takes absolute local file paths; the server reads and uploads the files directly, so their contents do not pass through model tokens. A forward keeps the original's attachments. `scale_images: true` shrinks JPEG, PNG, and WebP attachments so their longest side fits `max_image_px` (default 1600; setting it also turns scaling on). The photo's EXIF rotation is applied first, JPEG and WebP are sent as JPEG, PNG stays PNG to keep screenshots sharp and transparency intact, and an image that would not get smaller is sent as it is. Other files, HEIC included, are sent unchanged. The result's `images` lists each image's original and new dimensions and byte size.
- `exchange_respond` accepts, tentatively accepts, or declines an invitation, given the event or the invitation message.
- Recurring series: results report `is_recurring`, `is_occurrence`, and `is_series_master`, and a series master reports its `recurrence` pattern (frequency, interval, days, day of month, week number, month, range). `exchange_create` and `exchange_update` accept a `recurrence` pattern, and `recurrence_timezone` takes a Windows name such as `W. Europe Standard Time`.

- `rules` adds `create`, `update`, and `delete` to `exchange_rules`. `create` needs `display_name` and `actions`; it is enabled by default and placed after the last rule unless `priority` says otherwise, and it returns the stored rule with its new `rule_id`. Priorities are positions starting at 1; a value beyond the last position is compacted to the last position by Exchange. After create or update, the server reads the rule back and checks its priority, conditions, and exceptions. A mismatch is reported as an error even if Exchange acknowledged the write; the mailbox may already have changed, so inspect the rule with `get` or `list` before retrying. `update` is a patch: `display_name`, `priority`, and `is_enabled` change individually, while a supplied `conditions`, `exceptions`, or `actions` object replaces that whole section, and `{}` clears it. Folder targets take a canonical name such as `junkemail` or a `folder_ref`. When `outlook_rule_blob_exists` is true, Exchange refuses any change unless `remove_outlook_rule_blob: true` is passed, and removing the blob deletes rules that exist only in Outlook on the client; the tool reports this instead of removing it silently. Rules Exchange marks `is_not_supported`, or that report `unmodeled_elements`, are refused for editing because writing them back would drop what this server cannot represent; they can still be deleted. This scope is separate because a forwarding or redirect rule sends mail out of the mailbox indefinitely. It also adds `apply`, described next.

### Running a rule on existing mail

Exchange runs Inbox rules once, when a message arrives, and neither EWS nor OWA on Exchange 2019 has a call that runs one against mail already in a folder. Outlook's "Run Rules Now" evaluates the rule on the client, and so does this server, in two steps:

1. `preview` with `rule_id`, and optionally `folder`, `limit` (matching messages planned, default 400), and `scan_limit` (messages examined newest first, default 1000). Both preview limits cap at 50000; `truncated` reports that preview stopped before the folder was exhausted. It changes nothing and returns the actions, the matching messages, the skipped messages with reasons, and a `plan_token`.
2. `apply` with that `plan_token`. It refuses if any rule changed since the preview, re-reads every planned message, skips any that left the folder or no longer match, and then acts on exactly the rest. It reports `applied`, `skipped`, and `failed` per message.

To match what Exchange would have done, evaluation accepts only predicates with unambiguous server semantics: `contains_subject_strings` (case-insensitive substring, any listed string), `contains_header_strings` (the same test against the stored transport headers Exchange searches), `from_addresses` (the sender's SMTP address equals a listed one), `sent_to_addresses` (any To, Cc, or Bcc address equals a listed one), `importance`, and `within_date_range` (received strictly after start and before end; either bound may be omitted). Exceptions use the same predicates and exempt a matching message, limited to one kind of predicate, because how Exchange combines several kinds is not established. `preview` uses `limit` to cap matching messages planned (default 400, maximum 50000), and `scan_limit` to cap examined messages including nonmatches and skips (default 1000, maximum 50000). `preview` scans one folder, so mail already filed elsewhere needs `folder`: use a canonical name, `folder_ref`, or mailbox-relative path such as `Archives/2020`. Apply and its continuations use the resolved source folder saved in the preview plan, skipping messages that have left it. `mark_as_read` runs before a move, and a message whose earlier step fails is left in place and reported with the failing step. Replayed actions are `move_to_folder`, `delete` (to Deleted Items), `mark_as_read`, and `stop_processing_rules`; forwarding, redirecting, replies, and permanent deletion are never replayed on old mail. A message is skipped, not guessed, when an earlier enabled rule would have claimed it first, or when its sender and From address differ and only one is listed, since Exchange compares the sender. A rule using anything else, a rule with several kinds of exception, or a rule preceded by an enabled rule that cannot be evaluated, is refused with an error stating that this is a limitation of the server and that the rule itself is fine.

When `mutable` is absent or empty, mutation tools are not registered and cannot be called.

Account names are passed to every account-specific tool through its optional `account` argument. If no account is supplied, `default_account` is used.

Results carry a compact `ref` instead of a raw EWS ID: `msg_`, `evt_`, `con_`, `folder_`, or `cal_`. A ref knows its type and account, so the other tools need neither. Refs and page tokens last as long as the MCP server process; search again if a ref has expired after a restart. Events and contacts also report their raw EWS `id`, and every tool that takes a `ref` also accepts a raw ID together with `type`.

Mail date ranges take a `YYYY-MM-DD` date or an RFC3339 timestamp, so `start: "2026-10-28T08:00:00+01:00"` narrows to a time of day. A date-only `end` names a whole day and is inclusive of it: the tool sends the next midnight with an exclusive `<`, because Exchange reads `received:<=2026-02-01` as midnight at the start of that date. A date-only value is sent unqualified, and Exchange reads it in the mailbox timezone. A timestamp keeps the offset given. Event ranges read a date-only value in `timezone`, or UTC without one. Event times are reported in UTC as EWS returns them, plus `start_local` and `end_local` when `timezone` is given, for example `Thu 2026-11-05 16:00 CET`.

Attachment metadata uses compact `attachment_...` references under the same lifetime and account rules. Downloads create owner-only files, preserve the Exchange filename safely, choose a numbered filename rather than overwriting an existing file, and return the exact saved paths. A call supports up to 20 files, 25 MiB per file, and 50 MiB in total.

TLS certificate validation is mandatory by default. `--insecure-skip-verify` exists only for isolated testing and should not be used in production.

## MCP client configuration

Configure the MCP client to launch the compiled binary over standard input/output. Keep organization-specific values in the local TOML configuration, not in this repository.

## Security model

- Read-only EWS operations (`FindItem`, `GetItem`, `GetAttachment`, `FindFolder`, `GetFolder`, and `GetInboxRules`) are always available.
- Mutation EWS operations are registered only for capabilities explicitly listed in `mutable`.
- HTTPS required unless the explicitly unsafe test flag is enabled.
- Response bodies are size-limited.
- MCP mail searches default to 10 results and are capped at 25 messages per call. The standalone PDF exporter can request up to 100.
- Mail-folder listings default to 25 results and are capped at 100 folders per call.
- Credentials are not logged.
- Each account uses up to four EWS connections. NTLM authenticates a connection, so a request keeps one connection to itself for its whole handshake; concurrent requests no longer fail with HTTP 401.

Each rule `apply` call attempts up to `limit` planned messages (default and maximum 400). If `next_plan_token` is returned, call `apply` again with that token until `remaining` is zero. Continuations retain the original approved message IDs and rule fingerprint; they do not expand the plan or require another preview. Counts describe the current call. A transport failure can leave the last batch outcome uncertain; preview again to re-evaluate the remaining mail before retrying.
