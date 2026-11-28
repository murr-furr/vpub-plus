package customBlackfriday

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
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
		"jshref":      `[click](javascript:alert%281%29)`,
		"imgonerror":  `<img src="https://example.com/x.png" onerror="alert(1)" alt="x">`,
		"svgstyle":    `<svg><style>* { background: url(javascript:alert(1)) }</style><text onload="alert(1)">x</text></svg>`,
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
	runID := time.Now().UnixNano()
	var callID atomic.Uint64
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				for name, want := range goldenConvertOutputs {
					// Clear on every conversion and give each call a unique,
					// output-neutral link reference definition so no call can
					// hit a cache entry stored by another goroutine. Every
					// conversion therefore parses, renders and sanitizes.
					rendererCache.Clear()
					id := callID.Add(1)
					input := fmt.Sprintf("%s\n\n[cache-bust-%d-%d]: /%d", inputs[name], runID, id, id)
					got := r.Convert(input, true)
					if got != want {
						t.Errorf("%s: concurrent output changed: %q", name, got)
					}
				}
			}
		}()
	}
	wg.Wait()
}
