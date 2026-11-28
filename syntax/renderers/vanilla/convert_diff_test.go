package vanilla

// Reference implementation copied from the pre-optimization code, used only
// for randomized differential testing of Convert.
import (
	"fmt"
	"html"
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"vpub/syntax"
)

func (v *VanillaRenderer) refName() string {
	return "vanilla"
}

var refBlockquoteRegexp = regexp.MustCompile("^> (.*)$")
var refPreRegexp = regexp.MustCompile("^```.*$")
var refBulletRegexp = regexp.MustCompile(`^\* (.*)$`)
var refUrlRegexp = regexp.MustCompile(`https?://(www\.)?[-a-zA-Z0-9@:%._+~#=]{1,256}\.[a-zA-Z0-9()]{1,6}\b([-a-zA-Z0-9()@:%_+.~#?&/=]*)`)
var refImgRegexp = regexp.MustCompile(`!\[(.*?)]\((.*?)\)`)
var refLinkRegexp = regexp.MustCompile(`\[(.*?)]\((.*?)\)`)
var refBoldRegexp = regexp.MustCompile(`\*\*(.*?)\*\*`)
var refItalicsRegexp = regexp.MustCompile(`\*(.*?)\*`)
var refTableLikeHeader = regexp.MustCompile(`^\|\s.+\s\|$`)
var refTableSeparator = regexp.MustCompile(`(:?-.-+:?)`)
var refCodeRegexp = regexp.MustCompile("`(.*)`")
var refStrikethroughRegexp = regexp.MustCompile(`~~(.*?)~~`)

func (v *VanillaRenderer) refClearUlMode(ulMode *bool, rv *[]string) {
	if *ulMode {
		*rv = append(*rv, "</ul>")
		*ulMode = false
	}
}

func (v *VanillaRenderer) refSanitize(input string) string {
	return html.EscapeString(input)
}

func refAllowedHref(href string) bool {
	lower := strings.ToLower(href)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return true
	}
	if i := strings.IndexAny(lower, ":/?#"); i >= 0 {
		return lower[i] != ':'
	}
	return true
}

func (v *VanillaRenderer) refProcessLinks(input string) string {
	sane := html.EscapeString(input)
	if refImgRegexp.MatchString(input) || refLinkRegexp.MatchString(input) {
		matches := refImgRegexp.FindAllStringSubmatch(input, -1)
		for _, m := range matches {
			sane = strings.Replace(sane, m[0], fmt.Sprintf("<img src=\"%s%s\" alt=\"%s\"/>", syntax.ImageProxyURLBase, m[2], m[1]), 1)
		}
		matches = refLinkRegexp.FindAllStringSubmatch(sane, -1)
		for _, m := range matches {
			if !refAllowedHref(m[2]) {
				continue
			}
			sane = strings.Replace(sane, m[0], fmt.Sprintf("<a href=\"%s\" target=\"_blank\">%s</a>", m[2], m[1]), 1)
		}
	} else if refUrlRegexp.MatchString(input) {
		matches := refUrlRegexp.FindAllStringSubmatch(input, -1)
		for _, m := range matches {
			url := m[0]
			sane = strings.Replace(sane, url, fmt.Sprintf("<a href=\"%s\" target=\"_blank\">%s</a>", url, url), 1)
		}
	}
	return sane
}

func (v *VanillaRenderer) refProcessBold(input string) string {
	if refBoldRegexp.MatchString(input) {
		matches := refBoldRegexp.FindAllStringSubmatch(input, -1)
		for _, m := range matches {
			input = strings.Replace(input, m[0], fmt.Sprintf("<b>%s</b>", m[1]), 1)
		}
	}
	return input
}

func (v *VanillaRenderer) refProcessItalics(input string) string {
	if refItalicsRegexp.MatchString(input) {
		matches := refItalicsRegexp.FindAllStringSubmatch(input, -1)
		for _, m := range matches {
			input = strings.Replace(input, m[0], fmt.Sprintf("<i>%s</i>", m[1]), 1)
		}
	}
	return input
}

func (v *VanillaRenderer) refProcessCode(input string) string {
	if refCodeRegexp.MatchString(input) {
		matches := refCodeRegexp.FindAllStringSubmatch(input, -1)
		for _, m := range matches {
			input = strings.Replace(input, m[0], fmt.Sprintf("<code>%s</code>", m[1]), 1)
		}
	}
	return input
}

func (v *VanillaRenderer) refProcessStrikethrough(input string) string {
	if refStrikethroughRegexp.MatchString(input) {
		matches := refStrikethroughRegexp.FindAllStringSubmatch(input, -1)
		for _, m := range matches {
			input = strings.Replace(input, m[0], fmt.Sprintf("<s>%s</s>", m[1]), 1)
		}
	}
	return input
}

// Returns a sanitized output
func (v *VanillaRenderer) refProcessDecoration(input string) string {
	sane := v.refProcessLinks(input)
	sane = v.refProcessBold(sane)
	sane = v.refProcessItalics(sane)
	sane = v.refProcessCode(sane)
	sane = v.refProcessStrikethrough(sane)
	return sane
}

func (v *VanillaRenderer) refConvert(gmi string, wrap bool) string {
	var rv []string

	// Table parser logic
	var tableHeaderTmp string
	var tableHeaderAlreadyBuilt = false
	var tableBuilder strings.Builder
	var tableCenteredRows []int
	var tableRightAlignedRows []int
	var inCurrentTableTBodyIsAlreadyExists = false
	tableMode := false

	preMode := false
	ulMode := false

	// Remove \r from existence
	gmi = strings.ReplaceAll(gmi, "\r\n", "\n")
	separatedGmi := strings.Split(gmi, "\n")

	for index, l := range separatedGmi {
		if len(l) >= 4 && l[0:4] == "----" {
			rv = append(rv, "<hr>")
			continue
		}

		// Because of the semantics of the current document,
		// there a <h1> that already exists with the topic
		// name, and we can't use multiple <h1> in one document.
		//
		// So # means <h2>, ## = <h3> and so on.
		//
		// Also this implementation allows this syntax: "#header",
		// which is not typically allowed.
		if len(l) >= 1 && l[0:1] == "#" {
			c := 0
			for i, char := range l {
				if char == '#' {
					continue
				} else {
					c = i
					break
				}
			}
			if c >= 1 && c <= 5 {
				rv = append(rv, fmt.Sprintf("<h%d>%v</h%d>", c+1, v.refSanitize(l[c:]), c+1))
			}
			continue
		}

		// If tableMode detected, then we sure hope that the current string
		// is either a header separator, or a continuous table
		if tableMode {
			tmpIsThisAHeaderSeparator := false
			// Remembering what rows should be centered or right aligned
			for i, match := range refTableSeparator.FindAllStringSubmatch(l, -1) {
				tmpIsThisAHeaderSeparator = true
				if match[0][0:1] == ":" && match[0][len(match[0])-2:] == "-:" {
					tableCenteredRows = append(tableCenteredRows, i)
				} else if match[0][0:1] == "-" && match[0][len(match[0])-2:] == "-:" {
					tableRightAlignedRows = append(tableRightAlignedRows, i)
				}
			}

			if !tableHeaderAlreadyBuilt {
				tableBuilder.WriteString("<table><thead><tr>")
				sep := strings.Split(tableHeaderTmp, " | ")
				for i := 0; i < len(sep); i++ {
					sep[i] = strings.Trim(sep[i], "|")
					tmpAligned := false
					for _, centered := range tableCenteredRows {
						if i == centered {
							tableBuilder.WriteString("<td align=\"center\">" + v.refSanitize(sep[i]) + "</td>")
							tmpAligned = true
							break
						}
					}
					for _, rightAlign := range tableRightAlignedRows {
						if i == rightAlign {
							tableBuilder.WriteString("<td align=\"right\">" + v.refSanitize(sep[i]) + "</td>")
							tmpAligned = true
							break
						}
					}
					if !tmpAligned {
						tableBuilder.WriteString("<td>" + v.refSanitize(sep[i]) + "</td>")
						tmpAligned = false
					}
				}
				tableBuilder.WriteString("</tr></thead>")
				tableHeaderAlreadyBuilt = true
			}

			// Usually after the table ends there is an empty string with a newline in it
			if !tmpIsThisAHeaderSeparator && len(l) > 2 {
				if !inCurrentTableTBodyIsAlreadyExists {
					tableBuilder.WriteString("<tbody>")
					inCurrentTableTBodyIsAlreadyExists = true
				}

				sep := strings.Split(l, " | ")
				tableBuilder.WriteString("<tr>")
				for i := 0; i < len(sep); i++ {
					sep[i] = strings.Trim(sep[i], "|")
					tmpAligned := false
					for _, centered := range tableCenteredRows {
						if i == centered {
							tableBuilder.WriteString("<td align=\"center\">" + v.refSanitize(sep[i]) + "</td>")
							tmpAligned = true
							break
						}
					}
					for _, rightAlign := range tableRightAlignedRows {
						if i == rightAlign {
							tableBuilder.WriteString("<td align=\"right\">" + v.refSanitize(sep[i]) + "</td>")
							tmpAligned = true
							break
						}
					}

					if !tmpAligned {
						tableBuilder.WriteString("<td>" + v.refSanitize(sep[i]) + "</td>")
						tmpAligned = false
					}
				}
				tableBuilder.WriteString("</tr>")
			}

			// Sometimes tables ends without an \n at the end!
			// This stuff checks if we are on the end of our soulless existence
			// and if we are (at the end of the string without an \n) - we set
			// our table mode to false
			if len(separatedGmi) == index+1 {
				tableMode = false
			}

			// This triggers on the empty string with a newline on the end
			// Also this means that we have to close our tbody and table tags
			if !tmpIsThisAHeaderSeparator && !refTableLikeHeader.MatchString(l) || !tableMode {
				tableMode = false
				inCurrentTableTBodyIsAlreadyExists = false
				tableHeaderAlreadyBuilt = false
				tableBuilder.WriteString("</tbody>")
				tableBuilder.WriteString("</table>")
				rv = append(rv, tableBuilder.String())
				tableBuilder.Reset()
			}

			continue
		}
		if preMode {
			switch {
			case refPreRegexp.MatchString(l):
				rv = append(rv, "</pre>")
				preMode = false
			default:
				rv = append(rv, v.refSanitize(l))
			}
		} else {
			switch {
			case refTableLikeHeader.MatchString(l):
				tableMode = true
				tableHeaderTmp = l
			case refBlockquoteRegexp.MatchString(l):
				v.refClearUlMode(&ulMode, &rv)
				matches := refBlockquoteRegexp.FindStringSubmatch(l)
				rv = append(rv, "<blockquote>"+v.refSanitize(matches[1])+"</blockquote>")
			case refPreRegexp.MatchString(l):
				v.refClearUlMode(&ulMode, &rv)
				rv = append(rv, "<pre>")
				preMode = true
			case refBulletRegexp.MatchString(l):
				matches := refBulletRegexp.FindStringSubmatch(l)
				sane := v.refProcessDecoration(matches[1])
				if ulMode {
					rv = append(rv, "<li>"+sane+"</li>")
					continue
				}
				rv = append(rv, "<ul>\n<li>"+sane+"</li>")
				ulMode = true
			default:
				v.refClearUlMode(&ulMode, &rv)
				sane := v.refProcessDecoration(l)
				if len(l) != 0 {
					if wrap {
						rv = append(rv, "<p>"+sane+"</p>")
					} else {
						rv = append(rv, sane)
					}
				}
			}
		}
	}
	v.refClearUlMode(&ulMode, &rv)
	return strings.Join(rv, "\n")
}

var diffTokens = []string{
	"#", "## ", "### ", "#### ", "##### ", "###### ", "#header", "##hdr", "#######seven",
	"----", "-----", "----abc", "> ", "> quote", "> <b>&</b>", "* ", "* item",
	"```", "```go", "| a | b |", "| :-- | --: |", "| x | y |", "| a |", "|  |  |",
	"|:---:|", "|", "| |", "**bold**", "**a**b**c**", "***", "*i*", "a*b*c*d",
	"`code`", "`", "a`b`c", "~~s~~", "~~", "~~a~~ ~~b~~", "[x](https://a.com)",
	"[x](javascript:bad)", "[x](/rel)", "[x](#frag)", "![alt](https://a.com/i.png)",
	"![a&b](http://b/x.png)", "https://a.com/x?y=1&z=2", "http://www.b.com/",
	"plain text", "<b>&\"'</b>", "", " ", "  ", "\r", "\u00e9\u65e5\u672c",
	"[outer [inner]](https://x.com)", "**[link](https://x.com)**", "*`code`*",
	"escaped \\*x\\*", "| <b>& | \"q\" |", "https://x.io/a(b)c",
	"*****", "~~~~~", "```", "[a](b)[c](d)", "![a](b)", "######x", "#\t",
	"> \t", "* \t", "----\t", "|---|", "| : |", "| -: |", "\t", "\f", "\v",
	"\xff\xfe*", "\x00", strings.Repeat("x", 80), "| " + strings.Repeat("q", 70) + " |",
	"https://a.com/a?b=1&c=2#frag", "*[x](https://a.com)*", "`[x](https://a.com)`",
	"~~[x](https://a.com)~~", "![a](https://a.com/i.png) and [b](https://b.com)",
	"> > nested", "  | a | b |  ", "|\ta\t|", "a\rb", "\u2028",
}

func TestDifferentialConvert(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	r := &VanillaRenderer{}
	rng := rand.New(rand.NewSource(12345))
	for iter := 0; iter < 10000; iter++ {
		var lines []string
		n := rng.Intn(18) + 1
		for j := 0; j < n; j++ {
			lines = append(lines, diffTokens[rng.Intn(len(diffTokens))])
		}
		sep := "\n"
		if iter%5 == 0 {
			sep = "\r\n"
		}
		input := strings.Join(lines, sep)
		if iter%7 == 0 {
			input += "\n"
		}
		for _, wrap := range []bool{true, false} {
			want := r.refConvert(input, wrap)
			got := r.Convert(input, wrap)
			if got != want {
				t.Fatalf("iter %d wrap=%v input=%q\ngot =%q\nwant=%q", iter, wrap, input, got, want)
			}
		}
	}

	// Table-oriented fuzzing: separator-like lines with arbitrary dash/colon runs.
	tableAlphabet := []byte("-:| .x\t")
	for iter := 0; iter < 10000; iter++ {
		var lines []string
		n := rng.Intn(6) + 2
		for j := 0; j < n; j++ {
			b := make([]byte, rng.Intn(14)+1)
			for k := range b {
				b[k] = tableAlphabet[rng.Intn(len(tableAlphabet))]
			}
			lines = append(lines, "| "+string(b)+" |")
		}
		input := strings.Join(lines, "\n")
		for _, wrap := range []bool{true, false} {
			want := r.refConvert(input, wrap)
			got := r.Convert(input, wrap)
			if got != want {
				t.Fatalf("table iter %d wrap=%v input=%q\ngot =%q\nwant=%q", iter, wrap, input, got, want)
			}
		}
	}

	// Fully random byte strings biased toward markup characters.
	alphabet := []byte("#*~`[]()!|>:-\\r\n abc&<>\"'\xff\x00\t")
	for iter := 0; iter < 10000; iter++ {
		b := make([]byte, rng.Intn(100))
		for i := range b {
			b[i] = alphabet[rng.Intn(len(alphabet))]
		}
		input := string(b)
		for _, wrap := range []bool{true, false} {
			want := r.refConvert(input, wrap)
			got := r.Convert(input, wrap)
			if got != want {
				t.Fatalf("bytes iter %d wrap=%v input=%q\ngot =%q\nwant=%q", iter, wrap, input, got, want)
			}
		}
	}
}
