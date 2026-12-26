package mcpserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lang315/context-mode-go/internal/fetch"
	"github.com/lang315/context-mode-go/internal/security"
	"github.com/lang315/context-mode-go/internal/store"
	"github.com/lang315/context-mode-go/internal/walk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// indexSpec is ctx_index with v2's path, content and url (upstream index
// spec §2.1). url keeps its 2a checks (plan decision 4).
var indexSpec = toolSpec{
	Name: "ctx_index",
	Desc: "Example: `ctx_index({path:\"docs/api.md\"})`. Required: one of path, content, url.\n" +
		"Stores content so it can be searched later: a local file or folder (nested .gitignore files are respected), raw text, or a URL, which is fetched and converted to Markdown. Use it for documentation or large files you will query more than once, then use ctx_search instead of reading the content again. Returns the source label and how many chunks were stored.",
	Fields: []field{
		{Name: "path", Kind: kindString},
		{Name: "content", Kind: kindString},
		{Name: "url", Kind: kindString, MinLen: 1},
		{Name: "source", Kind: kindString},
	},
}

// oneOfInputLine is v2's ONE_OF_INPUT line (U:index.ts:148).
const oneOfInputLine = "Pass exactly one of path, content, url. Fix: drop the extra field."

// invalidPathLine is v2's INVALID_ARGS line for path (U:index.ts:75).
const invalidPathLine = "Invalid argument path. Fix: pass an existing file or folder."

func registerIndex(s *mcp.Server, d *Deps) {
	s.AddTool(&mcp.Tool{
		Name:        indexSpec.Name,
		Title:       "Index File, Folder, Text or URL",
		Description: indexSpec.Desc,
		InputSchema: indexSpec.inputSchema(),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(true)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (res *mcp.CallToolResult, _ error) {
		var raw int64
		defer func() { d.Stats.Record(d, "ctx_index", callID(req), raw, res) }()
		res, raw = indexTool(ctx, d, req.Params.Arguments, callRootsOf(req))
		return res, nil
	})
}

// indexItem is one text to store. read runs only when the item is stored,
// so a folder never holds every file in memory; ok false skips the item.
type indexItem struct {
	label string
	kind  string // "md", "html" or "text" (spec §5)
	read  func() (text string, ok bool)
}

// indexTool is U:index.ts:146-190 (spec §2.2): exactly one input, its items,
// each stored with IndexText, then one reply. It also returns the bytes read
// (stats spec §1.3). A call that asks the host for its roots reads nothing.
func indexTool(ctx context.Context, d *Deps, rawArgs []byte, cr callRoots) (*mcp.CallToolResult, int64) {
	a, line := indexSpec.check(rawArgs)
	if line != "" {
		return reply(line, true), 0
	}
	given := 0
	for _, f := range []string{"path", "content", "url"} {
		if _, ok := a[f]; ok {
			given++
		}
	}
	if given != 1 {
		return reply(oneOfInputLine, true), 0
	}
	source, hasSource := a["source"].(string)
	var items []indexItem
	var from, file string
	switch {
	case a["url"] != nil:
		return indexURL(ctx, d, a["url"].(string), source)
	case a["content"] != nil:
		text := a["content"].(string)
		from = "content"
		if hasSource {
			from = source
		}
		kind := "text"
		if store.HasMdStructure(text) {
			kind = "md"
		}
		items = []indexItem{{label: from, kind: kind, read: func() (string, bool) { return text, true }}}
	default:
		var res *mcp.CallToolResult
		if items, from, file, res = pathItems(d, a["path"].(string), source, hasSource, cr); res != nil {
			return res, 0
		}
	}
	return storeItems(ctx, d, items, from, file)
}

// pathItems is the path branch (spec §2.3). The roots decision comes first:
// nothing is read before it. from is the only item's label, else the path
// as given; file is the path label of a single file stored under source.
func pathItems(d *Deps, p, source string, hasSource bool, cr callRoots) (items []indexItem, from, file string, res *mcp.CallToolResult) {
	root, ask, err := d.checkPath(p, cr)
	switch {
	case ask != nil:
		return nil, "", "", ask
	case errors.Is(err, security.ErrOutside):
		return nil, "", "", reply(outsideRootLine(p, d.rootDir()), true)
	case err != nil:
		return nil, "", "", reply(err.Error(), true)
	}
	// raw is what CheckReadPath judged: ".." keeps its OS meaning. abs, the
	// cleaned path in the given spelling, gives the labels.
	raw, abs := p, p
	if !filepath.IsAbs(p) {
		raw, abs = d.Cfg.ProjectDir+string(filepath.Separator)+p, filepath.Join(d.Cfg.ProjectDir, p)
	}
	fi, err := os.Stat(raw)
	if err != nil {
		// Only a path inside a root says it is missing; one admitted by a
		// Read() allow rule alone does not tell (plan decision 2).
		if root != "" {
			return nil, "", "", reply(invalidPathLine, true)
		}
		return nil, "", "", reply(outsideRootLine(p, d.rootDir()), true)
	}
	switch {
	case fi.Mode().IsRegular():
		label := pathLabelOf(d.rootDir(), abs)
		if hasSource {
			label, file = source, label
		}
		return []indexItem{{label: label, kind: kindOfPath(abs), read: readUTF8(raw)}}, label, file, nil
	case fi.IsDir():
		real, err := filepath.EvalSymlinks(raw)
		if err != nil {
			return nil, "", "", reply(invalidPathLine, true)
		}
		contain := root
		if contain == "" { // admitted by a Read() allow rule: the folder is its own root (decision 2)
			contain = real
		}
		roots := d.readRoots(cr)
		for _, f := range walk.Dir(real, contain) {
			// A denied file is skipped without a word (Q51): not counted, so its
			// label never becomes from. Both the realpath and the spelling the
			// user gave are checked, so a rule on a link's name holds.
			given := filepath.Join(abs, f.Rel)
			if _, denied := d.Policy.ReadDenied(f.Abs, roots...); denied {
				continue
			}
			if _, denied := d.Policy.ReadDenied(given, roots...); denied {
				continue
			}
			items = append(items, indexItem{label: pathLabelOf(d.rootDir(), given), kind: kindOfPath(f.Rel), read: readUTF8(f.Abs)})
		}
		from = slashed(p)
		if len(items) == 1 {
			from = items[0].label
		}
		return items, from, "", nil
	default: // a FIFO, socket or device: reading it could block (decision 1)
		return nil, "", "", reply(invalidPathLine, true)
	}
}

// storeItems stores each item and words the reply (spec §2.2 steps 3-4).
func storeItems(ctx context.Context, d *Deps, items []indexItem, from, file string) (*mcp.CallToolResult, int64) {
	var sources, chunks int
	var bytes, lastID int64
	for _, it := range items {
		if ctx.Err() != nil {
			return reply(cancelledLine, true), bytes
		}
		text, ok := it.read()
		if !ok {
			continue
		}
		bytes += int64(len(text))
		kind := it.kind
		if kind == "html" {
			if md, err := fetch.HTMLToMarkdown(text); err == nil {
				text, kind = md, "md"
			} else {
				kind = "text"
			}
		}
		cs, stored := store.ChunkSpans(text, store.ChunkMaxBytes), ""
		if kind == "md" { // ChunkMarkdown drops blank lines between sections: keep the text (spec §5)
			cs, stored = store.ChunkMarkdown(text, store.ChunkMaxBytes), text
		}
		ir, err := d.Store.IndexText(d.key(), it.label, cs, stored)
		if err != nil {
			return reply("Index error: "+err.Error(), true), bytes
		}
		sources++
		chunks += ir.TotalChunks
		lastID = ir.SourceID
	}
	head := "Indexed " + strconv.Itoa(sources) + " source(s), " + strconv.Itoa(chunks) + " chunk(s) from "
	line := head + shownLabel(from, 0) + "."
	if sources == 1 && lastID > 0 { // one source: its handle first, then its label (U:index.ts:173-182)
		line = head + store.SourceHandle(lastID) + ". " + indexedLabelLine(from, lastID)
		if file != "" {
			line += " (file: " + file + ")"
		}
	}
	return reply(capBytes(line, outputCap), false), bytes
}

// readUTF8 reads path when called, only if it opens as a regular file; a file
// that is not valid UTF-8 is binary and skipped (U:index.ts readUtf8).
func readUTF8(path string) func() (string, bool) {
	return func() (string, bool) {
		b, err := walk.ReadRegular(path)
		if err != nil || !utf8.Valid(b) {
			return "", false
		}
		return string(b), true
	}
}

// kindOfPath is U:index.ts kindOfPath.
func kindOfPath(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".md":
		return "md"
	case ".html", ".htm":
		return "html"
	}
	return "text"
}

// pathLabelOf is a path's label: relative to the worktree with "/" separators
// (spec §2.3 step 4). Inside worktreeDir (case folded on darwin) it keeps the
// given spelling of the rest; outside it is a "../" path (plan decision 3).
func pathLabelOf(worktreeDir, abs string) string {
	wt, p := filepath.Clean(worktreeDir), filepath.Clean(abs)
	fw, fp := wt, p
	if runtime.GOOS == "darwin" {
		fw, fp = strings.ToLower(wt), strings.ToLower(p)
	}
	if len(fw) == len(wt) && len(fp) == len(p) && strings.HasPrefix(fp, fw+string(filepath.Separator)) {
		return slashed(p[len(wt)+1:])
	}
	if rel, err := filepath.Rel(wt, p); err == nil {
		return slashed(rel)
	}
	return slashed(p)
}

// slashed is U:fts.ts pathLabel: backslashes become "/".
func slashed(p string) string { return strings.ReplaceAll(p, `\`, "/") }

// indexURL is 2a's url branch, unchanged: it fetches one URL with cmgo's
// fetcher (PR 1 SSRF checks, 30 s, 50 MB), chunks it by content kind and
// indexes it under source, else the URL. It also returns the body size.
func indexURL(ctx context.Context, d *Deps, url, label string) (*mcp.CallToolResult, int64) {
	if label == "" {
		label = url
	}
	res, err := d.Fetch.Fetch(ctx, url)
	if err != nil {
		return reply(fetchErrorText(url, err), true), 0
	}
	var chunks []store.Chunk
	switch res.Kind {
	case fetch.KindJSON:
		if chunks, err = store.ChunkJSON(res.Body, store.ChunkMaxBytes); err != nil || len(chunks) == 0 {
			chunks = store.ChunkPlainText(res.Body, 20)
		}
	case fetch.KindHTML:
		chunks = store.ChunkMarkdown(res.Body, store.ChunkMaxBytes)
	default:
		chunks = store.ChunkPlainText(res.Body, 20)
	}
	ir, err := d.Store.Index(d.key(), label, chunks)
	if err != nil {
		return reply("Fetch error: "+err.Error(), true), int64(len(res.Body))
	}
	// One source: its handle first, then its label (U:tools/index.ts:173-176).
	return reply("Indexed 1 source(s), "+strconv.Itoa(ir.TotalChunks)+" chunk(s) from "+store.SourceHandle(ir.SourceID)+". "+
		indexedLabelLine(label, ir.SourceID), false), int64(len(res.Body))
}

// fetchErrorText keeps cmgo's fetch error texts (S:3606-3616, PR 1 §4.C6).
func fetchErrorText(url string, err error) string {
	if errors.Is(err, fetch.ErrEmpty) {
		return "Fetched " + url + " but got empty content"
	}
	return "Failed to fetch " + url + ": " + err.Error()
}
