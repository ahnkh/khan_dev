# AIVAX Gemini MITM Proxy (Go) — regular/direct mode

Go implementation of the Gemini MITM proxy. The proxy accepts HTTP CONNECT
from Squid, terminates client TLS, inspects Gemini requests and responses via
the AIVAX AI Engine Unix-domain socket, and connects directly to Google.

## Network mode

This build uses **regular/direct mode**: it has no upstream HTTP proxy. The
`--upstream` option and `AIVAX_UPSTREAM_PROXY` environment variable have been
removed. Do not point it back to Squid port 3000; that can create a proxy loop.

```text
Client -> Squid :3000 -> Go Gemini MITM :8444 -> Google Gemini
                                  |
                                  +-> AI Engine UDS
```

## Compatibility and operational notes

* Default listen address: `127.0.0.1:8444` (matches the existing Squid parent).
* The `--ca` file must be the existing mitmproxy CA PEM trusted by test clients;
  it must contain the CA certificate and RSA private key.
* The Go transport is shared across requests and reuses idle connections.
* Client-side ALPN is HTTP/1.1 only. HTTP/2 client negotiation is not enabled.
* Request and response bodies are buffered for AI Engine inspection. SSE is
  therefore not streamed live in this version; long streams may increase latency
  and memory use.
* Upstream TLS certificate verification is disabled in this initial build.
  Use only in the controlled inspection environment; production hardening should
  configure trusted roots and enable verification.
* Non-Gemini CONNECTs are also MITM'd and forwarded without AI Engine inspection.
  Keep Squid routing restricted to the intended Gemini domains.
* Validate the exact Gemini request variants and AI Engine result schema in the
  target environment before production rollout.

## Build (Rocky Linux 9 / Linux AMD64)

```bash
cd gemini_proxy_go
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o aivax-gemini-proxy .
```

The project uses only the Go standard library.

## Run

```bash
./aivax-gemini-proxy \
  --listen 127.0.0.1:8444 \
  --engine-socket /tmp/sslproxy-ai-engine.sock \
  --ca /home1/aivax/gemini_proxy/mitmproxy-conf/mitmproxy-ca.pem
```

Environment variables:

* `AIVAX_LISTEN` (default `127.0.0.1:8444`)
* `AIVAX_MITM_CA` (required unless `--ca` is supplied)
* `AIVAX_AI_ENGINE_SOCKET` (default `/tmp/sslproxy-ai-engine.sock`)
* `AIVAX_AI_ENGINE_TIMEOUT` (default `30`, seconds)
* `AIVAX_MAX_FRAME_SIZE` (default `67108864`)
* `AIVAX_FAIL_CLOSED` (default `0`)

## Squid routing

Keep the existing Squid parent target at `127.0.0.1:8444`. Stop the Python
Gemini proxy before binding Go to the same address. Start with a test client/ACL
and verify anonymous and logged-in Gemini traffic, request inspection, response
inspection, MASK/REWRITE, and BLOCK before moving all clients.

## Known limitations

1. AI Engine request IDs are generated locally for each inspected request.
2. Complete response bodies are buffered, including SSE responses; no live SSE
   pass-through/inspection is implemented.
3. Client-side HTTP/2 ALPN is not negotiated.
4. Upstream TLS verification is disabled in this test build.
5. Functional compatibility must be confirmed against the deployed Gemini
   traffic patterns and AI Engine response schema.
