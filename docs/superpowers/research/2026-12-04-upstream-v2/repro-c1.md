# C1 replay: Bash deny rules on whole code of non-shell ctx_execute

Scripts: scratchpad/c1-replay/replay.py, rules.py (python3 -I).

## Rules found
Global ~/.claude/settings.json: 9 Bash deny rules, 1 Read, 1 mcp:
- Bash(rm -rf /), Bash(sudo rm -rf *), six "Bash(<viewer> //Users/lang/.camoufox-recon.noindex/**)" rules for cat/head/tail/less/strings/xxd, and one grep variant (Bash(grep * //...camoufox-recon.noindex/**)).
- Read(//Users/lang/.camoufox-recon.noindex/**), mcp__gitnexus__rename
Project settings with Bash deny (none has a replayed ctx call): context-mode, mksglu/context-mode, .grok marketplace-cache (Bash(sudo *), Bash(rm -rf /*)); fx-trading (Bash(rm -rf /), Bash(sudo rm *)); deps/react (yarn download-build:*, yarn download-build-for-head:*, npm:*, pnpm:*, bun:*, npx:*).
Read-only deny rules in about 15 other projects (./**/*.db, .env etc.): out of scope for C1.
Bash rules effective for the replayed cwds: 9 (global only).

## Calls replayed
899 ctx_execute/_file/_batch calls in 107 cwds: 803 execute (440 shell, 363 non-shell: python 307, javascript 56), 96 batch.
Matcher: port of v2 user-deny.ts matchCommand (whole text, * and ? any char incl newline, `cmd:*` = head then end/whitespace, literal-run fast-no).

## Result
- New denials (non-shell whole-code): 0 of 363. By language: none. By rule: none.
- Current embedded check on same calls (approximation of embedded.go): 0.
- Delta: 0. TP 0, FP 0. No example hits exist.
- Shell-language whole-text hits (unchanged by C1): 0. Batch hits: 0.
- No call names the denied camoufox-recon dir. All 9 rules anchor at code start (`cat `, `sudo `, `rm -rf /`), and python/js code never starts with those.

## Caveats
- Risk is rule-dependent. A leading-`*` rule such as Bash(*secrets*) would flag any code that mentions the string (comment, string literal). None exists today. Such a hit is a TP only if the code reads the file; the matcher cannot tell.
- Project rules resolved from transcript cwd only (no walk-up); worktree cwds without settings get global rules only.
- Current-check approximation ignores collectCommandElements details.
