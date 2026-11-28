// Package customBlackfriday is a customized version of the Blackfriday Markdown renderer
// that adds support for the vpub image proxy service.
//
// To use the vpub image proxy service, you only need to replace the URL of an image.
// For example, a URL such as "https://i.imgur.com/404" will be replaced with
// "http://localhost:1337/image-proxy?url=https://i.imgur.com/404"
//
// To see source code of image proxy, check /web/handler/image_proxy.go
package customBlackfriday

import (
	"bytes"
	"crypto/sha256"
	"io"
	"net/url"
	"strings"
	"sync"
	"time"
	"vpub/syntax"

	"github.com/microcosm-cc/bluemonday"
	"github.com/russross/blackfriday/v2"
)

const cacheTTL = 5 * time.Minute
const cleanupInterval = 1 * time.Minute

// ugcPolicy is constructed once at package initialization: bluemonday explicitly
// documents that a constructed Policy is safe for concurrent SanitizeBytes calls,
// while constructing it on every conversion is expensive.
var ugcPolicy = bluemonday.UGCPolicy()

var rendererCache sync.Map

type cacheEntry struct {
	data      string
	timestamp time.Time
}

func init() {
	go startCacheCleanup()
}

func startCacheCleanup() {
	ticker := time.NewTicker(cleanupInterval)
	for range ticker.C {
		cleanupCache()
	}
}

func cleanupCache() {
	now := time.Now()
	rendererCache.Range(func(key, value any) bool {
		if entry, ok := value.(cacheEntry); ok {
			if now.Sub(entry.timestamp) > cacheTTL {
				rendererCache.Delete(key)
			}
		}
		return true
	})
}

type BlackfridayRenderer struct{}

type imageProxyRenderer struct {
	blackfriday.Renderer
}

func (r *imageProxyRenderer) RenderNode(w io.Writer, node *blackfriday.Node, entering bool) blackfriday.WalkStatus {
	if node.Type == blackfriday.Image && entering {
		originalURL := string(node.Destination)
		escapedURL := url.QueryEscape(originalURL)
		dst := make([]byte, 0, len(syntax.ImageProxyURLBase)+len(escapedURL))
		dst = append(dst, syntax.ImageProxyURLBase...)
		node.Destination = append(dst, escapedURL...)
	}
	return r.Renderer.RenderNode(w, node, entering)
}

func (b *BlackfridayRenderer) Convert(gmiContent string, wrap bool) string {
	// sha256.Sum256 never fails, and the raw digest is a perfectly good cache
	// key: hashing it to hex again only adds work and allocations.
	inputBytes := []byte(gmiContent)
	sum := sha256.Sum256(inputBytes)
	cacheKey := string(sum[:])

	if cached, ok := rendererCache.Load(cacheKey); ok {
		entry := cached.(cacheEntry)
		if time.Since(entry.timestamp) < cacheTTL {
			return entry.data // Cache hit!
		}
	}

	if strings.Contains(gmiContent, "\r\n") {
		inputBytes = []byte(strings.ReplaceAll(gmiContent, "\r\n", "\n"))
	}
	params := blackfriday.HTMLRendererParameters{
		Flags: blackfriday.CommonHTMLFlags,
	}
	base := blackfriday.NewHTMLRenderer(params)
	proxy := &imageProxyRenderer{Renderer: base}

	// This mirrors blackfriday.Run, but avoids the throwaway HTML renderer that
	// Run creates before applying WithRenderer, and pre-sizes the output buffer.
	parser := blackfriday.New(
		blackfriday.WithRenderer(proxy),
		blackfriday.WithExtensions(blackfriday.CommonExtensions),
	)
	ast := parser.Parse(inputBytes)
	var rendered bytes.Buffer
	// Cap pre-allocation at 1 MiB: doubling a huge input would amplify memory
	// use and can overflow int on 32-bit builds. The multiplication only runs
	// for inputs up to half the cap, so it is overflow-safe on every platform.
	const maxPrealloc = 1 << 20
	prealloc := len(inputBytes)
	if prealloc <= maxPrealloc/2 {
		prealloc *= 2
	} else if prealloc > maxPrealloc {
		prealloc = maxPrealloc
	}
	rendered.Grow(prealloc)
	proxy.RenderHeader(&rendered, ast)
	ast.Walk(func(node *blackfriday.Node, entering bool) blackfriday.WalkStatus {
		return proxy.RenderNode(&rendered, node, entering)
	})
	proxy.RenderFooter(&rendered, ast)

	result := string(ugcPolicy.SanitizeBytes(rendered.Bytes()))

	rendererCache.Store(cacheKey, cacheEntry{
		data:      result,
		timestamp: time.Now(),
	})
	return result
}

func (b *BlackfridayRenderer) Name() string {
	return "blackfriday"
}
