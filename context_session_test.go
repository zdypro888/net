package net

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"
)

type sessionTransport func(*http.Request) (*http.Response, error)

func (f sessionTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// 同一会话复用 Cookie，但不读取或修改共享客户端的账号 Cookie。
func TestHTTPSessionCookieIsolation(t *testing.T) {
	h := NewHTTP(nil)
	defer h.Dispose()
	original, _ := cookiejar.New(nil)
	u, _ := url.Parse("https://example.test")
	original.SetCookies(u, []*http.Cookie{{Name: "shared", Value: "private"}})
	h.ConfigureCookie(original)
	isolated, _ := cookiejar.New(nil)
	calls := 0
	ctx := ContextWithTransport(Context(context.Background(), h), sessionTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		want := ""
		if calls == 2 {
			want = "session=one"
		}
		if r.Header.Get("Cookie") != want {
			t.Fatalf("cookie=%q want=%q", r.Header.Get("Cookie"), want)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Set-Cookie": {"session=one; Path=/"}}, Body: io.NopCloser(strings.NewReader("ok")), Request: r}, nil
	}))
	ctx = ContextWithHTTPSession(ctx, isolated, func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse })
	for range 2 {
		r, e := Request(ctx, u.String(), nil, nil)
		if e != nil {
			t.Fatal(e)
		}
		r.Close()
	}
	if h.ClientSnapshot().Jar != original || len(original.Cookies(u)) != 1 || original.Cookies(u)[0].Name != "shared" {
		t.Fatal("shared cookie jar changed")
	}
}
func TestHTTPSessionRedirectPolicy(t *testing.T) {
	h := NewHTTP(nil)
	defer h.Dispose()
	calls := 0
	ctx := ContextWithTransport(Context(context.Background(), h), sessionTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://untrusted.test"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	}))
	ctx = ContextWithHTTPSession(ctx, nil, func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse })
	r, e := Request(ctx, "https://example.test", nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	if r.StatusCode != 302 || calls != 1 {
		t.Fatalf("status=%d requests=%d", r.StatusCode, calls)
	}
	if h.ClientSnapshot().CheckRedirect != nil {
		t.Fatal("shared redirect policy changed")
	}
}

// 单次请求保留已隔离的 Cookie 和 Content-Length，且不改变其他请求的跳转行为。
func TestSingleAttemptKeepsHTTPSessionAndStopsRedirect(t *testing.T) {
	h := NewHTTP(nil)
	defer h.Dispose()
	origin, _ := url.Parse("https://example.test")
	jar, _ := cookiejar.New(nil)
	jar.SetCookies(origin, []*http.Cookie{{Name: "session", Value: "fixture"}})
	calls := 0
	ctx := ContextWithTransport(Context(t.Context(), h), sessionTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Cookie") != "session=fixture" || r.ContentLength != 7 || r.Method != http.MethodPut {
			t.Fatal("single-attempt scope changed request credentials or framing")
		}
		if r.URL.Path == "/start" {
			return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": {"/next"}}, Body: http.NoBody, Request: r}, nil
		}
		return &http.Response{StatusCode: http.StatusNoContent, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
	}))
	ctx = ContextWithHTTPSession(ctx, jar, nil)
	request := func(scope context.Context) int {
		t.Helper()
		response, err := RequestMethod(scope, origin.String()+"/start", http.MethodPut, nil, strings.NewReader("fixture"))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Close()
		return response.StatusCode
	}
	if status := request(ContextWithSingleAttempt(ctx)); status != http.StatusTemporaryRedirect || calls != 1 {
		t.Fatalf("single-attempt request status=%d requests=%d", status, calls)
	}
	if status := request(ctx); status != http.StatusNoContent || calls != 3 {
		t.Fatalf("unscoped request status=%d requests=%d", status, calls)
	}
}

func TestSingleAttemptDoesNotRetryTransportErrors(t *testing.T) {
	h := NewHTTP(nil)
	defer h.Dispose()
	h.ConfigureAutoRetry(3)
	h.ConfigureRetryBackoff(func(int) time.Duration { return 0 })
	failure := errors.New("synthetic transport failure")
	calls := 0
	ctx := ContextWithTransport(Context(t.Context(), h), sessionTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, failure
	}))
	for _, test := range []struct {
		ctx       context.Context
		wantCalls int
	}{
		{ContextWithSingleAttempt(ctx), 1},
		{ctx, 3},
	} {
		calls = 0
		_, err := RequestMethod(test.ctx, "https://example.test", http.MethodPut, nil, strings.NewReader("fixture"))
		if !errors.Is(err, failure) || calls != test.wantCalls {
			t.Fatalf("requests=%d want=%d error=%v", calls, test.wantCalls, err)
		}
	}
}
