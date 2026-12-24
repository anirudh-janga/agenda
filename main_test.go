package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/anirudh-janga/agenda/internal/config"
	"github.com/anirudh-janga/agenda/internal/core"
	"github.com/anirudh-janga/agenda/internal/logfile"
)

// TestBinary uses agenda the way a person and an agent would: the built
// program, a config file, HTTP, a backup and a restart.
func TestBinary(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "agenda")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cfg := filepath.Join(dir, "config.toml")
	agenda := func(args ...string) (string, error) {
		cmd := exec.Command(bin, append([]string{"-config", cfg}, args...)...)
		cmd.Env = append(os.Environ(), "PATH=")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := agenda("init"); err != nil || !strings.Contains(out, "Wrote") {
		t.Fatalf("init: %v\n%s", err, out)
	}
	addr := freeAddr(t)
	settings := fmt.Sprintf("[database]\npath = \"data/agenda.db\"\n[server]\naddr = %q\ntoken = \"secret\"\n", addr)
	if err := os.WriteFile(cfg, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}

	stop := startServer(t, bin, cfg, addr)
	call(t, addr, "create_plan", map[string]any{"title": "Kept", "goal": "Survive", "waves": []any{map[string]any{
		"title": "One", "stories": []any{map[string]any{"title": "s", "goal": "g", "details": "d",
			"acceptance_criteria": []string{"a"}, "post_success_checks": []string{"p"}}}}}})

	copied := filepath.Join(dir, "copy.db")
	if out, err := agenda("backup", copied); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	if _, err := agenda("backup", copied); err == nil {
		t.Error("backup overwrote a file")
	}
	for _, path := range []string{copied, filepath.Join(dir, "data", "agenda.db"), filepath.Join(dir, "data", "agenda.log")} {
		if info, err := os.Stat(path); err != nil {
			t.Error(err)
		} else if info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v, want 0600", path, info.Mode())
		}
	}
	stop()

	// The backup is a working database.
	settings = strings.Replace(settings, "data/agenda.db", "copy.db", 1)
	if err := os.WriteFile(cfg, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	stop = startServer(t, bin, cfg, addr)
	defer stop()
	if out := call(t, addr, "list_plans", nil); !strings.Contains(out, `"Kept"`) {
		t.Errorf("the plan is not in the backup: %s", out)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// startServer runs "agenda serve" until the returned function is called.
func startServer(t *testing.T, bin, cfg, addr string) (stop func()) {
	t.Helper()
	var log bytes.Buffer
	cmd := exec.Command(bin, "-config", cfg, "serve")
	cmd.Stderr = &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop = func() {
		cmd.Process.Signal(syscall.SIGTERM)
		if err := cmd.Wait(); err != nil {
			t.Errorf("the server did not stop cleanly: %v\n%s", err, log.String())
		}
	}
	for range 100 {
		if res, err := http.Get("http://" + addr + "/healthz"); err == nil {
			res.Body.Close()
			return stop
		}
		time.Sleep(50 * time.Millisecond)
	}
	cmd.Process.Kill()
	cmd.Wait()
	t.Fatalf("the server did not start:\n%s", log.String())
	return nil
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func call(t *testing.T, addr, tool string, args map[string]any) string {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: "http://" + addr + "/mcp?agent=e2e", DisableStandaloneSSE: true,
		HTTPClient: &http.Client{Transport: bearer("secret")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res.StructuredContent)
	if res.IsError {
		t.Fatalf("%s: %+v", tool, res.Content[0])
	}
	return string(b)
}

// address is one that a single listener can have at a time, without a real port.
type address struct {
	taken atomic.Bool
	conns chan net.Conn
}

type listener struct {
	*address
	closed chan struct{}
	once   atomic.Bool
}

func (a *address) listen() (net.Listener, error) {
	if !a.taken.CompareAndSwap(false, true) {
		return nil, errors.New("address already in use")
	}
	return &listener{address: a, closed: make(chan struct{})}, nil
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *listener) Close() error {
	if l.once.CompareAndSwap(false, true) {
		close(l.closed)
		l.taken.Store(false)
	}
	return nil
}

func (l *listener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7777} }

func (a *address) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	server, client := net.Pipe()
	select {
	case a.conns <- server:
		return client, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// TestUIServesAndTakesOver runs the servers of two UIs on one address.
func TestUIServesAndTakesOver(t *testing.T) {
	c, err := config.Load(filepath.Join(t.TempDir(), "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	c.Database.Path = filepath.Join(t.TempDir(), "agenda.db")
	store, err := core.Open(t.Context(), c.Database.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	addr := &address{conns: make(chan net.Conn)}
	web := &http.Client{Transport: &http.Transport{DialContext: addr.dial, DisableKeepAlives: true}, Timeout: 5 * time.Second}

	run := func() (e *embedded, stop func()) {
		e = &embedded{listen: addr.listen, retry: 10 * time.Millisecond,
			serve: func(ctx context.Context, l net.Listener) error { return serveOn(ctx, c, store, l) }}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); e.run(ctx) }()
		return e, func() { cancel(); <-done }
	}
	// use calls a tool the way an agent would, and expects it in the log.
	use := func(agent string) {
		t.Helper()
		client := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "1"}, nil)
		session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
			Endpoint: "http://127.0.0.1:7777/mcp?agent=" + agent, DisableStandaloneSSE: true, HTTPClient: web}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()
		if res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_plans", Arguments: map[string]any{}}); err != nil || res.IsError {
			t.Fatal(res, err)
		}
		entries, err := logfile.Read(logfile.Path(c.Database.Path), 1)
		if err != nil || len(entries) != 1 || entries[0].Message != "tool called" || entries[0].Attrs[1].Value != agent {
			t.Errorf("the call is not the latest in the log: %+v, %v", entries, err)
		}
	}

	_, stopFirst := run()
	use("one")
	second, stopSecond := run()
	defer stopSecond()
	for range 100 {
		if second.problem() != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(second.problem(), "already in use") {
		t.Errorf("the second does not say why it waits: %q", second.problem())
	}
	stopFirst()
	use("two")
	if p := second.problem(); p != "" {
		t.Errorf("the problem is still there after taking over: %s", p)
	}
}
