// Package mcpserver registers cmgo's MCP tools and formats their output.
package mcpserver

import (
	"sync"
	"time"

	"github.com/lang315/context-mode-go/internal/config"
	"github.com/lang315/context-mode-go/internal/executor"
	"github.com/lang315/context-mode-go/internal/fetch"
	"github.com/lang315/context-mode-go/internal/security"
	"github.com/lang315/context-mode-go/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Deps are the long-lived services every tool handler uses.
type Deps struct {
	Cfg    config.Config
	Store  *store.Store
	Exec   *executor.Executor
	Policy *security.Policy
	Fetch  *fetch.Fetcher
	Now    func() time.Time // injectable clock; defaults to time.Now
	Stats  *StatsRecorder   // nil records no tool_stats
	Binary string           // cmgo's path for ctx_doctor and ctx_upgrade; "" = this executable
	// Session is the current Claude session id; nil asks the store for the
	// session linked to Stats.CCPID (upstream surface plan decision 4).
	Session func() string

	scratchMu   sync.Mutex
	scratchDirs map[string]string // session id -> scratchpad dir found (upstream index plan decision 5)
}

// session is the current session id, "" when unknown.
func (d *Deps) session() string {
	if d.Session != nil {
		return d.Session()
	}
	ccPID := 0
	if d.Stats != nil {
		ccPID = d.Stats.CCPID
	}
	sid, err := d.Store.CurrentSession(ccPID, d.Cfg.ProjectKey)
	if err != nil {
		return ""
	}
	return sid
}

// key is where this server's new sources belong.
func (d *Deps) key() store.Key {
	return store.Key{Project: d.Cfg.ProjectKey, Worktree: d.Cfg.Worktree, Session: d.session()}
}

// New builds the MCP server with all nine tools registered.
// serverInstructions is cmgo's MCP instructions text (upstream surface spec §2.1).
const serverInstructions = "cmgo keeps large output out of the conversation. When a step counts, sums, filters or finds something in more than about 20 lines of data (logs, test or build output, big JSON or CSV, long files, web pages), use ctx_execute (file: for one file) or ctx_batch, and print only the answer. A large Bash result is indexed and cut to its head and tail; ctx_search reads the rest. Use normal tools for small output and edits."

func New(d *Deps, version string) *mcp.Server {
	if d.Now == nil {
		d.Now = time.Now
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "cmgo", Version: version}, &mcp.ServerOptions{Instructions: serverInstructions})
	registerExecute(s, d)
	registerBatch(s, d)
	registerSearch(s, d)
	registerIndex(s, d)
	registerResume(s, d)
	registerPurge(s, d)
	registerStats(s, d, version)
	registerDoctor(s, d, version)
	registerUpgrade(s, d)
	return s
}
