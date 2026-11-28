package customBlackfriday

import (
	"sync"
	"testing"
)

func goldenTestInputs() map[string]string {
	return map[string]string{
		"empty":       "",
		"short":       benchShortPost,
		"long":        benchLongPost(),
		"crlf":        "line1\r\nline2\r\n\r\n**bold**\r\n",
		"image":       "![alt](https://example.com/a.png?x=1&y=2) and ![bad](javascript:alert(1))",
		"links":       "[ok](https://example.com/p?a=1&b=2) <https://foo.bar/x> [rel](/relative/path)",
		"rawhtml":     "<script>alert(1)</script> <b onclick=\"x()\">hi</b> <iframe src=\"https://evil.com\"></iframe>",
		"table":       "| A | B |\n| :- | -: |\n| 1 | 2 |\n",
		"unicode":     "# Héllo 🎉 **世界**\n\nSome -- text & <tags>",
		"code":        "```go\nfunc main(){ println(\"<x>\") }\n```\n\n`inline <b>x</b>`",
		"htmlcomment": "text <!-- comment --> more\n\n---\n",
	}
}

func TestConvertGolden(t *testing.T) {
	r := &BlackfridayRenderer{}
	inputs := goldenTestInputs()
	for name, want := range goldenConvertOutputs {
		got := r.Convert(inputs[name], true)
		if got != want {
			t.Errorf("%s: output changed\n got: %q\nwant: %q", name, got, want)
		}
	}
}

// TestConvertConcurrent checks that shared state (notably the sanitizer policy)
// is safe for concurrent use and produces identical output.
func TestConvertConcurrent(t *testing.T) {
	inputs := goldenTestInputs()
	r := &BlackfridayRenderer{}
	rendererCache.Clear()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				for name, want := range goldenConvertOutputs {
					got := r.Convert(inputs[name], true)
					if got != want {
						t.Errorf("%s: concurrent output changed: %q", name, got)
					}
				}
			}
		}()
	}
	wg.Wait()
}
