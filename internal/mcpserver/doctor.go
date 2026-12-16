package mcpserver

import (
	"context"

	"github.com/lang315/context-mode-go/internal/doctor"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// doctorSpec takes no arguments (upstream surface spec §2.1).
var doctorSpec = toolSpec{
	Name: "ctx_doctor",
	Desc: "Example: `ctx_doctor({})`. Required: none.\n" +
		"Checks this cmgo install and reports one [OK], [WARN] or [FAIL] line per check, with a fix hint for each problem. Use it when cmgo seems broken.",
}

// registerDoctor registers ctx_doctor (spec §1): the `cmgo doctor` text,
// run inside this server.
func registerDoctor(s *mcp.Server, d *Deps, version string) {
	s.AddTool(&mcp.Tool{
		Name:        "ctx_doctor",
		Title:       "Run Diagnostics",
		Description: doctorSpec.Desc,
		InputSchema: doctorSpec.inputSchema(),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(bool), IdempotentHint: true, OpenWorldHint: new(bool)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if _, line := doctorSpec.check(req.Params.Arguments); line != "" {
			res := reply(line, true)
			d.Stats.Record(d, doctorSpec.Name, callID(req), 0, res)
			return res, nil
		}
		e := doctor.NewEnv(d.Cfg, version, d.Exec)
		if d.Binary != "" {
			e.Binary = d.Binary
		}
		text, _ := doctor.Report(ctx, e)
		res := TextResult(text, false)
		d.Stats.Record(d, "ctx_doctor", callID(req), 0, res)
		return res, nil
	})
}
