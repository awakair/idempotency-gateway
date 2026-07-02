package idempotencyservice

import (
	"net/http"
	"net/http/httputil"
	"net/url"
)

func NewSingleHostReverseProxy(upstream *url.URL) proxy {
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	defaultDirector := proxy.Director
	proxy.Director = func(r *http.Request) {
		defaultDirector(r)
		r.Header.Del(headerIdempotencyKey)
	}
	return proxy
}
