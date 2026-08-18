package main

import (
	"context"
	"log"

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
	client := ews.New(cfg.EWSURL, cfg.Username, cfg.Password, cfg.Mailbox, cfg.InsecureSkipVerify)
	server := mcp.NewServer(&mcp.Implementation{Name: "exchange-mcp", Version: "0.1.0"}, nil)
	mcptools.Register(server, client, cfg.MutationsEnabled)
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
