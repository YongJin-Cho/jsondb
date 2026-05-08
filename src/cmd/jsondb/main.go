// Command jsondb is a small CLI front-end for the jsondb-server REST API.
//
// Subcommands (each takes a -base flag for the server URL and a -ns flag for
// the namespace):
//
//	jsondb put    -path spec/foo file.json
//	jsondb get    -path spec/foo [-fields /title -fields /status]
//	jsondb patch  -path spec/foo file.json
//	jsondb delete -path spec/foo
//	jsondb list   [-prefix spec/] [-limit 50] [-fields /title]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"jsondb/internal/client"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

type globals struct {
	base    string
	ns      string
	timeout time.Duration
}

func run(args []string) error {
	if len(args) == 0 {
		return printUsage()
	}
	cmd, rest := args[0], args[1:]

	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	g := &globals{}
	fs.StringVar(&g.base, "base", "http://127.0.0.1:8080", "jsondb-server base URL")
	fs.StringVar(&g.ns, "ns", "default", "namespace")
	fs.DurationVar(&g.timeout, "timeout", 30*time.Second, "request timeout")

	switch cmd {
	case "help", "-h", "--help":
		return printUsage()
	case "put":
		return cmdPut(fs, g, rest)
	case "get":
		return cmdGet(fs, g, rest)
	case "patch":
		return cmdPatch(fs, g, rest)
	case "delete":
		return cmdDelete(fs, g, rest)
	case "list":
		return cmdList(fs, g, rest)
	}
	return fmt.Errorf("unknown subcommand %q (use 'jsondb help')", cmd)
}

func printUsage() error {
	fmt.Println(strings.TrimSpace(`
jsondb - typed CLI for jsondb-server

Subcommands:
  put -path P FILE      create or replace document P from FILE (JSON)
  get -path P [-fields PTR ...]
  patch -path P FILE    apply RFC 7396 merge patch from FILE
  delete -path P [-rev R]
  list [-prefix PFX] [-limit N] [-fields PTR ...]

Global flags:
  -base URL   jsondb-server base URL (default http://127.0.0.1:8080)
  -ns NAME    namespace (default "default")
  -timeout D  request timeout (default 30s)
`))
	return nil
}

func newClient(g *globals) (*client.Client, error) {
	return client.New(client.Options{BaseURL: g.base, Timeout: g.timeout})
}

func cmdPut(fs *flag.FlagSet, g *globals, args []string) error {
	var path, ifMatch string
	fs.StringVar(&path, "path", "", "document path")
	fs.StringVar(&ifMatch, "rev", "", "expected_rev (If-Match)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if path == "" {
		return errors.New("-path required")
	}
	if fs.NArg() < 1 {
		return errors.New("FILE argument required (use '-' for stdin)")
	}
	body, err := readJSONFile(fs.Arg(0))
	if err != nil {
		return err
	}
	c, err := newClient(g)
	if err != nil {
		return err
	}
	doc, _, err := c.Put(context.Background(), g.ns, path, body, client.PutOptions{IfMatch: ifMatch})
	if err != nil {
		return err
	}
	return printJSON(doc)
}

func cmdGet(fs *flag.FlagSet, g *globals, args []string) error {
	var path string
	var fields multiFlag
	fs.StringVar(&path, "path", "", "document path")
	fs.Var(&fields, "fields", "JSON Pointer (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if path == "" {
		return errors.New("-path required")
	}
	c, err := newClient(g)
	if err != nil {
		return err
	}
	doc, err := c.Get(context.Background(), g.ns, path, client.GetOptions{Fields: fields})
	if err != nil {
		return err
	}
	return printJSON(doc)
}

func cmdPatch(fs *flag.FlagSet, g *globals, args []string) error {
	var path, ifMatch string
	fs.StringVar(&path, "path", "", "document path")
	fs.StringVar(&ifMatch, "rev", "", "expected_rev (If-Match)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if path == "" {
		return errors.New("-path required")
	}
	if fs.NArg() < 1 {
		return errors.New("FILE argument required (use '-' for stdin)")
	}
	body, err := readJSONAny(fs.Arg(0))
	if err != nil {
		return err
	}
	c, err := newClient(g)
	if err != nil {
		return err
	}
	doc, err := c.Patch(context.Background(), g.ns, path, body, client.PatchOptions{IfMatch: ifMatch})
	if err != nil {
		return err
	}
	return printJSON(doc)
}

func cmdDelete(fs *flag.FlagSet, g *globals, args []string) error {
	var path, ifMatch string
	fs.StringVar(&path, "path", "", "document path")
	fs.StringVar(&ifMatch, "rev", "", "expected_rev (If-Match)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if path == "" {
		return errors.New("-path required")
	}
	c, err := newClient(g)
	if err != nil {
		return err
	}
	if err := c.Delete(context.Background(), g.ns, path, client.DeleteOptions{IfMatch: ifMatch}); err != nil {
		return err
	}
	return printJSON(map[string]any{"deleted": true})
}

func cmdList(fs *flag.FlagSet, g *globals, args []string) error {
	var prefix string
	var limit int
	var fields multiFlag
	fs.StringVar(&prefix, "prefix", "", "path prefix")
	fs.IntVar(&limit, "limit", 0, "limit (0 = server default)")
	fs.Var(&fields, "fields", "JSON Pointer (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := newClient(g)
	if err != nil {
		return err
	}
	res, err := c.List(context.Background(), g.ns, client.ListOptions{
		Prefix: prefix, Limit: limit, Fields: fields,
	})
	if err != nil {
		return err
	}
	return printJSON(res)
}

func readJSONFile(name string) (map[string]any, error) {
	data, err := readAll(name)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("invalid JSON object in %s: %w", name, err)
	}
	return out, nil
}

func readJSONAny(name string) (any, error) {
	data, err := readAll(name)
	if err != nil {
		return nil, err
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("invalid JSON in %s: %w", name, err)
	}
	return out, nil
}

func readAll(name string) ([]byte, error) {
	if name == "-" {
		return io.ReadAll(os.Stdin)
	}
	return os.ReadFile(name)
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(s string) error { *m = append(*m, s); return nil }
