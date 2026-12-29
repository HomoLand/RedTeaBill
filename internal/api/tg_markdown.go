package api

import (
	"html"
	"regexp"
	"strings"
	"unicode"
)

var (
	tgCodeLangRe   = regexp.MustCompile(`^[a-zA-Z0-9_+-]+$`)
	tgTableSepRe   = regexp.MustCompile(`^\|?\s*:?-{1,}:?\s*(\|\s*:?-{1,}:?\s*)+\|?$`)
	tgTableSep1Re  = regexp.MustCompile(`^\|\s*:?-{1,}:?\s*\|$`)
	tgHRRe         = regexp.MustCompile(`^\s*(?:---+|\*\*\*+|___+)\s*$`)
	tgHeadingRe    = regexp.MustCompile(`^\s*(#{1,4})\s+(.+?)(?:\s+#+)?\s*$`)
	tgULRe         = regexp.MustCompile(`^(\s*)(?:[-*•])\s+(.*)$`)
	tgOLRe         = regexp.MustCompile(`^\s*(\d+)[.)]\s+(.*)$`)
	tgFenceStartRe = regexp.MustCompile("^\\s*```([\\w+-]*)\\s*$")
	tgFenceEndRe   = regexp.MustCompile("^\\s*```\\s*$")
)

func isTGTableSeparator(line string) bool {
	trimmed := strings.TrimSpace(line)
	if !strings.Contains(trimmed, "-") {
		return false
	}
	return tgTableSepRe.MatchString(trimmed) || tgTableSep1Re.MatchString(trimmed)
}

func splitTGTableRow(line string) []string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	if strings.HasSuffix(s, "|") && !strings.HasSuffix(s, `\|`) {
		s = strings.TrimSuffix(s, "|")
	}
	var cells []string
	var cur strings.Builder
	inCode := false
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == '|' {
			cur.WriteByte('|')
			i++
			continue
		}
		if s[i] == '`' {
			inCode = !inCode
			cur.WriteByte(s[i])
			continue
		}
		if s[i] == '|' && !inCode {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(s[i])
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	return cells
}

func isSafeTGHTTPURL(raw string) bool {
	s := strings.TrimSpace(raw)
	low := strings.ToLower(s)
	if !strings.HasPrefix(low, "https://") && !strings.HasPrefix(low, "http://") {
		return false
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func formatTGInline(s string, inBold bool, depth int) string {
	if s == "" {
		return ""
	}
	if depth >= 3 {
		return html.EscapeString(s)
	}
	var out strings.Builder
	var plain strings.Builder
	flushPlain := func() {
		if plain.Len() > 0 {
			out.WriteString(html.EscapeString(plain.String()))
			plain.Reset()
		}
	}

	for i := 0; i < len(s); {
		ch := s[i]

		// Inline code `...`
		if ch == '`' {
			if rel := strings.IndexByte(s[i+1:], '`'); rel > 0 {
				flushPlain()
				out.WriteString("<code>")
				out.WriteString(html.EscapeString(s[i+1 : i+1+rel]))
				out.WriteString("</code>")
				i += rel + 2
				continue
			}
		}

		// Safe link [label](url)
		if ch == '[' {
			if closeBr := strings.IndexByte(s[i+1:], ']'); closeBr > 0 {
				afterBr := i + 1 + closeBr + 1
				if afterBr < len(s) && s[afterBr] == '(' {
					if closePr := strings.IndexByte(s[afterBr+1:], ')'); closePr > 0 {
						label := s[i+1 : i+1+closeBr]
						linkURL := strings.TrimSpace(s[afterBr+1 : afterBr+1+closePr])
						if isSafeTGHTTPURL(linkURL) {
							flushPlain()
							out.WriteString(`<a href="`)
							out.WriteString(html.EscapeString(linkURL))
							out.WriteString(`">`)
							out.WriteString(formatTGInline(label, inBold, depth+1))
							out.WriteString(`</a>`)
							i = afterBr + 1 + closePr + 1
							continue
						}
					}
				}
			}
		}

		// Bold **...** or __...__
		if i+1 < len(s) && ((ch == '*' && s[i+1] == '*') || (ch == '_' && s[i+1] == '_')) {
			marker := s[i : i+2]
			if rel := strings.Index(s[i+2:], marker); rel > 0 {
				inner := s[i+2 : i+2+rel]
				if strings.TrimSpace(inner) != "" {
					flushPlain()
					if !inBold {
						out.WriteString("<b>")
					}
					out.WriteString(formatTGInline(inner, true, depth+1))
					if !inBold {
						out.WriteString("</b>")
					}
					i += rel + 4
					continue
				}
			}
		}

		// Strikethrough ~~...~~
		if i+1 < len(s) && ch == '~' && s[i+1] == '~' {
			if rel := strings.Index(s[i+2:], "~~"); rel > 0 {
				inner := s[i+2 : i+2+rel]
				if strings.TrimSpace(inner) != "" {
					flushPlain()
					out.WriteString("<s>")
					out.WriteString(formatTGInline(inner, inBold, depth+1))
					out.WriteString("</s>")
					i += rel + 4
					continue
				}
			}
		}

		// Italic *...* (non-space inner boundaries; never single _ so identifiers stay intact)
		if ch == '*' && i+1 < len(s) && s[i+1] != '*' && !isSpaceByte(s[i+1]) {
			searchFrom := i + 1
			end := -1
			for searchFrom < len(s) {
				rel := strings.IndexByte(s[searchFrom:], '*')
				if rel < 0 {
					break
				}
				cand := searchFrom + rel
				if cand+1 < len(s) && s[cand+1] == '*' {
					searchFrom = cand + 2
					continue
				}
				if cand > i+1 && !isSpaceByte(s[cand-1]) {
					end = cand
					break
				}
				searchFrom = cand + 1
			}
			if end > i+1 {
				flushPlain()
				out.WriteString("<i>")
				out.WriteString(formatTGInline(s[i+1:end], inBold, depth+1))
				out.WriteString("</i>")
				i = end + 1
				continue
			}
		}

		plain.WriteByte(ch)
		i++
	}
	flushPlain()
	return out.String()
}

// markdownToTelegramHTML converts common GFM Markdown (headings, tables, lists, quotes,
// code blocks, inline formatting, and safe HTTP/HTTPS links) into Telegram Bot API HTML.
// All non-tag text is HTML-escaped.
func markdownToTelegramHTML(md string) string {
	norm := strings.ReplaceAll(strings.ReplaceAll(md, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(norm, "\n")
	var out []string

	for i := 0; i < len(lines); {
		line := lines[i]

		// 1. Fenced code block
		if fm := tgFenceStartRe.FindStringSubmatch(line); fm != nil {
			lang := fm[1]
			i++
			var codeLines []string
			for i < len(lines) && !tgFenceEndRe.MatchString(lines[i]) {
				codeLines = append(codeLines, lines[i])
				i++
			}
			if i < len(lines) && tgFenceEndRe.MatchString(lines[i]) {
				i++
			}
			escaped := html.EscapeString(strings.Join(codeLines, "\n"))
			if lang != "" && tgCodeLangRe.MatchString(lang) {
				out = append(out, `<pre><code class="language-`+lang+`">`+escaped+`</code></pre>`)
			} else {
				out = append(out, `<pre><code>`+escaped+`</code></pre>`)
			}
			continue
		}

		// 2. GFM Table -> mobile-friendly Telegram structured list
		if i+1 < len(lines) && strings.Contains(line, "|") && isTGTableSeparator(lines[i+1]) {
			headers := splitTGTableRow(line)
			i += 2
			var rows [][]string
			for i < len(lines) && strings.TrimSpace(lines[i]) != "" && strings.Contains(lines[i], "|") {
				rows = append(rows, splitTGTableRow(lines[i]))
				i++
			}
			var tblLines []string
			var hParts []string
			for _, h := range headers {
				if h != "" {
					hParts = append(hParts, formatTGInline(h, true, 0))
				}
			}
			if len(hParts) > 0 {
				tblLines = append(tblLines, "<b>"+strings.Join(hParts, " · ")+"</b>")
			}
			for _, row := range rows {
				var nonEmpty []string
				for _, c := range row {
					if c != "" {
						nonEmpty = append(nonEmpty, c)
					}
				}
				if len(nonEmpty) == 0 {
					continue
				}
				if len(nonEmpty) == 1 {
					tblLines = append(tblLines, "• <b>"+formatTGInline(nonEmpty[0], true, 0)+"</b>")
				} else if len(nonEmpty) == 2 {
					tblLines = append(tblLines, "• <b>"+formatTGInline(nonEmpty[0], true, 0)+"</b>: "+formatTGInline(nonEmpty[1], false, 0))
				} else {
					parts := make([]string, 0, len(nonEmpty))
					parts = append(parts, "<b>"+formatTGInline(nonEmpty[0], true, 0)+"</b>")
					for _, c := range nonEmpty[1:] {
						parts = append(parts, formatTGInline(c, false, 0))
					}
					tblLines = append(tblLines, "• "+strings.Join(parts, " · "))
				}
			}
			if len(tblLines) > 0 {
				out = append(out, strings.Join(tblLines, "\n"))
			}
			continue
		}

		// 3. Heading
		if hm := tgHeadingRe.FindStringSubmatch(line); hm != nil {
			out = append(out, "<b>"+formatTGInline(hm[2], true, 0)+"</b>")
			i++
			continue
		}

		// 4. Horizontal rule (must precede unordered list)
		if tgHRRe.MatchString(line) {
			out = append(out, "────────")
			i++
			continue
		}

		// 5. Blockquote
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), ">") {
			var qLines []string
			for i < len(lines) && strings.HasPrefix(strings.TrimLeft(lines[i], " \t"), ">") {
				inner := strings.TrimLeft(lines[i], " \t")
				inner = strings.TrimPrefix(inner, ">")
				inner = strings.TrimPrefix(inner, " ")
				qLines = append(qLines, formatTGInline(inner, false, 0))
				i++
			}
			out = append(out, "<blockquote>"+strings.Join(qLines, "\n")+"</blockquote>")
			continue
		}

		// 6. Unordered list
		if um := tgULRe.FindStringSubmatch(line); um != nil {
			indent := ""
			if len(um[1]) >= 2 {
				indent = "  "
			}
			out = append(out, indent+"• "+formatTGInline(um[2], false, 0))
			i++
			continue
		}

		// 7. Ordered list
		if om := tgOLRe.FindStringSubmatch(line); om != nil {
			out = append(out, om[1]+". "+formatTGInline(om[2], false, 0))
			i++
			continue
		}

		// 8. Normal or blank line
		if strings.TrimSpace(line) == "" {
			out = append(out, "")
		} else {
			out = append(out, formatTGInline(line, false, 0))
		}
		i++
	}

	return strings.Join(out, "\n")
}
