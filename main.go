// vnet gateway: a browser-reachable virtual network for v86 guests.
//
// The guest's virtio-net traffic arrives as raw ethernet frames over a
// WebSocket (/x/net), framed Qemu-style (4-byte big-endian length
// prefix per frame). Each connection joins a netstack-based virtual
// network that answers DHCP, serves DNS and NATs TCP/UDP egress to the
// real internet — enough for apk/apt package installs and general TCP.
//
// Reference: apptron (tractordev) worker/cmd/worker/main.go, which
// wires the same vnet into their v86 environments.
package main

import (
	"context"
	"encoding/binary"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/progrium/go-netstack/vnet"
)

func main() {
	vn, err := vnet.New(&vnet.Configuration{
		Debug:             false,
		MTU:               1500,
		// QEMU slirp convention (10.0.2.x/24, gw .2): matches the static
		// guest configs baked into rv64.js and other emulator images, so
		// DHCP clients and static guests can share one gateway.
		Subnet:            "10.0.2.0/24",
		GatewayIP:         "10.0.2.2",
		GatewayMacAddress: "5a:94:ef:e4:0c:dd",
	})
	if err != nil {
		log.Fatal(err)
	}

	http.HandleFunc("/x/net", func(w http.ResponseWriter, r *http.Request) {
		if !websocket.IsWebSocketUpgrade(r) {
			http.Error(w, "expecting websocket upgrade", http.StatusBadRequest)
			return
		}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			log.Println("upgrade:", err)
			return
		}
		defer ws.Close()
		if err := vn.AcceptQemu(r.Context(), &qemuAdapter{Conn: ws}); err != nil {
			log.Println("session:", err)
		}
	})

	// HTTP reverse proxy into the virtual network: lets browser pages
	// reach services the guests listen on (e.g. the rv64 guest's httpd
	// terminal-resize CGI) without implementing a TCP stack in JS.
	http.HandleFunc("/x/http", func(w http.ResponseWriter, r *http.Request) {
		ip := r.URL.Query().Get("ip")
		port := r.URL.Query().Get("port")
		if ip == "" || port == "" {
			http.Error(w, "ip and port are mandatory", http.StatusBadRequest)
			return
		}
		target := net.JoinHostPort(ip, port)
		proxy := &httputil.ReverseProxy{
			Director: func(req *http.Request) {
				req.URL.Scheme = "http"
				req.URL.Host = target
				req.Host = target
				req.URL.Path = strings.TrimPrefix(req.URL.Path, "/x/http")
			},
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return vn.DialContextTCP(ctx, target)
				},
			},
		}
		proxy.ServeHTTP(w, r)
	})

	// debug endpoints from the vnet mux: /stats /cam /leases
	http.Handle("/", vn.Mux())

	log.Println("vnet gateway listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	// any origin: the browser page (gear.sh) and the guest are unrelated.
	CheckOrigin: func(r *http.Request) bool { return true },
}

// qemuAdapter adapts a WebSocket to the net.Conn interface the vnet
// switch expects, adding/removing the QemuProtocol 4-byte big-endian
// length prefix on each ethernet frame.
type qemuAdapter struct {
	*websocket.Conn
	mu          sync.Mutex
	readBuffer  []byte
	writeBuffer []byte
	readOffset  int
}

func (q *qemuAdapter) Read(p []byte) (n int, err error) {
	if len(q.readBuffer) == 0 {
		_, message, err := q.ReadMessage()
		if err != nil {
			return 0, err
		}
		length := uint32(len(message))
		prefix := make([]byte, 4)
		binary.BigEndian.PutUint32(prefix, length)
		q.readBuffer = append(prefix, message...)
		q.readOffset = 0
	}
	n = copy(p, q.readBuffer[q.readOffset:])
	q.readOffset += n
	if q.readOffset >= len(q.readBuffer) {
		q.readBuffer = nil
	}
	return n, nil
}

func (q *qemuAdapter) Write(p []byte) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.writeBuffer = append(q.writeBuffer, p...)
	if len(q.writeBuffer) < 4 {
		return len(p), nil
	}
	length := binary.BigEndian.Uint32(q.writeBuffer[:4])
	if len(q.writeBuffer) < int(length)+4 {
		return len(p), nil
	}
	if err := q.WriteMessage(websocket.BinaryMessage, q.writeBuffer[4:4+length]); err != nil {
		return 0, err
	}
	q.writeBuffer = q.writeBuffer[4+length:]
	return len(p), nil
}

func (c *qemuAdapter) LocalAddr() net.Addr                { return &net.UnixAddr{} }
func (c *qemuAdapter) RemoteAddr() net.Addr               { return &net.UnixAddr{} }
func (c *qemuAdapter) SetDeadline(t time.Time) error      { return nil }
func (c *qemuAdapter) SetReadDeadline(t time.Time) error  { return nil }
func (c *qemuAdapter) SetWriteDeadline(t time.Time) error { return nil }
