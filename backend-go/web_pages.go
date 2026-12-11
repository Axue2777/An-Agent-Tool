package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/html"
)

var blockedNetworks = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("fc00::/7"),
}

func publicWebURL(raw string) (*url.URL, error) {
	if len(raw) > 2000 {
		return nil, fmt.Errorf("网页地址过长")
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("只允许公开的 HTTP/HTTPS 网页")
	}
	if strings.EqualFold(u.Hostname(), "localhost") || strings.HasSuffix(strings.ToLower(u.Hostname()), ".localhost") {
		return nil, fmt.Errorf("不允许读取本机或内网地址")
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !isPublicIP(ip) {
		return nil, fmt.Errorf("不允许读取本机或内网地址")
	}
	return u, nil
}

func isPublicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, prefix := range blockedNetworks {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

// DNS 解析与实际连接绑定，避免先检查域名后被重定向到内网。
func publicWebClient() *http.Client {
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, candidate := range ips {
			ip, ok := netip.AddrFromSlice(candidate.IP)
			if ok && isPublicIP(ip) {
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
		}
		return nil, fmt.Errorf("网页解析到本机或内网地址")
	}
	return &http.Client{Transport: transport, Timeout: 12 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("网页跳转次数过多")
			}
			_, err := publicWebURL(req.URL.String())
			return err
		}}
}

func pageText(raw string) (string, string) {
	reader := html.NewTokenizer(strings.NewReader(raw))
	var content strings.Builder
	var title strings.Builder
	skip := 0
	inTitle := false
	for content.Len() < 40000 {
		token := reader.Next()
		if token == html.ErrorToken {
			break
		}
		valueToken := reader.Token()
		name := strings.ToLower(valueToken.Data)
		switch token {
		case html.StartTagToken:
			if name == "script" || name == "style" || name == "svg" || name == "noscript" {
				skip++
			}
			if name == "title" {
				inTitle = true
			}
			if name == "p" || name == "h1" || name == "h2" || name == "li" || name == "br" {
				content.WriteByte('\n')
			}
		case html.EndTagToken:
			if name == "script" || name == "style" || name == "svg" || name == "noscript" {
				if skip > 0 {
					skip--
				}
			}
			if name == "title" {
				inTitle = false
			}
		case html.TextToken:
			if skip > 0 {
				continue
			}
			value := html.UnescapeString(valueToken.Data)
			if inTitle {
				title.WriteString(value)
			} else {
				content.WriteString(value)
				content.WriteByte(' ')
			}
		}
	}
	trim := func(value string) string { return strings.Join(strings.Fields(value), " ") }
	runes := []rune(trim(content.String()))
	if len(runes) > 12000 {
		runes = runes[:12000]
	}
	return trim(title.String()), string(runes)
}

func fetchWebPage(ctx context.Context, rawURL string) map[string]any {
	u, err := publicWebURL(strings.TrimSpace(rawURL))
	if err != nil {
		return toolError(err.Error())
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return toolError("网页请求无效")
	}
	req.Header.Set("User-Agent", "AgentWorkspace/0.1.5")
	resp, err := publicWebClient().Do(req)
	if err != nil {
		return toolError("网页连接失败或地址不允许")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return toolError(fmt.Sprintf("网页返回 HTTP %d", resp.StatusCode))
	}
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "text/html") && !strings.Contains(contentType, "text/plain") && !strings.Contains(contentType, "application/xhtml+xml") {
		return toolError("网页不是可读取的文字内容")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512001))
	if err != nil || len(raw) > 512000 {
		return toolError("网页内容超过 512 KB")
	}
	title, text := pageText(string(raw))
	if strings.Contains(contentType, "text/plain") {
		runes := []rune(strings.TrimSpace(string(raw)))
		if len(runes) > 12000 {
			runes = runes[:12000]
		}
		text = string(runes)
	}
	return map[string]any{"url": resp.Request.URL.String(), "title": title, "content": text,
		"truncated": len([]rune(text)) >= 12000}
}
