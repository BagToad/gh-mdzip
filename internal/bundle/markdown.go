package bundle

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	xhtml "golang.org/x/net/html"
)

type span struct{ start, end int }

type edit struct {
	span
	value string
}

// Only destination bytes are changed. Parsing and re-rendering the whole body
// would lose the author's formatting and could change GitHub's rendering.
func rewriteMarkdown(markdown string, resolve func(string) (string, error)) (string, error) {
	source := []byte(markdown)
	doc := goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser().Parse(text.NewReader(source))
	var edits []edit
	definitions := make(map[string]string)
	err := ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		var destination string
		var reference bool
		var image bool
		switch n := node.(type) {
		case *ast.Link:
			destination, reference = string(n.Destination), n.Reference != nil
		case *ast.Image:
			destination, reference = string(n.Destination), n.Reference != nil
			image = true
		case *ast.RawHTML:
			return ast.WalkContinue, checkHTML(n.Segments.Value(source))
		case *ast.HTMLBlock:
			return ast.WalkContinue, checkHTML(n.Lines().Value(source))
		default:
			return ast.WalkContinue, nil
		}
		decoded := decodeDestination(destination)
		local, err := localDestination(decoded)
		if err != nil {
			return ast.WalkStop, err
		}
		if !local {
			return ast.WalkContinue, nil
		}
		if image && reference && isVideo(strings.SplitN(strings.SplitN(decoded, "#", 2)[0], "?", 2)[0]) {
			return ast.WalkStop, fmt.Errorf("cannot embed video %q as a reference-style image; use a Markdown link instead", destination)
		}
		replacement, err := resolve(decoded)
		if err != nil {
			return ast.WalkStop, err
		}
		if reference {
			definitions[decoded] = replacement
			return ast.WalkContinue, nil
		}
		at, ok := inlineDestination(source, node)
		if !ok || decodeDestination(trimAngles(string(source[at.start:at.end]))) != decoded {
			return ast.WalkStop, fmt.Errorf("cannot safely locate Markdown destination %q", destination)
		}
		edits = append(edits, edit{at, replacement})
		return ast.WalkContinue, nil
	})
	if err != nil {
		return "", err
	}
	found := make(map[string]bool)
	err = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		def, ok := node.(*ast.LinkReferenceDefinition)
		if !entering || !ok {
			return ast.WalkContinue, nil
		}
		destination := decodeDestination(string(def.Destination))
		replacement, used := definitions[destination]
		if !used {
			return ast.WalkContinue, nil
		}
		at, continuation, ok := definitionDestination(source, def)
		if !ok || decodeDestination(trimAngles(string(source[at.start:at.end]))) != destination {
			return ast.WalkStop, fmt.Errorf("cannot safely locate reference definition for %q; keep its destination on the label's line", destination)
		}
		found[destination] = true
		if continuation >= 0 {
			// Native gh cannot rewrite a definition whose destination is on
			// a blockquote continuation. A single-line definition renders
			// identically and is supported by its attachment rewriter.
			at.start = continuation
			replacement = " " + replacement
		}
		edits = append(edits, edit{at, replacement})
		return ast.WalkContinue, nil
	})
	if err != nil {
		return "", err
	}
	for destination := range definitions {
		if !found[destination] {
			return "", fmt.Errorf("cannot locate reference definition for %q", destination)
		}
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	var out strings.Builder
	end := 0
	for _, e := range edits {
		if e.start < end || e.end < e.start || e.end > len(source) {
			return "", fmt.Errorf("overlapping Markdown destination edits")
		}
		out.Write(source[end:e.start])
		out.WriteString(e.value)
		end = e.end
	}
	out.Write(source[end:])
	return out.String(), nil
}

func localDestination(destination string) (bool, error) {
	if destination == "" || strings.HasPrefix(destination, "#") || strings.HasPrefix(destination, "?") ||
		strings.HasPrefix(destination, "//") {
		return false, nil
	}
	u, err := url.Parse(destination)
	if err == nil && u.Scheme != "" {
		if strings.EqualFold(u.Scheme, "file") || len(u.Scheme) == 1 {
			return false, fmt.Errorf("local filesystem reference %q is not allowed", destination)
		}
		return false, nil
	}
	return true, nil
}

func checkHTML(source []byte) error {
	tokens := xhtml.NewTokenizer(bytes.NewReader(source))
	for {
		kind := tokens.Next()
		if kind == xhtml.ErrorToken {
			if err := tokens.Err(); err != io.EOF {
				return fmt.Errorf("read HTML: %w", err)
			}
			return nil
		}
		if kind != xhtml.StartTagToken && kind != xhtml.SelfClosingTagToken {
			continue
		}
		for _, attribute := range tokens.Token().Attr {
			switch attribute.Key {
			case "src", "href", "poster", "srcset":
				values := []string{attribute.Val}
				if attribute.Key == "srcset" {
					values = strings.Split(attribute.Val, ",")
				}
				for _, value := range values {
					if fields := strings.Fields(value); len(fields) > 0 && attribute.Key == "srcset" {
						value = fields[0]
					}
					local, err := localDestination(value)
					if err != nil {
						return err
					}
					if local {
						return fmt.Errorf("HTML reference %q cannot be uploaded by native gh; use Markdown links or images for local media", value)
					}
				}
			}
		}
	}
}

var characterReference = regexp.MustCompile(`^&(?:[A-Za-z][A-Za-z0-9]{1,31}|#[0-9]{1,7}|#[xX][0-9A-Fa-f]{1,6});`)

func decodeDestination(value string) string {
	var out strings.Builder
	const punctuation = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"
	for i := 0; i < len(value); i++ {
		if value[i] == '\\' && i+1 < len(value) && strings.ContainsRune(punctuation, rune(value[i+1])) {
			i++
		} else if value[i] == '&' {
			// Markdown requires a semicolon. Decode once so a literal "&copy"
			// or a newly decoded ampersand cannot select a different file.
			if entity := characterReference.FindString(value[i:]); entity != "" {
				out.WriteString(html.UnescapeString(entity))
				i += len(entity) - 1
				continue
			}
		}
		out.WriteByte(value[i])
	}
	return out.String()
}

func inlineDestination(source []byte, node ast.Node) (span, bool) {
	start := node.Pos()
	if start < 0 || start >= len(source) {
		return span{}, false
	}
	if source[start] == '!' {
		start++
	}
	if start >= len(source) || source[start] != '[' {
		return span{}, false
	}
	var literal []span
	_ = ast.Walk(node, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if code, ok := n.(*ast.CodeSpan); entering && ok {
			for child := code.FirstChild(); child != nil; child = child.NextSibling() {
				if t, ok := child.(*ast.Text); ok {
					literal = append(literal, span{t.Segment.Start, t.Segment.Stop})
				}
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	depth := 0
	for i := start; i < len(source); i++ {
		quoted := false
		for _, at := range literal {
			quoted = quoted || (i >= at.start && i < at.end)
		}
		if escaped(source, i) || quoted {
			continue
		}
		switch source[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				if i+1 >= len(source) || source[i+1] != '(' {
					return span{}, false
				}
				return destinationSpan(source, i+2, len(source))
			}
		}
	}
	return span{}, false
}

func definitionDestination(source []byte, def *ast.LinkReferenceDefinition) (span, int, bool) {
	afterLabel := false
	labelLine, labelEnd := -1, -1
	for i := 0; i < def.Lines().Len(); i++ {
		line := def.Lines().At(i)
		start := line.Start
		if !afterLabel {
			for ; start+1 < line.Stop; start++ {
				if source[start] == ']' && source[start+1] == ':' && !escaped(source, start) {
					start += 2
					afterLabel = true
					labelLine, labelEnd = i, start
					break
				}
			}
		}
		if afterLabel {
			at, ok := destinationSpan(source, start, line.Stop)
			if ok && at.start < at.end {
				if i != labelLine {
					return at, labelEnd, true
				}
				return at, -1, true
			}
		}
	}
	return span{}, -1, false
}

func destinationSpan(source []byte, start, limit int) (span, bool) {
	for start < limit && strings.ContainsRune(" \t\r\n", rune(source[start])) {
		start++
	}
	if start >= limit {
		return span{}, false
	}
	if source[start] == '<' {
		for i := start + 1; i < limit; i++ {
			if source[i] == '>' && !escaped(source, i) {
				return span{start, i + 1}, true
			}
			if source[i] == '\r' || source[i] == '\n' {
				break
			}
		}
		return span{}, false
	}
	depth := 0
	for i := start; i < limit; i++ {
		if escaped(source, i) {
			continue
		}
		switch source[i] {
		case ' ', '\t', '\r', '\n':
			return span{start, i}, true
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return span{start, i}, true
			}
			depth--
		}
	}
	return span{start, limit}, true
}

func escaped(source []byte, at int) bool {
	count := 0
	for i := at - 1; i >= 0 && source[i] == '\\'; i-- {
		count++
	}
	return count%2 != 0
}

func trimAngles(value string) string {
	if strings.HasPrefix(value, "<") && strings.HasSuffix(value, ">") {
		return value[1 : len(value)-1]
	}
	return value
}
