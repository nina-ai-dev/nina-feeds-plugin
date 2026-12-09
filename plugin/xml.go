package plugin

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A reader of RSS 2.0, RSS 1.0 (RDF) and Atom just large enough for a feed: elements by their local name, their
// text (CDATA kept, markup dropped, entities decoded), an attribute of a start tag. No encoding/xml: a module may not
// use reflect (nina-live wasmplug/ABI.md).

// element: one element's start tag and its inner bytes.
type element struct {
	tag, inner []byte
}

// localIs: the tag name at b (just after '<') is NAME, with or without a prefix (atom:link, dc:date), and ends there.
func localIs(b []byte, name string) (int, bool) {
	end := 0
	for end < len(b) && b[end] != ' ' && b[end] != '>' && b[end] != '/' && b[end] != '\t' && b[end] != '\n' && b[end] != '\r' {
		end++
	}
	n := b[:end]
	if i := bytes.LastIndexByte(n, ':'); i >= 0 {
		n = n[i+1:]
	}
	return end, string(n) == name
}

// elements: the elements named NAME in doc, in order (an element of that name inside another one is the outer's).
func elements(doc []byte, name string, most int) []element {
	var out []element
	for i := 0; i < len(doc) && len(out) < most; {
		j := bytes.IndexByte(doc[i:], '<')
		if j < 0 {
			break
		}
		i += j + 1
		if i < len(doc) && doc[i] == '!' { // a comment or CDATA outside: skipped whole
			if bytes.HasPrefix(doc[i:], []byte("![CDATA[")) {
				if k := bytes.Index(doc[i:], []byte("]]>")); k >= 0 {
					i += k + 3
					continue
				}
			} else if bytes.HasPrefix(doc[i:], []byte("!--")) {
				if k := bytes.Index(doc[i:], []byte("-->")); k >= 0 {
					i += k + 3
					continue
				}
			}
			continue
		}
		end, ok := localIs(doc[i:], name)
		if !ok {
			continue
		}
		gt := bytes.IndexByte(doc[i:], '>')
		if gt < 0 {
			break
		}
		tag := doc[i-1 : i+gt+1]
		if gt > 0 && doc[i+gt-1] == '/' { // empty: <link href="…"/>
			out = append(out, element{tag: tag})
			i += gt + 1
			continue
		}
		start := i + gt + 1
		close := closing(doc[start:], doc[i:i+end])
		if close < 0 {
			break
		}
		out = append(out, element{tag: tag, inner: doc[start : start+close]})
		i = start + close
	}
	return out
}

// closing: where </NAME> (the full name, prefix and all) is in b, CDATA skipped; -1: none.
func closing(b, full []byte) int {
	want := append(append([]byte("</"), full...), '>')
	for i := 0; i < len(b); {
		c := bytes.Index(b[i:], []byte("<![CDATA["))
		e := bytes.Index(b[i:], want)
		if e < 0 {
			return -1
		}
		if c >= 0 && c < e {
			k := bytes.Index(b[i+c:], []byte("]]>"))
			if k < 0 {
				return -1
			}
			i += c + k + 3
			continue
		}
		return i + e
	}
	return -1
}

// first: the first element named NAME's text in doc ("": none).
func first(doc []byte, name string) string {
	if es := elements(doc, name, 1); len(es) > 0 {
		return text(es[0].inner)
	}
	return ""
}

// attr: a start tag's attribute (its value decoded; "": none).
func attr(tag []byte, key string) string {
	for i := 0; i < len(tag); {
		j := bytes.Index(tag[i:], []byte(key+"="))
		if j < 0 {
			return ""
		}
		k := i + j
		i = k + len(key) + 1
		if k > 0 && tag[k-1] != ' ' && tag[k-1] != '\t' && tag[k-1] != '\n' {
			continue
		}
		if i >= len(tag) || (tag[i] != '"' && tag[i] != '\'') {
			return ""
		}
		q := tag[i]
		e := bytes.IndexByte(tag[i+1:], q)
		if e < 0 {
			return ""
		}
		return unescape(string(tag[i+1 : i+1+e]))
	}
	return ""
}

// text: an element's text as words: its CDATA as written, then markup (an HTML summary's tags) dropped, entities
// decoded, spaces collapsed.
func text(inner []byte) string {
	var b strings.Builder
	for i := 0; i < len(inner); {
		if bytes.HasPrefix(inner[i:], []byte("<![CDATA[")) {
			k := bytes.Index(inner[i:], []byte("]]>"))
			if k < 0 {
				b.Write(inner[i+9:])
				break
			}
			b.Write(inner[i+9 : i+k])
			i += k + 3
			continue
		}
		b.WriteByte(inner[i])
		i++
	}
	s := unescape(stripTags(b.String())) // escaped markup (&lt;p&gt;) is markup too, and its text escaped once more
	s = unescape(stripTags(s))
	return strings.Join(strings.Fields(s), " ")
}

// stripTags: s without its <…> tags (a tag's place a space).
func stripTags(s string) string {
	if !strings.Contains(s, "<") {
		return s
	}
	var b strings.Builder
	in := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '<':
			in = true
			b.WriteByte(' ')
		case c == '>' && in:
			in = false
		case !in:
			b.WriteByte(c)
		}
	}
	return b.String()
}

var named = map[string]string{"amp": "&", "lt": "<", "gt": ">", "quot": `"`, "apos": "'", "nbsp": " ", "hellip": "…",
	"mdash": "—", "ndash": "–", "rsquo": "’", "lsquo": "‘", "rdquo": "”", "ldquo": "“"}

// unescape: entities decoded (named ones a feed uses, and numeric ones); an unknown one kept as written.
func unescape(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '&' {
			b.WriteByte(s[i])
			continue
		}
		semi := strings.IndexByte(s[i:], ';')
		if semi < 2 || semi > 10 {
			b.WriteByte('&')
			continue
		}
		ent := s[i+1 : i+semi]
		if v, ok := named[ent]; ok {
			b.WriteString(v)
			i += semi
			continue
		}
		if ent[0] == '#' {
			var n uint64
			var err error
			if len(ent) > 1 && (ent[1] == 'x' || ent[1] == 'X') {
				n, err = strconv.ParseUint(ent[2:], 16, 32)
			} else {
				n, err = strconv.ParseUint(ent[1:], 10, 32)
			}
			if err == nil && utf8.ValidRune(rune(n)) {
				b.WriteRune(rune(n))
				i += semi
				continue
			}
		}
		b.WriteByte('&')
	}
	return b.String()
}
