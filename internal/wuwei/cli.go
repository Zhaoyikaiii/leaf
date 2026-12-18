package wuwei

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"wuwei.local/app/internal/acp"
	"wuwei.local/app/internal/dbsql"
	"wuwei.local/app/internal/index"
	"wuwei.local/app/internal/mcptools"
)

type CLIFailure int

func (e CLIFailure) Error() string { return "schema checks failed" }
func Run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "version", "--version":
			info, ok := debug.ReadBuildInfo()
			if !ok {
				return errors.New("build information unavailable")
			}
			fmt.Printf("wuwei %s %s\n", info.Main.Version, info.GoVersion)
			for _, s := range info.Settings {
				if strings.HasPrefix(s.Key, "vcs.") {
					fmt.Printf("%s=%s\n", s.Key, s.Value)
				}
			}
			return nil
		case "schema", "new", "lint", "doctor":
			return runWorkflow(args, os.Stdout)
		}
	}
	mcpMode := len(args) > 0 && args[0] == "mcp"
	command := "wuwei"
	if mcpMode {
		if os.Getenv("WUWEI_WORKSPACE_ID") != "" || os.Getenv("WUWEI_CONTEXT_URL") != "" {
			return errors.New("工作组终端请使用 WUWEI_MCP_URL，无法启动全库 MCP")
		}
		args, command = args[1:], "wuwei mcp"
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	var port int
	var root, viewer, token string
	libraries := &libraryHost{}
	flags.StringVar(&libraries.data, "data", "", "Index cache directory (default: per-user cache)")
	flags.StringVar(&libraries.modelDir, "model", "", "Optional local BGE model directory")
	flags.BoolVar(&libraries.autoVectors, "auto-vectors", false, "Build missing vectors in the background after indexing")
	if mcpMode {
		flags.StringVar(&root, "root", "", "Markdown directory to expose via MCP (required)")
		flags.IntVar(&port, "port", 0, "Serve Streamable HTTP MCP on 127.0.0.1:<port>/mcp instead of stdio")
		flags.StringVar(&token, "token", "", "Optional Bearer token for HTTP MCP (defaults to WUWEI_MCP_TOKEN)")
	} else {
		flags.Usage = func() {
			fmt.Fprintln(flags.Output(), "Usage: wuwei [server flags] | wuwei <mcp|schema|new|lint|doctor|version> [flags]")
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
	if mcpMode {
		if root == "" {
			return errors.New("wuwei mcp requires -root")
		}
		if port < 0 || port > 65535 {
			return errors.New("port must be between 0 and 65535")
		}
		if port == 0 && token != "" {
			return errors.New("-token requires -port")
		}
	}
	if root != "" {
		var err error
		if root, err = filepath.Abs(root); err != nil {
			return err
		}
	}
	if libraries.data == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return err
		}
		libraries.data = filepath.Join(cache, "Wuwei", "indexes")
	}
	ctx, cancel := commandContext()
	defer cancel()
	libraries.ctx = ctx
	defer libraries.close()
	if mcpMode {
		if _, err := libraries.open(root); err != nil {
			return err
		}
		if port == 0 {
			err := newMCPServer(libraries.current).Run(ctx, &mcp.StdioTransport{})
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		}
		token = cmp.Or(strings.TrimSpace(token), strings.TrimSpace(os.Getenv("WUWEI_MCP_TOKEN")))
		listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			return err
		}
		defer listener.Close()
		log.Printf("Wuwei MCP  http://%s/mcp", listener.Addr())
		return serveHTTP(ctx, cancel, listener, mcpHTTPHandler(libraries.current, token), 0)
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
	log.Printf("Wuwei  http://%s", listener.Addr())
	return serveHTTP(ctx, cancel, listener, libraries.handler(strconv.Itoa(port), trustedOrigin), 90*time.Second)
}
func serveHTTP(ctx context.Context, cancel context.CancelFunc, listener net.Listener, handler http.Handler, idleTimeout time.Duration) error {
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: idleTimeout}
	stopped := make(chan struct{})
	go func() {
		<-ctx.Done()
		sh, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = server.Shutdown(sh)
		close(stopped)
	}()
	err := server.Serve(listener)
	cancel()
	<-stopped
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
func generateMCPToken() string {
	return loadOrCreateMCPToken("")
}

// loadOrCreateMCPToken returns a stable Bearer token for the dynamic HTTP MCP
// endpoint, honoring WUWEI_MCP_TOKEN first and otherwise persisting to dataDir/mcp_token.
func loadOrCreateMCPToken(dataDir string) string {
	if tok := strings.TrimSpace(os.Getenv("WUWEI_MCP_TOKEN")); tok != "" {
		return tok
	}
	tokenPath := ""
	if strings.TrimSpace(dataDir) != "" {
		tokenPath = filepath.Join(dataDir, "mcp_token")
		if raw, err := os.ReadFile(tokenPath); err == nil {
			if tok := strings.TrimSpace(string(raw)); tok != "" {
				return tok
			}
		}
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	tok := hex.EncodeToString(b[:])
	if tokenPath != "" {
		if err := os.MkdirAll(filepath.Dir(tokenPath), 0700); err == nil {
			_ = os.WriteFile(tokenPath, []byte(tok+"\n"), 0600)
		}
	}
	return tok
}

func dynamicMCPHandler(resolve func() (*application, error), token string) http.Handler {
	streamable := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		root := ""
		if a, err := resolve(); err == nil && a != nil {
			root = a.root
		}
		return newDynamicMCPServer(resolve, root)
	}, &mcp.StreamableHTTPOptions{SessionTimeout: 2 * time.Hour})
	var h http.Handler = streamable
	if token != "" {
		want := []byte("Bearer " + token)
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
				w.Header().Set("WWW-Authenticate", "Bearer")
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			streamable.ServeHTTP(w, r)
		})
	}
	return h
}

func mcpHTTPHandler(a *application, token string) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/mcp", dynamicMCPHandler(func() (*application, error) { return a, nil }, token))
	return mux
}

func StartDynamicMCP(ctx context.Context, l *Library) (*acp.MCPInfo, error) {
	port := 4318
	if raw := strings.TrimSpace(os.Getenv("WUWEI_MCP_PORT")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 65535 {
			port = n
		}
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		listener, err = net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
	}
	actualPort := listener.Addr().(*net.TCPAddr).Port
	token := loadOrCreateMCPToken(l.host.data)
	l.host.setMCPInfo(actualPort, token)
	mux := http.NewServeMux()
	mux.Handle("/mcp", dynamicMCPHandler(l.host.activeApp, token))
	l.host.workspaceRoutes(mux)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		sh, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = srv.Shutdown(sh)
	}()
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("Wuwei dynamic MCP: %v", err)
		}
	}()
	return &acp.MCPInfo{
		URL:   fmt.Sprintf("http://127.0.0.1:%d/mcp", actualPort),
		Token: token,
		Port:  actualPort,
	}, nil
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
	ancestor := dir
	for {
		if _, err = os.Lstat(ancestor); err == nil {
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
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return filepath.Join(dir, fmt.Sprintf("%x-v%d.sqlite", key[:16], dbsql.CacheVersion)), nil
}
func runWorkflow(args []string, out io.Writer) error {
	command, args := args[0], args[1:]
	if command == "schema" {
		if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
			fmt.Fprintln(out, "Usage: wuwei schema prompt [--entity ENTITY] [--relations RELATION,...] [--root DIR]")
			return nil
		}
		if len(args) == 0 || args[0] != "prompt" {
			return errors.New("usage: wuwei schema prompt")
		}
		args = args[1:]
	}
	flags := flag.NewFlagSet("wuwei "+command, flag.ContinueOnError)
	root := flags.String("root", ".", "Vault directory")
	var entity, parent, title, relations, since string
	var strict, views bool
	properties := make(map[string]string)
	switch command {
	case "schema":
		flags.StringVar(&entity, "entity", "", "Show rules for one entity")
		flags.StringVar(&relations, "relations", "", "Comma-separated relation names")
	case "new":
		flags.StringVar(&entity, "entity", "note", "Entity of note to scaffold")
		flags.StringVar(&parent, "parent", "", "Parent wikilink or vault-relative path")
		flags.StringVar(&title, "title", "", "Heading (defaults to the filename stem)")
		flags.Func("set", "Set a frontmatter property as KEY=VALUE (repeatable)", func(arg string) error {
			k, v, ok := strings.Cut(arg, "=")
			k = strings.ToLower(strings.TrimSpace(k))
			if !ok || k == "" {
				return errors.New("expected KEY=VALUE")
			}
			if _, exists := properties[k]; exists {
				return fmt.Errorf("duplicate property %q", k)
			}
			properties[k] = v
			return nil
		})
	case "lint", "doctor":
		flags.BoolVar(&strict, "strict", false, "Fail on warnings as well as errors")
	}
	if command == "lint" {
		flags.StringVar(&since, "since", "", "Report only new findings compared with a Git revision")
		flags.BoolVar(&views, "views", false, "Also validate current .wuwei/views.yaml")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if (command == "new" && flags.NArg() != 1) || (command != "new" && flags.NArg() != 0) {
		if command == "new" {
			return errors.New("usage: wuwei new [flags] PATH.md")
		}
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	ctx, stop := commandContext()
	defer stop()
	switch command {
	case "schema":
		var selected []string
		if relations != "" {
			selected = strings.Split(relations, ",")
		}
		prompt, err := index.SchemaPrompt(*root, entity, selected)
		if err != nil {
			return err
		}
		_, err = fmt.Fprint(out, prompt)
		return err
	case "lint", "doctor":
		check := index.Lint
		if command == "doctor" {
			check = index.Doctor
		}
		issues, err := check(ctx, *root)
		if err == nil && since != "" {
			issues, err = index.NewFindings(ctx, *root, since, issues)
		}
		if err != nil {
			return err
		}
		if views {
			if err := index.ValidateViews(*root); err != nil {
				return err
			}
		}
		failed := false
		for _, issue := range issues {
			if _, err := fmt.Fprintln(out, issue); err != nil {
				return err
			}
			failed = failed || strict || !issue.Warning
		}
		if failed {
			return CLIFailure(1)
		}
		if len(issues) == 0 {
			fmt.Fprintln(out, "No findings.")
		}
		return nil
	case "new":
		// With creation rules, share the default index with the watcher so
		// either process can accept the file without delivering it twice.
		dbPath := ":memory:"
		if index.HasWorkflows(*root) {
			cache, err := os.UserCacheDir()
			if err != nil {
				return err
			}
			abs, err := filepath.Abs(*root)
			if err != nil {
				return err
			}
			dbPath, err = indexLocation(abs, filepath.Join(cache, "Wuwei", "indexes"))
			if err != nil {
				return err
			}
		}
		store, err := index.Open(dbPath)
		if err != nil {
			return err
		}
		defer store.Close()
		if dbPath != ":memory:" && store.GraphRevision() == 0 {
			if err := store.Sync(ctx, *root); err != nil {
				return err
			}
		}
		res, err := store.Scaffold(ctx, *root, index.ScaffoldRequest{Path: flags.Arg(0), Entity: entity, Title: title, Parent: parent, Properties: properties})
		if err != nil {
			return err
		}
		if dbPath != ":memory:" {
			if err := store.SyncPaths(ctx, *root, []string{res.Path}); err != nil {
				return fmt.Errorf("created %s, index refresh: %w", res.Path, err)
			}
		}
		_, err = fmt.Fprintln(out, res.Path)
		return err
	}
	return fmt.Errorf("unknown command %q", command)
}

type noteInput struct {
	Path string `json:"path" jsonschema:"Vault-relative Markdown path"`
}
type indexedNote struct {
	index.Note
	IndexWarning string `json:"index_warning,omitempty"`
}
type relatedNoteInput struct {
	Path         string            `json:"path" jsonschema:"New vault-relative Markdown path"`
	Source       string            `json:"source" jsonschema:"Existing note path from read_note"`
	ExpectedHash string            `json:"expected_hash" jsonschema:"Current content_hash of source from read_note"`
	Relation     string            `json:"relation" jsonschema:"Use links_to for a body link or a declared relation name"`
	Reverse      bool              `json:"reverse" jsonschema:"True links the new note to source without changing source. False appends a link to source."`
	Entity       string            `json:"entity,omitempty" jsonschema:"Entity template for the new note"`
	Properties   map[string]string `json:"properties,omitempty" jsonschema:"Frontmatter values for the new note"`
	Body         string            `json:"body,omitempty" jsonschema:"Markdown to append after the generated heading and template"`
}
type graphInput struct {
	Center string `json:"center" jsonschema:"Vault-relative path of the center note"`
	Hops   *int   `json:"hops,omitempty" jsonschema:"Number of graph hops, 0 to 6 (default 2)"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum number of nodes, 1 to 5000 (default 500)"`
	index.EdgeFilter
}
type schemaInput struct {
	Entity    string   `json:"entity,omitempty" jsonschema:"Show match rules for this entity"`
	Relations []string `json:"relations,omitempty" jsonschema:"Show only these relation names"`
}
type schemaResult struct {
	Prompt string `json:"prompt"`
}
type toolSet struct {
	resolve     func() (*application, error)
	server      *mcp.Server
	annotations *mcp.ToolAnnotations
	ready       func(*application, context.Context) error
}

func addTool[Req, Res any](set toolSet, name, desc string, run operation[Req, Res]) {
	mcp.AddTool(set.server, &mcp.Tool{Name: name, Description: desc, Annotations: set.annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, req Req) (*mcp.CallToolResult, Res, error) {
		var zero Res
		app, err := set.resolve()
		if err != nil {
			return nil, zero, err
		}
		if set.ready != nil {
			if err := set.ready(app, ctx); err != nil {
				return nil, zero, err
			}
		}
		res, err := run(app, ctx, req)
		if err == nil || set.annotations.ReadOnlyHint {
			return nil, res, err
		}
		if _, reply := noteProblem(err); reply != nil {
			body, err := json.Marshal(reply)
			if err != nil {
				return nil, zero, err
			}
			return &mcp.CallToolResult{IsError: true, StructuredContent: reply, Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, zero, nil
		}
		return nil, res, err
	})
}
func newMCPServer(a *application) *mcp.Server {
	return newDynamicMCPServer(func() (*application, error) { return a, nil }, a.root)
}

const (
	diagnosticsResourceURI      = "wuwei://diagnostics"
	diagnosticsResourceTemplate = "wuwei://diagnostics/{path}"
)

func newDynamicMCPServer(resolve func() (*application, error), initialRoot string) *mcp.Server {
	inst := "Call describe_schema before your first query or write. Wuwei binds schema.yaml to each note's Markdown AST (frontmatter properties, headings, nested outline lists, inline relations, wikilinks, and protected blocks). Use scaffold_note for entity notes, create_related_note for linked notes, edit_note/batch_edit/move_note for guarded updates, and lint_vault to validate single or multi-file drafts. Subscribe to the wuwei://diagnostics resource to receive live diagnostic updates when files change. Reads follow vault switches. Reconnect after a switch before writing."
	if initialRoot != "" {
		if summary, err := index.SchemaSummary(initialRoot); err == nil {
			inst += "\n\n" + summary
		}
	}
	// Reads and diagnostic subscriptions follow the active vault. Keep writes bound
	// to the vault instance from initialization, even across an A -> B -> A switch.
	var initialDone <-chan struct{}
	if a, err := resolve(); err == nil && a != nil && a.root == initialRoot {
		initialDone = a.ctx.Done()
	}
	resolveWrite := func() (*application, error) {
		a, err := resolve()
		if err != nil {
			return nil, err
		}
		if initialRoot == "" || a.root != initialRoot || a.ctx.Done() != initialDone || a.ctx.Err() != nil {
			return nil, errors.New("active vault changed; reconnect to Wuwei MCP and call describe_schema before writing")
		}
		return a, nil
	}
	var (
		subMu      sync.Mutex
		subscribed = map[*mcp.ServerSession]map[string]bool{}
		stopListen func()
		srv        *mcp.Server
	)
	dropSubscription := func(session *mcp.ServerSession, uri string) {
		subMu.Lock()
		defer subMu.Unlock()
		if uri == "" {
			delete(subscribed, session)
		} else {
			delete(subscribed[session], uri)
		}
		for _, uris := range subscribed {
			if len(uris) > 0 {
				return
			}
		}
		if stopListen != nil {
			stopListen()
			stopListen = nil
		}
	}
	notify := func(ctx context.Context) {
		subMu.Lock()
		uris := make(map[string]bool)
		for _, set := range subscribed {
			maps.Copy(uris, set)
		}
		subMu.Unlock()
		for u := range uris {
			_ = srv.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{URI: u})
		}
	}
	validDiagURI := func(uri string) bool {
		return uri == diagnosticsResourceURI || strings.HasPrefix(uri, diagnosticsResourceURI+"/")
	}
	opts := &mcp.ServerOptions{
		Instructions: inst,
		SubscribeHandler: func(_ context.Context, req *mcp.SubscribeRequest) error {
			if !validDiagURI(req.Params.URI) {
				return mcp.ResourceNotFoundError(req.Params.URI)
			}
			a, err := resolve()
			if err != nil {
				return err
			}
			d := a.subscriptions()
			subMu.Lock()
			if stopListen == nil {
				stopListen = d.listen(notify)
			}
			session := req.Session
			if subscribed[session] == nil {
				subscribed[session] = make(map[string]bool)
				// Disconnect does not invoke the SDK unsubscribe callback.
				go func() {
					_ = session.Wait()
					dropSubscription(session, "")
				}()
			}
			subscribed[session][req.Params.URI] = true
			subMu.Unlock()
			return nil
		},
		UnsubscribeHandler: func(_ context.Context, req *mcp.UnsubscribeRequest) error {
			dropSubscription(req.Session, req.Params.URI)
			return nil
		},
	}
	srv = mcp.NewServer(&mcp.Implementation{Name: mcptools.Server, Version: "0.1.0"}, opts)
	readDiagResource := func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		uri := req.Params.URI
		if !validDiagURI(uri) {
			return nil, mcp.ResourceNotFoundError(uri)
		}
		a, err := resolve()
		if err != nil {
			return nil, err
		}
		_, _ = a.awaitSnapshot(ctx)
		lintReq := index.LintRequest{}
		if rawPath, ok := strings.CutPrefix(uri, diagnosticsResourceURI+"/"); ok && rawPath != "" {
			notePath, err := url.PathUnescape(rawPath)
			if err != nil {
				return nil, fmt.Errorf("invalid diagnostic path %q: %w", rawPath, err)
			}
			lintReq.Path = notePath
		}
		issues, err := canvasLint(a, ctx, lintReq)
		if err != nil {
			return nil, err
		}
		if issues == nil {
			issues = []index.LintIssue{}
		}
		a.mu.RLock()
		rev, idxErr := a.revision, a.indexErr
		a.mu.RUnlock()
		payload := DiagnosticsEvent{Root: a.root, Revision: rev, Issues: issues, Error: idxErr}
		body, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      uri,
				MIMEType: "application/json",
				Text:     string(body),
			}},
		}, nil
	}
	srv.AddResource(&mcp.Resource{
		URI:         diagnosticsResourceURI,
		Name:        "vault_diagnostics",
		Title:       "Vault Diagnostics",
		Description: "Live structured schema and graph diagnostics for the vault. Subscribe to receive notifications when files change.",
		MIMEType:    "application/json",
	}, readDiagResource)
	srv.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: diagnosticsResourceTemplate,
		Name:        "note_diagnostics",
		Title:       "Note Diagnostics",
		Description: "Live structured diagnostics for a specific vault-relative Markdown path.",
		MIMEType:    "application/json",
	}, readDiagResource)
	read := toolSet{resolve, srv, &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}, nil}
	indexed := toolSet{resolve, srv, read.annotations, (*application).awaitIndex}
	create := toolSet{resolveWrite, srv, &mcp.ToolAnnotations{DestructiveHint: new(false), IdempotentHint: true, OpenWorldHint: new(false)}, nil}
	edit := toolSet{resolveWrite, srv, &mcp.ToolAnnotations{DestructiveHint: new(true), IdempotentHint: true, OpenWorldHint: new(false)}, func(a *application, ctx context.Context) error { _, err := a.awaitSnapshot(ctx); return err }}
	addTool(indexed, "query_vault", "Search by text, vector similarity, graph scope, or a shared view. Call describe_schema with no filters to discover saved view names. Pass view with optional scope, limit and enrich to run one.", query)
	addTool(indexed, "pack_context", "Pack ranked notes, hierarchy and link evidence within a Unicode character budget.", packContext)
	addTool(indexed, "diagnose_vault", "Report link problems, hierarchy cycles, cycles in acyclic relations, isolated notes and references to superseded notes.",
		func(a *application, ctx context.Context, req index.DiagnoseRequest) (index.Diagnosis, error) {
			return a.store.DiagnoseVault(ctx, a.root, req)
		})
	addTool(read, "read_note", "Read an indexed note and its content_hash for guarded edits. An index_warning marks the last accepted snapshot after lint rejection.",
		func(a *application, ctx context.Context, req noteInput) (indexedNote, error) {
			warn, err := a.awaitSnapshot(ctx)
			if err != nil {
				return indexedNote{}, err
			}
			n, err := a.store.Note(ctx, req.Path)
			return indexedNote{Note: n, IndexWarning: warn}, err
		})
	addTool(read, "inspect_graph", "Return a bounded subgraph around a note.", func(a *application, ctx context.Context, req graphInput) (index.Graph, error) {
		hops, limit := *cmp.Or(req.Hops, new(2)), cmp.Or(req.Limit, 500)
		if req.Center == "" || hops < 0 || hops > 6 || limit < 1 || limit > 5000 {
			return index.Graph{}, errors.New("center is required, hops must be 0–6 and limit 1–5000")
		}
		if err := a.awaitIndex(ctx); err != nil {
			return index.Graph{}, err
		}
		return a.store.InspectGraph(ctx, index.GraphRequest{Center: req.Center, Hops: hops, Limit: limit, EdgeFilter: req.EdgeFilter})
	})
	addTool(read, "describe_schema", "Read the vault's schema.yaml contract (entities, typed properties, relations, hierarchies, protected blocks, guidelines). With no filters, also list the live folder structure and saved views for query_vault.",
		func(a *application, _ context.Context, req schemaInput) (schemaResult, error) {
			p, err := index.SchemaPrompt(a.root, req.Entity, req.Relations)
			return schemaResult{Prompt: p}, err
		})
	addTool(read, "lint_vault", "Validate Markdown AST and schema.yaml constraints on disk or preview a draft without writing it. Returns diagnostics with paths and lines.",
		func(a *application, ctx context.Context, req index.LintRequest) (lintResult, error) {
			issues, err := canvasLint(a, ctx, req)
			return lintResult{Issues: issues}, err
		})
	addTool(create, "create_note", "Create a UTF-8 Markdown note at an unused vault path. Call describe_schema before your first write. With lint.enforce enabled, lint errors reject the draft before writing.", writeNote((*index.Store).CreateNote))
	addTool(create, "scaffold_note", "Validate and create a note using schema.yaml, including entity metadata and protected blocks.", writeNote((*index.Store).Scaffold))
	addTool(edit, "create_related_note", "Create a linked note with a guarded source hash. Set reverse=true to leave the source unchanged, or false to update both files together.",
		func(a *application, ctx context.Context, req relatedNoteInput) (index.EditResult, error) {
			if req.Source == "" || req.Relation == "" {
				return index.EditResult{}, index.ErrInvalidEdit
			}
			return createCanvasNote(a, ctx, index.CanvasNoteRequest{Path: req.Path, Source: req.Source, ExpectedHash: req.ExpectedHash, Relation: req.Relation, Reverse: req.Reverse, Entity: req.Entity, Properties: req.Properties, Body: req.Body})
		})
	addTool(edit, "edit_note", "Edit an existing note with content or a unique old_text/new_text patch guarded by expected_hash. Call describe_schema before your first write. With lint.enforce enabled, lint errors reject the draft before writing.", writeNote((*index.Store).EditNote))
	addTool(edit, "batch_edit", "Stage multiple creates and edits together. Strict vaults validate the combined draft. On failure, rollback preserves intervening external saves. Use this when renaming headings or refactoring definitions and their references simultaneously.", batchEdit)
	addTool(edit, "move_note", "Rename or move a note if expected_hash matches, automatically updating wikilinks, relation properties, and relative Markdown links across the vault.", moveNote)
	addTool(edit, "archive_note", "Move a note if expected_hash matches without rewriting incoming links. Strict vaults reject moves that would violate lint, including broken wikilinks.", archiveNote)
	addTool(read, "inspect_workspace", "Inspect the current workspace groups, selected group, and open/pinned note cards in Wuwei Desktop.", inspectWorkspace)
	addTool(create, "manage_workspace_group", "Manage Wuwei Desktop workspace groups and open note cards: open (create/reuse group and lay out linked notes), select, close_notes, close_unpinned, rename, or delete. Call inspect_workspace first to see existing groups and pinned cards.", manageWorkspaceGroup)
	addTool(read, "inspect_workflows", "Read .wuwei/workflows.yaml, parsed workflow rules, content_hash, validation errors, and recent causal execution traces.",
		func(a *application, _ context.Context, _ struct{}) (index.WorkflowView, error) {
			return a.store.Workflows(a.root)
		})
	addTool(read, "simulate_workflow", "Dry-run a workflow transition or creation event against the current vault graph (or draft YAML) without writing notes.", simulateWorkflow)
	addTool(edit, "save_workflows", "Validate and save .wuwei/workflows.yaml (via yaml or workflows) guarded by expected_hash. Call describe_schema and inspect_workflows first so entities, properties, and relations match the vault schema.", saveWorkflows)
	return srv
}
func (a *application) awaitIndex(ctx context.Context) error {
	warn, err := a.awaitSnapshot(ctx)
	if warn != "" {
		return errors.New(warn)
	}
	return err
}
func (a *application) awaitSnapshot(ctx context.Context) (string, error) {
	a.mu.RLock()
	if a.indexing {
		done := a.indexDone
		a.mu.RUnlock()
		select {
		case <-done:
		case <-ctx.Done():
			return "", ctx.Err()
		case <-a.ctx.Done():
			return "", a.ctx.Err()
		}
		a.mu.RLock()
	}
	defer a.mu.RUnlock()
	if a.indexErr != "" {
		if a.lintRejected {
			return a.indexErr, nil
		}
		return "", errors.New(a.indexErr)
	}
	return "", ctx.Err()
}
