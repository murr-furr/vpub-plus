package handler

import (
	"container/list"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	jsEmbed "vpub/assets/js"
	"vpub/web/handler/request"
	"vpub/web/session"
)

// views holds the fallback templates used when no per-user variant is
// available. They are deliberately distinct from the clone prototypes in
// activeTpl, because html/template cannot Clone a template after execution.
// views is replaced as a whole by initTpl so that the most recently
// initialised handler wins, as it did before the per-user cache was introduced.
var views = make(map[string]*template.Template)

type View struct {
	w      http.ResponseWriter
	r      *http.Request
	tpl    string
	params map[string]interface{}
}

// tplVariants holds templates specialised for a single user name. The two
// template funcs that depend on the request (hasPermission and logged) only
// depend on user.Name, so a template is specialised once per name instead of
// calling Funcs on every render.
//
// byUser doubles as the LRU index: its values are list elements whose front is
// the most recently used variant and whose back is the least recently used one.
type tplVariants struct {
	prototypes map[string]*template.Template
	mu         sync.RWMutex
	byUser     map[string]*list.Element
	lru        *list.List
}

type tplVariantEntry struct {
	key string
	tpl *template.Template
}

func newTplVariants(prototypes map[string]*template.Template) *tplVariants {
	return &tplVariants{
		prototypes: prototypes,
		byUser:     make(map[string]*list.Element, 4),
		lru:        list.New(),
	}
}

// Bound the number of specialised templates: a forum can have many users, and
// each clone carries its own copy of the parse trees. The cap is shared by all
// templates, so variants are evicted individually rather than clearing every
// variant whenever the cap is reached.
const maxTplVariants = 256

var activeTpl atomic.Pointer[tplVariants]

// stringCache memoises pure formatting helpers. Entries are cleared rather
// than evicted one by one once the bound is reached, which keeps the hot path
// to an RLock and a map lookup.
type stringCache[K comparable] struct {
	mu      sync.RWMutex
	entries map[K]string
	compute func(K) string
}

func newStringCache[K comparable](compute func(K) string) *stringCache[K] {
	return &stringCache[K]{
		entries: make(map[K]string, 64),
		compute: compute,
	}
}

const maxStringCacheEntries = 4096

func (c *stringCache[K]) get(key K) string {
	c.mu.RLock()
	result, ok := c.entries[key]
	c.mu.RUnlock()
	if ok {
		return result
	}
	result = c.compute(key)
	c.mu.Lock()
	if len(c.entries) >= maxStringCacheEntries {
		c.entries = make(map[K]string, 64)
	}
	c.entries[key] = result
	c.mu.Unlock()
	return result
}

// agoEntry is valid until the next second/minute/etc. boundary at which the
// wording of timeAgo changes. Until then the cached string is exactly what a
// fresh time.Since(t) would produce.
type agoEntry struct {
	text       string
	validUntil time.Time
}

type timeAgoCache struct {
	mu      sync.RWMutex
	entries map[time.Time]agoEntry
}

// formatTimeAgo mirrors the original timeAgo branch for branch and also
// reports when that branch's wording can change.
func formatTimeAgo(d time.Duration, t time.Time) (string, time.Time) {
	const (
		day   = 24 * time.Hour
		month = 730 * time.Hour
		year  = 8760 * time.Hour
	)
	switch {
	case d < time.Minute:
		seconds := int(d.Seconds())
		until := t.Add(time.Duration(seconds+1) * time.Second)
		if limit := t.Add(time.Minute); limit.Before(until) {
			until = limit
		}
		if seconds == 1 {
			return "1 second ago", until
		}
		return strconv.Itoa(seconds) + " seconds ago", until
	case d < time.Hour:
		minutes := int(d.Minutes())
		until := t.Add(time.Duration(minutes+1) * time.Minute)
		if limit := t.Add(time.Hour); limit.Before(until) {
			until = limit
		}
		if minutes == 1 {
			return "1 minute ago", until
		}
		return strconv.Itoa(minutes) + " minutes ago", until
	case d < day:
		hours := int(d.Hours())
		until := t.Add(time.Duration(hours+1) * time.Hour)
		if limit := t.Add(day); limit.Before(until) {
			until = limit
		}
		if hours == 1 {
			return "1 hour ago", until
		}
		return strconv.Itoa(hours) + " hours ago", until
	case d < month:
		days := int(d.Hours()) / 24
		until := t.Add(time.Duration(days+1) * day)
		if limit := t.Add(month); limit.Before(until) {
			until = limit
		}
		if days == 1 {
			return "1 day ago", until
		}
		return strconv.Itoa(days) + " days ago", until
	case d < year:
		months := int(d.Hours()) / 730
		until := t.Add(time.Duration(months+1) * month)
		if limit := t.Add(year); limit.Before(until) {
			until = limit
		}
		if months == 1 {
			return "1 month ago", until
		}
		return strconv.Itoa(months) + " months ago", until
	default:
		years := int(d.Hours()) / 8760
		until := t.Add(time.Duration(years+1) * year)
		if years == 1 {
			return "1 year ago", until
		}
		return strconv.Itoa(years) + " years ago", until
	}
}

func (c *timeAgoCache) ago(t time.Time) string {
	now := time.Now()
	c.mu.RLock()
	entry, ok := c.entries[t]
	c.mu.RUnlock()
	if ok && now.Before(entry.validUntil) {
		return entry.text
	}
	text, until := formatTimeAgo(now.Sub(t), t)
	c.mu.Lock()
	if len(c.entries) >= maxStringCacheEntries {
		c.entries = make(map[time.Time]agoEntry, 64)
	}
	c.entries[t] = agoEntry{text: text, validUntil: until}
	c.mu.Unlock()
	return text
}

// Pure formatting helpers shared by the template funcs and their caches.
func formatProxyURL(raw string) string {
	return "/image-proxy?url=" + url.QueryEscape(raw)
}

func formatISO8601(t time.Time) string {
	return t.Format("2006-01-02")
}

func formatISO8601Time(t time.Time) string {
	return t.Format("2006-01-02 15:04:05")
}

func formatHumanizeBytes(b int) string {
	const unit = 1024
	if b < unit {
		return strconv.Itoa(b) + " B"
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

func NewView(w http.ResponseWriter, r *http.Request, tpl string) View {
	params := make(map[string]interface{}, 12)
	csrfToken := request.GetCSRFTokenContextKey(r)
	params["csrfField"] = template.HTML(`<input type="hidden" name="csrf_token" value="` + template.HTMLEscapeString(csrfToken) + `">`)
	return View{
		w:      w,
		r:      r,
		tpl:    tpl,
		params: params,
	}
}

func (v View) Set(key string, val interface{}) {
	v.params[key] = val
}

func (v View) Render() {
	user := request.GetUserContextKey(v.r)
	data := v.params
	data["logged"] = user
	settings := request.GetSettingsContextKey(v.r)
	data["settings"] = settings
	data["errors"] = session.GetFlashErrors(v.r)
	data["info"] = session.GetFlashInfo(v.r)
	sess := request.GetSessionContextKey(v.r)
	if sess != nil {
		sess.Save(v.r, v.w)
	}
	if err := userTemplate(v.tpl, user.Name).ExecuteTemplate(v.w, "layout", data); err != nil {
		fmt.Println(err)
	}
}

// userTemplate returns a template whose hasPermission/logged funcs are bound
// to userName. Cloning is done from a prototype that is never executed, so it
// remains cloneable no matter how often the derived templates are used.
func userTemplate(name, userName string) *template.Template {
	state := activeTpl.Load()
	if state == nil {
		return views[name]
	}
	key := name + "\x00" + userName
	state.mu.RLock()
	elem := state.byUser[key]
	state.mu.RUnlock()
	if elem != nil {
		tpl := elem.Value.(*tplVariantEntry).tpl
		// MoveToFront is a no-op if another goroutine evicted the element
		// between the read and write locks.
		state.mu.Lock()
		state.lru.MoveToFront(elem)
		state.mu.Unlock()
		return tpl
	}
	prototype := state.prototypes[name]
	if prototype == nil {
		return views[name]
	}
	tpl, err := prototype.Clone()
	if err != nil {
		fmt.Println(err)
		return views[name]
	}
	tpl.Funcs(template.FuncMap{
		"hasPermission": func(required string) bool {
			return userName == required
		},
		"logged": func() bool {
			return userName != ""
		},
	})
	state.mu.Lock()
	if existing := state.byUser[key]; existing != nil {
		// Another goroutine populated the same variant while we were cloning.
		state.lru.MoveToFront(existing)
		state.mu.Unlock()
		return existing.Value.(*tplVariantEntry).tpl
	}
	elem = state.lru.PushFront(&tplVariantEntry{key: key, tpl: tpl})
	state.byUser[key] = elem
	for state.lru.Len() > maxTplVariants {
		oldest := state.lru.Back()
		delete(state.byUser, oldest.Value.(*tplVariantEntry).key)
		state.lru.Remove(oldest)
	}
	state.mu.Unlock()
	return tpl
}

func scriptFiles() []string {
	files, err := jsEmbed.Scripts.ReadDir(".")
	if err != nil {
		return nil
	}
	filenames := make([]string, 0, len(files))
	for _, file := range files {
		if !file.IsDir() {
			filenames = append(filenames, file.Name())
		}
	}
	return filenames
}

func (h *Handler) initTpl() {
	var commonBuilder strings.Builder
	for _, content := range TplCommonMap {
		commonBuilder.WriteString(content)
	}
	commonTemplates := commonBuilder.String()
	scripts := scriptFiles()

	proxyCache := newStringCache(formatProxyURL)
	dateCache := newStringCache(formatISO8601)
	dateTimeCache := newStringCache(formatISO8601Time)
	bytesCache := newStringCache(formatHumanizeBytes)
	agoCache := &timeAgoCache{entries: make(map[time.Time]agoEntry, 64)}

	prototypes := make(map[string]*template.Template, len(TplMap))
	views = make(map[string]*template.Template, len(TplMap))
	for name, content := range TplMap {
		base := template.Must(template.New("main").Funcs(template.FuncMap{
			"hasPermission": func(name string) bool {
				return false
			},
			"logged": func() bool {
				return false
			},
			"syntax": func(input string) template.HTML {
				return template.HTML((*h.currentRenderEngine).Convert(input, true))
			},
			"sig": func(input string) template.HTML {
				return template.HTML((*h.currentRenderEngine).Convert(input, false))
			},
			"iso8601": func(t time.Time) string {
				return dateCache.get(t.Round(0))
			},
			"now": func() time.Time { return time.Now() },
			"iso8601Time": func(t time.Time) string {
				return dateTimeCache.get(t.Round(0))
			},
			"html": func(s string) template.HTML {
				return template.HTML(s)
			},
			"timeAgo": func(t time.Time) string {
				return agoCache.ago(t)
			},
			"inc": func(v int64) int64 {
				return v + 1
			},
			"dec": func(v int64) int64 {
				return v - 1
			},
			"unsafeHtml": func(html string) template.HTML {
				return template.HTML(html)
			},
			"unsafeRender": func(text string) template.HTML {
				return template.HTML((*h.currentRenderEngine).Convert(text, false))
			},
			"tableNameToRoute": func(table string) string {
				switch table {
				case "posts":
					return "topics"
				default:
					return table
				}
			},
			"scripts": func() []string {
				return scripts
			},
			"proxyURL": func(urlToProxy string) string {
				return proxyCache.get(urlToProxy)
			},
			"humanizeBytes": func(b int) string {
				return bytesCache.get(b)
			},
		}).Parse(commonTemplates + content))
		// Clone before anything can execute the parsed template. html/template
		// refuses to Clone a template after it has been executed (it sets
		// escapeErr on execution), so the clone source must never double as
		// the fallback view that Render executes.
		prototype, err := base.Clone()
		if err != nil {
			panic(err)
		}
		prototypes[name] = prototype
		views[name] = base
	}
	activeTpl.Store(newTplVariants(prototypes))
}
