package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/pblumer/atlas/api"
	"github.com/pblumer/atlas/connector/mcptool"
	"github.com/pblumer/atlas/internal/mcphost"
)

// runMCPChat is `atlas mcp-chat`: a question-and-answer session in which a language
// model behind an OpenAI-compatible gateway operates an Atlas server through its MCP
// tools (ADR-draft-mcp-chat-host).
//
// The model is configured exactly as an agent Worker's is — ATLAS_AGENT_<NAME>_* — so
// a gateway set up for processes is usable here without a second configuration, and an
// OAuth2 client (KOBY's AI Gateway behind Keycloak) is exchanged for tokens the same way.
func runMCPChat(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return runMCPChatOn(ctx, args, os.Getenv, os.Stdin, os.Stdout, os.Stderr)
}

// runMCPChatOn is runMCPChat with its environment and streams supplied, so a test can
// drive the real flag parsing and wiring against httptest servers.
func runMCPChatOn(ctx context.Context, args []string, env func(string) string, in io.Reader, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("mcp-chat", flag.ContinueOnError)
	fs.SetOutput(errOut)
	server := fs.String("server", orDefault(env("ATLAS_SERVER"), "http://localhost:8080"),
		"base URL of the atlas server whose MCP endpoint (<server>/mcp) is offered to the model (or ATLAS_SERVER)")
	token := fs.String("token", env("ATLAS_TOKEN"),
		"bearer token for the atlas server, when it requires authentication; an API token needs the mcp scope (or ATLAS_TOKEN)")
	tlsCA := fs.String("tls-ca", env("ATLAS_TLS_CA"),
		"PEM bundle of certificate authorities to trust in addition to the host's, for an https server or gateway with an internal CA (or ATLAS_TLS_CA)")
	agentName := fs.String("agent", env("ATLAS_CHAT_AGENT"),
		"name of the model configuration to use: ATLAS_AGENT_<NAME>_PROTOCOL=chat-completions, _ENDPOINT, _MODEL and _API_KEY or _TOKEN_URL/_CLIENT_ID/_CLIENT_SECRET (or ATLAS_CHAT_AGENT)")
	tools := fs.String("tools", "",
		"comma-separated tool-name patterns to offer the model, e.g. atlas_list_*,atlas_get_task; empty offers the read-only default")
	yes := fs.Bool("yes", false,
		"run tools that may write without asking first; without it each such call is confirmed on the terminal")
	prompt := fs.String("prompt", "", "ask this one question, print the answer and exit, instead of an interactive session")
	maxRounds := fs.Int("max-rounds", 20, "most model calls one question may take")
	quiet := fs.Bool("quiet", false, "do not print the tool calls as they run")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*agentName) == "" {
		return errors.New("name the model configuration with --agent (or ATLAS_CHAT_AGENT)")
	}
	model, err := mcphost.ModelFromEnv(env, *agentName)
	if err != nil {
		return err
	}
	roots, err := trustPool(*tlsCA)
	if err != nil {
		return err
	}
	var httpc *http.Client
	if roots != nil {
		httpc = &http.Client{Timeout: 2 * time.Minute, Transport: &http.Transport{
			Proxy:           http.ProxyFromEnvironment,
			TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		}}
		model.Client = httpc
	}
	bearer := strings.TrimSpace(*token)
	mcpClient := &mcptool.Client{
		Endpoint:      strings.TrimRight(strings.TrimSpace(*server), "/") + "/mcp",
		HTTP:          httpc,
		ClientVersion: api.Build().Version,
		Authorize: func(h http.Header) error {
			if bearer != "" {
				h.Set("Authorization", "Bearer "+bearer)
			}
			return nil
		},
	}

	reader := bufio.NewReader(in)
	cfg := mcphost.Config{
		Model: model, Tools: mcpClient, Allow: splitList(*tools), MaxRounds: *maxRounds,
	}
	if !*quiet {
		cfg.Trace = errOut
	}
	if !*yes {
		cfg.Confirm = func(tool string, arguments map[string]any) bool {
			shown, _ := json.Marshal(arguments)
			fmt.Fprintf(errOut, "? run %s %s? [y/N] ", tool, shown)
			line, _ := reader.ReadString('\n')
			switch strings.ToLower(strings.TrimSpace(line)) {
			case "y", "yes", "j", "ja":
				return true
			}
			return false
		}
	}
	host, err := mcphost.New(ctx, cfg)
	if err != nil {
		return err
	}

	if *prompt != "" {
		answer, err := host.Ask(ctx, *prompt)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, answer)
		return nil
	}

	fmt.Fprintf(errOut, "atlas mcp-chat: %s via %s, %d tools. An empty line or Ctrl-D ends the session.\n",
		model.Model, mcpClient.Endpoint, len(host.Offered()))
	for {
		fmt.Fprint(errOut, "> ")
		line, err := reader.ReadString('\n')
		question := strings.TrimSpace(line)
		if question == "" {
			return nil
		}
		answer, askErr := host.Ask(ctx, question)
		if askErr != nil {
			if ctx.Err() != nil {
				return nil
			}
			fmt.Fprintln(errOut, "error:", askErr)
		} else {
			fmt.Fprintln(out, answer)
		}
		if err != nil {
			return nil
		}
	}
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return strings.TrimSpace(v)
}
