package mcpserver

import (
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lang315/context-mode-go/internal/store"
)

// statsFlushWait bounds how long ctx_stats and ctx_purge wait for queued
// records to be written.
const statsFlushWait = time.Second

// statsQueue is how many records wait for the worker. When it is full a
// record is dropped: stats are best effort, a tool call is not.
const statsQueue = 256

// StatsRecorder writes this server's tool_stats rows (stats spec §1.3).
// Record only enqueues; one background worker writes, so a tool call never
// waits on the DB (another session may hold its write lock for a while).
// The zero value works; the worker starts with the first Record.
type StatsRecorder struct {
	ServerID  string // "<pid>-<start unix nanos>" of this cmgo serve process
	CCPID     int    // owning Claude Code process, 0 if unknown
	StartedAt string // server start, UTC 'YYYY-MM-DD HH:MM:SS'

	mu     sync.RWMutex
	ch     chan statJob
	closed bool
	done   chan struct{} // closed when the worker has stopped
}

// statJob is one finished call, or (flush set) a marker the worker answers
// once everything queued before it is written.
type statJob struct {
	st             *store.Store
	project, tool  string
	callID         string // Claude Code's tool use id, "" when the call had none
	returned, kept int64
	unmeasured     int64 // 1 for a ctx_execute run that could not be measured
	flush          chan struct{}
}

// start creates the queue and the worker. The caller holds r.mu.
func (r *StatsRecorder) start() {
	r.ch = make(chan statJob, statsQueue)
	r.done = make(chan struct{})
	go func() {
		defer close(r.done)
		for j := range r.ch {
			if j.flush != nil {
				close(j.flush)
				continue
			}
			_ = j.st.AddToolStatExec(r.ServerID, r.CCPID, j.project, r.StartedAt, j.tool, j.returned, j.kept, j.unmeasured, j.callID)
		}
	}()
}

// MaxKeptPerCall caps bytes_kept for one call at about what one Bash result
// can carry into the context (Claude Code shows about 30,000 characters and
// spills the rest to a file), so a run that reads or downloads a large file
// counts what the context was spared, not the file size. TS has no cap.
const MaxKeptPerCall = 30000

// Record adds one finished call of tool: bytes_returned is the UTF-8 size of
// the result text, bytes_kept is max(0, raw - returned) up to MaxKeptPerCall,
// where raw is what the tool produced or read. A nil recorder records
// nothing, a full queue or a closed recorder drops the call, and a failed
// write is dropped too: stats never fail or slow a tool.
func (r *StatsRecorder) Record(d *Deps, tool, callID string, raw int64, res *mcp.CallToolResult) {
	r.RecordExec(d, tool, callID, raw, res, false)
}

// RecordExec is Record for a call that ran code: unmeasured says the executor
// could not count what the code read, so its kept bytes are unknown (not zero).
func (r *StatsRecorder) RecordExec(d *Deps, tool, callID string, raw int64, res *mcp.CallToolResult, unmeasured bool) {
	if r == nil || res == nil || res.InputRequests != nil { // the first round of a two-round call counts with the second
		return
	}
	var returned int64
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			returned += int64(len(tc.Text))
		}
	}
	job := statJob{st: d.Store, project: d.Cfg.ProjectKey, tool: tool, callID: callID, returned: returned, kept: min(max(0, raw-returned), MaxKeptPerCall)}
	if unmeasured {
		job.unmeasured = 1
	}
	r.mu.Lock() // not RLock: the first call starts the worker
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	if r.ch == nil {
		r.start()
	}
	select {
	case r.ch <- job:
	default: // full: drop
	}
}

// callID is the call's Claude Code tool use id, _meta["claudecode/toolUseId"]
// (PR 5 spec §2.3), or "" when it is missing or not a string.
func callID(req *mcp.CallToolRequest) string {
	if req == nil || req.Params == nil {
		return ""
	}
	id, _ := req.Params.Meta["claudecode/toolUseId"].(string)
	return id
}

// Flush waits until every record queued before the call is written, or
// timeout passes; it reports whether they were. Tests and ctx_stats use it so
// a report sees the calls before it.
func (r *StatsRecorder) Flush(timeout time.Duration) bool {
	if r == nil {
		return true
	}
	marker := make(chan struct{})
	r.mu.Lock()
	if r.closed || r.ch == nil {
		r.mu.Unlock()
		return true // nothing is queued
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		select {
		case r.ch <- statJob{flush: marker}:
			r.mu.Unlock()
			select {
			case <-marker:
				return true
			case <-deadline.C:
				return false
			}
		case <-deadline.C:
			r.mu.Unlock()
			return false
		default:
			// Queue full: Record cannot enqueue while we hold the lock, so
			// release it briefly and let the worker make room.
			r.mu.Unlock()
			time.Sleep(time.Millisecond)
			r.mu.Lock()
			if r.closed {
				r.mu.Unlock()
				return true
			}
		}
	}
}

// Close stops accepting records and waits up to timeout for the worker to
// write what is queued. Serve calls it at shutdown with a short limit.
func (r *StatsRecorder) Close(timeout time.Duration) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	ch, done := r.ch, r.done
	if ch != nil {
		close(ch)
	}
	r.mu.Unlock()
	if done == nil {
		return
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	}
}
