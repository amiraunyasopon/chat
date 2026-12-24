package httpserver

import (
	"fmt"
	"net"
	"net/http"

	"chat/internal/account"
	"chat/internal/client"
	"chat/internal/hub"
	"chat/internal/ratelimit"
)

type Server struct {
	Hub                *hub.Hub
	IPLimiter          *ratelimit.IPLimiter
	AuthAttemptLimiter *ratelimit.AuthAttemptLimiter
	Accounts           account.Service
}

func New(
	h *hub.Hub,
	ipLimiter *ratelimit.IPLimiter,
	accounts account.Service,
	authAttemptLimiter *ratelimit.AuthAttemptLimiter,
) *http.ServeMux {
	s := &Server{
		Hub:                h,
		IPLimiter:          ipLimiter,
		AuthAttemptLimiter: authAttemptLimiter,
		Accounts:           accounts,
	}
	mux := http.NewServeMux()

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		w.WriteHeader(http.StatusOK)
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/ws", s.websocketHandler)

	return mux
}

func (s *Server) websocketHandler(w http.ResponseWriter, r *http.Request) {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		http.Error(w, "invalid remote address", http.StatusBadRequest)
		return
	}
	if !s.IPLimiter.Allow(ip) {
		http.Error(w, "too many connection attempts", http.StatusTooManyRequests)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	cl := client.New(newWebSocketConn(conn), s.Hub, s.Accounts, ip, s.AuthAttemptLimiter)
	go cl.WriteLoop()
	go cl.Run()
}
