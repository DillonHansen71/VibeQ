package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"vibeq/internal/bot"
	"vibeq/internal/config"
)

const mcpUsage = `vibeq [--repo path] mcp [options]

Connect an assistant to this project. The default is local standard
input/output and read-only access to the connection's own requests.

  --name "Grok Bot"       choose the bot's fixed requester name
  --profile grok-build     use the connection saved in /bots, by itself
  --branch main           choose the target branch (default current)
  --mode vibes            review plans first, or use vibing to start work
  --allow submit,reply    allow submission and guidance
  --deliver local         local delivery, review PRs or github merges
  --per-chat              isolate by Grok Bot conversation metadata
  --http 127.0.0.1:8214   enable authenticated HTTP at /mcp on loopback

Additional grants are history (past discussions), approve (plans and repairs),
diff (patches), revise (request edits to local changes), merge
(local delivery) and publish (GitHub PRs). GitHub merges need a separate
decision in VibeQ. HTTP requires a random VIBEQ_MCP_TOKEN of at least 32
characters. Run the VibeQ worker separately. See docs/bots.md.
`

func mcpCommand(repoFlag string, args []string) int {
	// Clear the reserved secret before any Git or tool subprocess starts.
	secret := os.Getenv("VIBEQ_MCP_TOKEN")
	if err := os.Unsetenv("VIBEQ_MCP_TOKEN"); err != nil {
		fmt.Fprintln(os.Stderr, "Could not isolate the connection secret.")
		return 1
	}
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var o bot.Options
	profile := fs.String("profile", "", "local profile chosen in /bots")
	fs.StringVar(&o.Name, "name", "VibeQ bot", "connection name")
	fs.StringVar(&o.Branch, "branch", "", "target branch")
	fs.StringVar(&o.Mode, "mode", config.Vibes, "vibes or vibing")
	fs.StringVar(&o.Delivery, "deliver", "local", "local, review or github")
	fs.BoolVar(&o.PerChat, "per-chat", false, "require Grok Bot conversation metadata")
	fs.Func("allow", "comma-separated grants", func(value string) error {
		for _, name := range strings.Split(value, ",") {
			o.Allow = append(o.Allow, strings.TrimSpace(name))
		}
		return nil
	})
	address := fs.String("http", "", "loopback address for HTTP")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(os.Stdout, mcpUsage)
			return 0
		}
		fmt.Fprint(os.Stderr, mcpUsage)
		return 1
	}
	fail := func(err error) int { fmt.Fprintln(os.Stderr, "vibeq mcp:", err); return 1 }
	var err error
	o.Repo, err = resolveRepo(repoFlag)
	if err != nil {
		return fail(err)
	}
	if *address != "" {
		o.Connection = "http"
	}
	var s *bot.Server
	if *profile != "" {
		if fs.NFlag() != 1 || (*profile != bot.GrokBuild && *profile != bot.Local) {
			return fail(errors.New("use --profile grok-build or --profile local on its own"))
		}
		p, readErr := bot.ReadProfile(o.Repo, *profile)
		if readErr != nil {
			return fail(readErr)
		}
		s, err = bot.OpenProfile(o.Repo, p)
	} else {
		s, err = bot.Open(o)
	}
	if err != nil {
		return fail(err)
	}
	defer s.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if *address == "" {
		err = s.Stdio(ctx)
	} else {
		h, err := s.Handler(secret)
		if err != nil {
			return fail(err)
		}
		ln, err := bot.Listen(*address)
		if err != nil {
			return fail(err)
		}
		defer ln.Close()
		fmt.Fprintf(os.Stderr, "VibeQ MCP listening at http://%s/mcp\n", ln.Addr())
		if err := bot.Serve(ctx, ln, h); err != nil {
			return fail(err)
		}
	}
	if err != nil && ctx.Err() == nil {
		return fail(err)
	}
	return 0
}
