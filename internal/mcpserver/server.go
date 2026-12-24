// Package mcpserver exposes core over MCP. Tools are what an agent wants to do,
// not what the database looks like; all rules stay in core.
package mcpserver

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/anirudh-janga/agenda/internal/core"
)

const instructions = `agenda holds long-running plans for software projects, from planning through implementation to operations, that agents carry out together.

A plan has ordered waves, a wave has stories that can be done in parallel, and a story has tasks, acceptance criteria and post-success checks. The agent that wrote a plan is usually not the one doing the work, so everything needed is in the story.

A story also has a code, three letters such as KTX that are unique in its plan. The person sees it in the UI, so name stories by code when you talk to them. Tools take the numeric id.

Use one stable, lowercase agent name in every call. Your claims and messages belong to it.

When you start, call introduce_self with your program and model, so that your work is attributed.

To work, repeat:
1. check_inbox. Act on each message, then ack_messages. Messages come back until acked.
2. claim_story. It returns a full brief. Calling it again returns the story you already hold.
3. Do the work. Keep tasks current with update_tasks, and use add_note for decisions and lessons the next agent needs.
4. record_checks with real evidence for every acceptance criterion, then complete_story. Attach the pull request or commits with add_link.
5. Test the result in the real world and record the post-success checks. The story is done when they pass.
If you cannot go on, use block_story and say what you need. Messages are only between agents, so this is also how you reach the person. With nothing to claim, call check_inbox with wait_seconds.

Messages titled "Routine: ..." are recurring work. Do what they say, then ack with a note on the result.

To plan, use create_plan with the whole tree. Write each story for a capable worker who knows nothing about this conversation.

To critique or improve a draft, use propose_revision on that plan. Never create a second plan as its next version. Only when the person asks, settle the review with finalize_plan.`

// agentHeader carries the caller's name from the URL to the tools.
const agentHeader = "X-Agenda-Agent"

// Options configures the server.
type Options struct {
	Store   *core.Store
	Token   string // required from clients when set
	Version string
	// Timezone is the default for new routines.
	Timezone string
	// Skills holds NAME/SKILL.md files, offered as prompts so that clients
	// without plugin support can use them too.
	Skills fs.FS
	Log    *slog.Logger
}

// Handler serves MCP at /mcp and a health check at /healthz. A client may name
// itself once with /mcp?agent=NAME rather than in every call.
func Handler(o Options) (http.Handler, error) {
	server := mcp.NewServer(&mcp.Implementation{Name: "agenda", Version: o.Version},
		&mcp.ServerOptions{Instructions: instructions})
	addTools(server, o)
	if err := addPrompts(server, o.Skills); err != nil {
		return nil, err
	}

	// Stateless, so agents that run for weeks survive a server restart.
	streamable := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, Logger: o.Log})

	mux := http.NewServeMux()
	mux.Handle("/mcp", authorize(o.Token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name := r.URL.Query().Get("agent"); name != "" {
			r.Header.Set(agentHeader, name)
		}
		streamable.ServeHTTP(w, r)
	})))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "agenda", o.Version)
	})
	// Web pages must not be able to reach a server on the user's machine.
	return http.NewCrossOriginProtection().Handler(mux), nil
}

func authorize(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "missing or wrong bearer token", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Serve answers requests on l until ctx is cancelled.
func Serve(ctx context.Context, l net.Listener, h http.Handler, log *slog.Logger) error {
	// Without ErrorLog, net/http would write to the terminal, over the UI.
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second,
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelError)}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		grace, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if srv.Shutdown(grace) != nil {
			srv.Close() // agents waiting on their inbox simply ask again
		}
	}()
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-stopped
	return nil
}
