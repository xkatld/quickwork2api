package netproxy

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseAndMaskProxyURL(t *testing.T) {
	cases := []struct {
		in       string
		wantNorm string
		wantMask string
		wantAuth bool
		wantErr  bool
	}{
		{
			in:       "http://user:pass@127.0.0.1:8080",
			wantNorm: "http://user:pass@127.0.0.1:8080",
			wantMask: "http://***:***@127.0.0.1:8080",
			wantAuth: true,
		},
		{
			in:       "https://10.0.0.1:8443",
			wantNorm: "https://10.0.0.1:8443",
			wantMask: "https://10.0.0.1:8443",
			wantAuth: false,
		},
		{
			in:       "socks5://u1:p1@127.0.0.1:1080",
			wantNorm: "socks5://u1:p1@127.0.0.1:1080",
			wantMask: "socks5://***:***@127.0.0.1:1080",
			wantAuth: true,
		},
		{
			in:       "socks5h://127.0.0.1:1081",
			wantNorm: "socks5h://127.0.0.1:1081",
			wantMask: "socks5h://127.0.0.1:1081",
			wantAuth: false,
		},
		{
			in:       "user:pass@192.168.1.2:3128",
			wantNorm: "http://user:pass@192.168.1.2:3128",
			wantMask: "http://***:***@192.168.1.2:3128",
			wantAuth: true,
		},
		{
			in:       "192.168.1.3:3128:u2:p2",
			wantNorm: "http://u2:p2@192.168.1.3:3128",
			wantMask: "http://***:***@192.168.1.3:3128",
			wantAuth: true,
		},
		{
			in:       "192.168.1.4:8888",
			wantNorm: "http://192.168.1.4:8888",
			wantMask: "http://192.168.1.4:8888",
			wantAuth: false,
		},
		{
			in:      "ftp://127.0.0.1:21",
			wantErr: true,
		},
		{
			in:      "http://127.0.0.1:99999",
			wantErr: true,
		},
		{
			in:      "",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		p, err := ParseProxyURL(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("expected error for %q, got %+v", tc.in, p)
			}
			continue
		}
		if err != nil {
			t.Fatalf("unexpected error for %q: %v", tc.in, err)
		}
		if p.NormalizedURL != tc.wantNorm {
			t.Fatalf("norm mismatch for %q: got %q want %q", tc.in, p.NormalizedURL, tc.wantNorm)
		}
		if p.HasAuth != tc.wantAuth {
			t.Fatalf("auth mismatch for %q: got %v want %v", tc.in, p.HasAuth, tc.wantAuth)
		}
		if got := MaskProxyURL(tc.in); got != tc.wantMask {
			t.Fatalf("mask mismatch for %q: got %q want %q", tc.in, got, tc.wantMask)
		}
	}
}

func TestPoolReuseAndStrictIsolation(t *testing.T) {
	pool := NewPool()
	tr1, err := pool.Transport("127.0.0.1:8080")
	if err != nil {
		t.Fatalf("Transport failed: %v", err)
	}
	tr2, err := pool.Transport("http://127.0.0.1:8080")
	if err != nil {
		t.Fatalf("Transport failed: %v", err)
	}
	if tr1 != tr2 {
		t.Fatal("expected normalized proxy URL to reuse same transport")
	}

	t.Setenv("HTTP_PROXY", "http://127.0.0.1:59999")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:59999")
	req, _ := http.NewRequest(http.MethodGet, "http://example.com", nil)
	proxyURL, err := tr1.Proxy(req)
	if err != nil {
		t.Fatalf("Proxy func failed: %v", err)
	}
	if proxyURL == nil || proxyURL.Host != "127.0.0.1:8080" {
		t.Fatalf("expected explicit proxy 127.0.0.1:8080, got %v", proxyURL)
	}

	trSocks, err := pool.Transport("socks5h://u:p@127.0.0.1:1080")
	if err != nil {
		t.Fatalf("socks5h Transport failed: %v", err)
	}
	if trSocks.Proxy != nil {
		t.Fatal("expected socks5h transport Proxy to be nil to prevent env proxy fallback")
	}
	if trSocks.DialContext == nil {
		t.Fatal("expected socks5h transport DialContext to be configured")
	}
}

func TestSOCKS5AuthAndConnectAndProbe(t *testing.T) {
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer targetSrv.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	errCh := make(chan error, 4)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go handleMockSOCKS5(c, "alice", "secret", errCh)
		}
	}()

	proxyAddr := ln.Addr().String()
	ms, err := ProbeProxyTarget(context.Background(), "socks5h://alice:secret@"+proxyAddr, targetSrv.URL)
	if err != nil {
		t.Fatalf("ProbeProxyTarget failed: %v", err)
	}
	if ms <= 0 {
		t.Fatalf("expected positive latency ms, got %d", ms)
	}
	select {
	case e := <-errCh:
		if e != nil {
			t.Fatalf("mock socks5 error: %v", e)
		}
	default:
	}

	if _, err := ProbeProxyTarget(context.Background(), "socks5h://alice:wrong@"+proxyAddr, targetSrv.URL); err == nil {
		t.Fatal("expected auth failure for wrong password")
	}
}

func handleMockSOCKS5(c net.Conn, wantUser, wantPass string, errCh chan<- error) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))

	var hdr [2]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil {
		return
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}
	_, _ = c.Write([]byte{0x05, 0x02})

	var authHdr [2]byte
	if _, err := io.ReadFull(c, authHdr[:]); err != nil {
		return
	}
	uBuf := make([]byte, authHdr[1])
	if _, err := io.ReadFull(c, uBuf); err != nil {
		return
	}
	var pLen [1]byte
	if _, err := io.ReadFull(c, pLen[:]); err != nil {
		return
	}
	pBuf := make([]byte, pLen[0])
	if _, err := io.ReadFull(c, pBuf); err != nil {
		return
	}
	if string(uBuf) != wantUser || string(pBuf) != wantPass {
		_, _ = c.Write([]byte{0x01, 0x01})
		return
	}
	_, _ = c.Write([]byte{0x01, 0x00})

	var reqHdr [4]byte
	if _, err := io.ReadFull(c, reqHdr[:]); err != nil {
		errCh <- err
		return
	}
	var host string
	switch reqHdr[3] {
	case 0x01:
		var ip [4]byte
		if _, err := io.ReadFull(c, ip[:]); err != nil {
			return
		}
		host = net.IP(ip[:]).String()
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return
		}
		d := make([]byte, l[0])
		if _, err := io.ReadFull(c, d); err != nil {
			return
		}
		host = string(d)
	case 0x04:
		var ip [16]byte
		if _, err := io.ReadFull(c, ip[:]); err != nil {
			return
		}
		host = net.IP(ip[:]).String()
	}
	var portBuf [2]byte
	if _, err := io.ReadFull(c, portBuf[:]); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(portBuf[:])
	target, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))), 3*time.Second)
	if err != nil {
		_, _ = c.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer target.Close()
	_, _ = c.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
	_ = c.SetDeadline(time.Time{})

	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(target, c)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(c, target)
		done <- struct{}{}
	}()
	<-done
	_ = strings.TrimSpace("")
}

func TestSOCKS5RemoteDomainFrameForBothSchemes(t *testing.T) {
	for _, scheme := range []string{"socks5", "socks5h"} {
		t.Run(scheme, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()

			type frameResult struct {
				atyp byte
				host string
				port uint16
				err  error
			}
			resCh := make(chan frameResult, 1)
			go func() {
				c, err := ln.Accept()
				if err != nil {
					resCh <- frameResult{err: err}
					return
				}
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))

				var hdr [2]byte
				if _, err := io.ReadFull(c, hdr[:]); err != nil {
					resCh <- frameResult{err: err}
					return
				}
				methods := make([]byte, hdr[1])
				if _, err := io.ReadFull(c, methods); err != nil {
					resCh <- frameResult{err: err}
					return
				}
				_, _ = c.Write([]byte{0x05, 0x00})

				var reqHdr [4]byte
				if _, err := io.ReadFull(c, reqHdr[:]); err != nil {
					resCh <- frameResult{err: err}
					return
				}
				var host string
				switch reqHdr[3] {
				case 0x01:
					var ip [4]byte
					_, _ = io.ReadFull(c, ip[:])
					host = net.IP(ip[:]).String()
				case 0x03:
					var l [1]byte
					if _, err := io.ReadFull(c, l[:]); err != nil {
						resCh <- frameResult{err: err}
						return
					}
					d := make([]byte, l[0])
					if _, err := io.ReadFull(c, d); err != nil {
						resCh <- frameResult{err: err}
						return
					}
					host = string(d)
				case 0x04:
					var ip [16]byte
					_, _ = io.ReadFull(c, ip[:])
					host = net.IP(ip[:]).String()
				}
				var portBuf [2]byte
				if _, err := io.ReadFull(c, portBuf[:]); err != nil {
					resCh <- frameResult{err: err}
					return
				}
				port := binary.BigEndian.Uint16(portBuf[:])
				_, _ = c.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
				resCh <- frameResult{atyp: reqHdr[3], host: host, port: port}
			}()

			parsed, err := ParseProxyURL(scheme + "://" + ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			dial := newSOCKS5Dialer(parsed)
			conn, err := dial(context.Background(), "tcp", "nonexistent.invalid:8443")
			if err != nil {
				t.Fatalf("dial failed: %v", err)
			}
			_ = conn.Close()

			res := <-resCh
			if res.err != nil {
				t.Fatalf("mock socks5 error: %v", res.err)
			}
			if res.atyp != 0x03 {
				t.Fatalf("expected ATYP 0x03 domain frame for %s, got 0x%02x", scheme, res.atyp)
			}
			if res.host != "nonexistent.invalid" || res.port != 8443 {
				t.Fatalf("unexpected target frame: host=%q port=%d", res.host, res.port)
			}
		})
	}
}
