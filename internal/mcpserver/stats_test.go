package mcpserver

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/anirudh-janga/agenda/internal/core"
)

func TestToolCallsAreCounted(t *testing.T) {
	ctx := t.Context()
	store, err := core.Open(ctx, filepath.Join(t.TempDir(), "agenda.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server := mcp.NewServer(&mcp.Implementation{Name: "agenda", Version: "test"}, nil)
	addTools(server, Options{Store: store, Log: slog.New(slog.DiscardHandler)})
	near, far := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, far, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, near, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	c := client{t, cs}

	c.ok("list_plans", object{"agent": "ann"})
	c.refused("get_plan", object{"agent": "ann", "plan_id": 7}, "no plan 7")
	c.refused("list_plans", object{}, "say who you are") // by nobody, so not counted

	st, err := store.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Calls.Calls != 2 || st.Calls.Refused != 1 || len(st.Tools) != 2 || len(st.Callers) != 1 || st.Callers[0].Name != "ann" {
		t.Errorf("unexpected counts: %+v", st)
	}
}
