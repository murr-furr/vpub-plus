package vanilla

import (
	"html"
	"regexp"
	"strings"
	"vpub/syntax"
)

type VanillaRenderer struct{}

func (v *VanillaRenderer) Name() string {
	return "vanilla"
}

var urlRegexp = regexp.MustCompile(`https?://(www\.)?[-a-zA-Z0-9@:%._+~#=]{1,256}\.[a-zA-Z0-9()]{1,6}\b([-a-zA-Z0-9()@:%_+.~#?&/=]*)`)
var imgRegexp = regexp.MustCompile(`!\[(.*?)]\((.*?)\)`)
var linkRegexp = regexp.MustCompile(`\[(.*?)]\((.*?)\)`)
var boldRegexp = regexp.MustCompile(`\*\*(.*?)\*\*`)
var italicsRegexp = regexp.MustCompile(`\*(.*?)\*`)
var codeRegexp = regexp.MustCompile("`(.*)`")
var strikethroughRegexp = regexp.MustCompile(`~~(.*?)~~`)
var tableSeparator = regexp.MustCompile(`(:?-.-+:?)`)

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

func (v *VanillaRenderer) processLinks(input string) string {
	sane := html.EscapeString(input)
	// Keep the original guard, match/replace order and strings.Replace(..., 1)
	// semantics: images are matched on the raw input and replaced in the
	// escaped string, links are matched on the escaped string afterwards, and
	// bare URLs are only handled when neither image nor link syntax is present.
	// FindAllStringSubmatchIndex performs a single pass over the input instead
	// of repeatedly rescanning the suffix for every candidate bracket.
	if imgRegexp.MatchString(input) || linkRegexp.MatchString(input) {
		for _, m := range imgRegexp.FindAllStringSubmatchIndex(input, -1) {
			sane = strings.Replace(sane, input[m[0]:m[1]],
				"<img src=\""+syntax.ImageProxyURLBase+input[m[4]:m[5]]+"\" alt=\""+input[m[2]:m[3]]+"\"/>", 1)
		}
		origSane := sane
		for _, m := range linkRegexp.FindAllStringSubmatchIndex(origSane, -1) {
			href := origSane[m[4]:m[5]]
			if !allowedHref(href) {
				continue
			}
			sane = strings.Replace(sane, origSane[m[0]:m[1]],
				"<a href=\""+href+"\" target=\"_blank\">"+origSane[m[2]:m[3]]+"</a>", 1)
		}
	} else if urlRegexp.MatchString(input) {
		for _, m := range urlRegexp.FindAllStringSubmatchIndex(input, -1) {
			url := input[m[0]:m[1]]
			sane = strings.Replace(sane, url, "<a href=\""+url+"\" target=\"_blank\">"+url+"</a>", 1)
		}
	}
	return sane
}

func (v *VanillaRenderer) processBold(input string) string {
	if !boldRegexp.MatchString(input) {
		return input
	}
	orig := input
	for _, m := range boldRegexp.FindAllStringSubmatchIndex(orig, -1) {
		input = strings.Replace(input, orig[m[0]:m[1]], "<b>"+orig[m[2]:m[3]]+"</b>", 1)
	}
	return input
}

func (v *VanillaRenderer) processItalics(input string) string {
	if !italicsRegexp.MatchString(input) {
		return input
	}
	orig := input
	for _, m := range italicsRegexp.FindAllStringSubmatchIndex(orig, -1) {
		input = strings.Replace(input, orig[m[0]:m[1]], "<i>"+orig[m[2]:m[3]]+"</i>", 1)
	}
	return input
}

func (v *VanillaRenderer) processCode(input string) string {
	if !codeRegexp.MatchString(input) {
		return input
	}
	orig := input
	for _, m := range codeRegexp.FindAllStringSubmatchIndex(orig, -1) {
		input = strings.Replace(input, orig[m[0]:m[1]], "<code>"+orig[m[2]:m[3]]+"</code>", 1)
	}
	return input
}

func (v *VanillaRenderer) processStrikethrough(input string) string {
	if !strikethroughRegexp.MatchString(input) {
		return input
	}
	orig := input
	for _, m := range strikethroughRegexp.FindAllStringSubmatchIndex(orig, -1) {
		input = strings.Replace(input, orig[m[0]:m[1]], "<s>"+orig[m[2]:m[3]]+"</s>", 1)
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
			for i, m := range tableSeparator.FindAllStringSubmatchIndex(l, -1) {
				match := l[m[0]:m[1]]
				tmpIsThisAHeaderSeparator = true
				if match[0] == ':' && match[len(match)-2:] == "-:" {
					tableCenteredRows = append(tableCenteredRows, i)
				} else if match[0] == '-' && match[len(match)-2:] == "-:" {
					tableRightAlignedRows = append(tableRightAlignedRows, i)
				}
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
