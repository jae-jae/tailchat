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
	"tailchat/internal/model"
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

// maybeRunCLI dispatches headless CLI subcommands ("send", "channels", and "mcp") without starting the GUI.
// GUI flags (like -data-dir, -name, or macOS -psn_*) return handled=false so normal app startup proceeds.
func maybeRunCLI(args []string, stdin io.Reader, stdout, stderr io.Writer, defaultDataDir string) (exitCode int, handled bool) {
	if len(args) == 0 {
		return 0, false
	}
	switch args[0] {
	case "send":
		return runSendCLI(args[1:], stdin, stdout, stderr, defaultDataDir), true
	case "channels":
		return runChannelsCLI(args[1:], stdout, stderr, defaultDataDir), true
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
		channel string
		dataDir string
		asJSON  bool
	)
	fs.Var(&files, "file", "local file path to send (repeatable)")
	fs.Var(&files, "f", "local file path to send (shorthand, repeatable)")
	fs.StringVar(&channel, "channel", "", "target channel ID or name (defaults to default channel)")
	fs.StringVar(&channel, "c", "", "target channel ID or name (shorthand)")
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
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	var results []*aiapi.SendResult
	if strings.TrimSpace(text) != "" {
		res, err := client.SendTextInChannel(ctx, channel, text)
		if err != nil {
			fmt.Fprintf(stderr, "tailchat send: %v\n", err)
			return 1
		}
		results = append(results, res)
	}
	for _, f := range files {
		res, err := client.SendFileInChannel(ctx, channel, f)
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
		chTag := formatChannelTag(res)
		if res.Kind == "file" {
			fmt.Fprintf(stdout, "Sent file %q (%d bytes, %smsg_id=%s, online_peers=%d)\n", res.FileName, res.FileSize, chTag, res.MsgID, res.OnlinePeers)
		} else {
			fmt.Fprintf(stdout, "Sent text (%smsg_id=%s, online_peers=%d)\n", chTag, res.MsgID, res.OnlinePeers)
		}
	}
	return 0
}

func formatChannelTag(res *aiapi.SendResult) string {
	if res == nil || res.ChannelID == "" || res.ChannelID == model.DefaultChannelID {
		return ""
	}
	if res.ChannelName != "" && res.ChannelName != res.ChannelID {
		return fmt.Sprintf("channel=%s (%s), ", res.ChannelName, res.ChannelID)
	}
	return fmt.Sprintf("channel=%s, ", res.ChannelID)
}

func runChannelsCLI(args []string, stdout, stderr io.Writer, defaultDataDir string) int {
	fs := flag.NewFlagSet("channels", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		dataDir string
		asJSON  bool
	)
	fs.StringVar(&dataDir, "data-dir", defaultDataDir, "TailChat data directory containing ai-api.json")
	fs.BoolVar(&asJSON, "json", false, "output JSON result")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage:\n  tailchat channels [flags]\n\nFlags:\n")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	info, err := aiapi.ResolveEndpoint(dataDir)
	if err != nil {
		fmt.Fprintf(stderr, "tailchat channels: %v\n", err)
		return 1
	}
	client := aiapi.NewClient(info)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	channels, err := client.ListChannels(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "tailchat channels: %v\n", err)
		return 1
	}

	if asJSON {
		_ = json.NewEncoder(stdout).Encode(aiapi.ChannelsResponse{
			OK:       true,
			Channels: channels,
		})
		return 0
	}

	if len(channels) == 0 {
		fmt.Fprintln(stdout, "No joined channels.")
		return 0
	}
	for _, ch := range channels {
		tag := ""
		if ch.IsDefault {
			tag = " [default]"
		}
		fmt.Fprintf(stdout, "%s\t%s\tmembers=%d%s\n", ch.ChannelID, ch.Name, ch.MemberCount, tag)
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
