package wuwei

import (
	"bufio"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Forward just this capability, never the desktop's admin MCP or web API.
// Use an OS-assigned remote port so concurrent vaults cannot share a route.
func (h *libraryHost) workspaceTunnel(ctx context.Context, g *shellGrant, target string) (string, error) {
	if !sshWorkspaceTarget.MatchString(target) {
		return "", errors.New("无效的 Herdr SSH 目标")
	}
	resolveCtx, done := context.WithTimeout(ctx, 5*time.Second)
	defer done()
	lookup := exec.CommandContext(resolveCtx, "ssh", "-G", "--", target)
	hideWorkspaceSSH(lookup)
	cfg, err := lookup.Output()
	if err != nil {
		return "", errors.New("无法解析 Herdr 的 SSH 目标")
	}
	options := workspaceSSHOptions(string(cfg))
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	lifetime, stop := context.WithCancel(g.ctx)
	srv := &http.Server{Handler: h.tunnelHandler(g), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(listener); stop() }()
	context.AfterFunc(lifetime, func() { _ = srv.Close() })
	args := []string{"-NT", "-S", "none", "-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes", "-o", "ForwardAgent=no", "-o", "ForwardX11=no",
		"-o", "ConnectTimeout=6", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=2",
		"-o", "ExitOnForwardFailure=yes", "-o", "LogLevel=INFO",
	}
	args = append(args, options...)
	args = append(args, "-R", "127.0.0.1:0:"+listener.Addr().String(), "--", target)
	cmd := exec.CommandContext(lifetime, "ssh", args...)
	hideWorkspaceSSH(cmd)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		stop()
		return "", err
	}
	if err = cmd.Start(); err != nil {
		stop()
		return "", err
	}
	ready := make(chan int, 1)
	go func() {
		port := allocatedWorkspacePort(stderr)
		if port != 0 {
			ready <- port
			_, _ = io.Copy(io.Discard, stderr)
		}
		_ = cmd.Wait()
		stop()
		if port != 0 {
			w := &g.app.workspace
			w.mu.Lock()
			g.revokeLocked()
			w.mu.Unlock()
		}
	}()
	select {
	case port := <-ready:
		go g.monitorTunnel(lifetime, stop)
		return fmt.Sprintf("http://127.0.0.1:%d/mcp/workspace", port), nil
	case <-ctx.Done():
		stop()
		return "", ctx.Err()
	case <-lifetime.Done():
	case <-time.After(8 * time.Second):
		stop()
	}
	return "", errors.New("工作组 MCP 无法建立 SSH 转发，请检查已信任的 SSH 主机、非交互登录和端口转发权限")
}

// OpenSSH applies every configured RemoteForward to a new connection, even
// when -R is supplied. An occupied unrelated port then kills our tunnel.
// Resolve the alias normally, but on hosts with extra forwards carry over
// connection settings only. Never change the user's SSH files or listeners.
func workspaceSSHOptions(config string) []string {
	opts := []string{"-F", "none"}
	isolate := false
	for _, line := range strings.Split(config, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || value == "" {
			continue
		}
		switch key {
		case "remoteforward", "localforward", "dynamicforward":
			isolate = true
		case "hostname", "user", "port", "identityfile", "identitiesonly", "identityagent", "certificatefile", "userknownhostsfile", "globalknownhostsfile", "hostkeyalias", "proxyjump", "addressfamily", "hostkeyalgorithms", "pubkeyacceptedalgorithms", "kexalgorithms", "ciphers", "macs", "checkhostip", "verifyhostkeydns", "preferredauthentications", "bindaddress", "bindinterface", "revokedhostkeys", "securitykeyprovider":
			opts = append(opts, "-o", key+"="+value)
		}
	}
	if !isolate {
		return nil
	}
	return opts
}

var sshWorkspaceTarget = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.@%:\[\]-]*$`)
var allocatedPortLine = regexp.MustCompile(`^Allocated port ([0-9]+) for remote forward to 127\.0\.0\.1:[0-9]+$`)

func allocatedWorkspacePort(reader io.Reader) int {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		if match := allocatedPortLine.FindStringSubmatch(scanner.Text()); match != nil {
			port, err := strconv.ParseUint(match[1], 10, 16)
			if err == nil && port > 0 {
				return int(port)
			}
		}
	}
	return 0
}

func (h *libraryHost) tunnelHandler(g *shellGrant) http.Handler {
	mux := http.NewServeMux()
	h.workspaceRoutes(mux)
	want := []byte("Bearer " + g.token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (g *shellGrant) monitorTunnel(ctx context.Context, stop context.CancelFunc) {
	defer stop()
	select {
	case <-ctx.Done():
		return
	case <-g.ready:
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// A definitive terminal exit revokes the grant. A transient Herdr error
			// denies reads until the next successful verification.
			_, _ = g.verify(ctx)
		}
	}
}
