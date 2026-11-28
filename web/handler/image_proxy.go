package handler

import (
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"vpub/web/handler/request"
)

func validateImageProxyURL(u *url.URL) error {
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("invalid image proxy URL")
	}

	host := u.Hostname()
	// A literal IP never needs a resolver round-trip. LookupIP would parse it
	// and hand back the same address, so handle it directly. Hostnames (and
	// unusual forms such as scoped addresses that ParseIP cannot parse) still
	// go through the resolver exactly as before.
	if ip := net.ParseIP(host); ip != nil {
		if !ip.IsGlobalUnicast() || ip.IsPrivate() {
			return fmt.Errorf("image proxy URL resolves to private IP")
		}
		return nil
	}

	ips, err := net.LookupIP(host)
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

// imageProxyURLParam returns the "url" query parameter.
//
// The common case is a single, plain "url=" parameter. Decoding just that
// value avoids building the whole url.Values map that URL.Query allocates.
// Anything else (extra parameters, semicolons, malformed escapes, encoded
// keys, ...) falls back to the original Query().Get so the parsing semantics
// stay identical.
func imageProxyURLParam(u *url.URL) string {
	const prefix = "url="
	raw := u.RawQuery
	if strings.HasPrefix(raw, prefix) && !strings.ContainsAny(raw, "&;") {
		if value, err := url.QueryUnescape(raw[len(prefix):]); err == nil {
			return value
		}
	}
	return u.Query().Get("url")
}

// safeProxyURLChars reports whether every byte in s is left unescaped by
// net/url when it re-renders that component. It is deliberately conservative:
// anything unusual takes the slow path through URL.String.
func safeProxyURLChars(s string, allowColon bool) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' {
			continue
		}
		switch c {
		case '-', '_', '.', '~', '$', '&', '+', ',', ';', '=':
			continue
		case ':':
			if allowColon {
				continue
			}
		case '[', ']':
			if allowColon {
				// Only hosts may contain literal IPv6 brackets.
				continue
			}
		case '/', '@':
			if !allowColon {
				continue
			}
		}
		return false
	}
	return true
}

// canonicalImageProxyURL returns the same string that parsedURL.String() would
// return, but without allocating when the parsed URL is already in canonical
// form. Non-canonical URLs are rendered by URL.String as before, so cache keys
// and outgoing request URLs are unchanged.
func canonicalImageProxyURL(rawURL string, parsedURL *url.URL) string {
	scheme := parsedURL.Scheme
	prefixLen := len(scheme) + len("://")
	canonicalScheme := len(rawURL) >= prefixLen &&
		rawURL[:len(scheme)] == scheme && rawURL[len(scheme):prefixLen] == "://" &&
		// URL.String drops a trailing '#' with an empty fragment.
		rawURL[len(rawURL)-1] != '#'
	// Percent escapes in the authority are decoded by url.Parse into Host and
	// may be rendered back differently, so let URL.String handle those.
	hostEnd := len(rawURL)
	for i := prefixLen; i < hostEnd; i++ {
		if c := rawURL[i]; c == '/' || c == '?' || c == '#' {
			hostEnd = i
			break
		}
	}
	if strings.IndexByte(rawURL[min(prefixLen, hostEnd):hostEnd], '%') >= 0 {
		canonicalScheme = false
	}
	if canonicalScheme && parsedURL.Host != "" &&
		parsedURL.Opaque == "" && parsedURL.User == nil && !parsedURL.OmitHost &&
		parsedURL.RawPath == "" && parsedURL.RawFragment == "" &&
		safeProxyURLChars(parsedURL.Host, true) &&
		safeProxyURLChars(parsedURL.Path, false) &&
		safeProxyURLChars(parsedURL.Fragment, false) {
		return rawURL
	}
	return parsedURL.String()
}

// imageProxyCacheControl formats the max-age header. strconv.AppendFloat with
// 'f', 0 produces exactly the same digits as fmt.Sprintf("%.0f").
func imageProxyCacheControl(maxAge float64) string {
	var storage [64]byte
	buf := append(storage[:0], "public, max-age="...)
	buf = strconv.AppendFloat(buf, maxAge, 'f', 0, 64)
	return string(buf)
}

func isSupportedBrowserImageContentType(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}

	switch mediaType {
	case "image/apng", "image/avif", "image/gif", "image/jpeg", "image/png", "image/webp":
		return true
	}
	return false
}

// imageProxyHandler GETs the image from remote host and serves it from a string map.
func (h *ImageProxyHandler) imageProxyHandler(w http.ResponseWriter, r *http.Request) {
	settings := request.GetSettingsContextKey(r)
	imageSizeLimit := settings.ImageProxySizeLimit
	cacheTime := time.Duration(settings.ImageProxyCacheTime) * time.Second

	rawURL := imageProxyURLParam(r.URL)
	if rawURL == "" {
		http.Error(w, "Missing URL parameter", http.StatusBadRequest)
		return
	}

	parsedURL, err := url.Parse(rawURL)
	if err != nil || validateImageProxyURL(parsedURL) != nil {
		http.Error(w, "Invalid URL parameter", http.StatusBadRequest)
		return
	}

	urlStr := canonicalImageProxyURL(rawURL, parsedURL)

	val, ok := h.cachedImages.Get(urlStr)
	isStale := ok && time.Since(val.lastUpdate) > cacheTime

	// Cache hit
	if ok && !isStale {
		h.serveFromCache(w, val, cacheTime)
		return
	}

	// No cache hit :(
	req, err := http.NewRequest(http.MethodGet, urlStr, nil)
	if err != nil {
		log.Printf("Error creating request for %s: %v", urlStr, err)
		http.Error(w, "Failed to create request", http.StatusInternalServerError)
		return
	}

	req.Header.Set("User-Agent", "vpub-plus/1.13")

	resp, err := h.httpClient.Do(req)

	// Try to serve from cache upon error
	if err != nil {
		if isStale {
			h.serveFromCache(w, val, cacheTime)
			return
		}
		log.Printf("Error getting an image from remote resource %s: %v", urlStr, err)
		http.Error(w, "Error getting an image from remote resource", http.StatusInternalServerError)
		return
	}
	defer func(Body io.ReadCloser) {
		err := Body.Close()
		if err != nil {
			log.Printf("Error closing response body: %v", err)
		}
	}(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Try to serve from cache upon error again
		if isStale {
			log.Printf("Non-cacheable response for %s, serving stale data instead.", urlStr)
			h.serveFromCache(w, val, cacheTime)
			return
		}

		http.Error(w, fmt.Sprintf("Upstream server returned status %d", resp.StatusCode), http.StatusBadGateway)
		return
	}

	respContentType := resp.Header.Get("Content-Type")
	if !isSupportedBrowserImageContentType(respContentType) {
		http.Error(w, "Remote server returned unsupported image type", http.StatusBadGateway)
		return
	}

	imageBytes, err := io.ReadAll(io.LimitReader(resp.Body, imageSizeLimit+1))
	if err != nil {
		log.Printf("Error reading body for %s: %v", urlStr, err)
		if isStale {
			log.Printf("Read body failed for %s, serving stale data: %v", urlStr, err)
			h.serveFromCache(w, val, cacheTime)
			return
		}
		http.Error(w, "Failed to read response body", http.StatusBadGateway)
		return
	}

	if int64(len(imageBytes)) > imageSizeLimit {
		http.Error(w, "Image size too big", http.StatusRequestEntityTooLarge)
		return
	}

	newValue := &lruItem{
		lastUpdate:  time.Now(),
		value:       imageBytes,
		contentType: respContentType,
	}

	h.cachedImages.Set(urlStr, newValue)

	log.Printf("Fetched and cached: %s", urlStr)

	h.serveFromCache(w, newValue, cacheTime)
}

func (h *ImageProxyHandler) serveFromCache(w http.ResponseWriter, item *lruItem, cacheTime time.Duration) {
	expires := item.lastUpdate.Add(cacheTime)
	if time.Now().Before(expires) {
		maxAge := time.Until(expires).Seconds()
		w.Header().Set("Cache-Control", imageProxyCacheControl(maxAge))
	}

	w.Header().Set("Content-Type", item.contentType)
	if _, err := w.Write(item.value); err != nil {
		log.Printf("Error writing response body from cache: %v", err)
		http.Error(w, "Error writing response body from cache", http.StatusInternalServerError)
		return
	}
}

type CachedImageInfo struct {
	URL         string
	Size        int
	ContentType string
	ExpiresAt   time.Time
}

func (h *ImageProxyHandler) List(cacheTime time.Duration) []CachedImageInfo {
	var list []CachedImageInfo
	items := h.cachedImages.Items()
	for k, v := range items {
		list = append(list, CachedImageInfo{
			URL:         k,
			Size:        len(v.value),
			ContentType: v.contentType,
			ExpiresAt:   v.lastUpdate.Add(cacheTime),
		})
	}
	return list
}

func (h *ImageProxyHandler) Remove(urlStr string) {
	h.cachedImages.Delete(urlStr)
}

func (h *ImageProxyHandler) RemoveAll() {
	h.cachedImages.Clear()
}
