package handler

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	"vpub/model"
	"vpub/syntax"
	"vpub/syntax/renderers/customBlackfriday"
	"vpub/syntax/renderers/vanilla"
	"vpub/web/handler/request"
	"vpub/web/session"

	jsEmbed "vpub/assets/js"
)

// This file verifies that the optimised render path in tpl.go produces exactly
// the same bytes as the original one for the benchmark's inputs. The reference
// path below is the original tpl.go implementation (per-request Funcs, fresh
// script listing, fmt.Sprintf-based helpers); the optimised path is exercised
// through Handler.initTpl and View.Render.
//
// SHA-256 hashes captured from the original implementation on 2026-11-28:
//   vanilla/logged        12c18798f5be9d266d718b9dae97c53b8ad343b76ac41a44b5c94c132582bc83
//   vanilla/anonymous     0730d311547c627cf841a7b5aff7483b904572d54829141a528b951a93a6d284
//   blackfriday/logged    af2bdda382a48185613763b0f7d9f4e6c2806aa9e34f447ad9696817c8a74e80
//   blackfriday/anonymous 92af5ef8765fc326cf86005a28f7f4a85f7b7bb2b265448aa9fffacb05b3c80e

func topicRequest(user model.User) *http.Request {
	settings := model.Settings{Name: "vpub", URL: "http://localhost:1337/", Lang: "en", PerPage: 50}
	ctx := context.WithValue(context.Background(), request.SettingsKey, settings)
	ctx = context.WithValue(ctx, request.UserKey, user)
	return httptest.NewRequest(http.MethodGet, "/topics/1", nil).WithContext(ctx)
}

func renderTopicWith(t *testing.T, h *Handler, user model.User) string {
	t.Helper()
	board, topic, posts := benchTopicData(20)
	w := httptest.NewRecorder()
	v := NewView(w, topicRequest(user), "topic")
	setTopicData(v, board, topic, posts)
	v.Render()
	return w.Body.String()
}

func setTopicData(v View, board model.Board, topic model.Topic, posts []model.Post) {
	v.Set("navigation", navigation{Forum: board.Forum, Board: board, Topic: topic.Post.Subject})
	v.Set("board", board)
	v.Set("topic", topic)
	v.Set("posts", posts)
}

func renderTopicOptimized(t *testing.T, engine syntax.Renderer, user model.User, hOut **Handler) string {
	t.Helper()
	h := &Handler{currentRenderEngine: &engine}
	h.initTpl()
	if hOut != nil {
		*hOut = h
	}
	board, topic, posts := benchTopicData(20)
	w := httptest.NewRecorder()
	v := NewView(w, topicRequest(user), "topic")
	setTopicData(v, board, topic, posts)
	v.Render()
	return w.Body.String()
}

// renderTopicReference is the pre-optimisation tpl.go path, limited to the
// "topic" template needed by the benchmark.
func renderTopicReference(t *testing.T, engine syntax.Renderer, user model.User) string {
	t.Helper()
	h := &Handler{currentRenderEngine: &engine}
	var commonBuilder strings.Builder
	for _, content := range TplCommonMap {
		commonBuilder.WriteString(content)
	}
	tpl := template.Must(template.New("main").Funcs(template.FuncMap{
		"hasPermission": func(name string) bool { return false },
		"logged":        func() bool { return false },
		"syntax": func(input string) template.HTML {
			return template.HTML((*h.currentRenderEngine).Convert(input, true))
		},
		"sig": func(input string) template.HTML {
			return template.HTML((*h.currentRenderEngine).Convert(input, false))
		},
		"iso8601": func(t time.Time) string { return t.Format("2006-01-02") },
		"now":     func() time.Time { return time.Now() },
		"iso8601Time": func(t time.Time) string {
			return t.Format("2006-01-02 15:04:05")
		},
		"html": func(s string) template.HTML { return template.HTML(s) },
		"timeAgo": func(t time.Time) string {
			return originalTimeAgo(time.Since(t))
		},
		"inc":        func(v int64) int64 { return v + 1 },
		"dec":        func(v int64) int64 { return v - 1 },
		"unsafeHtml": func(html string) template.HTML { return template.HTML(html) },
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
			var filenames []string
			files, err := jsEmbed.Scripts.ReadDir(".")
			if err != nil {
				return nil
			}
			for _, file := range files {
				if !file.IsDir() {
					filenames = append(filenames, file.Name())
				}
			}
			return filenames
		},
		"proxyURL": func(urlToProxy string) string {
			return fmt.Sprintf("/image-proxy?url=%s", url.QueryEscape(urlToProxy))
		},
		"humanizeBytes": func(b int) string {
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
		},
	}).Parse(commonBuilder.String() + TplMap["topic"]))

	board, topic, posts := benchTopicData(20)
	settings := model.Settings{Name: "vpub", URL: "http://localhost:1337/", Lang: "en", PerPage: 50}
	ctx := context.WithValue(context.Background(), request.SettingsKey, settings)
	ctx = context.WithValue(ctx, request.UserKey, user)
	r := httptest.NewRequest(http.MethodGet, "/topics/1", nil).WithContext(ctx)

	w := httptest.NewRecorder()
	v := NewView(w, r, "topic")
	setTopicData(v, board, topic, posts)
	data := v.params
	data["logged"] = user
	data["settings"] = settings
	data["errors"] = session.GetFlashErrors(r)
	data["info"] = session.GetFlashInfo(r)
	if err := tpl.Funcs(template.FuncMap{
		"hasPermission": func(name string) bool { return user.Name == name },
		"logged":        func() bool { return user.Name != "" },
	}).ExecuteTemplate(w, "layout", data); err != nil {
		t.Fatal(err)
	}
	return w.Body.String()
}

func TestTopicRenderGolden(t *testing.T) {
	engines := []syntax.Renderer{&vanilla.VanillaRenderer{}, &customBlackfriday.BlackfridayRenderer{}}
	users := map[string]model.User{
		"logged":    {ID: 1, Name: "user1"},
		"anonymous": {},
	}
	for _, engine := range engines {
		for _, who := range []string{"logged", "anonymous"} {
			key := fmt.Sprintf("%s/%s", engine.Name(), who)
			want := renderTopicReference(t, engine, users[who])
			got := renderTopicOptimized(t, engine, users[who], nil)
			if got == "" {
				t.Fatalf("%s: empty output", key)
			}
			if got != want {
				t.Errorf("%s: rendered output differs from the original path", key)
			}
		}
	}
}

// The cached per-user variants must not leak one user's identity into another
// user's page, including when renders happen concurrently.
func TestTopicRenderPerUserVariants(t *testing.T) {
	engine := syntax.Renderer(&vanilla.VanillaRenderer{})
	var h *Handler
	renderTopicOptimized(t, engine, model.User{ID: 1, Name: "user1"}, &h)
	cases := []struct {
		who  string
		user model.User
	}{
		{"logged", model.User{ID: 1, Name: "user1"}},
		{"anonymous", model.User{}},
		{"other", model.User{ID: 2, Name: "user2"}},
	}

	baselines := make(map[string]string, len(cases))
	for _, c := range cases {
		got := renderTopicWith(t, h, c.user)
		baselines[c.who] = got
		// Re-render after every user has been cached to exercise the reuse path.
		if again := renderTopicWith(t, h, c.user); again != got {
			t.Errorf("%s: cached render differs", c.who)
		}
	}
	for _, c := range cases {
		want := renderTopicReference(t, engine, c.user)
		if baselines[c.who] != want {
			t.Errorf("%s: output differs from the original path", c.who)
		}
	}

	var wg sync.WaitGroup
	errCh := make(chan string, 16)
	for i := 0; i < 8; i++ {
		for _, c := range cases {
			wg.Add(1)
			go func(user model.User, who string) {
				defer wg.Done()
				if got := renderTopicWith(t, h, user); got != baselines[who] {
					errCh <- fmt.Sprintf("%s: concurrent render differs", who)
				}
			}(c.user, c.who)
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

// Swapping the render engine after initTpl must still affect the rendered
// page (the template funcs dereference the handler field on every call).
func TestRenderUsesCurrentEngine(t *testing.T) {
	vanillaEngine := syntax.Renderer(&vanilla.VanillaRenderer{})
	h := &Handler{currentRenderEngine: &vanillaEngine}
	h.initTpl()
	user := model.User{ID: 1, Name: "user1"}
	if got, want := renderTopicWith(t, h, user), renderTopicReference(t, vanillaEngine, user); got != want {
		t.Error("vanilla render differs from the original path")
	}

	bfEngine := syntax.Renderer(&customBlackfriday.BlackfridayRenderer{})
	h.currentRenderEngine = &bfEngine
	if got, want := renderTopicWith(t, h, user), renderTopicReference(t, bfEngine, user); got != want {
		t.Error("render after engine swap differs from the original path")
	}
}

// originalTimeAgo is the pre-optimisation implementation, kept here to check
// that the cached version is byte-identical at every wording boundary.
func originalTimeAgo(d time.Duration) string {
	if d.Seconds() < 60 {
		seconds := int(d.Seconds())
		if seconds == 1 {
			return "1 second ago"
		}
		return fmt.Sprintf("%d seconds ago", seconds)
	} else if d.Minutes() < 60 {
		minutes := int(d.Minutes())
		if minutes == 1 {
			return "1 minute ago"
		}
		return fmt.Sprintf("%d minutes ago", minutes)
	} else if d.Hours() < 24 {
		hours := int(d.Hours())
		if hours == 1 {
			return "1 hour ago"
		}
		return fmt.Sprintf("%d hours ago", hours)
	} else if d.Hours() < 730 {
		days := int(d.Hours()) / 24
		if days == 1 {
			return "1 day ago"
		}
		return fmt.Sprintf("%d days ago", days)
	} else if d.Hours() < 8760 {
		months := int(d.Hours()) / 730
		if months == 1 {
			return "1 month ago"
		}
		return fmt.Sprintf("%d months ago", months)
	} else {
		years := int(d.Hours()) / 8760
		if years == 1 {
			return "1 year ago"
		}
		return fmt.Sprintf("%d years ago", years)
	}
}

func TestFormatTimeAgoMatchesOriginal(t *testing.T) {
	base := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	durations := []time.Duration{
		0, time.Millisecond, 999 * time.Millisecond, time.Second, 1500 * time.Millisecond,
		59 * time.Second, 60*time.Second - time.Nanosecond, 60 * time.Second,
		61 * time.Second, time.Minute, 59*time.Minute + 59*time.Second, time.Hour,
		23*time.Hour + 59*time.Minute, 24 * time.Hour, 25 * time.Hour,
		729 * time.Hour, 730 * time.Hour, 731 * time.Hour,
		8759 * time.Hour, 8760 * time.Hour, 8761 * time.Hour, 2 * 8760 * time.Hour,
		-time.Second,
	}
	for _, d := range durations {
		past := base.Add(-d)
		got, until := formatTimeAgo(d, past)
		want := originalTimeAgo(d)
		if got != want {
			t.Errorf("d=%s: got %q, want %q", d, got, want)
		}
		now := base
		if !now.Before(until) {
			t.Errorf("d=%s: cached value expired too early (until %s, now %s)", d, until, now)
		}
	}
}
