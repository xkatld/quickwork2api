package netproxy

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const ProbeTargetURL = "https://oidc.us-east-1.amazonaws.com"

type ParsedProxy struct {
	NormalizedURL string
	Protocol      string
	HostPort      string
	Host          string
	Port          string
	Username      string
	Password      string
	HasAuth       bool
	URL           *url.URL
}

func ParseProxyURL(raw string) (*ParsedProxy, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("proxy url is empty")
	}
	if !strings.Contains(s, "://") {
		s = normalizeSchemelessProxy(s)
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil, errors.New("invalid proxy url")
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	switch scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("unsupported proxy protocol %q", u.Scheme)
	}
	host := strings.TrimSpace(u.Hostname())
	portStr := strings.TrimSpace(u.Port())
	if host == "" || portStr == "" {
		return nil, errors.New("proxy url must include host and port")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid proxy port %q", portStr)
	}
	hostPort := net.JoinHostPort(host, strconv.Itoa(port))
	cleanU := &url.URL{
		Scheme: scheme,
		Host:   hostPort,
	}
	var user, pass string
	var hasAuth bool
	if u.User != nil {
		user = u.User.Username()
		p, ok := u.User.Password()
		if ok {
			pass = p
		}
		if user != "" || ok {
			hasAuth = true
			cleanU.User = url.UserPassword(user, pass)
		}
	}
	return &ParsedProxy{
		NormalizedURL: cleanU.String(),
		Protocol:      scheme,
		HostPort:      hostPort,
		Host:          host,
		Port:          strconv.Itoa(port),
		Username:      user,
		Password:      pass,
		HasAuth:       hasAuth,
		URL:           cleanU,
	}, nil
}

func normalizeSchemelessProxy(s string) string {
	if !strings.Contains(s, "@") {
		if strings.HasPrefix(s, "[") {
			if idx := strings.Index(s, "]:"); idx != -1 {
				rest := strings.SplitN(s[idx+2:], ":", 3)
				if len(rest) == 3 && isValidPort(rest[0]) {
					u := &url.URL{
						Scheme: "http",
						User:   url.UserPassword(rest[1], rest[2]),
						Host:   s[:idx+1] + ":" + rest[0],
					}
					return u.String()
				}
			}
		} else {
			parts := strings.SplitN(s, ":", 4)
			if len(parts) == 4 && parts[0] != "" && isValidPort(parts[1]) {
				u := &url.URL{
					Scheme: "http",
					User:   url.UserPassword(parts[2], parts[3]),
					Host:   net.JoinHostPort(parts[0], parts[1]),
				}
				return u.String()
			}
		}
	}
	return "http://" + s
}

func isValidPort(s string) bool {
	p, err := strconv.Atoi(strings.TrimSpace(s))
	return err == nil && p >= 1 && p <= 65535
}

func MaskProxyURL(raw string) string {
	p, err := ParseProxyURL(raw)
	if err != nil {
		return ""
	}
	if p.HasAuth {
		return fmt.Sprintf("%s://***:***@%s", p.Protocol, p.HostPort)
	}
	return fmt.Sprintf("%s://%s", p.Protocol, p.HostPort)
}

type Pool struct {
	mu         sync.Mutex
	transports map[string]*http.Transport
}

func NewPool() *Pool {
	return &Pool{
		transports: make(map[string]*http.Transport),
	}
}

var DefaultPool = NewPool()

func Transport(proxyURL string) (*http.Transport, error) {
	return DefaultPool.Transport(proxyURL)
}

func HTTPClient(proxyURL string, timeout time.Duration) (*http.Client, error) {
	return DefaultPool.HTTPClient(proxyURL, timeout)
}

func WebSocketDialer(proxyURL string, handshakeTimeout time.Duration) (*websocket.Dialer, error) {
	return DefaultPool.WebSocketDialer(proxyURL, handshakeTimeout)
}

func (p *Pool) Transport(proxyURL string) (*http.Transport, error) {
	raw := strings.TrimSpace(proxyURL)
	if raw == "" {
		p.mu.Lock()
		defer p.mu.Unlock()
		if tr, ok := p.transports[""]; ok {
			return tr, nil
		}
		tr := &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			MaxIdleConns:          100,
			MaxIdleConnsPerHost:   20,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
			ForceAttemptHTTP2:     true,
		}
		p.transports[""] = tr
		return tr, nil
	}

	parsed, err := ParseProxyURL(raw)
	if err != nil {
		return nil, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if tr, ok := p.transports[parsed.NormalizedURL]; ok {
		return tr, nil
	}

	tr := &http.Transport{
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   20,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	switch parsed.Protocol {
	case "http", "https":
		tr.Proxy = http.ProxyURL(parsed.URL)
	case "socks5", "socks5h":
		tr.Proxy = nil
		tr.DialContext = newSOCKS5Dialer(parsed)
	default:
		return nil, fmt.Errorf("unsupported proxy protocol %q", parsed.Protocol)
	}
	p.transports[parsed.NormalizedURL] = tr
	return tr, nil
}

func (p *Pool) HTTPClient(proxyURL string, timeout time.Duration) (*http.Client, error) {
	tr, err := p.Transport(proxyURL)
	if err != nil {
		return nil, err
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}, nil
}

func (p *Pool) WebSocketDialer(proxyURL string, handshakeTimeout time.Duration) (*websocket.Dialer, error) {
	if handshakeTimeout <= 0 {
		handshakeTimeout = 20 * time.Second
	}
	raw := strings.TrimSpace(proxyURL)
	if raw == "" {
		d := *websocket.DefaultDialer
		d.HandshakeTimeout = handshakeTimeout
		return &d, nil
	}
	parsed, err := ParseProxyURL(raw)
	if err != nil {
		return nil, err
	}
	d := &websocket.Dialer{
		HandshakeTimeout: handshakeTimeout,
	}
	switch parsed.Protocol {
	case "http", "https":
		d.Proxy = http.ProxyURL(parsed.URL)
	case "socks5", "socks5h":
		d.Proxy = nil
		d.NetDialContext = newSOCKS5Dialer(parsed)
	default:
		return nil, fmt.Errorf("unsupported proxy protocol %q", parsed.Protocol)
	}
	return d, nil
}

func ProbeProxy(ctx context.Context, proxyURL string) (int64, error) {
	return ProbeProxyTarget(ctx, proxyURL, ProbeTargetURL)
}

func ProbeProxyTarget(ctx context.Context, proxyURL, targetURL string) (int64, error) {
	if strings.TrimSpace(proxyURL) == "" {
		return 0, errors.New("proxy url is empty")
	}
	client, err := HTTPClient(proxyURL, 10*time.Second)
	if err != nil {
		return 0, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodHead, targetURL, nil)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	ms := time.Since(start).Milliseconds()
	if ms <= 0 {
		ms = 1
	}
	return ms, nil
}

func newSOCKS5Dialer(parsed *ParsedProxy) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if !strings.HasPrefix(network, "tcp") {
			return nil, fmt.Errorf("socks5 unsupported network %q", network)
		}
		targetHost, targetPortStr, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("invalid target address %q: %w", addr, err)
		}
		portNum, err := strconv.Atoi(targetPortStr)
		if err != nil || portNum < 1 || portNum > 65535 {
			return nil, fmt.Errorf("invalid target port %q", targetPortStr)
		}

		dialer := &net.Dialer{Timeout: 15 * time.Second}
		conn, err := dialer.DialContext(ctx, "tcp", parsed.HostPort)
		if err != nil {
			return nil, fmt.Errorf("dial socks5 proxy %s: %w", parsed.HostPort, err)
		}

		stop := context.AfterFunc(ctx, func() {
			_ = conn.Close()
		})
		if deadline, ok := ctx.Deadline(); ok {
			_ = conn.SetDeadline(deadline)
		} else {
			_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
		}

		if err := socks5Handshake(ctx, conn, parsed, targetHost, uint16(portNum)); err != nil {
			stop()
			_ = conn.Close()
			return nil, err
		}

		stop()
		_ = conn.SetDeadline(time.Time{})
		return conn, nil
	}
}

func socks5Handshake(ctx context.Context, conn net.Conn, parsed *ParsedProxy, targetHost string, targetPort uint16) error {
	methods := []byte{0x05, 0x01, 0x00}
	if parsed.HasAuth {
		methods = []byte{0x05, 0x02, 0x00, 0x02}
	}
	if _, err := conn.Write(methods); err != nil {
		return fmt.Errorf("socks5 greeting write: %w", err)
	}
	var methodResp [2]byte
	if _, err := io.ReadFull(conn, methodResp[:]); err != nil {
		return fmt.Errorf("socks5 greeting read: %w", err)
	}
	if methodResp[0] != 0x05 {
		return fmt.Errorf("socks5 unexpected version %d", methodResp[0])
	}
	switch methodResp[1] {
	case 0x00:
	case 0x02:
		if !parsed.HasAuth {
			return errors.New("socks5 proxy requires authentication")
		}
		if err := socks5AuthPassword(conn, parsed.Username, parsed.Password); err != nil {
			return err
		}
	case 0xff:
		return errors.New("socks5 proxy rejected all authentication methods")
	default:
		return fmt.Errorf("socks5 unsupported auth method %d", methodResp[1])
	}

	req := make([]byte, 0, 262)
	req = append(req, 0x05, 0x01, 0x00)

	ip := net.ParseIP(targetHost)
	if ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, 0x01)
			req = append(req, ip4...)
		} else if ip6 := ip.To16(); ip6 != nil {
			req = append(req, 0x04)
			req = append(req, ip6...)
		} else {
			return fmt.Errorf("socks5 invalid ip %q", targetHost)
		}
	} else {
		if len(targetHost) > 255 {
			return errors.New("socks5 target hostname too long")
		}
		req = append(req, 0x03, byte(len(targetHost)))
		req = append(req, targetHost...)
	}

	var portBuf [2]byte
	binary.BigEndian.PutUint16(portBuf[:], targetPort)
	req = append(req, portBuf[:]...)

	if _, err := conn.Write(req); err != nil {
		return fmt.Errorf("socks5 connect write: %w", err)
	}

	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return fmt.Errorf("socks5 connect read: %w", err)
	}
	if hdr[0] != 0x05 {
		return fmt.Errorf("socks5 connect unexpected version %d", hdr[0])
	}
	if hdr[1] != 0x00 {
		return fmt.Errorf("socks5 connect failed with code %d", hdr[1])
	}

	var addrLen int
	switch hdr[3] {
	case 0x01:
		addrLen = 4
	case 0x04:
		addrLen = 16
	case 0x03:
		var lb [1]byte
		if _, err := io.ReadFull(conn, lb[:]); err != nil {
			return fmt.Errorf("socks5 bind domain len: %w", err)
		}
		addrLen = int(lb[0])
	default:
		return fmt.Errorf("socks5 unknown bind address type %d", hdr[3])
	}
	discard := make([]byte, addrLen+2)
	if _, err := io.ReadFull(conn, discard); err != nil {
		return fmt.Errorf("socks5 bind address read: %w", err)
	}
	return nil
}

func socks5AuthPassword(conn net.Conn, user, pass string) error {
	if len(user) > 255 || len(pass) > 255 {
		return errors.New("socks5 credentials exceed 255 bytes")
	}
	buf := make([]byte, 0, 3+len(user)+len(pass))
	buf = append(buf, 0x01, byte(len(user)))
	buf = append(buf, user...)
	buf = append(buf, byte(len(pass)))
	buf = append(buf, pass...)
	if _, err := conn.Write(buf); err != nil {
		return fmt.Errorf("socks5 auth write: %w", err)
	}
	var resp [2]byte
	if _, err := io.ReadFull(conn, resp[:]); err != nil {
		return fmt.Errorf("socks5 auth read: %w", err)
	}
	if resp[1] != 0x00 {
		return errors.New("socks5 authentication failed")
	}
	return nil
}
