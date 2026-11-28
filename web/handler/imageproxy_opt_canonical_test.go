package handler

import (
	"fmt"
	"math"
	"net"
	"net/url"
	"testing"
)

// oldValidateImageProxyURL is the pre-optimization validation logic, kept here
// to check that the ParseIP short-circuit is equivalent.
func oldValidateImageProxyURL(u *url.URL) error {
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("invalid image proxy URL")
	}
	ips, err := net.LookupIP(u.Hostname())
	if err != nil {
		return err
	}
	for _, ip := range ips {
		if !ip.IsGlobalUnicast() || ip.IsPrivate() {
			return fmt.Errorf("image proxy URL resolves to private IP")
		}
	}
	return nil
}

func TestImageProxyOptValidateIPParity(t *testing.T) {
	hosts := []string{
		"93.184.215.14", "8.8.8.8", "127.0.0.1", "10.0.0.1", "192.168.1.1",
		"0.0.0.0", "255.255.255.255", "224.0.0.1", "::1", "::",
		"2606:4700::1111", "fe80::1", "::ffff:192.168.1.1", "::ffff:8.8.8.8",
		"fc00::1", "2001:db8::1", "169.254.1.1", "100.64.0.1", "127.1",
	}
	for _, host := range hosts {
		u := &url.URL{Scheme: "http", Host: host, Path: "/a.png"}
		want := oldValidateImageProxyURL(u)
		got := validateImageProxyURL(u)
		wantStr, gotStr := "", ""
		if want != nil {
			wantStr = want.Error()
		}
		if got != nil {
			gotStr = got.Error()
		}
		if gotStr != wantStr {
			t.Errorf("host %q: got %q, want %q", host, gotStr, wantStr)
		}
	}
}

// TestImageProxyOptURLParamParity checks that the fast path for reading the
// url query parameter always agrees with url.Values.Get.
func TestImageProxyOptURLParamParity(t *testing.T) {
	queries := []string{
		"",
		"url=" + url.QueryEscape("http://93.184.215.14/images/dark.png"),
		"url=http%3A%2F%2Fexample.com%2Fa+b",
		"url=http://example.com/a+b",
		"url=",
		"url",
		"url=%invalid%",
		"url=%invalid%&url=http://example.com/a.png",
		"url=http://example.com/a.png&x=1",
		"x=1&url=http://example.com/a.png",
		"url=http://example.com/a.png;x=1",
		"URL=http://example.com/a.png",
		"url=http%3A%2F%2Fexample.com%2Fa%3Fb%3D1",
		"url=%2F%2Fexample.com%2Fa.png",
		"url=http://example.com/a.png&url=http://example.com/b.png",
		"url=%zz&x=1",
	}
	for _, q := range queries {
		u := &url.URL{RawQuery: q}
		want := u.Query().Get("url")
		if got := imageProxyURLParam(u); got != want {
			t.Errorf("RawQuery %q: got %q, want %q", q, got, want)
		}
	}
}

// TestImageProxyOptCanonicalURLParity checks that whenever the allocation-free
// path is taken, it returns exactly what URL.String would have returned.
func TestImageProxyOptCanonicalURLParity(t *testing.T) {
	urls := []string{
		"http://93.184.215.14/images/dark.png",
		"https://example.com/a/b/c.png",
		"http://example.com",
		"http://example.com/a?x=1&y=2",
		"http://example.com/a#fragment",
		"http://example.com/a?x=1#fragment",
		"http://[2606:4700::1111]/a.png",
		"http://example.com:8080/a.png",
		"http://example.com/a%20b.png",
		"http://example.com/a.png?x=a+b",
		"http://user:pass@example.com/a.png",
		"http://example.com/a[1].png",
		"http://example.com/a.png?",
		"HTTP://example.com/a.png",
		"http://example.com/~a.png",
		"http://example.com/a:b.png",
		"http://example.com/a.png?x=1%262",
		"http://ex%61mple.com/a.png",
		"http://example.com:80/a.png",
	}

	// Deterministic pseudo-random URLs built from the characters the fast path
	// accepts, plus a few characters it must reject.
	alphabet := []byte("abcXYZ019-._~!$&+,;=:@/?#[]% '()")
	var state uint32 = 1
	next := func() byte {
		state = state*1664525 + 1013904223
		return alphabet[(state>>16)%uint32(len(alphabet))]
	}
	for range 20000 {
		n := 8 + int(next()%40)
		b := make([]byte, 0, n)
		switch next() % 2 {
		case 0:
			b = append(b, "http://"...)
		default:
			b = append(b, "https://"...)
		}
		for range n {
			b = append(b, next())
		}
		urls = append(urls, string(b))
	}

	for _, raw := range urls {
		parsed, err := url.Parse(raw)
		if err != nil {
			continue
		}
		want := parsed.String()
		if got := canonicalImageProxyURL(raw, parsed); got != want {
			t.Errorf("raw %q: canonical path returned %q, URL.String() = %q", raw, got, want)
		}
	}
}

// TestImageProxyOptCacheControlFormat checks that the replacement for
// fmt.Sprintf("public, max-age=%.0f", ...) is byte-for-byte identical.
func TestImageProxyOptCacheControlFormat(t *testing.T) {
	values := []float64{
		0, -0, 0.5, -0.5, 1.25, -1.25, 59.4, 59.5, 60, 3600, 3599.6,
		1e6, 1e20, 1e300, math.Inf(1), math.Inf(-1), math.NaN(),
	}
	for _, v := range values {
		want := fmt.Sprintf("public, max-age=%.0f", v)
		if got := imageProxyCacheControl(v); got != want {
			t.Errorf("maxAge %v: got %q, want %q", v, got, want)
		}
	}
}
