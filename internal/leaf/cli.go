package leaf

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"leaf.local/app/internal/dbsql"
)

func Run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "version", "--version":
			info, ok := debug.ReadBuildInfo()
			if !ok {
				return errors.New("build information unavailable")
			}
			fmt.Printf("leaf %s %s\n", info.Main.Version, info.GoVersion)
			for _, setting := range info.Settings {
				if strings.HasPrefix(setting.Key, "vcs.") {
					fmt.Printf("%s=%s\n", setting.Key, setting.Value)
				}
			}
			return nil
		case "schema", "new", "lint", "doctor":
			return runWorkflow(args, os.Stdout)
		}
	}
	stdio := len(args) > 0 && args[0] == "mcp"
	command := "leaf"
	if stdio {
		args, command = args[1:], "leaf mcp"
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	var port int
	var root, viewer string
	libraries := &libraryHost{}
	flags.StringVar(&libraries.data, "data", "", "Index cache directory (default: per-user cache)")
	flags.StringVar(&libraries.modelDir, "model", "", "Optional local BGE model directory")
	flags.BoolVar(&libraries.autoVectors, "auto-vectors", false, "Build missing vectors in the background after indexing")
	if stdio {
		flags.StringVar(&root, "root", "", "Markdown directory to expose via MCP (required)")
	} else {
		flags.Usage = func() {
			fmt.Fprintln(flags.Output(), "Usage: leaf [server flags] | leaf <mcp|schema|new|lint|doctor|version> [flags]")
			flags.PrintDefaults()
		}
		flags.StringVar(&root, "root", "", "Markdown directory to index; alternatively POST /api/library")
		flags.IntVar(&port, "port", 4317, "Local browser port")
		flags.StringVar(&viewer, "viewer-origin", "", "Exact local HTTP origin allowed to access the API from a browser")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if stdio && root == "" {
		return errors.New("leaf mcp requires -root")
	}
	if root != "" {
		var err error
		root, err = filepath.Abs(root)
		if err != nil {
			return err
		}
	}
	if libraries.data == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return err
		}
		libraries.data = filepath.Join(cache, "Leaf", "indexes")
	}
	ctx, cancel := commandContext()
	defer cancel()
	libraries.ctx = ctx
	defer libraries.close()
	if stdio {
		if _, err := libraries.open(root); err != nil {
			return err
		}
		return serveMCP(ctx, libraries.current)
	}
	trustedOrigin, err := viewerOrigin(viewer)
	if err != nil {
		return err
	}
	if port < 1 || port > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	defer listener.Close()
	if root != "" {
		if _, err := libraries.open(root); err != nil {
			return err
		}
	}
	server := &http.Server{
		Handler: libraries.handler(strconv.Itoa(port), trustedOrigin), ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout: 90 * time.Second,
	}
	log.Printf("Leaf  http://%s", listener.Addr())
	stopped := make(chan struct{})
	go func() {
		<-ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = server.Shutdown(shutdown)
		close(stopped)
	}()
	err = server.Serve(listener)
	cancel()
	<-stopped
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func commandContext() (context.Context, context.CancelFunc) {
	signals := []os.Signal{os.Interrupt}
	if runtime.GOOS != "windows" {
		signals = append(signals, syscall.SIGTERM)
	}
	return signal.NotifyContext(context.Background(), signals...)
}

func indexLocation(root, directory string) (string, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	dir, err := filepath.Abs(directory)
	if err != nil {
		return "", err
	}
	// Resolve the existing part before creating directories. A configured
	// cache (or one of its parents) can itself be a symlink into the vault.
	ancestor := dir
	for {
		_, err = os.Lstat(ancestor)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) || filepath.Dir(ancestor) == ancestor {
			return "", err
		}
		ancestor = filepath.Dir(ancestor)
	}
	resolved, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return "", err
	}
	suffix, err := filepath.Rel(ancestor, dir)
	if err != nil {
		return "", err
	}
	dir = filepath.Join(resolved, suffix)
	if rel, err := filepath.Rel(root, dir); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return "", errors.New("index cache must be outside the Markdown directory")
	}
	identity := filepath.Clean(root)
	if runtime.GOOS == "windows" {
		identity = strings.ToLower(identity)
	}
	key := sha256.Sum256([]byte(identity))
	path := filepath.Join(dir, fmt.Sprintf("%x-v%d.sqlite", key[:16], dbsql.CacheVersion))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return path, nil
}
