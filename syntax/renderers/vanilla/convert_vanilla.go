package vanilla

import (
	"html"
	"regexp"
	"strings"
	"unicode/utf8"
	"vpub/syntax"
)

type VanillaRenderer struct{}

func (v *VanillaRenderer) Name() string {
	return "vanilla"
}

var urlRegexp = regexp.MustCompile(`https?://(www\.)?[-a-zA-Z0-9@:%._+~#=]{1,256}\.[a-zA-Z0-9()]{1,6}\b([-a-zA-Z0-9()@:%_+.~#?&/=]*)`)

// nextTableSeparator implements the regexp `(:?-.-+:?)` used to detect table
// header separators and alignment columns (leftmost match, greedy `-+`).
func nextTableSeparator(s string, from int) (match string, next int, ok bool) {
	for i := from; i < len(s); {
		p := i
		if s[p] == ':' {
			p++
		}
		if p >= len(s) || s[p] != '-' {
			// Backtrack the optional colon.
			p = i
			if p >= len(s) || s[p] != '-' {
				i++
				continue
			}
		}
		// `.` consumes exactly one rune (lines contain no '\n').
		if p+1 >= len(s) {
			i++
			continue
		}
		_, size := utf8.DecodeRuneInString(s[p+1:])
		q := p + 1 + size
		if q >= len(s) || s[q] != '-' {
			i++
			continue
		}
		for q < len(s) && s[q] == '-' {
			q++
		}
		end := q
		if end < len(s) && s[end] == ':' {
			end++
		}
		return s[i:end], end, true
	}
	return "", from, false
}

func (v *VanillaRenderer) sanitize(input string) string {
	return html.EscapeString(input)
}

func allowedHref(href string) bool {
	lower := strings.ToLower(href)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return true
	}
	if i := strings.IndexAny(lower, ":/?#"); i >= 0 {
		return lower[i] != ':'
	}
	return true
}

// isTableSpace reports whether b is one of the ASCII whitespace bytes
// matched by the \s class of the original table-header regexp.
func isTableSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r'
}

// tableLikeHeader is equivalent to the original ^\|\s.+\s\|$ regexp.
// Lines contain no '\n' because the input is split on newlines first.
func tableLikeHeader(l string) bool {
	n := len(l)
	return n >= 5 && l[0] == '|' && l[n-1] == '|' && isTableSpace(l[1]) && isTableSpace(l[n-2])
}

// bracketMatch is a match of the original `\[(.*?)]\((.*?)\)` regexp.
type bracketMatch struct {
	end      int // end of the whole match
	g1s, g1e int // first capture group (link text / alt text)
	g2s, g2e int // second capture group (href)
}

// findBracketMatch implements the leftmost, non-greedy match of
// `\[(.*?)]\((.*?)\)`, optionally prefixed by "!" for images. It scans the
// same way as the regexp engine: try each ']' whose next byte is '(' and take
// the first ')' after it, backtracking to a later ']' if needed.
func findBracketMatch(s string, i, prefixLen int) (bracketMatch, bool) {
	for k := i + prefixLen; k < len(s); k++ {
		if s[k] != ']' || k+1 >= len(s) || s[k+1] != '(' {
			continue
		}
		rel := strings.IndexByte(s[k+2:], ')')
		if rel < 0 {
			continue
		}
		end := k + 2 + rel
		return bracketMatch{end: end + 1, g1s: i + prefixLen, g1e: k, g2s: k + 2, g2e: end}, true
	}
	return bracketMatch{}, false
}

// hasBracketMatch reports whether the raw input contains image or link syntax,
// matching the original imgRegexp.MatchString || linkRegexp.MatchString guard.
func hasBracketMatch(s string) bool {
	for i := 0; i < len(s); i++ {
		var prefixLen int
		switch {
		case s[i] == '[':
			prefixLen = 1
		case s[i] == '!' && i+1 < len(s) && s[i+1] == '[':
			prefixLen = 2
		default:
			continue
		}
		if _, ok := findBracketMatch(s, i, prefixLen); ok {
			return true
		}
	}
	return false
}

func (v *VanillaRenderer) processLinks(input string) string {
	sane := html.EscapeString(input)

	if hasBracketMatch(input) {
		// Images are matched against the raw input but replaced in the escaped
		// string, keeping the raw (unescaped) URL and alt text.
		if strings.Contains(input, "![") {
			orig := input
			for i := 0; i+1 < len(orig); i++ {
				if orig[i] != '!' || orig[i+1] != '[' {
					continue
				}
				m, ok := findBracketMatch(orig, i, 2)
				if !ok {
					continue
				}
				sane = strings.Replace(sane, orig[i:m.end], "<img src=\""+syntax.ImageProxyURLBase+orig[m.g2s:m.g2e]+"\" alt=\""+orig[m.g1s:m.g1e]+"\"/>", 1)
				i = m.end - 1
			}
		}
		// Links are matched against the already-escaped (and image-replaced)
		// string, exactly as before.
		if strings.Contains(sane, "[") {
			origSane := sane
			for i := 0; i < len(origSane); i++ {
				if origSane[i] != '[' {
					continue
				}
				m, ok := findBracketMatch(origSane, i, 1)
				if !ok {
					continue
				}
				if allowedHref(origSane[m.g2s:m.g2e]) {
					sane = strings.Replace(sane, origSane[i:m.end], "<a href=\""+origSane[m.g2s:m.g2e]+"\" target=\"_blank\">"+origSane[m.g1s:m.g1e]+"</a>", 1)
				}
				i = m.end - 1
			}
		}
	} else if strings.Contains(input, "http") {
		// Bare URLs are only processed when no image or link syntax is present.
		orig := input
		for _, m := range urlRegexp.FindAllStringSubmatchIndex(orig, -1) {
			url := orig[m[0]:m[1]]
			sane = strings.Replace(sane, url, "<a href=\""+url+"\" target=\"_blank\">"+url+"</a>", 1)
		}
	}
	return sane
}

func (v *VanillaRenderer) processBold(input string) string {
	if !strings.Contains(input, "**") {
		return input
	}
	orig := input
	for i := 0; i+2 < len(orig); i++ {
		if orig[i] != '*' || orig[i+1] != '*' {
			continue
		}
		j := strings.Index(orig[i+2:], "**")
		if j < 0 {
			continue
		}
		j += i + 2
		input = strings.Replace(input, orig[i:j+2], "<b>"+orig[i+2:j]+"</b>", 1)
		i = j + 1
	}
	return input
}

func (v *VanillaRenderer) processItalics(input string) string {
	if !strings.Contains(input, "*") {
		return input
	}
	orig := input
	for i := 0; i < len(orig); i++ {
		if orig[i] != '*' {
			continue
		}
		j := strings.IndexByte(orig[i+1:], '*')
		if j < 0 {
			continue
		}
		j += i + 1
		input = strings.Replace(input, orig[i:j+1], "<i>"+orig[i+1:j]+"</i>", 1)
		i = j
	}
	return input
}

func (v *VanillaRenderer) processCode(input string) string {
	if !strings.Contains(input, "`") {
		return input
	}
	orig := input
	// The greedy `.*` makes the match run from the first backtick to the
	// last one on the line.
	first := strings.IndexByte(orig, '`')
	if last := strings.LastIndexByte(orig, '`'); last > first {
		input = strings.Replace(input, orig[first:last+1], "<code>"+orig[first+1:last]+"</code>", 1)
	}
	return input
}

func (v *VanillaRenderer) processStrikethrough(input string) string {
	if !strings.Contains(input, "~~") {
		return input
	}
	orig := input
	for i := 0; i+2 < len(orig); i++ {
		if orig[i] != '~' || orig[i+1] != '~' {
			continue
		}
		j := strings.Index(orig[i+2:], "~~")
		if j < 0 {
			continue
		}
		j += i + 2
		input = strings.Replace(input, orig[i:j+2], "<s>"+orig[i+2:j]+"</s>", 1)
		i = j + 1
	}
	return input
}

// Returns a sanitized output
func (v *VanillaRenderer) processDecoration(input string) string {
	sane := v.processLinks(input)
	sane = v.processBold(sane)
	sane = v.processItalics(sane)
	sane = v.processCode(sane)
	sane = v.processStrikethrough(sane)
	return sane
}

// writeAlignedCells reproduces the original table-cell emission, including
// the quirk that a cell listed in both alignment slices is emitted twice.
func (v *VanillaRenderer) writeAlignedCells(out *strings.Builder, split string, centered, right []int) {
	// Iterate over " | " separated cells without allocating a []string.
	i := 0
	for {
		cell := split
		last := false
		if k := strings.Index(split, " | "); k >= 0 {
			cell = split[:k]
			split = split[k+3:]
		} else {
			last = true
		}
		// Equivalent to strings.Trim(cell, "|"), without the allocation.
		start, end := 0, len(cell)
		for start < end && cell[start] == '|' {
			start++
		}
		for end > start && cell[end-1] == '|' {
			end--
		}
		cell = cell[start:end]

		aligned := false
		for _, c := range centered {
			if i == c {
				out.WriteString("<td align=\"center\">")
				out.WriteString(v.sanitize(cell))
				out.WriteString("</td>")
				aligned = true
				break
			}
		}
		for _, r := range right {
			if i == r {
				out.WriteString("<td align=\"right\">")
				out.WriteString(v.sanitize(cell))
				out.WriteString("</td>")
				aligned = true
				break
			}
		}
		if !aligned {
			out.WriteString("<td>")
			out.WriteString(v.sanitize(cell))
			out.WriteString("</td>")
		}

		if last {
			break
		}
		i++
	}
}

func (v *VanillaRenderer) Convert(gmi string, wrap bool) string {
	var out strings.Builder
	wroteBlock := false
	beginBlock := func() {
		if wroteBlock {
			out.WriteByte('\n')
		}
		wroteBlock = true
	}
	appendBlock := func(s string) {
		beginBlock()
		out.WriteString(s)
	}

	// Table parser state
	var tableHeaderTmp string
	var tableHeaderAlreadyBuilt bool
	var tableCenteredRows []int
	var tableRightAlignedRows []int
	var inCurrentTableTBodyIsAlreadyExists bool
	tableMode := false
	// Table content is buffered and emitted as a single block when the table
	// closes. This preserves the original ordering when other blocks (e.g.
	// headers) are emitted while a table is still open.
	var tableBuilder strings.Builder
	writeTable := func(s string) {
		tableBuilder.WriteString(s)
	}

	preMode := false
	ulMode := false
	clearUl := func() {
		if ulMode {
			appendBlock("</ul>")
			ulMode = false
		}
	}

	// Remove \r from existence
	gmi = strings.ReplaceAll(gmi, "\r\n", "\n")
	// The rendered output is usually somewhat larger than the source because
	// of the added tags; pre-size the builder to avoid repeated growth.
	out.Grow(len(gmi) + len(gmi)/2)

	for {
		var l string
		last := false
		if i := strings.IndexByte(gmi, '\n'); i >= 0 {
			l = gmi[:i]
			gmi = gmi[i+1:]
		} else {
			l = gmi
			last = true
		}

		switch {
		case strings.HasPrefix(l, "----"):
			appendBlock("<hr>")

		// Because of the semantics of the current document,
		// there a <h1> that already exists with the topic
		// name, and we can't use multiple <h1> in one document.
		//
		// So # means <h2>, ## = <h3> and so on.
		//
		// Also this implementation allows this syntax: "#header",
		// which is not typically allowed.
		case len(l) > 0 && l[0] == '#':
			c := 0
			for c < len(l) && l[c] == '#' {
				c++
			}
			if c == len(l) {
				c = 0
			}
			if c >= 1 && c <= 5 {
				beginBlock()
				out.WriteString("<h")
				out.WriteByte(byte('0' + c + 1))
				out.WriteByte('>')
				out.WriteString(v.sanitize(l[c:]))
				out.WriteString("</h")
				out.WriteByte(byte('0' + c + 1))
				out.WriteByte('>')
			}

		// If tableMode detected, then we sure hope that the current string
		// is either a header separator, or a continuous table
		case tableMode:
			tmpIsThisAHeaderSeparator := false
			// Remembering what rows should be centered or right aligned
			for i, pos := 0, 0; ; i++ {
				match, next, ok := nextTableSeparator(l, pos)
				if !ok {
					break
				}
				tmpIsThisAHeaderSeparator = true
				if match[0] == ':' && match[len(match)-2:] == "-:" {
					tableCenteredRows = append(tableCenteredRows, i)
				} else if match[0] == '-' && match[len(match)-2:] == "-:" {
					tableRightAlignedRows = append(tableRightAlignedRows, i)
				}
				pos = next
			}

			if !tableHeaderAlreadyBuilt {
				writeTable("<table><thead><tr>")
				v.writeAlignedCells(&tableBuilder, tableHeaderTmp, tableCenteredRows, tableRightAlignedRows)
				writeTable("</tr></thead>")
				tableHeaderAlreadyBuilt = true
			}

			// Usually after the table ends there is an empty string with a newline in it
			if !tmpIsThisAHeaderSeparator && len(l) > 2 {
				if !inCurrentTableTBodyIsAlreadyExists {
					writeTable("<tbody>")
					inCurrentTableTBodyIsAlreadyExists = true
				}
				writeTable("<tr>")
				v.writeAlignedCells(&tableBuilder, l, tableCenteredRows, tableRightAlignedRows)
				writeTable("</tr>")
			}

			// Sometimes tables ends without an \n at the end!
			// This stuff checks if we are on the end of our soulless existence
			// and if we are (at the end of the string without an \n) - we set
			// our table mode to false
			if last {
				tableMode = false
			}

			// This triggers on the empty string with a newline on the end
			// Also this means that we have to close our tbody and table tags
			if (!tmpIsThisAHeaderSeparator && !tableLikeHeader(l)) || !tableMode {
				tableMode = false
				inCurrentTableTBodyIsAlreadyExists = false
				tableHeaderAlreadyBuilt = false
				writeTable("</tbody>")
				writeTable("</table>")
				appendBlock(tableBuilder.String())
				tableBuilder.Reset()
			}

		case preMode:
			switch {
			case strings.HasPrefix(l, "```"):
				appendBlock("</pre>")
				preMode = false
			default:
				appendBlock(v.sanitize(l))
			}

		default:
			switch {
			case tableLikeHeader(l):
				tableMode = true
				tableHeaderTmp = l
			case strings.HasPrefix(l, "> "):
				clearUl()
				appendBlock("<blockquote>" + v.sanitize(l[2:]) + "</blockquote>")
			case strings.HasPrefix(l, "```"):
				clearUl()
				appendBlock("<pre>")
				preMode = true
			case strings.HasPrefix(l, "* "):
				sane := v.processDecoration(l[2:])
				if ulMode {
					appendBlock("<li>" + sane + "</li>")
				} else {
					appendBlock("<ul>\n<li>" + sane + "</li>")
					ulMode = true
				}
			default:
				clearUl()
				sane := v.processDecoration(l)
				if len(l) != 0 {
					if wrap {
						appendBlock("<p>" + sane + "</p>")
					} else {
						appendBlock(sane)
					}
				}
			}
		}

		if last {
			break
		}
	}

	clearUl()
	return out.String()
}
