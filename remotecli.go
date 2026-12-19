package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/aldan9610/llm-wiki-plugin-go/internal/remote"
)

// flagSet aliases the standard FlagSet for the helper signatures below.
type flagSet = flag.FlagSet

// cmdRemote dispatches the hosted-wiki client subcommands (wiki_remote.py).
func cmdRemote(args []string) error {
	if len(args) == 0 {
		remoteUsage(os.Stderr)
		os.Exit(2)
	}
	sub, rest := args[0], args[1:]
	ctx := context.Background()
	if sub == "-h" || sub == "--help" {
		remoteUsage(os.Stdout)
		return nil
	}
	var global remote.GlobalOptions
	var jsonOut bool
	fs := newFlagSet("llm-wiki remote "+sub, "")
	addRemoteGlobals(fs, &global, &jsonOut)

	switch sub {
	case "login":
		fs = newFlagSet("llm-wiki remote login", `Save a server URL and token. The server checks the token first.

Usage:
  llm-wiki remote login --url https://wiki.example.workers.dev --token lw_main_...`)
		var opts remote.LoginOptions
		addRemoteBase(fs, &opts.Global, &opts.JSON)
		fs.StringVar(&opts.LoginURL, "url", "", "Server URL, for example https://wiki.example.workers.dev.")
		fs.StringVar(&opts.Token, "token", "", "Token. Use '-' to read it from standard input.")
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) > 0 {
			fs.Usage()
			os.Exit(2)
		}
		return remote.LoginCommand(ctx, opts, os.Stdin, os.Stdout, os.Stderr)

	case "status":
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) > 0 {
			fs.Usage()
			os.Exit(2)
		}
		return remote.StatusCommand(ctx, global, jsonOut, os.Stdout, os.Stderr)

	case "wiki":
		return remoteWiki(ctx, fs, global, jsonOut, rest)

	case "token":
		return remoteToken(ctx, fs, global, jsonOut, rest)

	case "pair":
		var label, scopes string
		fs.StringVar(&label, "label", "", "Name of the agent that uses the code.")
		fs.StringVar(&scopes, "scopes", "", "Comma list: read, write, raw:write, admin.")
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if label == "" || scopes == "" {
			return &remote.UsageError{Message: "--label and --scopes are required."}
		}
		if len(positional) > 0 {
			fs.Usage()
			os.Exit(2)
		}
		return remote.PairCommand(ctx, global, label, scopes, jsonOut, os.Stdout, os.Stderr)

	case "import":
		fs = newFlagSet("llm-wiki remote import", `Copy a local wiki to the server. The command does not change the local wiki.

Usage:
  llm-wiki remote import <wiki-dir> [--raw <dir>] [--no-raw] [--dry-run] [--overwrite]
                          [--batch-files 25] [--batch-bytes 400000]

Run the command again after a failure. It continues from the last good batch.`)
		var opts remote.ImportOptions
		addRemoteGlobals(fs, &opts.Global, &opts.JSON)
		fs.StringVar(&opts.Raw, "raw", "", "Raw files folder. Default: <wiki-dir>/raw when it exists.")
		fs.BoolVar(&opts.NoRaw, "no-raw", false, "Do not upload raw files.")
		fs.BoolVar(&opts.DryRun, "dry-run", false, "Show the plan. Do not write to the server.")
		fs.IntVar(&opts.BatchFiles, "batch-files", 25, "Maximum pages in one commit (default 25).")
		fs.IntVar(&opts.BatchBytes, "batch-bytes", 400000, "Maximum bytes in one commit (default 400000).")
		fs.BoolVar(&opts.Overwrite, "overwrite", false, "Replace remote pages that differ from the local pages.")
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) != 1 {
			fs.Usage()
			os.Exit(2)
		}
		opts.WikiDir = positional[0]
		return remote.ImportCommand(ctx, opts, os.Stdout, os.Stderr)

	case "pull":
		var dir string
		var useGit bool
		var message string
		fs.StringVar(&dir, "dir", "", "Mirror folder. The command creates it when it does not exist.")
		fs.BoolVar(&useGit, "git", false, "Commit the changes when the folder is in a git repository.")
		fs.StringVar(&message, "message", "", "Git commit message.")
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) != 1 {
			fs.Usage()
			os.Exit(2)
		}
		return remote.PullCommand(ctx, global, positional[0], useGit, message, jsonOut, os.Stdout, os.Stderr)

	case "export":
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) != 1 {
			fs.Usage()
			os.Exit(2)
		}
		return remote.ExportCommand(ctx, global, positional[0], jsonOut, os.Stdout, os.Stderr)

	case "raw":
		return remoteRaw(ctx, fs, global, jsonOut, rest)

	case "search":
		var opts remote.SearchOptions
		var top, perPage int
		fs.StringVar(&opts.Query, "query", "", "Search text.")
		fs.IntVar(&top, "top", 0, "Number of results.")
		fs.StringVar(&opts.Type, "type", "", "Show only pages of this type.")
		fs.StringVar(&opts.Tag, "tag", "", "Show only pages with this tag.")
		fs.StringVar(&opts.Since, "since", "", "Show only pages updated on or after this date (YYYY-MM-DD).")
		fs.StringVar(&opts.Granularity, "granularity", "", "Return sections or pages.")
		fs.IntVar(&perPage, "per-page", 0, "Maximum sections from one page.")
		fs.BoolVar(&opts.Lexical, "lexical", false, "Use keyword search only.")
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) < 1 {
			fs.Usage()
			os.Exit(2)
		}
		opts.Query = positional[0]
		if top > 0 {
			opts.Top = &top
		}
		if perPage > 0 {
			opts.PerPage = &perPage
		}
		opts.JSON = jsonOut
		opts.Global = global
		return remote.SearchRemoteCommand(ctx, opts, os.Stdout, os.Stderr)

	case "read":
		var opts remote.ReadOptions
		var startLine, endLine int
		fs.StringVar(&opts.Heading, "heading", "", "Print only the section with this heading.")
		fs.IntVar(&startLine, "start-line", 0, "First line (1-based).")
		fs.IntVar(&endLine, "end-line", 0, "Last line (1-based).")
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) < 1 {
			fs.Usage()
			os.Exit(2)
		}
		opts.Paths = positional
		if startLine > 0 {
			opts.StartLine = &startLine
		}
		if endLine > 0 {
			opts.EndLine = &endLine
		}
		opts.JSON = jsonOut
		opts.Global = global
		return remote.ReadCommand(ctx, opts, os.Stdout, os.Stderr)

	case "commit":
		var opts remote.CommitOptions
		fs.StringVar(&opts.Message, "message", "", "Commit message.")
		fs.StringVar(&opts.Log, "log", "", "One line to add to log.md in the same commit.")
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) != 1 {
			fs.Usage()
			os.Exit(2)
		}
		opts.Ops = positional[0]
		opts.JSON = jsonOut
		opts.Global = global
		return remote.CommitCommand(ctx, opts, os.Stdin, os.Stdout, os.Stderr)

	case "history":
		var opts remote.HistoryOptions
		var limit, beforeSeq, rev int
		var diff twoInts
		fs.IntVar(&limit, "limit", 0, "Maximum number of commits.")
		fs.IntVar(&beforeSeq, "before-seq", 0, "Show commits before this seq.")
		fs.Var(&diff, "diff", "Show the diff between two revisions of the page (FROM TO).")
		fs.IntVar(&rev, "rev", 0, "Print this revision of the page.")
		fs.StringVar(&opts.Revert, "revert", "", "Revert this commit with a new commit.")
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) > 0 {
			opts.Path = positional[0]
		}
		if limit > 0 {
			opts.Limit = &limit
		}
		if beforeSeq > 0 {
			opts.BeforeSeq = &beforeSeq
		}
		if rev > 0 {
			opts.Rev = &rev
		}
		if diff[0] != 0 || diff[1] != 0 {
			opts.Diff = []int{diff[0], diff[1]}
		}
		opts.JSON = jsonOut
		opts.Global = global
		return remote.HistoryCommand(ctx, opts, os.Stdout, os.Stderr)

	case "lint":
		var staleDays int
		fs.IntVar(&staleDays, "stale-days", 0, "Report pages older than this number of days.")
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) > 0 {
			fs.Usage()
			os.Exit(2)
		}
		var opts remote.LintOptions
		opts.Global = global
		opts.JSON = jsonOut
		if staleDays > 0 {
			opts.StaleDays = &staleDays
		}
		return remote.LintRemoteCommand(ctx, opts, os.Stdout, os.Stderr)

	case "stats":
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) > 0 {
			fs.Usage()
			os.Exit(2)
		}
		return remote.StatsCommand(ctx, global, jsonOut, os.Stdout, os.Stderr)

	case "graph":
		var opts remote.GraphOptions
		var depth, limit, maxDepth int
		fs.StringVar(&opts.Op, "op", "", "Graph operation.")
		fs.IntVar(&depth, "depth", 0, "Depth for neighbors.")
		fs.StringVar(&opts.Predicate, "predicate", "", "Show only edges with this predicate.")
		fs.StringVar(&opts.Node, "node", "", "Show only edges of this node (edges).")
		fs.StringVar(&opts.Status, "status", "", "Show only edges with this status (edges).")
		fs.IntVar(&limit, "limit", 0, "Maximum number of edges.")
		fs.IntVar(&maxDepth, "max-depth", 0, "Maximum path length (path).")
		fs.StringVar(&opts.Format, "format", "jsonl", "Export format (jsonl, graphml).")
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) < 1 {
			fs.Usage()
			os.Exit(2)
		}
		if opts.Op == "" {
			opts.Op = positional[0]
			opts.Args = positional[1:]
		} else {
			opts.Args = positional
		}
		if depth > 0 {
			opts.Depth = &depth
		}
		if limit > 0 {
			opts.Limit = &limit
		}
		if maxDepth > 0 {
			opts.MaxDepth = &maxDepth
		}
		opts.JSON = jsonOut
		opts.Global = global
		return remote.GraphRemoteCommand(ctx, opts, os.Stdout, os.Stderr)

	case "review":
		var opts remote.ReviewOptions
		fs.StringVar(&opts.Resolve, "resolve", "", "Resolve this review flag.")
		fs.StringVar(&opts.Status, "status", "", "New status for --resolve (accepted|dismissed).")
		fs.StringVar(&opts.Show, "show", "open", "Flags to list (open|accepted|dismissed|all).")
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) > 0 {
			fs.Usage()
			os.Exit(2)
		}
		opts.JSON = jsonOut
		opts.Global = global
		return remote.ReviewCommand(ctx, opts, os.Stdout, os.Stderr)

	case "settings":
		var sets stringList
		fs.Var(&sets, "set", "Change one setting, for example decisions.enabled=true. Repeatable.")
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) > 0 {
			fs.Usage()
			os.Exit(2)
		}
		return remote.SettingsCommand(ctx, global, sets, jsonOut, os.Stdout, os.Stderr)

	case "mcp-config":
		var opts remote.MCPConfigOptions
		fs.StringVar(&opts.Name, "name", "llm-wiki", "Server name in the client config (default llm-wiki).")
		fs.BoolVar(&opts.ShowToken, "show-token", false, "Put the token in the output. Do not share the output.")
		positional, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if len(positional) != 1 {
			fs.Usage()
			os.Exit(2)
		}
		opts.Client = positional[0]
		opts.JSON = jsonOut
		opts.Global = global
		return remote.MCPConfigCommand(ctx, opts, os.Stdout, os.Stderr)

	default:
		fmt.Fprintf(os.Stderr, "llm-wiki remote: unknown subcommand %q\n\n", sub)
		remoteUsage(os.Stderr)
		os.Exit(2)
	}
	return nil
}

func remoteWiki(ctx context.Context, fs *flagSet, global remote.GlobalOptions, jsonOut bool, args []string) error {
	positional, err := parseMixed(fs, args)
	if err != nil {
		return err
	}
	if len(positional) < 1 {
		fs.Usage()
		os.Exit(2)
	}
	action := positional[0]
	id := ""
	if len(positional) > 1 {
		id = positional[1]
	}
	return remote.WikiCommand(ctx, global, action, id, jsonOut, os.Stdout, os.Stderr)
}

func remoteToken(ctx context.Context, fs *flagSet, global remote.GlobalOptions, jsonOut bool, args []string) error {
	var label, scopes string
	fs.StringVar(&label, "label", "", "Name of the agent that uses the token.")
	fs.StringVar(&scopes, "scopes", "", "Comma list: read, write, raw:write, admin.")
	positional, err := parseMixed(fs, args)
	if err != nil {
		return err
	}
	if len(positional) < 1 {
		fs.Usage()
		os.Exit(2)
	}
	action := positional[0]
	id := ""
	if len(positional) > 1 {
		id = positional[1]
	}
	return remote.TokenCommand(ctx, global, action, id, label, scopes, jsonOut, os.Stdout, os.Stderr)
}

func remoteRaw(ctx context.Context, fs *flagSet, global remote.GlobalOptions, jsonOut bool, args []string) error {
	var file, asPath, contentType, path, output, prefix string
	fs.StringVar(&file, "file", "", "Local file (put).")
	fs.StringVar(&asPath, "as", "", "Path on the server. Default: the file name.")
	fs.StringVar(&contentType, "content-type", "", "Content type. Default: from the file name.")
	fs.StringVar(&path, "path", "", "Path on the server (get).")
	fs.StringVar(&output, "o", "", "Output file. Default: standard output.")
	fs.StringVar(&output, "output", "", "Output file. Default: standard output.")
	fs.StringVar(&prefix, "prefix", "", "Show only paths that start with this text.")
	positional, err := parseMixed(fs, args)
	if err != nil {
		return err
	}
	if len(positional) < 2 {
		fs.Usage()
		os.Exit(2)
	}
	action := positional[0]
	arg := positional[1]
	switch action {
	case "put":
		file = arg
	case "get":
		path = arg
	default: // ls
		if arg != "" {
			prefix = arg
		}
	}
	return remote.RawCommand(ctx, global, action, file, asPath, contentType, path, output, prefix, jsonOut, os.Stdout, os.Stderr)
}

// addRemoteBase registers the flags every remote subcommand accepts
// (the argparse "base" parser: --json, --profile, --wiki).
func addRemoteBase(fs *flagSet, global *remote.GlobalOptions, jsonOut *bool) {
	fs.BoolVar(jsonOut, "json", false, "Print JSON output.")
	fs.StringVar(&global.Profile, "profile", "", "Use this saved profile.")
	fs.StringVar(&global.Wiki, "wiki", "", "Select this wiki (admin token only).")
}

// addRemoteGlobals registers the shared connection flags (the argparse
// "common" parser: base plus --url).
func addRemoteGlobals(fs *flagSet, global *remote.GlobalOptions, jsonOut *bool) {
	addRemoteBase(fs, global, jsonOut)
	fs.StringVar(&global.URL, "url", "", "Use this server URL.")
}

func remoteUsage(w *os.File) {
	fmt.Fprint(w, `Usage: llm-wiki remote <command> [options]

Connect to a hosted LLM Wiki server. Move, mirror, export, and search a wiki.

Commands:
  login       Save a server URL and token
  status      Show the server, the wiki, and your access
  wiki        Create or list wikis (deployment admin)
  token       Create, list, or revoke agent tokens (admin)
  pair        Create a one-time pairing code for OAuth sign-in (admin)
  import      Copy a local wiki to the server
  pull        Copy server changes into a local mirror folder
  export      Save all pages in a .tar.gz file
  raw         Upload, download, or list raw files
  search      Search the wiki
  read        Print one or more pages
  commit      Send a commit from a JSON file (exit code 3 on conflict)
  history     Show commits, a diff, or an old revision; revert a commit
  lint        Check the wiki for structure and graph problems
  stats       Show wiki size, page types, and link density
  graph       Query the knowledge graph
  review      List or resolve review flags
  settings    Show or change wiki settings
  mcp-config  Print MCP configuration for an agent client

Configuration:
  ~/.config/llm-wiki/remote.json (mode 0600)
  Environment: LLM_WIKI_URL, LLM_WIKI_TOKEN, LLM_WIKI_CONFIG
  An explicit --profile wins over the environment. The environment wins
  over the default profile.

Exit codes: 0 success, 1 failure, 2 usage error, 3 conflict.
`)
}
