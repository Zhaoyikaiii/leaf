package main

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
	"strconv"
	"strings"
	"time"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	rootArg := flag.String("root", "", "Markdown directory to index; alternatively POST /api/library")
	dataArg := flag.String("data", "", "Index cache directory (default: per-user cache)")
	port := flag.Int("port", 4317, "Local browser port")
	modelDir := flag.String("model", "", "Optional local BGE model directory")
	viewer := flag.String("viewer-origin", "", "Exact local HTTP origin allowed to access the API from a browser")
	flag.Parse()
	trustedOrigin, err := viewerOrigin(*viewer)
	if err != nil {
		return err
	}
	if *port < 1 || *port > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		return err
	}
	defer listener.Close()
	data := *dataArg
	if data == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return err
		}
		data = filepath.Join(cache, "Leaf", "indexes")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	libraries := &libraryHost{ctx: ctx, data: data, modelDir: *modelDir}
	defer libraries.close()
	if *rootArg != "" {
		root, err := filepath.Abs(*rootArg)
		if err != nil {
			return err
		}
		if _, err = libraries.open(root); err != nil {
			return err
		}
	}
	server := &http.Server{
		Handler: libraries.handler(strconv.Itoa(*port), trustedOrigin), ReadHeaderTimeout: 5 * time.Second,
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

func indexLocation(root, directory string) (string, error) {
	dir, err := filepath.Abs(directory)
	if err != nil {
		return "", err
	}
	identity := filepath.Clean(root)
	if runtime.GOOS == "windows" {
		identity = strings.ToLower(identity)
	}
	key := sha256.Sum256([]byte(identity))
	path := filepath.Join(dir, fmt.Sprintf("%x.sqlite", key[:16]))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return path, nil
}
