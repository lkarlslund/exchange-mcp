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

Configuration is supplied at runtime and must not be committed:

```sh
export EXCHANGE_EWS_URL='https://mail.example.com/EWS/Exchange.asmx'
export EXCHANGE_USERNAME='EXAMPLE\\username'
export EXCHANGE_PASSWORD='...'
export EXCHANGE_MAILBOX='username@example.com' # optional
./exchange-mcp
```

The URL and username can also be supplied using `--ews-url` and `--username`. Passwords are deliberately accepted only through the environment. Prefer injecting `EXCHANGE_PASSWORD` from a desktop keyring or process supervisor rather than saving it in a shell profile.

TLS certificate validation is mandatory by default. `--insecure-skip-verify` exists only for isolated testing and should not be used in production.

## MCP client configuration

Configure the MCP client to launch the compiled binary over standard input/output and provide the environment variables above. Keep organization-specific values in the local MCP configuration, not in this repository.

## Security model

- Read-only EWS operations (`FindItem`, `GetItem`, and `FindFolder`) only.
- HTTPS required unless the explicitly unsafe test flag is enabled.
- Response bodies are size-limited.
- Search results are capped at 100 messages per call.
- Credentials are not logged.
