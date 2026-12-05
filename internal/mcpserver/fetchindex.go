package mcpserver

import (
	"context"
	"errors"
	"strconv"

	"github.com/lang315/context-mode-go/internal/fetch"
	"github.com/lang315/context-mode-go/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// indexSpec is ctx_index in 2a: URLs only (upstream surface spec §2.4).
var indexSpec = toolSpec{
	Name: "ctx_index",
	Desc: "Example: `ctx_index({url:\"https://example.com/docs\"})`. Required: url.\n" +
		"Stores content so it can be searched later: a URL, which is fetched and converted to Markdown. Use it for documentation you will query more than once, then use ctx_search instead of reading the content again. Returns the source label and how many chunks were stored.",
	Fields: []field{
		{Name: "url", Kind: kindString, Required: true, MinLen: 1},
		{Name: "source", Kind: kindString},
	},
}

func registerIndex(s *mcp.Server, d *Deps) {
	s.AddTool(&mcp.Tool{
		Name:        indexSpec.Name,
		Title:       "Fetch & Index URL(s)",
		Description: indexSpec.Desc,
		InputSchema: indexSpec.inputSchema(),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(true)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (res *mcp.CallToolResult, _ error) {
		var raw int64
		defer func() { d.Stats.Record(d, "ctx_index", raw, res) }()
		res, raw = indexTool(ctx, d, req.Params.Arguments)
		return res, nil
	})
}

// indexTool fetches one URL with cmgo's fetcher (PR 1 SSRF checks, 30 s, 50 MB),
// chunks it by content kind and indexes it under source, else the URL. It also
// returns the body size (stats spec §1.3).
func indexTool(ctx context.Context, d *Deps, rawArgs []byte) (*mcp.CallToolResult, int64) {
	a, line := indexSpec.check(rawArgs)
	if line != "" {
		return reply(line, true), 0
	}
	url := a["url"].(string)
	label, _ := a["source"].(string)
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
