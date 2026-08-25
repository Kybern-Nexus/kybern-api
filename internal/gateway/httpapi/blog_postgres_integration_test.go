package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/content"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestContentBlogHTTPAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	db := testDatabase.OpenPool(t)
	service, err := content.NewPostgreSQLBlogService(db, contentHTTPAuthorizer{})
	if err != nil {
		t.Fatalf("Content blog service: %v", err)
	}
	actor := "d1000000-0000-4000-8000-000000000001"
	middleware := newTestSessionMiddleware(t, &bytes.Buffer{}, &sessionVerifierStub{principal: gatewayauth.Principal{UserID: actor, SessionID: sessionMiddlewareSessionID}})
	api, err := NewBlogAPI(slog.Default(), middleware, service)
	if err != nil {
		t.Fatalf("NewBlogAPI() error=%v", err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatalf("Register() error=%v", err)
	}
	cookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}
	visitor := blogHTTPVisitor(0x41)

	unauthenticated := serveBlogRequest(mux, http.MethodPost, "/v1/admin/content/blog/posts", `{"slug":"secure-go","title":"Secure Go"}`, nil, "", "")
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated post create=%d %s", unauthenticated.Code, unauthenticated.Body.String())
	}
	created := serveBlogRequest(mux, http.MethodPost, "/v1/admin/content/blog/posts", `{"slug":"secure-go","title":"Secure Go"}`, cookie, testCSRFSecret, "")
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), `"status":"draft"`) {
		t.Fatalf("create post=%d %s", created.Code, created.Body.String())
	}
	postID := contentResponseString(t, created.Body.Bytes(), "data", "id")
	draftMetrics := serveBlogRequest(mux, http.MethodGet, "/v1/content/blog/posts/secure-go/metrics", "", nil, "", visitor)
	if draftMetrics.Code != http.StatusNotFound {
		t.Fatalf("draft metrics=%d %s", draftMetrics.Code, draftMetrics.Body.String())
	}
	published := serveBlogRequest(mux, http.MethodPost, "/v1/admin/content/blog/posts/"+postID+"/publish", `{"expectedVersion":1}`, cookie, testCSRFSecret, "")
	if published.Code != http.StatusOK || !strings.Contains(published.Body.String(), `"status":"published"`) {
		t.Fatalf("publish post=%d %s", published.Code, published.Body.String())
	}
	for attempt := 0; attempt < 2; attempt++ {
		view := serveBlogRequest(mux, http.MethodPost, "/v1/content/blog/posts/secure-go/views", "", nil, "", visitor)
		if view.Code != http.StatusOK || !strings.Contains(view.Body.String(), `"views":1`) {
			t.Fatalf("view %d=%d %s", attempt, view.Code, view.Body.String())
		}
		like := serveBlogRequest(mux, http.MethodPut, "/v1/content/blog/posts/secure-go/like", "", nil, "", visitor)
		if like.Code != http.StatusOK || !strings.Contains(like.Body.String(), `"likes":1`) || !strings.Contains(like.Body.String(), `"liked":true`) {
			t.Fatalf("like %d=%d %s", attempt, like.Code, like.Body.String())
		}
	}

	comment := serveBlogRequest(mux, http.MethodPost, "/v1/content/blog/posts/secure-go/comments", `{"parentId":null,"displayName":"A Reader","body":"This clarified the security model."}`, nil, "", visitor)
	if comment.Code != http.StatusCreated || !strings.Contains(comment.Body.String(), `"status":"pending"`) {
		t.Fatalf("guest comment=%d %s", comment.Code, comment.Body.String())
	}
	commentID := contentResponseString(t, comment.Body.Bytes(), "data", "id")
	publicPending := serveBlogRequest(mux, http.MethodGet, "/v1/content/blog/posts/secure-go/comments?limit=20&offset=0", "", nil, "", visitor)
	if publicPending.Code != http.StatusOK || !strings.Contains(publicPending.Body.String(), `"total":0`) {
		t.Fatalf("public pending comments=%d %s", publicPending.Code, publicPending.Body.String())
	}
	approved := serveBlogRequest(mux, http.MethodPost, "/v1/admin/content/blog/comments/"+commentID+"/moderation", `{"expectedVersion":1,"decision":"approve","reason":""}`, cookie, testCSRFSecret, "")
	if approved.Code != http.StatusOK || !strings.Contains(approved.Body.String(), `"status":"approved"`) {
		t.Fatalf("approve comment=%d %s", approved.Code, approved.Body.String())
	}
	publicApproved := serveBlogRequest(mux, http.MethodGet, "/v1/content/blog/posts/secure-go/comments?limit=20&offset=0", "", nil, "", visitor)
	publicBody := publicApproved.Body.String()
	if publicApproved.Code != http.StatusOK || !strings.Contains(publicBody, "clarified the security model") || strings.Contains(publicBody, "authorUserId") || strings.Contains(publicBody, "visitorDigest") || strings.Contains(publicBody, `"status"`) {
		t.Fatalf("public approved comments=%d %s", publicApproved.Code, publicBody)
	}
	edited := serveBlogRequest(mux, http.MethodPut, "/v1/content/blog/comments/"+commentID, `{"expectedVersion":2,"body":"This edited text is awaiting review."}`, nil, "", visitor)
	if edited.Code != http.StatusOK || !strings.Contains(edited.Body.String(), `"status":"pending"`) {
		t.Fatalf("edit comment=%d %s", edited.Code, edited.Body.String())
	}
	publicDuringReview := serveBlogRequest(mux, http.MethodGet, "/v1/content/blog/posts/secure-go/comments?limit=20&offset=0", "", nil, "", visitor)
	if !strings.Contains(publicDuringReview.Body.String(), "clarified the security model") || strings.Contains(publicDuringReview.Body.String(), "awaiting review") {
		t.Fatalf("public comment during review=%d %s", publicDuringReview.Code, publicDuringReview.Body.String())
	}
	authenticatedComment := serveBlogRequest(mux, http.MethodPost, "/v1/content/blog/posts/secure-go/comments", `{"parentId":null,"displayName":"Signed In","body":"Authenticated author without visitor token."}`, cookie, testCSRFSecret, "")
	if authenticatedComment.Code != http.StatusCreated {
		t.Fatalf("authenticated comment=%d %s", authenticatedComment.Code, authenticatedComment.Body.String())
	}
	malformedCookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: "malformed"}
	malformed := serveBlogRequest(mux, http.MethodPost, "/v1/content/blog/posts/secure-go/comments", `{"parentId":null,"displayName":"Bad","body":"Must not downgrade."}`, malformedCookie, "", visitor)
	if malformed.Code != http.StatusUnauthorized || malformed.Header().Get("Set-Cookie") == "" {
		t.Fatalf("malformed optional session=%d %s", malformed.Code, malformed.Body.String())
	}
	stats := serveBlogRequest(mux, http.MethodGet, "/v1/admin/content/blog/stats?limit=20&offset=0", "", cookie, "", "")
	if stats.Code != http.StatusOK || !strings.Contains(stats.Body.String(), `"views":1`) || !strings.Contains(stats.Body.String(), `"likes":1`) || !strings.Contains(stats.Body.String(), `"pendingComments":2`) {
		t.Fatalf("stats=%d %s", stats.Code, stats.Body.String())
	}

	var before, after int
	if err := db.QueryRow(context.Background(), `SELECT COUNT(*) FROM content.blog_posts`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	missing := serveBlogRequest(mux, http.MethodPost, "/v1/content/blog/posts/not-registered/views", "", nil, "", visitor)
	if err := db.QueryRow(context.Background(), `SELECT COUNT(*) FROM content.blog_posts`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if missing.Code != http.StatusNotFound || before != after {
		t.Fatalf("arbitrary slug status=%d post count=%d/%d body=%s", missing.Code, before, after, missing.Body.String())
	}
}

func serveBlogRequest(handler http.Handler, method, path, body string, cookie *http.Cookie, csrf, visitor string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	if csrf != "" {
		request.Header.Set("Origin", "http://localhost:3000")
		request.Header.Set(CSRFHeaderName, csrf)
	}
	if visitor != "" {
		request.Header.Set(blogVisitorHeader, visitor)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func blogHTTPVisitor(value byte) string {
	raw := make([]byte, 32)
	for index := range raw {
		raw[index] = value
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}
