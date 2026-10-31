package ews

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Azure/go-ntlmssp"
)

const (
	soapNS  = "http://schemas.xmlsoap.org/soap/envelope/"
	typesNS = "http://schemas.microsoft.com/exchange/services/2006/types"
	msgNS   = "http://schemas.microsoft.com/exchange/services/2006/messages"
)

// connectionCount bounds concurrent EWS requests per account.
const connectionCount = 4

type Client struct {
	url      string
	username string
	password string
	mailbox  string
	// connections holds single-connection HTTP clients. NTLM authenticates a
	// TCP connection, not a request: its negotiate, challenge, and
	// authenticate legs must travel on one connection. With a shared
	// transport, concurrent requests took over each other's half-finished
	// handshakes and Exchange answered 401. A request therefore checks out a
	// client, whose transport holds at most one connection, for its whole
	// exchange.
	connections chan *http.Client
}

func New(endpoint, username, password, mailbox string, insecureSkipVerify bool) *Client {
	c := &Client{
		url: endpoint, username: username, password: password, mailbox: mailbox,
		connections: make(chan *http.Client, connectionCount),
	}
	for range connectionCount {
		transport := &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: insecureSkipVerify}, //nolint:gosec -- explicit opt-in
			MaxConnsPerHost:     1,
			MaxIdleConnsPerHost: 1,
			IdleConnTimeout:     90 * time.Second,
		}
		c.connections <- &http.Client{Transport: ntlmssp.Negotiator{RoundTripper: transport}, Timeout: 45 * time.Second}
	}
	return c
}

func (c *Client) do(ctx context.Context, action, body string, out any) error {
	return c.doWithLimit(ctx, action, body, out, 16<<20)
}

func (c *Client) doWithLimit(ctx context.Context, action, body string, out any, responseLimit int64) error {
	envelope := `<?xml version="1.0" encoding="utf-8"?>` +
		`<s:Envelope xmlns:s="` + soapNS + `" xmlns:t="` + typesNS + `" xmlns:m="` + msgNS + `">` +
		`<s:Header><t:RequestServerVersion Version="Exchange2016"/></s:Header><s:Body>` + body + `</s:Body></s:Envelope>`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewBufferString(envelope))
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.username, c.password)
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", "\"http://schemas.microsoft.com/exchange/services/2006/messages/"+action+"\"")
	req.Header.Set("User-Agent", "exchange-mcp/0.1")
	if c.mailbox != "" {
		req.Header.Set("X-AnchorMailbox", c.mailbox)
	}

	data, resp, err := c.roundTrip(req, responseLimit)
	if err != nil {
		return err
	}
	if int64(len(data)) > responseLimit {
		return fmt.Errorf("EWS response exceeds %d bytes", responseLimit)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("EWS returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if err := xml.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode EWS response: %w", err)
	}
	if fault := responseFault(data); fault != "" {
		return errors.New(fault)
	}
	return nil
}

// roundTrip sends req on a connection no other request is using and reads the
// whole response before releasing it, so the connection is idle and
// reusable when the next request takes it.
func (c *Client) roundTrip(req *http.Request, responseLimit int64) ([]byte, *http.Response, error) {
	var client *http.Client
	select {
	case client = <-c.connections:
	case <-req.Context().Done():
		return nil, nil, req.Context().Err()
	}
	defer func() { c.connections <- client }()
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("EWS request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	if err != nil {
		return nil, nil, err
	}
	return data, resp, nil
}

type soapFaultEnvelope struct {
	Body struct {
		Fault struct {
			FaultString string `xml:"faultstring"`
		} `xml:"Fault"`
	} `xml:"Body"`
}

func responseFault(data []byte) string {
	var envelope soapFaultEnvelope
	if xml.Unmarshal(data, &envelope) == nil && envelope.Body.Fault.FaultString != "" {
		return "EWS SOAP fault: " + envelope.Body.Fault.FaultString
	}
	return ""
}

func escape(value string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(value))
	return b.String()
}
