package net

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"time"
)

type ContextKey int

const (
	ContextHTTPKey ContextKey = iota
)

var ErrHTTPNotInContext = errors.New("http not in context")

type requestTransportKey struct{}

type httpSessionKey struct{}
type singleAttemptKey struct{}
type httpSession struct {
	jar      http.CookieJar
	redirect func(*http.Request, []*http.Request) error
}

// ContextWithHTTPSession 为本次协议交互隔离 Cookie 和重定向策略，保留既有代理、TLS 和观察器。
// 不修改共享客户端；同一 ctx 派生的多轮请求复用传入的会话容器。
func ContextWithHTTPSession(ctx context.Context, jar http.CookieJar, redirect func(*http.Request, []*http.Request) error) context.Context {
	return context.WithValue(ctx, httpSessionKey{}, httpSession{jar: jar, redirect: redirect})
}

// ContextWithSingleAttempt 为不可重放的请求禁用库层重试和重定向，保留原 Cookie 会话及传输出口。
func ContextWithSingleAttempt(ctx context.Context) context.Context {
	return context.WithValue(ctx, singleAttemptKey{}, struct{}{})
}

// ContextWithTransport 为当前请求链指定传输出口，不修改共享 HTTP 客户端。
// 多个调用方可在同一连接池上并发选择不同出口；认证、重定向和响应处理仍由 HTTP 负责。
func ContextWithTransport(ctx context.Context, transport http.RoundTripper) context.Context {
	return context.WithValue(ctx, requestTransportKey{}, transport)
}

func Context(ctx context.Context, h *HTTP) context.Context {
	return context.WithValue(ctx, ContextHTTPKey, h)
}

func FromContext(ctx context.Context) *HTTP {
	if hi := ctx.Value(ContextHTTPKey); hi != nil {
		h, _ := hi.(*HTTP)
		return h
	}
	return nil
}

func SetProxy(ctx context.Context, proxy func(*http.Request) (*url.URL, error), storeCache bool) error {
	if h := FromContext(ctx); h != nil {
		return h.ConfigureProxy(proxy, storeCache)
	}
	return ErrHTTPNotInContext
}

func SetProxyDial(ctx context.Context, dialContext func(ctx context.Context, network, addr string) (net.Conn, error), storeCache bool) error {
	if h := FromContext(ctx); h != nil {
		return h.ConfigureProxyDial(dialContext, storeCache)
	}
	return ErrHTTPNotInContext
}

func SetCookie(ctx context.Context, c http.CookieJar) error {
	if h := FromContext(ctx); h != nil {
		h.ConfigureCookie(c)
		return nil
	}
	return ErrHTTPNotInContext
}

func GetCookie(ctx context.Context) http.CookieJar {
	if h := FromContext(ctx); h != nil {
		h.mu.RLock()
		defer h.mu.RUnlock()
		return h.client.Jar
	}
	return nil
}

func SetTimeout(ctx context.Context, timeout time.Duration) error {
	if h := FromContext(ctx); h != nil {
		h.ConfigureTimeout(timeout)
		return nil
	}
	return ErrHTTPNotInContext
}

func SetRedirect(ctx context.Context, r func(req *http.Request, via []*http.Request) error) error {
	if h := FromContext(ctx); h != nil {
		h.ConfigureRedirect(r)
		return nil
	}
	return ErrHTTPNotInContext
}
