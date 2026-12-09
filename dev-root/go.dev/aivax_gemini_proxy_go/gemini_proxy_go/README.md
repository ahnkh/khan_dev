# AIVAX Gemini MITM Proxy (Go)

This is a side-by-side test implementation of the supplied `gemini_mitm.py`.
It keeps the AI Engine wire protocol (4-byte big-endian length + UTF-8 JSON,
`payload.raw_b64`) and the Gemini service identifier.

## Important compatibility notes

* Default listen address is **127.0.0.1:8446**, not 8444, so the Python proxy
  can remain running during comparison.
* The `--ca` file must be the **same mitmproxy CA PEM** whose certificate is
  trusted by test clients. Usually this is `mitmproxy-ca.pem` in the existing
  mitmproxy confdir. It must contain the CA certificate and RSA private key.
* The upstream proxy defaults to `http://127.0.0.1:3001`, matching the
  Python mitmproxy `--mode upstream:http://127.0.0.1:3001`.
* This initial version advertises HTTP/1.1 to clients. HTTP/2 client ALPN and
  fully streaming SSE inspection are not implemented yet. Responses are read
  into memory before AI Engine inspection, matching the supplied Python
  response-hook behavior more closely than a pass-through stream.
* TLS upstream verification is disabled in this initial test build because
  the upstream chain may be controlled by the existing inspection environment.
  For production, configure trusted upstream roots and enable verification.
* Non-Gemini HTTPS CONNECTs are MITM'd, then forwarded without AI Engine
  inspection. Restrict Squid routing to Gemini hosts as in the existing setup.

## Build (Rocky Linux 9)

```bash
cd gemini_proxy_go
go build -trimpath -o aivax-gemini-go .
```

If the build host is offline, install a matching Go toolchain and pre-populate
the Go module/build cache. This project currently uses only the Go standard
library, so it has no third-party Go module downloads.

## Run

Find the CA file in the existing mitmproxy confdir, then:

```bash
./aivax-gemini-go \
  --listen 127.0.0.1:8446 \
  --upstream http://127.0.0.1:3001 \
  --engine-socket /tmp/sslproxy-ai-engine.sock \
  --ca /home1/aivax/gemini_proxy/mitmproxy-conf/mitmproxy-ca.pem
```

Environment variables:
* `AIVAX_LISTEN` (default `127.0.0.1:8446`)
* `AIVAX_UPSTREAM_PROXY` (default `http://127.0.0.1:3001`)
* `AIVAX_MITM_CA` (required unless `--ca` supplied)
* `AIVAX_AI_ENGINE_SOCKET` (default `/tmp/sslproxy-ai-engine.sock`)
* `AIVAX_AI_ENGINE_TIMEOUT` (default `30`, seconds)
* `AIVAX_MAX_FRAME_SIZE` (default `67108864`)
* `AIVAX_FAIL_CLOSED` (default `0`)

## Squid test routing

Keep the Python Gemini parent on 8444. Add a separate test parent on 8446
and route only a test client / test ACL to it. Do not route all clients to
the Go proxy until the comparison is complete.

## Known gaps before production

1. Request IDs are generated locally per inspection call rather than reusing
   mitmproxy's stable `flow.id`. The engine protocol remains compatible, but
   correlation IDs differ.
2. Response inspection currently buffers the complete response; large SSE
   streams may be slow and memory intensive.
3. Each request currently creates a short-lived HTTP transport. Reuse a shared
   transport for production throughput.
4. HTTP/2 from client to MITM is not negotiated.
5. Upstream TLS verification should be enabled with the deployment's CA roots.
6. This Go implementation needs functional testing against the exact Gemini
   request variants and the deployed AI Engine response schema.
