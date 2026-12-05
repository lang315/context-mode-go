package mcpserver

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lang315/context-mode-go/internal/hookio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// outputCap is v2's OUTPUT_CAP: every reply of the surface tools is cut to
// this many bytes (upstream surface spec §2.1, U:sandbox/cap.ts).
const outputCap = 16384

// correctedCallCap is v2's CORRECTED_CALL_CAP, in UTF-16 units.
const correctedCallCap = 300

type fieldKind int

const (
	kindString  fieldKind = iota // JSON string
	kindBool                     // JSON boolean
	kindInt                      // JSON number with no fraction
	kindStrings                  // JSON array of strings
)

// field is one property of a strict tool schema.
type field struct {
	Name     string
	Kind     fieldKind
	Required bool
	Enum     []string // kindString: allowed values; nil = any string
	MinLen   int      // kindString: min characters; kindStrings: min items
	ItemMin  int      // kindStrings: min characters per item
	Gt0      bool     // kindInt: must be > 0
	Ge0      bool     // kindInt: must be >= 0
	Max      int64    // kindInt: must be <= Max when Max > 0
	Desc     string   // JSON Schema description
}

// toolSpec is a tool's strict schema: unknown fields, wrong types and missing
// required fields are refused with v2's one-line error (spec §2.1, S3).
type toolSpec struct {
	Name   string
	Desc   string  // its first backtick span is the correct-call example
	Fields []field // schema order: the order of issues and of the generated schema
}

type issue struct {
	path []string
	msg  string
}

// jsType names the JS type of a raw JSON value, as zod's "received" does.
func jsType(v json.RawMessage) string {
	v = bytes.TrimSpace(v)
	if len(v) == 0 {
		return "undefined"
	}
	switch v[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	return "number"
}

func invalidType(expected string, v json.RawMessage) string {
	return "Invalid input: expected " + expected + ", received " + jsType(v)
}

// Args is a checked arguments object: string, bool, int64 or []string values.
type Args map[string]any

// validate checks o against the fields in schema order, then names the first
// unknown key last, as zod v4's strict object does.
func (t *toolSpec) validate(o *hookio.Object) (Args, []issue) {
	args := Args{}
	var issues []issue
	add := func(msg string, path ...string) { issues = append(issues, issue{path, msg}) }
	for _, f := range t.Fields {
		v, ok := o.Get(f.Name)
		if !ok {
			if f.Required {
				add(invalidType(f.kindName(), nil), f.Name)
			}
			continue
		}
		if jsType(v) != f.kindName() {
			add(invalidType(f.kindName(), v), f.Name)
			continue
		}
		switch f.Kind {
		case kindString:
			var s string
			_ = json.Unmarshal(v, &s)
			switch {
			case f.Enum != nil && !slices.Contains(f.Enum, s):
				q := make([]string, len(f.Enum))
				for i, e := range f.Enum {
					q[i] = string(hookio.QuoteString(e))
				}
				add("Invalid option: expected one of "+strings.Join(q, "|"), f.Name)
			case hookio.JSLen(s) < f.MinLen:
				add("Too small: expected string to have >="+strconv.Itoa(f.MinLen)+" characters", f.Name)
			default:
				args[f.Name] = s
			}
		case kindBool:
			var b bool
			_ = json.Unmarshal(v, &b)
			args[f.Name] = b
		case kindInt:
			n, err := strconv.ParseFloat(string(bytes.TrimSpace(v)), 64)
			bad := err != nil || n != math.Trunc(n)
			if bad {
				add("Invalid input: expected int, received number", f.Name)
			}
			if f.Gt0 && n <= 0 {
				bad = true
				add("Too small: expected number to be >0", f.Name)
			}
			if f.Ge0 && n < 0 {
				bad = true
				add("Too small: expected number to be >=0", f.Name)
			}
			if f.Max > 0 && n > float64(f.Max) {
				bad = true
				add("Too big: expected number to be <="+strconv.FormatInt(f.Max, 10), f.Name)
			}
			if !bad {
				args[f.Name] = int64(n)
			}
		case kindStrings:
			var items []json.RawMessage
			_ = json.Unmarshal(v, &items)
			out, bad := make([]string, 0, len(items)), false
			for i, it := range items {
				if jsType(it) != "string" {
					bad = true
					add(invalidType("string", it), f.Name, strconv.Itoa(i))
					continue
				}
				var s string
				_ = json.Unmarshal(it, &s)
				if hookio.JSLen(s) < f.ItemMin {
					bad = true
					add("Too small: expected string to have >="+strconv.Itoa(f.ItemMin)+" characters", f.Name, strconv.Itoa(i))
				}
				out = append(out, s)
			}
			if len(items) < f.MinLen {
				bad = true
				add("Too small: expected array to have >="+strconv.Itoa(f.MinLen)+" items", f.Name)
			}
			if !bad {
				args[f.Name] = out
			}
		}
	}
	for _, k := range o.Keys() {
		if !slices.ContainsFunc(t.Fields, func(f field) bool { return f.Name == k }) {
			add(`Unknown field "` + k + `". Fix: use "queries".`)
			break
		}
	}
	return args, issues
}

func (f field) kindName() string {
	switch f.Kind {
	case kindBool:
		return "boolean"
	case kindInt:
		return "number"
	case kindStrings:
		return "array"
	}
	return "string"
}

// check validates a tools/call arguments object. It returns the arguments
// (string, bool, int64 or []string values) and "", or the one-line error of
// U:tools/registry.ts:130-147 (invalidCallLine).
func (t *toolSpec) check(raw json.RawMessage) (Args, string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		trimmed = []byte("{}")
	}
	if jsType(trimmed) != "object" {
		return nil, t.Name + ": " + invalidType("object", trimmed) + ". Correct call: " + t.example()
	}
	o, err := hookio.ParseObject(trimmed)
	if err != nil {
		return nil, t.Name + ": Invalid arguments. Correct call: " + t.example()
	}
	args, issues := t.validate(o)
	if len(issues) == 0 {
		return args, ""
	}
	// Every issue a top-level field the caller left out: the corrected call keeps their args.
	onlyMissing := true
	for _, is := range issues {
		if len(is.path) != 1 || o.Has(is.path[0]) {
			onlyMissing = false
		}
	}
	parts := make([]string, 0, 3)
	for _, is := range issues[:min(len(issues), 3)] {
		where := ""
		if len(is.path) > 0 {
			where = strings.Join(is.path, ".") + ": "
		}
		msg := is.msg
		if onlyMissing {
			msg = "missing"
		}
		one := hookio.JSTrim(strings.ReplaceAll(where+msg, "\n", " "))
		parts = append(parts, strings.TrimRight(one, "."))
	}
	call := t.example()
	if onlyMissing {
		call = t.correctedCall(o)
	}
	return nil, t.Name + ": " + strings.Join(parts, "; ") + ". Correct call: " + call
}

// example is the first backtick span of the description (U:registry.ts callExample).
func (t *toolSpec) example() string {
	a := strings.IndexByte(t.Desc, '`')
	if a < 0 {
		return t.Name + "({})"
	}
	b := strings.IndexByte(t.Desc[a+1:], '`')
	if b < 0 {
		return t.Name + "({})"
	}
	return t.Desc[a+1 : a+1+b]
}

// exampleArgs parses the example `name({key:<JSON>,...})` by quoting each bare
// key outside a string, as U:registry.ts:76-99 does.
func (t *toolSpec) exampleArgs() *hookio.Object {
	call := t.example()
	empty, _ := hookio.ParseObject(nil)
	if len(call) < len(t.Name)+2 {
		return empty
	}
	src := call[len(t.Name)+1 : len(call)-1]
	var js strings.Builder
	inString, keyStart := false, -1
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case inString:
			js.WriteByte(c)
			if c == '\\' && i+1 < len(src) {
				i++
				js.WriteByte(src[i])
			} else if c == '"' {
				inString = false
			}
		case keyStart >= 0:
			if c == ':' {
				js.WriteString(`"` + src[keyStart:i] + `":`)
				keyStart = -1
			}
		default:
			js.WriteByte(c)
			if c == '"' {
				inString = true
			} else if (c == '{' || c == ',') && i+1 < len(src) && !strings.ContainsRune(`"}{[`, rune(src[i+1])) {
				keyStart = i + 1
			}
		}
	}
	o, err := hookio.ParseObject([]byte(js.String()))
	if err != nil {
		return empty
	}
	return o
}

// correctedCall is U:registry.ts:105-117: the example's values, then each
// caller value the schema accepts, in the caller's order.
func (t *toolSpec) correctedCall(given *hookio.Object) string {
	args := t.exampleArgs()
	if _, is := t.validate(args); len(is) > 0 {
		return t.example()
	}
	for _, k := range given.Keys() {
		v, _ := given.Get(k)
		next := args.Clone()
		next.Set(k, v)
		if _, is := t.validate(next); len(is) == 0 {
			args = next
		}
	}
	parts := make([]string, 0, len(args.Keys()))
	for _, k := range args.Keys() {
		v, _ := args.Get(k)
		var x any
		_ = json.Unmarshal(v, &x)
		b, _ := hookio.Marshal(x)
		parts = append(parts, k+":"+string(b))
	}
	call := t.Name + "({" + strings.Join(parts, ",") + "})"
	if hookio.JSLen(call) > correctedCallCap {
		return t.example()
	}
	return call
}

// inputSchema is the JSON Schema of the fields, in field order, with
// additionalProperties false.
func (t *toolSpec) inputSchema() json.RawMessage {
	var b strings.Builder
	b.WriteString(`{"type":"object","properties":{`)
	var required []string
	for i, f := range t.Fields {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(hookio.QuoteString(f.Name))
		b.WriteString(`:{`)
		switch f.Kind {
		case kindString:
			b.WriteString(`"type":"string"`)
			if f.Enum != nil {
				e, _ := hookio.Marshal(f.Enum)
				b.WriteString(`,"enum":` + string(e))
			}
			if f.MinLen > 0 {
				b.WriteString(`,"minLength":` + strconv.Itoa(f.MinLen))
			}
		case kindBool:
			b.WriteString(`"type":"boolean"`)
		case kindInt:
			b.WriteString(`"type":"integer"`)
			if f.Gt0 {
				b.WriteString(`,"exclusiveMinimum":0`)
			}
			if f.Ge0 {
				b.WriteString(`,"minimum":0`)
			}
			if f.Max > 0 {
				b.WriteString(`,"maximum":` + strconv.FormatInt(f.Max, 10))
			}
		case kindStrings:
			b.WriteString(`"type":"array","items":{"type":"string"`)
			if f.ItemMin > 0 {
				b.WriteString(`,"minLength":` + strconv.Itoa(f.ItemMin))
			}
			b.WriteByte('}')
			if f.MinLen > 0 {
				b.WriteString(`,"minItems":` + strconv.Itoa(f.MinLen))
			}
		}
		if f.Desc != "" {
			b.WriteString(`,"description":` + string(hookio.QuoteString(f.Desc)))
		}
		b.WriteByte('}')
		if f.Required {
			required = append(required, f.Name)
		}
	}
	b.WriteString(`}`)
	if len(required) > 0 {
		r, _ := hookio.Marshal(required)
		b.WriteString(`,"required":` + string(r))
	}
	b.WriteString(`,"additionalProperties":false}`)
	return json.RawMessage(b.String())
}

// capBytes returns the longest prefix of s that is at most n bytes and does
// not end inside a UTF-8 sequence.
func capBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := n
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i]
}

// reply is the final bound of every surface tool reply: invalid UTF-8 becomes
// U+FFFD first, so the cut text never grows past outputCap.
func reply(text string, isError bool) *mcp.CallToolResult {
	return TextResult(capBytes(strings.ToValidUTF8(text, "�"), outputCap), isError)
}
