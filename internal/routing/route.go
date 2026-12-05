package routing

import (
	neturl "net/url"
	"strings"

	"github.com/lang315/context-mode-go/internal/hookio"
	"github.com/lang315/context-mode-go/internal/security"
)

// Deps is what Route needs from the hook process.
type Deps struct {
	ProjectDir string // absolute project dir
	SessionID  string
	RunDir     string // $CMGO_DIR/run (guidance markers, MCP sentinels)
	Policy     *security.Policy
	Getenv     func(string) string // CMGO_BASH_NUDGE_MIN_COMMAND_BYTES
	MCPReady   func() bool         // usually func() bool { return MCPReady(RunDir) }
	Cwd        string              // dir that relative paths in a command resolve against
	Home       string              // for ~ in a command
}

// Redirect is the TS redirectMeta: what a redirect kept out of the context.
type Redirect struct {
	Tool, Type   string // "Bash","bash-redirected" | "Read","read-redirected" | "WebFetch","webfetch-redirected"
	BytesAvoided int64
	Summary      string // first 200 UTF-16 units
}

// Decision is the normalized TS routing decision.
type Decision struct {
	Action            string         // "" (passthrough), "deny", "ask", "modify", "context"
	Reason            string         // deny
	UpdatedInput      *hookio.Object // modify
	AdditionalContext string         // context
	Redirect          *Redirect
}

// Route ports routePreToolUse (routing.mjs:670-1017) for Claude Code with
// the spec §2.3 differences: no ctx_* or external-MCP branches, no
// fail-closed gate, and only the Claude Code input field names. subagent is
// true when the hook input has agent_id or agent_type.
func Route(toolName string, toolInput *hookio.Object, subagent bool, d Deps) Decision {
	if toolInput == nil {
		toolInput = &hookio.Object{}
	}
	switch toolName {
	case "Bash":
		return routeBash(toolInput, subagent, d)
	case "WebFetch":
		if !canRedirect(subagent, d) {
			return Decision{}
		}
		url, _ := toolInput.String("url")
		if neverDenyHost(url) {
			return Decision{}
		}
		return Decision{Action: "deny", Reason: webFetchMessage(url), Redirect: &Redirect{
			Tool: "WebFetch", Type: "webfetch-redirected", BytesAvoided: 16384, Summary: hookio.JSPrefix(url, 200),
		}}
	case "Agent":
		return routeAgent(toolInput)
	}
	return Decision{}
}

// neverDenyHost reports whether rawURL's host is, or is under, one of Claude's
// own artifact hosts, which WebFetch must reach (U: contracts/constants.ts:351-352).
func neverDenyHost(rawURL string) bool {
	u, err := neturl.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, d := range []string{"claude.ai", "claude.site", "claudeusercontent.com"} {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// canRedirect ports mcpRedirect (routing.mjs:28-32): the redirects that
// point at ctx_* tools pass through when the caller cannot call them.
func canRedirect(subagent bool, d Deps) bool {
	return !subagent && d.MCPReady != nil && d.MCPReady()
}

func routeBash(in *hookio.Object, subagent bool, d Deps) Decision {
	command, _ := in.String("command")
	if d.Policy != nil {
		// Only an explicit rule acts; allow and the default ask fall through.
		switch decision, pattern := d.Policy.EvaluateCommand(command); {
		case decision == "deny":
			return Decision{Action: "deny", Reason: "Blocked by security policy: matches deny pattern " + pattern}
		case decision == "ask" && pattern != "":
			return Decision{Action: "ask"}
		}
	}
	stripped := stripQuotedContent(command)
	if found, dangerous := curlCheck(stripped); found {
		if !dangerous || !canRedirect(subagent, d) {
			return Decision{}
		}
		dec := redirectTo(curlMessage)
		dec.Redirect = &Redirect{Tool: "Bash", Type: "bash-redirected", BytesAvoided: 8192, Summary: hookio.JSPrefix(command, 200)}
		return dec
	}
	if inlineHTTP(stripHeredocs(command)) {
		if !canRedirect(subagent, d) {
			return Decision{}
		}
		return redirectTo(inlineMessage)
	}
	if buildTool(stripped) {
		if !canRedirect(subagent, d) {
			return Decision{}
		}
		return redirectTo(buildMessage(command))
	}
	if isStructurallyBounded(command) {
		return Decision{}
	}
	if text, ok := bashReadGuidance(command, d); ok {
		return Decision{Action: "context", AdditionalContext: text}
	}
	// The Bash tip is off by default (upstream surface spec §2.6, D2); the
	// command nudge env var turns it on for commands of at least N bytes.
	if n := nudgeMinBytes(d.Getenv); n == 0 || len(command) < n {
		return Decision{}
	}
	return guidance(d, "bash", bashGuidance)
}

// nudgeMinBytes ports getBashNudgeMinCommandBytes (routing.mjs:97-108):
// an int in [1, 100000], else 0 (off).
func nudgeMinBytes(getenv func(string) string) int {
	if getenv == nil {
		return 0
	}
	n, ok := jsParseInt(getenv("CMGO_BASH_NUDGE_MIN_COMMAND_BYTES"))
	if !ok || n <= 0 || n > 100_000 {
		return 0
	}
	return int(n)
}

// guidance returns text as context the first time typ is due this session.
func guidance(d Deps, typ, text string) Decision {
	if !guidanceOnce(d.RunDir, d.SessionID, typ) {
		return Decision{}
	}
	return Decision{Action: "context", AdditionalContext: text}
}

// redirectTo is the TS Bash redirect: a modify whose command echoes msg.
// Format turns it into a deny with msg as the reason.
func redirectTo(msg string) Decision {
	in := &hookio.Object{}
	in.SetString("command", `echo "`+msg+`"`)
	return Decision{Action: "modify", UpdatedInput: in}
}

// routeAgent keeps only the subagent_type Bash to general-purpose rewrite
// (routing.mjs:894-916); the routing block is no longer appended (upstream
// surface spec §2.6, D3). Keys keep their order.
func routeAgent(in *hookio.Object) Decision {
	if st, _ := in.String("subagent_type"); st != "Bash" {
		return Decision{}
	}
	out := in.Clone()
	out.SetString("subagent_type", "general-purpose")
	return Decision{Action: "modify", UpdatedInput: out}
}
