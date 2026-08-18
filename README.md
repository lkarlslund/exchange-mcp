# Exchange MCP

A small, read-only Model Context Protocol server for searching an on-premises Microsoft Exchange mailbox through Exchange Web Services (EWS).

The server exposes only three tools:

- `search_mail` searches mail and returns metadata and previews.
- `get_message` reads one message returned by a search.
- `list_mail_folders` lists mailbox folders.

It has no tools for sending, deleting, moving, or updating mailbox data.

## Requirements

- Go 1.26 or newer
- An on-premises Exchange server with EWS and NTLM enabled
- Network access to the EWS HTTPS endpoint

## Build

```sh
go build ./cmd/exchange-mcp
```

## Configuration

The default credential file follows the XDG Base Directory convention: `$XDG_CONFIG_HOME/exchange-mcp/.env`, or `~/.config/exchange-mcp/.env` when `XDG_CONFIG_HOME` is unset. Create it with owner-only permissions:

```sh
mkdir -p ~/.config/exchange-mcp
install -m 600 /dev/null ~/.config/exchange-mcp/.env
```

Then edit that file and add:

```dotenv
EXCHANGE_EWS_URL=https://mail.example.com/EWS/Exchange.asmx
EXCHANGE_USERNAME=EXAMPLE\\username
EXCHANGE_PASSWORD=replace-with-password
EXCHANGE_MAILBOX=username@example.com
```

`EXCHANGE_MAILBOX` is optional. The server refuses to read a Unix environment file that is accessible by group or other users. Set `EXCHANGE_MCP_ENV_FILE` to use a different file location.

Values already present in the process environment take precedence over the file. The URL and username can also be supplied using `--ews-url` and `--username`. Do not embed credentials in the EWS URL: URLs are frequently exposed in logs and diagnostics, and URL user information is not a suitable way to configure NTLM.

TLS certificate validation is mandatory by default. `--insecure-skip-verify` exists only for isolated testing and should not be used in production.

## MCP client configuration

Configure the MCP client to launch the compiled binary over standard input/output and provide the environment variables above. Keep organization-specific values in the local MCP configuration, not in this repository.

## Security model

- Read-only EWS operations (`FindItem`, `GetItem`, and `FindFolder`) only.
- HTTPS required unless the explicitly unsafe test flag is enabled.
- Response bodies are size-limited.
- Search results are capped at 100 messages per call.
- Credentials are not logged.
