# vnet

A browser-reachable virtual network gateway for v86 guests. Each WebSocket
connection to `/x/net` joins a netstack-based virtual network (`10.0.0.0/8`)
that answers DHCP, serves DNS, and NATs TCP/UDP egress to the real internet.
This is what lets a browser-only v86 Linux guest run `apk`/`apt`.

## Why not a wisp relay?

v86's wisp client is TCP-only, so DHCP and UDP DNS fail without workarounds.
This gateway tunnels raw ethernet frames (Qemu framing, 4-byte BE length
prefix) over WebSocket, so UDP works and the guest uses a stock
`udhcpc`/DHCP setup. Reference: tractordev/apptron.

## Local dev

```sh
go run .
```

WebSocket endpoint: `ws://localhost:8080/x/net`. Debug endpoints from the
vnet mux: `/stats`, `/cam`, `/leases`, `/services/`.

## Deploy (k3s)

Builds from source at startup on `btwiuse/arch:golang` (no image push):

```sh
kubectl apply -f deploy/k8s.yaml
```

Ingress: `wss://vnet.net.k0s.io/x/net` (TLS via cert-manager letsencrypt).
