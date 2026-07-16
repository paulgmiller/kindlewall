package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"kindlescreensaver/internal/importer"
	"kindlescreensaver/internal/metadata"
	"kindlescreensaver/internal/render"
	"kindlescreensaver/internal/store"
	"kindlescreensaver/internal/webapp"
)

func main() {
	if err := run(); err != nil {
		log.Printf("error: %v", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		return usage(errors.New("missing command"))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch os.Args[1] {
	case "serve":
		return serve(ctx, os.Args[2:])
	case "import":
		return importData(ctx, os.Args[2:])
	case "resolve":
		return resolve(ctx, os.Args[2:])
	case "render":
		return renderImages(ctx, os.Args[2:])
	case "help", "-h", "--help":
		return usage(nil)
	default:
		return usage(fmt.Errorf("unknown command %q", os.Args[1]))
	}
}

func serve(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	data := fs.String("data-dir", defaultDataDir(), "persistent data directory")
	addr := fs.String("listen", "127.0.0.1:8090", "HTTP listen address")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, err := store.Open(*data)
	if err != nil {
		return err
	}
	defer st.Close()
	app, err := webapp.New(st, filepath.Join(*data, "output"), log.Default())
	if err != nil {
		return err
	}
	return webapp.Serve(ctx, *addr, app)
}

func importData(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	data := fs.String("data-dir", defaultDataDir(), "persistent data directory")
	findCovers := fs.Bool("resolve", true, "look up missing cover art")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: kindlewall import [flags] export.zip")
	}
	st, err := store.Open(*data)
	if err != nil {
		return err
	}
	defer st.Close()
	report, err := importer.Import(ctx, st, fs.Arg(0))
	if err != nil {
		return err
	}
	result := map[string]any{"import": report}
	if *findCovers {
		covers, e := metadata.New().ResolveAll(ctx, st)
		if e != nil {
			return e
		}
		result["covers"] = covers
	}
	return printJSON(result)
}

func resolve(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("resolve", flag.ContinueOnError)
	data := fs.String("data-dir", defaultDataDir(), "persistent data directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, err := store.Open(*data)
	if err != nil {
		return err
	}
	defer st.Close()
	r, err := metadata.New().ResolveAll(ctx, st)
	if err != nil {
		return err
	}
	return printJSON(r)
}

func renderImages(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	data := fs.String("data-dir", defaultDataDir(), "persistent data directory")
	output := fs.String("output", "", "output directory (default: DATA_DIR/output)")
	seed := fs.Uint64("seed", 0, "optional deterministic layout seed")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *output == "" {
		*output = filepath.Join(*data, "output")
	}
	st, err := store.Open(*data)
	if err != nil {
		return err
	}
	defer st.Close()
	result, err := render.Generate(ctx, st, *output, *seed)
	if err != nil {
		return err
	}
	return printJSON(result)
}

func defaultDataDir() string {
	if v := os.Getenv("KINDLEWALL_DATA_DIR"); v != "" {
		return v
	}
	if v := os.Getenv("XDG_DATA_HOME"); v != "" {
		return filepath.Join(v, "kindlewall")
	}
	home, err := os.UserHomeDir()
	if err == nil {
		return filepath.Join(home, ".local", "share", "kindlewall")
	}
	return ".kindlewall"
}
func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
func usage(err error) error {
	fmt.Fprintln(os.Stderr, `Kindle Wall — turn completed Kindle books into Fire TV photo mosaics

Usage:
  kindlewall serve [--listen 127.0.0.1:8090] [--data-dir PATH]
  kindlewall import [--resolve=true] [--data-dir PATH] export.zip
  kindlewall resolve [--data-dir PATH]
  kindlewall render [--output PATH] [--seed N] [--data-dir PATH]

The web interface is the easiest workflow. All Amazon export processing remains local.`)
	return err
}
