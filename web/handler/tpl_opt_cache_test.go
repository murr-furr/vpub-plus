package handler

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
	"vpub/model"
	"vpub/syntax"
	"vpub/syntax/renderers/customBlackfriday"
	"vpub/syntax/renderers/vanilla"
)

func tplVariantKey(name, userName string) string {
	return name + "\x00" + userName
}

// A global cap shared by all templates must evict one variant at a time and
// refresh entries on hits, instead of clearing every variant once it fills up.
func TestTplOptVariantLRU(t *testing.T) {
	engine := syntax.Renderer(&vanilla.VanillaRenderer{})
	h := &Handler{currentRenderEngine: &engine}
	h.initTpl()
	state := activeTpl.Load()

	const extra = 44
	total := maxTplVariants + extra
	for i := 0; i < total; i++ {
		userTemplate("topic", fmt.Sprintf("visitor%03d", i))
	}

	state.mu.RLock()
	size := len(state.byUser)
	_, newest := state.byUser[tplVariantKey("topic", fmt.Sprintf("visitor%03d", total-1))]
	_, oldestEvicted := state.byUser[tplVariantKey("topic", "visitor000")]
	state.mu.RUnlock()
	if size != maxTplVariants {
		t.Fatalf("cache size = %d, want %d", size, maxTplVariants)
	}
	if !newest {
		t.Error("most recently added variant was evicted")
	}
	if oldestEvicted {
		t.Error("oldest variant was not evicted")
	}

	// Hit the oldest surviving entry; it must become the most recently used.
	oldestCached := fmt.Sprintf("visitor%03d", extra)
	userTemplate("topic", oldestCached)
	newcomer := fmt.Sprintf("visitor%03d", total)
	userTemplate("topic", newcomer)
	state.mu.RLock()
	_, refreshed := state.byUser[tplVariantKey("topic", oldestCached)]
	_, nextOldestEvicted := state.byUser[tplVariantKey("topic", fmt.Sprintf("visitor%03d", extra+1))]
	state.mu.RUnlock()
	if !refreshed {
		t.Error("hit on the least-recently-used variant did not refresh it")
	}
	if nextOldestEvicted {
		t.Error("expected the new least-recently-used variant to be evicted")
	}

	// The most recently cached user still renders with its own permissions,
	// both on a cache miss and on a subsequent hit.
	user := model.User{ID: 1, Name: "user1"}
	got := renderTopicWith(t, h, user)
	if want := renderTopicReference(t, engine, user); got != want {
		t.Error("render after evictions differs from the original path")
	}
	if !strings.Contains(got, `href="/posts/1/edit"`) {
		t.Error("user1 lost permission to edit user1's post")
	}
	if !strings.Contains(got, `action="/posts/save"`) {
		t.Error("logged-in user lost the reply form")
	}
	if again := renderTopicWith(t, h, user); again != got {
		t.Error("cached render differs from its first render")
	}

	// A different user must not inherit the cached permissions.
	other := model.User{ID: 2, Name: "user2"}
	gotOther := renderTopicWith(t, h, other)
	if want := renderTopicReference(t, engine, other); gotOther != want {
		t.Error("second user's render differs from the original path")
	}
	if strings.Contains(gotOther, `href="/posts/1/edit"`) {
		t.Error("user2 inherited user1's edit permission")
	}
	if !strings.Contains(gotOther, `href="/posts/2/edit"`) {
		t.Error("user2 lost permission to edit user2's post")
	}
}

// Reinitialising the templates (and swapping the engine) must install a fresh
// cache that still renders correctly.
func TestTplOptInitTplTwice(t *testing.T) {
	vanillaEngine := syntax.Renderer(&vanilla.VanillaRenderer{})
	h := &Handler{currentRenderEngine: &vanillaEngine}
	h.initTpl()
	user := model.User{ID: 1, Name: "user1"}
	if got, want := renderTopicWith(t, h, user), renderTopicReference(t, vanillaEngine, user); got != want {
		t.Error("render before reinit differs from the original path")
	}

	h.initTpl()
	if got, want := renderTopicWith(t, h, user), renderTopicReference(t, vanillaEngine, user); got != want {
		t.Error("render after reinit differs from the original path")
	}

	bfEngine := syntax.Renderer(&customBlackfriday.BlackfridayRenderer{})
	h.currentRenderEngine = &bfEngine
	h.initTpl()
	if got, want := renderTopicWith(t, h, user), renderTopicReference(t, bfEngine, user); got != want {
		t.Error("render after engine swap and reinit differs from the original path")
	}
}

// html/template refuses to Clone a template after it has executed. A fallback
// render therefore must never execute the same pointer used as a clone source.
func TestTplOptFallbackDoesNotPoisonPrototype(t *testing.T) {
	engine := syntax.Renderer(&vanilla.VanillaRenderer{})
	h := &Handler{currentRenderEngine: &engine}
	h.initTpl()
	state := activeTpl.Load()
	if views["topic"] == state.prototypes["topic"] {
		t.Fatal("views and prototypes share a pointer; a fallback execution would poison cloning")
	}

	user := model.User{ID: 1, Name: "user1"}
	saved := activeTpl.Load()
	activeTpl.Store(nil)
	renderTopicWith(t, h, user) // executes the fail-closed fallback view
	activeTpl.Store(saved)
	if got, want := renderTopicWith(t, h, user), renderTopicReference(t, engine, user); got != want {
		t.Error("cloning after a fallback execution produced a different render")
	}
}

// The pure formatting helpers must return the same bytes on cache misses,
// hits and after the cache is cleared at its bound.
func TestTplOptPureHelperCaches(t *testing.T) {
	proxyCache := newStringCache(formatProxyURL)
	proxyInputs := []string{
		"https://example.com/a?b=c&d=e",
		"",
		"/local image.png",
		"https://例子.测试/路径?q=空格",
	}
	for _, raw := range proxyInputs {
		want := fmt.Sprintf("/image-proxy?url=%s", url.QueryEscape(raw))
		for i := 0; i < 2; i++ { // first miss, then hit
			if got := proxyCache.get(raw); got != want {
				t.Errorf("proxyURL(%q) = %q, want %q", raw, got, want)
			}
		}
	}

	dateCache := newStringCache(formatISO8601)
	dateTimeCache := newStringCache(formatISO8601Time)
	times := []time.Time{
		time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC),
		time.Date(1999, 12, 31, 23, 59, 59, 123456789, time.UTC),
		{},
	}
	for _, tm := range times {
		wantDate := tm.Format("2006-01-02")
		wantDateTime := tm.Format("2006-01-02 15:04:05")
		for i := 0; i < 2; i++ {
			if got := dateCache.get(tm); got != wantDate {
				t.Errorf("iso8601(%s) = %q, want %q", tm, got, wantDate)
			}
			if got := dateTimeCache.get(tm); got != wantDateTime {
				t.Errorf("iso8601Time(%s) = %q, want %q", tm, got, wantDateTime)
			}
		}
	}

	bytesCache := newStringCache(formatHumanizeBytes)
	for _, b := range []int{0, 1, 1023, 1024, 1536, 1048576, 1610612736} {
		want := originalHumanizeBytes(b)
		for i := 0; i < 2; i++ {
			if got := bytesCache.get(b); got != want {
				t.Errorf("humanizeBytes(%d) = %q, want %q", b, got, want)
			}
		}
	}

	// Fill past the bound to exercise the clear path, then re-check old keys.
	for i := 0; i < maxStringCacheEntries+10; i++ {
		key := fmt.Sprintf("https://example.com/%d", i)
		if got, want := proxyCache.get(key), formatProxyURL(key); got != want {
			t.Fatalf("proxyURL(%q) after fill = %q, want %q", key, got, want)
		}
	}
	for _, raw := range proxyInputs {
		want := fmt.Sprintf("/image-proxy?url=%s", url.QueryEscape(raw))
		if got := proxyCache.get(raw); got != want {
			t.Errorf("proxyURL(%q) after cache clear = %q, want %q", raw, got, want)
		}
	}
}

func originalHumanizeBytes(b int) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}
