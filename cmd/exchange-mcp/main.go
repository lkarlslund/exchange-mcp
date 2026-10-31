package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"example.com/exchange-mcp/internal/config"
	"example.com/exchange-mcp/internal/ews"
	mcptools "example.com/exchange-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	clients := make(map[string]*ews.Client, len(cfg.Accounts))
	for name, account := range cfg.Accounts {
		clients[name] = ews.New(account.EWSURL, account.Username, account.Password, account.Mailbox, cfg.InsecureSkipVerify)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "exchange-mcp", Version: "0.1.0"}, nil)
	mcptools.Register(server, clients, cfg.DefaultAccount, mcptools.MutableScopes{
		Mailbox: cfg.IsMutable("mailbox"), Calendar: cfg.IsMutable("calendar"), Contacts: cfg.IsMutable("contacts"),
		Rules: cfg.IsMutable("rules"),
	})
	// The MCP client stops the server with SIGTERM; treat that, like a
	// closed stdin, as a normal shutdown rather than dying by the signal.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
