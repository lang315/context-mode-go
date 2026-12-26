package fetch

import (
	"bytes"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// metaPrescanBytes is how far into a page the HTML meta charset is looked for.
const metaPrescanBytes = 1024

// decodeCharset turns body into UTF-8 by its BOM, else by the charset the
// Content-Type header or, for HTML, a meta tag declares. With none, or an
// unknown label, body is returned as it is (read as UTF-8).
func decodeCharset(body []byte, ct string) ([]byte, error) {
	label := charsetParam(ct)
	meta := label == "" && (strings.Contains(ct, "text/html") || strings.Contains(ct, "application/xhtml"))
	if meta {
		label = metaCharset(body[:min(len(body), metaPrescanBytes)])
	}
	var dec transform.Transformer = transform.Nop
	// "replacement" would turn the whole page into one U+FFFD: read it as
	// unknown. A page whose meta tag was readable as ASCII is not UTF-16.
	if enc, name := charset.Lookup(label); enc != nil && name != "utf-8" && name != "replacement" && !(meta && strings.HasPrefix(name, "utf-16")) {
		dec = enc.NewDecoder()
	}
	out, _, err := transform.Bytes(unicode.BOMOverride(dec), body)
	return out, err
}

// charsetParam is what follows "charset=" in a Content-Type value, lowercased.
// mime.ParseMediaType would drop it when any other part is malformed (U:src/
// core/sandbox/fetch.ts charsetAfter).
func charsetParam(ct string) string {
	_, v, _ := strings.Cut(strings.ToLower(ct), "charset=")
	v = strings.TrimLeft(v, `"' `)
	if end := strings.IndexAny(v, "\"';>/ \t\r\n\f"); end >= 0 {
		v = v[:end]
	}
	return v
}

// metaCharset reads <meta charset=…> or <meta http-equiv=content-type content=…>.
func metaCharset(head []byte) string {
	z := html.NewTokenizer(bytes.NewReader(head))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return ""
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			if t.DataAtom != atom.Meta {
				continue
			}
			attr := map[string]string{}
			for _, a := range t.Attr {
				attr[a.Key] = a.Val
			}
			if cs := attr["charset"]; cs != "" {
				return cs
			}
			if strings.EqualFold(attr["http-equiv"], "content-type") {
				if cs := charsetParam(attr["content"]); cs != "" {
					return cs
				}
			}
		}
	}
}
