package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Client struct{ HTTP *http.Client }

// A generation can take longer than an ordinary download, especially while
// Gemini retrieves a page. Reuse one connection pool per timeout policy.
type serviceTransport struct {
	*http.Transport
	gemini *http.Transport
}

func (t *serviceTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("x-goog-api-key") != "" {
		return t.gemini.RoundTrip(r)
	}
	return t.Transport.RoundTrip(r)
}

func (t *serviceTransport) CloseIdleConnections() {
	t.Transport.CloseIdleConnections()
	t.gemini.CloseIdleConnections()
}

var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this network"
	netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT shared address space
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1 documentation
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2 documentation
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3 documentation
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved and broadcast
	netip.MustParsePrefix("100::/64"),        // discard-only
	netip.MustParsePrefix("2001:2::/48"),     // benchmarking
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
	netip.MustParsePrefix("3fff::/20"),       // documentation
	netip.MustParsePrefix("fec0::/10"),       // deprecated site-local
}

func publicIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	for _, prefix := range nonPublicPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}
func New() *Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{MaxIdleConns: 32, MaxIdleConnsPerHost: 8, MaxConnsPerHost: 8, IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second, ForceAttemptHTTP2: true}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, errors.New("không phân giải được tên miền")
		}
		for _, ip := range ips {
			if !publicIP(ip.IP) {
				return nil, errors.New("chặn địa chỉ mạng nội bộ")
			}
		}
		for _, ip := range ips {
			conn, e := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
			if e == nil {
				return conn, nil
			}
		}
		return nil, errors.New("không kết nối được dịch vụ")
	}
	gemini := transport.Clone()
	gemini.ResponseHeaderTimeout = generationTimeout
	return &Client{&http.Client{Transport: &serviceTransport{transport, gemini}, Timeout: 20 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("quá nhiều chuyển hướng")
		}
		return ValidateURL(req.URL.String())
	}}}
}
func ValidateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("URL phải là HTTP(S) công khai")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && !publicIP(ip) {
		return errors.New("URL mạng nội bộ bị chặn")
	}
	return nil
}
func (c *Client) Get(ctx context.Context, u string, limit int64) ([]byte, string, error) {
	return c.Do(ctx, "GET", u, nil, nil, limit)
}
func (c *Client) Do(ctx context.Context, method, u string, body []byte, headers map[string]string, limit int64) ([]byte, string, error) {
	if err := ValidateURL(u); err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return nil, "", errors.New("yêu cầu HTTP không hợp lệ")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; UmaGPBot/2.0)")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	httpClient := c.HTTP
	if req.Header.Get("x-goog-api-key") != "" {
		// Gemini is reached only at its configured origin. Do not forward the
		// credential or the question to any redirect destination.
		if req.URL.Scheme != "https" || req.URL.Host != "generativelanguage.googleapis.com" {
			return nil, "", errors.New("địa chỉ Gemini không hợp lệ")
		}
		isolated := *httpClient
		isolated.Timeout = generationTimeout
		isolated.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		httpClient = &isolated
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", fmt.Errorf("không gọi được dịch vụ: %s", safeError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, "", &HTTPError{resp.StatusCode, resp.Header.Get("Retry-After")}
	}
	if limit < 0 {
		return nil, "", errors.New("phản hồi vượt giới hạn dung lượng")
	}
	n := limit + 1
	if n < 0 {
		// limit == math.MaxInt64 would overflow int64; read the whole body.
		n = math.MaxInt64
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, n))
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", errors.New("đọc phản hồi thất bại")
	}
	if int64(len(data)) > limit {
		return nil, "", errors.New("phản hồi vượt giới hạn dung lượng")
	}
	return data, resp.Header.Get("Content-Type"), nil
}
func safeError(err error) string {
	if errors.Is(err, context.Canceled) {
		return "đã hủy"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "hết thời gian chờ"
	}
	return "lỗi kết nối"
}

type HTTPError struct {
	Status     int
	RetryAfter string
}

func (e *HTTPError) Error() string { return fmt.Sprintf("HTTP %d", e.Status) }
func (e *HTTPError) Delay(attempt int) time.Duration {
	if n, err := strconv.Atoi(e.RetryAfter); err == nil && n > 0 {
		return min(time.Duration(n)*time.Second, 30*time.Second)
	}
	if t, err := http.ParseTime(e.RetryAfter); err == nil {
		return max(0, min(time.Until(t), 30*time.Second))
	}
	return time.Duration(attempt+1) * 1500 * time.Millisecond
}
func Wait(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
func IsImage(contentType string) bool {
	return strings.HasPrefix(strings.ToLower(contentType), "image/")
}
