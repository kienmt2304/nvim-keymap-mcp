package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"nvim-keymap/internal/config"
	"nvim-keymap/internal/index"
	"nvim-keymap/internal/mcpserver"
)

func main() {
	// MCP stdio servers must never write logs to stdout.
	log.SetOutput(os.Stderr)
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	var (
		configDir      string
		dataDir        string
		appName        string
		nvimBin        string
		defaultRuntime bool
		runtimeTimeout time.Duration
		showVersion    bool
	)

	flag.StringVar(&configDir, "config-dir", "", "Path to Neovim config directory (defaults to $XDG_CONFIG_HOME/$NVIM_APPNAME or ~/.config/nvim)")
	flag.StringVar(&dataDir, "data-dir", "", "Path to Neovim data directory containing lazy/ plugins (defaults to $XDG_DATA_HOME/$NVIM_APPNAME or ~/.local/share/nvim)")
	flag.StringVar(&appName, "appname", "", "Neovim NVIM_APPNAME (defaults to $NVIM_APPNAME or 'nvim')")
	flag.StringVar(&nvimBin, "nvim-bin", "", "Path to nvim binary for optional headless runtime extraction (default 'nvim')")
	flag.BoolVar(&defaultRuntime, "runtime", false, "Enable headless Neovim runtime extraction by default on all queries")
	flag.DurationVar(&runtimeTimeout, "runtime-timeout", 8*time.Second, "Timeout for headless Neovim runtime extraction")
	flag.BoolVar(&showVersion, "version", false, "Print version and exit")
	flag.Parse()

	if showVersion {
		fmt.Printf("%s v%s\n", mcpserver.ServerName, mcpserver.ServerVersion)
		return
	}

	paths := config.Resolve(config.Options{
		AppName:   appName,
		ConfigDir: configDir,
		DataDir:   dataDir,
		NvimBin:   nvimBin,
	})

	idx := index.New(index.Options{
		Paths:          paths,
		DefaultRuntime: defaultRuntime,
		RuntimeTimeout: runtimeTimeout,
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Optional CLI utility subcommands for quick local inspection/debugging
	args := flag.Args()
	if len(args) > 0 && args[0] != "serve" {
		runCLI(ctx, idx, args)
		return
	}

	server := mcpserver.New(idx)
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil {
		log.Fatalf("mcp server error: %v", err)
	}
}

func runCLI(ctx context.Context, idx *index.Index, args []string) {
	switch args[0] {
	case "info":
		printJSON(idx.GetStats(ctx, true))
	case "search":
		fs := flag.NewFlagSet("search", flag.ExitOnError)
		query := fs.String("q", "", "Search query")
		lhs := fs.String("lhs", "", "Key / prefix filter")
		mode := fs.String("mode", "", "Mode filter")
		source := fs.String("source", "all", "Source filter (all|user|lazyvim|plugin|runtime)")
		plugin := fs.String("plugin", "", "Plugin filter")
		rt := fs.Bool("runtime", false, "Include headless nvim runtime keymaps")
		extras := fs.Bool("all-extras", false, "Include disabled LazyVim extras")
		limit := fs.Int("limit", 50, "Result limit")
		_ = fs.Parse(args[1:])
		if *query == "" && fs.NArg() > 0 {
			*query = fs.Arg(0)
		}
		printJSON(idx.Search(ctx, index.SearchOptions{
			Query:                 *query,
			LHS:                   *lhs,
			Mode:                  *mode,
			Source:                *source,
			Plugin:                *plugin,
			IncludeRuntime:        *rt,
			IncludeDisabledExtras: *extras,
			Limit:                 *limit,
		}))
	case "lookup":
		fs := flag.NewFlagSet("lookup", flag.ExitOnError)
		mode := fs.String("mode", "", "Mode filter")
		rt := fs.Bool("runtime", false, "Include headless nvim runtime keymaps")
		_ = fs.Parse(args[1:])
		if fs.NArg() == 0 {
			fmt.Fprintln(os.Stderr, "usage: nvim-keymap lookup [--mode n] [--runtime] <key>")
			os.Exit(2)
		}
		printJSON(idx.LookupKey(ctx, index.LookupOptions{
			Key:            fs.Arg(0),
			Mode:           *mode,
			IncludeRuntime: *rt,
		}))
	case "plugins":
		fs := flag.NewFlagSet("plugins", flag.ExitOnError)
		rt := fs.Bool("runtime", false, "Include headless nvim runtime keymaps")
		extras := fs.Bool("all-extras", false, "Include disabled LazyVim extras")
		_ = fs.Parse(args[1:])
		printJSON(idx.ListPlugins(ctx, *extras, *rt))
	case "conflicts":
		fs := flag.NewFlagSet("conflicts", flag.ExitOnError)
		mode := fs.String("mode", "", "Mode filter")
		prefix := fs.Bool("prefix", false, "Include prefix conflicts")
		rt := fs.Bool("runtime", false, "Include headless nvim runtime keymaps")
		limit := fs.Int("limit", 50, "Result limit")
		_ = fs.Parse(args[1:])
		printJSON(idx.FindConflicts(ctx, index.ConflictOptions{
			Mode:           *mode,
			IncludePrefix:  *prefix,
			IncludeRuntime: *rt,
			Limit:          *limit,
		}))
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (expected: serve, info, search, lookup, plugins, conflicts)\n", args[0])
		os.Exit(2)
	}
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		log.Fatalf("json encode: %v", err)
	}
}
