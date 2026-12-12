package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"tailchat/internal/aiapi"
	"tailchat/internal/updater"
)

type multiStringFlag []string

func (m *multiStringFlag) String() string {
	return strings.Join(*m, ",")
}

func (m *multiStringFlag) Set(val string) error {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return errors.New("file path cannot be empty")
	}
	*m = append(*m, trimmed)
	return nil
}

// maybeRunCLI dispatches headless CLI subcommands ("send" and "mcp") without starting the GUI.
// GUI flags (like -data-dir, -name, or macOS -psn_*) return handled=false so normal app startup proceeds.
func maybeRunCLI(args []string, stdin io.Reader, stdout, stderr io.Writer, defaultDataDir string) (exitCode int, handled bool) {
	if len(args) == 0 {
		return 0, false
	}
	switch args[0] {
	case "send":
		return runSendCLI(args[1:], stdin, stdout, stderr, defaultDataDir), true
	case "mcp":
		return runMCPCLI(args[1:], stdin, stdout, stderr, defaultDataDir), true
	default:
		return 0, false
	}
}

func runSendCLI(args []string, stdin io.Reader, stdout, stderr io.Writer, defaultDataDir string) int {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		files   multiStringFlag
		dataDir string
		asJSON  bool
	)
	fs.Var(&files, "file", "local file path to send (repeatable)")
	fs.Var(&files, "f", "local file path to send (shorthand, repeatable)")
	fs.StringVar(&dataDir, "data-dir", defaultDataDir, "TailChat data directory containing ai-api.json")
	fs.BoolVar(&asJSON, "json", false, "output JSON result")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage:\n  tailchat send [flags] <text | ->\n  tailchat send [flags] -f <path> [-f <path>...]\n\nFlags:\n")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	pos := fs.Args()
	var text string
	if len(pos) == 1 && pos[0] == "-" {
		raw, err := io.ReadAll(io.LimitReader(stdin, aiapi.MaxTextBytes+1))
		if err != nil {
			fmt.Fprintf(stderr, "tailchat send: read stdin: %v\n", err)
			return 1
		}
		if len(raw) > aiapi.MaxTextBytes {
			fmt.Fprintf(stderr, "tailchat send: stdin text exceeds %d bytes limit\n", aiapi.MaxTextBytes)
			return 1
		}
		text = string(raw)
	} else if len(pos) > 0 {
		text = strings.Join(pos, " ")
	}

	if strings.TrimSpace(text) == "" && len(files) == 0 {
		fs.Usage()
		return 2
	}

	info, err := aiapi.ResolveEndpoint(dataDir)
	if err != nil {
		fmt.Fprintf(stderr, "tailchat send: %v\n", err)
		return 1
	}
	client := aiapi.NewClient(info)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var results []*aiapi.SendResult
	if strings.TrimSpace(text) != "" {
		res, err := client.SendText(ctx, text)
		if err != nil {
			fmt.Fprintf(stderr, "tailchat send: %v\n", err)
			return 1
		}
		results = append(results, res)
	}
	for _, f := range files {
		res, err := client.SendFile(ctx, f)
		if err != nil {
			fmt.Fprintf(stderr, "tailchat send (%s): %v\n", f, err)
			return 1
		}
		results = append(results, res)
	}

	if asJSON {
		enc := json.NewEncoder(stdout)
		if len(results) == 1 {
			_ = enc.Encode(results[0])
		} else {
			_ = enc.Encode(results)
		}
		return 0
	}

	for _, res := range results {
		if res.Kind == "file" {
			fmt.Fprintf(stdout, "Sent file %q (%d bytes, msg_id=%s, online_peers=%d)\n", res.FileName, res.FileSize, res.MsgID, res.OnlinePeers)
		} else {
			fmt.Fprintf(stdout, "Sent text (msg_id=%s, online_peers=%d)\n", res.MsgID, res.OnlinePeers)
		}
	}
	return 0
}

func runMCPCLI(args []string, stdin io.Reader, stdout, stderr io.Writer, defaultDataDir string) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var dataDir string
	fs.StringVar(&dataDir, "data-dir", defaultDataDir, "TailChat data directory containing ai-api.json")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := aiapi.ServeStdioMCP(ctx, stdin, stdout, aiapi.StdioOptions{
		DataDir: dataDir,
		Version: updater.FallbackVersion,
	}); err != nil {
		fmt.Fprintf(stderr, "tailchat mcp: %v\n", err)
		return 1
	}
	return 0
}
