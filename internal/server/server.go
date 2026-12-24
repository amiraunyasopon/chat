package server

import (
	"context"
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"golang.org/x/time/rate"

	"chat/internal/account"
	"chat/internal/client"
	"chat/internal/fanout"
	"chat/internal/history"
	"chat/internal/httpserver"
	"chat/internal/hub"
	"chat/internal/postgres"
	"chat/internal/ratelimit"
)

func Run() error {
	ipLimiter := ratelimit.NewIPLimiter(rate.Limit(1.0/10), 5)
	authAttemptLimiter := ratelimit.NewAuthAttemptLimiter()

	chatPort := os.Getenv("CHAT_PORT")
	if chatPort == "" {
		chatPort = "8080"
	}
	if len(os.Args) > 1 {
		chatPort = os.Args[1]
	}

	wsPort := os.Getenv("WS_PORT")
	if wsPort == "" {
		wsPort = "8081"
	}
	if len(os.Args) > 2 {
		wsPort = os.Args[2]
	}

	certFile := os.Getenv("TLS_CERT_FILE")
	if certFile == "" {
		certFile = "server.crt"
	}
	keyFile := os.Getenv("TLS_KEY_FILE")
	if keyFile == "" {
		keyFile = "server.key"
	}

	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return err
	}

	config := &tls.Config{
		Certificates: []tls.Certificate{cert},
	}

	dbCtx, cancelDBConnect := context.WithTimeout(context.Background(), 10*time.Second)
	dbPool, err := postgres.Open(dbCtx, os.Getenv("DATABASE_URL"))
	cancelDBConnect()
	if err != nil {
		return fmt.Errorf("initialize PostgreSQL: %w", err)
	}
	defer dbPool.Close()
	accountService := account.NewService(account.NewPostgresRepository(dbPool))

	redisCtx, cancelRedisConnect := context.WithTimeout(context.Background(), 10*time.Second)
	fanoutBroker, err := fanout.NewRedisBroker(redisCtx, os.Getenv("REDIS_URL"))
	cancelRedisConnect()
	if err != nil {
		return fmt.Errorf("initialize Redis fanout: %w", err)
	}
	defer fanoutBroker.Close()

	listener, err := tls.Listen("tcp", ":"+chatPort, config)
	if err != nil {
		return err
	}
	defer listener.Close()

	h := hub.New(history.NewPostgresRepository(dbPool), fanoutBroker)
	go h.Run()

	go func() {
		log.Println("HTTPS/WebSocket server listening on", ":"+wsPort)
		wsServer := &http.Server{
			Addr:      ":" + wsPort,
			Handler:   httpserver.New(h, ipLimiter, accountService, authAttemptLimiter),
			TLSConfig: config.Clone(),
		}
		if err := wsServer.ListenAndServeTLS("", ""); err != nil {
			log.Println("HTTP server stopped:", err)
		}
	}()

	log.Println("Chat server listening on", ":"+chatPort)

	for {
		conn, err := listener.Accept()
		if err != nil {
			log.Printf("Error accepting conn: %v", err)
			continue
		}

		ip, _, err := net.SplitHostPort(conn.RemoteAddr().String())
		if err != nil {
			log.Printf("Invalid remote address %q: %v", conn.RemoteAddr(), err)
			conn.Close()
			continue
		}
		if !ipLimiter.Allow(ip) {
			log.Printf("Connection rate limit exceeded for %s", ip)
			conn.Close()
			continue
		}

		cl := client.New(conn, h, accountService, ip, authAttemptLimiter)
		go cl.WriteLoop()
		go cl.Run()
	}
}
