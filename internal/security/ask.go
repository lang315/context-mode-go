package security

// AskCommand returns the first Bash ask rule that matches an element of cmd,
// or "". Elements and files loop as matchCommand does (elements outer, files
// inner). Allow rules are not read: Claude Code checks deny, then ask, then
// allow, and an allow must not hide a later file's ask (spec §1).
func (p *Policy) AskCommand(cmd string) string {
	if p == nil {
		return ""
	}
	return askMatch(p.rules(), cmd)
}

// AskCode is AskCommand for ctx_execute code: shell code is one command, other
// languages go through the embedded-command extractor that deny uses.
func (p *Policy) AskCode(language, code string) string {
	if p == nil {
		return ""
	}
	if language == "shell" {
		return askMatch(p.rules(), code)
	}
	cmds := extractShellCommands(code, language)
	if len(cmds) == 0 {
		return ""
	}
	rules := p.rules() // one stat per settings file per call
	for _, c := range cmds {
		if pat := askMatch(rules, c); pat != "" {
			return pat
		}
	}
	return ""
}

func askMatch(rules []*fileRules, cmd string) string {
	if pat := askElements(rules, elementsFor(collectCommandElements(cmd))); pat != "" {
		return pat
	}
	return askElements(rules, elementsFor(lineSegments(cmd))) // line fallback, see lineSegments
}

func askElements(rules []*fileRules, els []string) string {
	for _, el := range els {
		for _, r := range rules {
			if pat := firstMatch(r.bashAsk, el); pat != "" {
				return pat
			}
		}
	}
	return ""
}
