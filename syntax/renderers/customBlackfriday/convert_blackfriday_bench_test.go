package customBlackfriday

import (
	"strings"
	"testing"
)

const benchShortPost = "Hello everyone! Check out **this** *great* link: <https://example.com/some/page?x=1>"

const benchLongPostSection = `## Release notes

Here is a summary of the **latest** changes, with some *emphasis*, ~~old text~~ and ` + "`inline code`" + `.

> Quoting a previous message from someone
> that spans two lines

* First item with a [link](https://example.com/docs)
* Second item with **bold** text
* Third item with an image ![alt text](https://example.com/image.png)

` + "```go" + `
func main() {
	fmt.Println("hello <world>")
}
` + "```" + `

| Name | Value | Note |
| :--- | :---: | ---: |
| alpha | 1 | first |
| beta | 2 | second |

Plain paragraph with a bare URL https://example.org/path and some <script>alert(1)</script> to sanitize.

---
`

func benchLongPost() string {
	return strings.Repeat(benchLongPostSection, 10)
}

// BenchmarkBlackfridayConvert measures the full markdown to sanitized HTML
// pipeline. The render cache is cleared before each call so every iteration
// parses, renders and sanitizes the input.
func BenchmarkBlackfridayConvert(b *testing.B) {
	r := &BlackfridayRenderer{}
	cases := []struct {
		name  string
		input string
	}{
		{"short", benchShortPost},
		{"long", benchLongPost()},
	}
	for _, c := range cases {
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				rendererCache.Clear()
				_ = r.Convert(c.input, true)
			}
		})
	}
	rendererCache.Clear()
}

// BenchmarkBlackfridayConvertCached measures a render cache hit, which is the
// common case when the same topic page is viewed repeatedly.
func BenchmarkBlackfridayConvertCached(b *testing.B) {
	r := &BlackfridayRenderer{}
	input := benchLongPost()
	_ = r.Convert(input, true)
	for b.Loop() {
		_ = r.Convert(input, true)
	}
	rendererCache.Clear()
}
