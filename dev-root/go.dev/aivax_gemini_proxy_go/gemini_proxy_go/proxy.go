package main

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"

	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Proxy struct {
	CA         *CertificateAuthority
	Engine     *EngineClient
	Upstream   *url.URL
	Transport  *http.Transport
	FailClosed bool
}

var geminiHosts = map[string]bool{
	"gemini.google.com": true, "bard.google.com": true,
	"geminiweb-pa.clients6.google.com": true, "push.clients6.google.com": true,
}

func isGemini(host, path string) bool {
	host = strings.ToLower(host)
	if geminiHosts[host] {
		if host == "push.clients6.google.com" {
			return strings.Contains(strings.ToLower(path), "/upload")
		}
		return true
	}
	if host == "accounts.google.com" {
		p := strings.TrimRight(strings.Split(path, "?")[0], "/")
		return p == "/listaccounts"
	}
	return false
}
func unitRequest(ct string) string {
	ct = strings.ToLower(ct)
	if strings.Contains(ct, "multipart/form-data") || strings.Contains(ct, "x-www-form-urlencoded") {
		return "form_body"
	}
	if strings.Contains(ct, "application/octet-stream") {
		return "raw_body"
	}
	return "json_body"
}
func unitResponse(ct string) string {
	if strings.Contains(strings.ToLower(ct), "text/event-stream") {
		return "sse_event"
	}
	return "json_body"
}
func headersMap(h http.Header) map[string]string {
	m := map[string]string{}
	for k, v := range h {
		if len(v) > 0 {
			m[strings.ToLower(k)] = strings.Join(v, ", ")
		}
	}
	return m
}
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "CONNECT" {
		http.Error(w, "CONNECT required", http.StatusMethodNotAllowed)
		return
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	raw, err := p.CA.LeafPEM(host)
	if err != nil {
		http.Error(w, "certificate generation failed", 500)
		return
	}
	cert, err := tls.X509KeyPair(raw, raw)
	_ = cert
	// PEM includes both certificate and key; X509KeyPair accepts the same PEM bundle.
	if err != nil {
		http.Error(w, "certificate parse failed", 500)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijacking unsupported", 500)
		return
	}
	client, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	_, _ = buf.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
	_ = buf.Flush()
	tlsConn := tls.Server(client, &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"http/1.1"}})
	if err = tlsConn.Handshake(); err != nil {
		_ = client.Close()
		return
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		p.handleInner(rw, req, host, client.RemoteAddr().String())
	}), ReadHeaderTimeout: 30 * time.Second}
	srv.Serve(&singleConnListener{conn: tlsConn})
	_ = tlsConn.Close()
}

type singleConnListener struct {
	conn net.Conn
	used bool
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	if l.used {
		return nil, net.ErrClosed
	}
	l.used = true
	return l.conn, nil
}
func (l *singleConnListener) Close() error   { return nil }
func (l *singleConnListener) Addr() net.Addr { return l.conn.LocalAddr() }

func (p *Proxy) handleInner(w http.ResponseWriter, r *http.Request, connectHost, clientIP string) {
	host := r.URL.Host
	if host == "" {
		host = r.Host
	}
	if host == "" {
		host = connectHost
	}
	path := r.URL.RequestURI()
	if path == "" {
		path = "/"
	}
	if !isGemini(host, path) {
		// Non-Gemini traffic is tunneled without inspection.
		p.forward(w, r, host, nil, "")
		return
	}
	if h, _, e := net.SplitHostPort(clientIP); e == nil {
		clientIP = h
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "request read failed", 400)
		return
	}
	_ = r.Body.Close()
	meta := map[string]any{
		"host": host, "client_ip": clientIP, "path": path, "method": r.Method, "status": "",
		"authorization": r.Header.Get("Authorization"), "x_userid": r.Header.Get("X-UserId"),
		"cookie": r.Header.Get("Cookie"), "pplx_visitor_id": r.Header.Get("Pplx-Visitor-Id"),
		"content_length": r.Header.Get("Content-Length"), "request_headers": headersMap(r.Header),
		"response_headers": map[string]string{}, "content_encoding": r.Header.Get("Content-Encoding"),
		"file_allow_extension": "", "file_control_maxsize": "",
	}
	rid := fmt.Sprintf("%d", time.Now().UnixNano())
	req := map[string]any{"request_id": rid, "service_id": "gemini", "direction": "request", "protocol": "https", "content_type": r.Header.Get("Content-Type"), "unit_type": unitRequest(r.Header.Get("Content-Type")), "content_encoding": r.Header.Get("Content-Encoding"), "meta": meta}
	result, err := p.Engine.Call(req, body)
	if err != nil {
		log.Printf("AI Engine request inspection failed: %v", err)
		if p.FailClosed {
			http.Error(w, "AIVAX inspection unavailable", 502)
			return
		}
	}
	if err == nil {
		action := strings.ToUpper(asString(result["action"], "ALLOW"))
		log.Printf("Gemini request action=%s host=%s path=%s bytes=%d", action, host, path, len(body))
		switch action {
		case "BLOCK":
			p.block(w, result)
			return
		case "MASK", "REWRITE":
			b, ok := resultPayload(result)
			if !ok {
				http.Error(w, "AIVAX request rewrite failed", 502)
				return
			}
			body = b
			r.Header.Del("Content-Encoding")
			r.Header.Set("Content-Length", strconv.Itoa(len(body)))
		}
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	p.forward(w, r, host, meta, rid)
}
func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, host string, requestMeta map[string]any, requestID string) {
	target := *r.URL
	target.Scheme = "https"
	target.Host = host
	out := r.Clone(r.Context())
	out.URL = &target
	out.RequestURI = ""
	out.Header = r.Header.Clone()
	out.Header.Del("Proxy-Connection")
	out.Header.Del("Proxy-Authorization")
	resp, err := p.Transport.RoundTrip(out)
	if err != nil {
		http.Error(w, "upstream request failed", 502)
		return
	}
	defer resp.Body.Close()
	respBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		http.Error(w, "upstream response read failed", 502)
		return
	}
	if requestMeta != nil {
		rm := map[string]any{}
		for k, v := range requestMeta {
			rm[k] = v
		}
		rm["status"] = strconv.Itoa(resp.StatusCode)
		rm["response_headers"] = headersMap(resp.Header)
		rm["content_length"] = strconv.Itoa(len(respBody))
		rm["content_encoding"] = resp.Header.Get("Content-Encoding")
		er := map[string]any{"request_id": requestID, "service_id": "gemini", "direction": "response", "protocol": "https", "content_type": resp.Header.Get("Content-Type"), "unit_type": unitResponse(resp.Header.Get("Content-Type")), "content_encoding": resp.Header.Get("Content-Encoding"), "meta": rm}
		result, e := p.Engine.Call(er, respBody)
		if e != nil {
			log.Printf("AI Engine response inspection failed: %v", e)
			if p.FailClosed {
				http.Error(w, "AIVAX inspection unavailable", 502)
				return
			}
		}
		if e == nil {
			action := strings.ToUpper(asString(result["action"], "ALLOW"))
			log.Printf("Gemini response action=%s status=%d bytes=%d", action, resp.StatusCode, len(respBody))
			if action == "BLOCK" {
				p.block(w, result)
				return
			}
			if action == "MASK" || action == "REWRITE" {
				b, ok := resultPayload(result)
				if !ok {
					http.Error(w, "AIVAX response rewrite failed", 502)
					return
				}
				respBody = b
				resp.Header.Del("Content-Encoding")
			}
		}
	}
	for k, v := range resp.Header {
		for _, vv := range v {
			if !hopHeader(k) {
				w.Header().Add(k, vv)
			}
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBody)
}
func hopHeader(k string) bool {
	switch strings.ToLower(k) {
	case "connection", "proxy-connection", "keep-alive", "transfer-encoding", "upgrade", "trailer":
		return true
	}
	return false
}
func asString(v any, fallback string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return fallback
}
func resultPayload(result map[string]any) ([]byte, bool) {
	var s string
	if m, ok := result["payload"].(map[string]any); ok {
		s, _ = m["raw_b64"].(string)
	}
	if s == "" {
		s, _ = result["payload_b64"].(string)
	}
	if s == "" {
		return nil, false
	}
	b, e := base64.StdEncoding.DecodeString(s)
	return b, e == nil
}
func (p *Proxy) block(w http.ResponseWriter, result map[string]any) {
	b, _ := result["block_response"].(map[string]any)
	status := 403
	ct := "application/json"
	body := ""
	if b != nil {
		if n, ok := b["status"].(float64); ok && n > 0 {
			status = int(n)
		}
		ct = asString(b["content_type"], ct)
		body = asString(b["body"], "")
	}
	if body == "" {
		msg := asString(result["block_message"], "Blocked by AIVAX")
		bb, _ := json.Marshal(map[string]string{"error": msg})
		body = string(bb)
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}
func envBool(k string, d bool) bool {
	v := strings.ToLower(strings.TrimSpace(getenv(k)))
	if v == "" {
		return d
	}
	return v == "1" || v == "true" || v == "yes" || v == "on"
}
func getenv(k string) string {
	return strings.TrimSpace(strings.TrimSpace(strings.TrimSpace(getenvOS(k))))
}

var getenvOS = func(k string) string { return os.Getenv(k) }
