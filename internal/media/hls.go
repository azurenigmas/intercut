package media

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"
)

// HLSServer serves locally generated MPEG-TS HLS playlists and segments to MyGo ui/video.
// Windows Media Foundation requires MPEG-TS (not fMP4) for sliding-window live HLS streams.
type HLSServer struct {
	dir string
	ln  net.Listener
	srv *http.Server

	mu     sync.Mutex
	closed bool
}

// NewHLSServer starts a loopback HTTP server bound to 127.0.0.1 with an ephemeral port.
func NewHLSServer(dir string) (*HLSServer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	fs := http.FileServer(http.Dir(dir))
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		fs.ServeHTTP(w, r)
	})
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	h := &HLSServer{dir: dir, ln: ln, srv: srv}
	go func() {
		_ = srv.Serve(ln)
	}()
	return h, nil
}

// PlaylistURL returns the loopback URL for the named m3u8 playlist (e.g. "live.m3u8").
func (h *HLSServer) PlaylistURL(name string) string {
	return "http://" + h.ln.Addr().String() + "/" + name
}

// Close shuts down the loopback HLS server cleanly.
func (h *HLSServer) Close(ctx context.Context) error {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil
	}
	h.closed = true
	h.mu.Unlock()
	return h.srv.Shutdown(ctx)
}
