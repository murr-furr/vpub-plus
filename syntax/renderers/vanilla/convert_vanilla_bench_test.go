package vanilla

import (
	"strings"
	"testing"
)

const benchShortPost = "Hello everyone! Check out **this** *great* link: https://example.com/some/page?x=1"

const benchLongPostSection = `# Release notes

Here is a summary of the **latest** changes, with some *emphasis*, ~~old text~~ and ` + "`inline code`" + `.

> Quoting a previous message from someone
> that spans two lines

* First item with a [link](https://example.com/docs)
* Second item with **bold** text
* Third item with an image ![alt text](https://example.com/image.png)

` + "```" + `
func main() {
	fmt.Println("hello <world>")
}
` + "```" + `

| Name | Value | Note |
| :--- | :---: | ---: |
| alpha | 1 | first |
| beta | 2 | second |

Plain paragraph with a bare URL https://example.org/path and some <b>raw html</b> that must be escaped.
----
`

func benchLongPost() string {
	return strings.Repeat(benchLongPostSection, 10)
}

func BenchmarkVanillaConvert(b *testing.B) {
	r := &VanillaRenderer{}
	cases := []struct {
		name  string
		input string
		wrap  bool
	}{
		{"short", benchShortPost, true},
		{"long", benchLongPost(), true},
		{"signature", benchShortPost, false},
	}
	for _, c := range cases {
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				_ = r.Convert(c.input, c.wrap)
			}
		})
	}
}
