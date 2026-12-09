package main

import (
	"crypto/tls"
	"flag"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	listen := flag.String("listen", env("AIVAX_LISTEN", "127.0.0.1:8446"), "listen address (use 8446 for side-by-side testing)")
	upstream := flag.String("upstream", env("AIVAX_UPSTREAM_PROXY", "http://127.0.0.1:3001"), "upstream HTTP proxy")
	caFile := flag.String("ca", env("AIVAX_MITM_CA", ""), "mitmproxy CA PEM containing certificate and private key")
	engineSock := flag.String("engine-socket", env("AIVAX_AI_ENGINE_SOCKET", "/tmp/sslproxy-ai-engine.sock"), "AI Engine UDS")
	flag.Parse()

	u, err := url.Parse(*upstream)
	if err != nil {
		log.Fatalf("invalid upstream proxy URL: %v", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		log.Fatalf("upstream proxy must use http or https")
	}

	ca, err := LoadCA(*caFile)
	if err != nil {
		log.Fatalf("load CA: %v", err)
	}

	timeout, _ := strconv.Atoi(env("AIVAX_AI_ENGINE_TIMEOUT", "30"))
	maxFrame, _ := strconv.ParseInt(env("AIVAX_MAX_FRAME_SIZE", "67108864"), 10, 64)
	failClosed := envBool("AIVAX_FAIL_CLOSED", false)

	engine := &EngineClient{Socket: *engineSock, Timeout: time.Duration(timeout) * time.Second, MaxFrame: uint32(maxFrame)}
	transport := &http.Transport{
		Proxy:             http.ProxyURL(u),
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, // see README security note
		ForceAttemptHTTP2: false,
		MaxIdleConns:      200, MaxIdleConnsPerHost: 50,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		DisableCompression:    true,
	}
	app := &Proxy{CA: ca, Engine: engine, Upstream: u, Transport: transport, FailClosed: failClosed}

	server := &http.Server{
		Addr: *listen, Handler: app,
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       90 * time.Second,
		TLSNextProto:      make(map[string]func(*http.Server, *tls.Conn, http.Handler)),
	}
	log.Printf("AIVAX Gemini Go MITM listening=%s upstream=%s engine=%s fail_closed=%v", *listen, u, *engineSock, failClosed)
	log.Fatal(server.ListenAndServe())
}
