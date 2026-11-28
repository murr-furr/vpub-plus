package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"vpub/model"
	"vpub/syntax"
	"vpub/syntax/renderers/customBlackfriday"
	"vpub/syntax/renderers/vanilla"
	"vpub/web/handler/request"
)

const benchPostContent = `Thanks for the update! A few notes:

* The **new** layout looks *great* on mobile
* See [the docs](https://example.com/docs) for details
* ` + "`go build`" + ` works fine here

> Quoting the previous post for context

Screenshot: ![screenshot](https://example.com/shot.png)
`

func benchTopicData(postCount int) (model.Board, model.Topic, []model.Post) {
	forum := model.Forum{ID: 1, Name: "General"}
	board := model.Board{ID: 1, Name: "Announcements", Forum: forum}
	created := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)

	posts := make([]model.Post, postCount)
	for i := range posts {
		user := model.User{
			ID:    int64(i%5 + 1),
			Name:  fmt.Sprintf("user%d", i%5+1),
			About: "My *signature* with a link https://example.com/~me",
		}
		if i%2 == 0 {
			user.Picture = "https://example.com/avatar.png"
			user.PictureAlt = "avatar"
		}
		posts[i] = model.Post{
			ID:        int64(i + 1),
			User:      user,
			Subject:   "Release 1.13",
			Content:   fmt.Sprintf("Post number %d.\n\n%s", i+1, benchPostContent),
			TopicID:   1,
			CreatedAt: created.Add(time.Duration(i) * time.Hour),
			UpdatedAt: created.Add(time.Duration(i) * time.Hour),
		}
	}
	topic := model.Topic{ID: 1, BoardID: board.ID, Posts: int64(postCount), Post: posts[0]}
	return board, topic, posts
}

// BenchmarkTopicPageRender measures rendering a topic page with 20 posts:
// executing the HTML templates and converting every post body and signature
// with the selected render engine. Database access is not included.
func BenchmarkTopicPageRender(b *testing.B) {
	engines := []syntax.Renderer{&vanilla.VanillaRenderer{}, &customBlackfriday.BlackfridayRenderer{}}
	board, topic, posts := benchTopicData(20)
	settings := model.Settings{Name: "vpub", URL: "http://localhost:1337/", Lang: "en", PerPage: 50}
	user := model.User{ID: 1, Name: "user1"}

	for _, engine := range engines {
		b.Run(engine.Name(), func(b *testing.B) {
			h := &Handler{currentRenderEngine: &engine}
			h.initTpl()

			ctx := context.WithValue(context.Background(), request.SettingsKey, settings)
			ctx = context.WithValue(ctx, request.UserKey, user)
			r := httptest.NewRequest(http.MethodGet, "/topics/1", nil).WithContext(ctx)

			for b.Loop() {
				w := httptest.NewRecorder()
				v := NewView(w, r, "topic")
				v.Set("navigation", navigation{Forum: board.Forum, Board: board, Topic: topic.Post.Subject})
				v.Set("board", board)
				v.Set("topic", topic)
				v.Set("posts", posts)
				v.Render()
				if w.Body.Len() == 0 {
					b.Fatal("empty topic page")
				}
			}
		})
	}
}

// BenchmarkImageProxyCacheHit measures serving a cached image through the
// image proxy handler. The URL uses a public IP literal so URL validation
// does not need a DNS lookup.
func BenchmarkImageProxyCacheHit(b *testing.B) {
	h := NewImageProxyHandler()
	imageURL := "http://93.184.215.14/images/dark.png"
	h.cachedImages.Set(imageURL, &lruItem{
		value:       darkAndEmptyPNG[:],
		contentType: "image/png",
		lastUpdate:  time.Now(),
	})

	settings := model.Settings{ImageProxyCacheTime: 3600, ImageProxySizeLimit: 1 << 20}
	ctx := context.WithValue(context.Background(), request.SettingsKey, settings)
	r := httptest.NewRequest(http.MethodGet, "/image-proxy?url="+url.QueryEscape(imageURL), nil).WithContext(ctx)

	for b.Loop() {
		w := httptest.NewRecorder()
		h.imageProxyHandler(w, r)
		if w.Code != http.StatusOK {
			b.Fatalf("unexpected status %d: %s", w.Code, strings.TrimSpace(w.Body.String()))
		}
	}
}
