package plugin

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mcxen/AGP/src/source"
)

const (
	maxHTMLBytes  = 8 << 20
	maxImageBytes = 48 << 20
	defaultUA     = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15"
)

// Client is a rate-limited, origin-allowlisted HTTP client used by MoeJS plugin sources.
type Client struct {
	origins       []string
	allowLoopback bool
	referer       string
	httpClient    *http.Client
	sem           chan struct{}
	interval      time.Duration
	retries       int

	rateMu sync.Mutex
	nextAt time.Time
}

// ClientOptions customizes plugin HTTP behavior (primarily for testing).
type ClientOptions struct {
	Origins       []string
	Referer       string
	AllowLoopback bool
	Interval      time.Duration
	Concurrency   int
	Retries       int
	HTTPClient    *http.Client
}

func NewClient(opts ClientOptions) *Client {
	conc := opts.Concurrency
	if conc <= 0 {
		conc = 2
	}
	retries := opts.Retries
	if retries <= 0 {
		retries = 3
	}
	c := &Client{
		origins:       opts.Origins,
		allowLoopback: opts.AllowLoopback,
		referer:       opts.Referer,
		sem:           make(chan struct{}, conc),
		interval:      opts.Interval,
		retries:       retries,
	}
	base := opts.HTTPClient
	if base == nil {
		base = &http.Client{Timeout: 15 * time.Second}
	}
	cloned := *base
	cloned.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return errors.New("重定向次数过多")
		}
		if !OriginAllowed(req.URL.String(), c.origins, c.allowLoopback) {
			return fmt.Errorf("重定向目标不在插件允许域名内: %s", req.URL.Hostname())
		}
		return nil
	}
	c.httpClient = &cloned
	return c
}

func (c *Client) acquire(ctx context.Context) error {
	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	if c.interval <= 0 {
		return nil
	}
	c.rateMu.Lock()
	now := time.Now()
	wait := time.Until(c.nextAt)
	if wait < 0 {
		wait = 0
	}
	c.nextAt = now.Add(wait + c.interval)
	c.rateMu.Unlock()
	if wait > 0 {
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			<-c.sem
			return ctx.Err()
		}
	}
	return nil
}

func (c *Client) release() { <-c.sem }

func shouldRetryStatus(code int) bool {
	switch code {
	case 408, 425, 429, 500, 502, 503, 504:
		return true
	}
	return false
}

func retryDelay(resp *http.Response, attempt int) time.Duration {
	if resp != nil {
		if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
			if secs, err := strconv.Atoi(ra); err == nil {
				return min(8*time.Second, max(200*time.Millisecond, time.Duration(secs)*time.Second))
			}
			if t, err := http.ParseTime(ra); err == nil {
				return min(8*time.Second, max(200*time.Millisecond, time.Until(t)))
			}
		}
	}
	d := 250 * time.Millisecond << attempt
	if d > 8*time.Second {
		d = 8 * time.Second
	}
	return d
}

// GetBytes fetches raw bytes from an allowlisted URL with rate limiting and retry.
func (c *Client) GetBytes(ctx context.Context, rawURL, accept string, limit int64) ([]byte, error) {
	if !OriginAllowed(rawURL, c.origins, c.allowLoopback) {
		return nil, fmt.Errorf("地址超出插件声明的网络权限: %s", rawURL)
	}
	var lastErr error
	for attempt := 0; attempt <= c.retries; attempt++ {
		if err := c.acquire(ctx); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			c.release()
			return nil, err
		}
		req.Header.Set("User-Agent", defaultUA)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if c.referer != "" {
			req.Header.Set("Referer", c.referer)
		}
		resp, err := c.httpClient.Do(req)
		c.release()
		if err != nil {
			lastErr = err
			if ctx.Err() != nil || attempt >= c.retries {
				return nil, err
			}
			if !sleepCtx(ctx, retryDelay(nil, attempt)) {
				return nil, ctx.Err()
			}
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			if shouldRetryStatus(resp.StatusCode) && attempt < c.retries {
				if !sleepCtx(ctx, retryDelay(resp, attempt)) {
					return nil, ctx.Err()
				}
				continue
			}
			return nil, lastErr
		}
		data, err := source.ReadLimit(resp.Body, limit)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		return data, nil
	}
	if lastErr == nil {
		lastErr = errors.New("请求失败")
	}
	return nil, lastErr
}

// GetHTML fetches UTF-8 HTML text from an allowlisted URL.
func (c *Client) GetHTML(ctx context.Context, rawURL string) (string, error) {
	data, err := c.GetBytes(ctx, rawURL, "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", maxHTMLBytes)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// mediaProxy serves allowlisted remote video URLs over localhost with Referer & Range forwarding
// so native video decoders (AVFoundation / FFmpeg / ExoPlayer) can stream referer-checked hosts cleanly.
type mediaProxy struct {
	server  *http.Server
	base    string
	client  *http.Client
	origins []string
	referer string
	loopOK  bool
	routes  sync.Map // route -> remoteURL, "url:"+remoteURL -> route
}

func newMediaProxy(origins []string, referer string, allowLoopback bool) (*mediaProxy, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &mediaProxy{
		base:    "http://" + ln.Addr().String(),
		origins: origins,
		referer: referer,
		loopOK:  allowLoopback,
		client: &http.Client{
			Timeout: 0, // streaming video may last minutes
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > 5 {
					return errors.New("too many redirects")
				}
				if !OriginAllowed(req.URL.String(), origins, allowLoopback) {
					return errors.New("disallowed redirect origin")
				}
				return nil
			},
		},
	}
	p.server = &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		Handler:           http.HandlerFunc(p.serveHTTP),
	}
	go func() { _ = p.server.Serve(ln) }()
	return p, nil
}

func (p *mediaProxy) URLFor(remoteURL string) string {
	if existing, ok := p.routes.Load("url:" + remoteURL); ok {
		return p.base + existing.(string)
	}
	ext := ".mp4"
	if u, err := url.Parse(remoteURL); err == nil {
		if e := path.Ext(u.Path); len(e) >= 2 && len(e) <= 6 {
			ext = e
		}
	}
	route := "/" + rand.Text() + ext
	actual, loaded := p.routes.LoadOrStore("url:"+remoteURL, route)
	if !loaded {
		p.routes.Store(route, remoteURL)
	}
	return p.base + actual.(string)
}

func (p *mediaProxy) Close() error {
	if p == nil || p.server == nil {
		return nil
	}
	return p.server.Close()
}

func (p *mediaProxy) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	val, ok := p.routes.Load(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	remoteURL := val.(string)
	if !OriginAllowed(remoteURL, p.origins, p.loopOK) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	upReq, err := http.NewRequestWithContext(r.Context(), r.Method, remoteURL, nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	upReq.Header.Set("User-Agent", defaultUA)
	if p.referer != "" {
		upReq.Header.Set("Referer", p.referer)
	}
	if rng := r.Header.Get("Range"); rng != "" {
		upReq.Header.Set("Range", rng)
	}
	resp, err := p.client.Do(upReq)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for _, hdr := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
		if v := resp.Header.Get(hdr); v != "" {
			w.Header().Set(hdr, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, resp.Body)
	}
}
