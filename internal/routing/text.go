package routing

import "strings"

// ToolPrefix is the name prefix of cmgo's MCP tools under
// `claude mcp add --scope user cmgo` (spec §1.3).
const ToolPrefix = "mcp__cmgo__"

// named stands in for the TS tool namer t(): every $T in a TS template
// becomes ToolPrefix. It is applied to constant text only, never to input.
func named(s string) string {
	return strings.ReplaceAll(s, "$T", ToolPrefix)
}

// SessionStartLine is what SessionStart prints in place of the routing block
// (upstream surface spec §2.6).
const SessionStartLine = "cmgo: for large output use " + ToolPrefix + "ctx_execute, " + ToolPrefix + "ctx_batch and " + ToolPrefix + "ctx_search (load them with ToolSearch)."

// The Bash tip (routing-block.mjs:82-92), shown only past the env-gated
// command nudge, and the redirect messages (routing.mjs:771, 802, 815, 879),
// with the v2 tool names (upstream surface spec §2.6).
var (
	bashGuidance  = named("<context_guidance>\n  <tip>\n    When you intend to PROCESS the output (filter, count, parse, aggregate), use $Tctx_batch(commands, queries) for multiple commands or $Tctx_execute(language: \"javascript\", code: \"...\") for one — the raw output stays in the sandbox and only what you print enters your conversation. Shell stays the right surface when you intend to OBSERVE a short fixed output or when you are mutating state (git, mkdir, rm, mv, navigation); if you use $Tctx_execute(language: \"shell\"), write syntax for the host shell.\n  </tip>\n</context_guidance>")
	curlMessage   = named(`context-mode: curl/wget redirected. Call $Tctx_execute(language, code) to fetch the URL, derive your answer in code, and print only the result — the raw HTTP body stays in the sandbox instead of entering your conversation. Or call $Tctx_index(url, source) when you want to query the response later via $Tctx_search. Both have full network access. Retry the same call on a transient DNS error (EAI_AGAIN, ETIMEDOUT, ENETUNREACH).`)
	inlineMessage = named(`context-mode: Inline HTTP redirected. Call $Tctx_execute(language, code) to fetch, derive your answer in code, and console.log() only the result — the raw response body stays in the sandbox instead of entering your conversation. Full network access. Retry the same call on a transient DNS error (EAI_AGAIN, ETIMEDOUT, ENETUNREACH).`)
	buildHead     = named(`context-mode: Build tool redirected. Call $Tctx_execute(language: \"shell\", code: \"`)
	buildTail     = ` 2>&1 | tail -30\") to run the build and print only the tail — the verbose build log stays in the sandbox instead of entering your conversation. For more targeted output, replace \"tail -30\" with \"grep -E '(error|warning|FAIL|✗|×)'\" or similar, so only the lines that matter come back.`
	webFetchHead  = named(`context-mode: WebFetch redirected. Call $Tctx_index(url: "`)
	webFetchTail  = named(`", source: "...") to fetch + index the page, then $Tctx_search(queries: [...]) to query the indexed content — the raw page bytes stay in storage instead of entering your conversation. Or call $Tctx_execute(language, code) when you want to derive your answer in one round trip (parse, extract, count) without persisting the response. Both have full network access. Retry the same call on a transient DNS error (EAI_AGAIN, ETIMEDOUT, ENETUNREACH).`)
)

// buildMessage is the build-tool redirect text for command. The command is
// escaped as routing.mjs:811 does, and the template's \" stay literal: the
// Claude Code formatter never unescapes them.
func buildMessage(command string) string {
	safe := strings.ReplaceAll(command, `\`, `\\`)
	safe = strings.ReplaceAll(safe, `"`, `\"`)
	return buildHead + safe + buildTail
}

// webFetchMessage is the WebFetch deny text; url goes in raw (R1 P16).
func webFetchMessage(url string) string {
	return webFetchHead + url + webFetchTail
}

// The Bash read guidance texts (bash-read-guidance spec §1.5): %d is the
// estimate in KB and %s the largest file's name.
var (
	bashReadLong  = named("<context_guidance>\n  <tip>\n    This command prints about %d KB (%s) straight into your conversation. Reading to Edit the file? Use Read: Edit needs a prior Read, not cat. Reading to analyze, summarize, search or extract from it? Use $Tctx_execute(language, code, file) for one file, or $Tctx_batch(commands, queries) for several files or commands: the bytes stay in the sandbox and only what your code prints enters your conversation. To read only part of it, print just that part with head or tail.\n  </tip>\n</context_guidance>")
	bashReadShort = named("<context_guidance>\n  <tip>\n    About %d KB of output (%s). To edit it use Read; to analyze it use $Tctx_execute or $Tctx_batch; or print only the part you need.\n  </tip>\n</context_guidance>")
)
