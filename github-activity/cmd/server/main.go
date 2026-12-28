// Command server runs the webhook receiver and the public read API on separate
// ports, so each public hostname can only reach its own side.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/time/rate"

	"github.com/fernandovmedina/jarvis/github-activity/internal/activity"
	"github.com/fernandovmedina/jarvis/github-activity/internal/api"
	"github.com/fernandovmedina/jarvis/github-activity/internal/store"
	"github.com/fernandovmedina/jarvis/github-activity/internal/webhook"
)

const (
	// The tunnel maps each hostname to one of the first two. Health stays on
	// loopback, only the container itself needs it.
	webhookAddr = ":8080"
	apiAddr     = ":8081"
	healthAddr  = "127.0.0.1:8082"
)

func main() {
	// The image is built from scratch, so there is no curl or shell for Docker's
	// healthcheck. The binary checks itself instead.
	check := flag.Bool("healthcheck", false, "ask a running server if it is healthy")
	flag.Parse()
	if *check {
		os.Exit(healthcheck())
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("stopped", "reason", err.Error())
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Refuse to start on bad config. A short secret would still "work", which is
	// worse than a crash.
	secret := os.Getenv("GITHUB_WEBHOOK_SECRET")
	if len(secret) < 32 {
		return errors.New("GITHUB_WEBHOOK_SECRET must have at least 32 characters")
	}
	logins := strings.FieldsFunc(os.Getenv("ACTIVITY_LOGINS"), func(r rune) bool { return r == ',' || r == ' ' })
	if len(logins) == 0 {
		return errors.New("ACTIVITY_LOGINS is empty")
	}
	// Two pools, two roles: a bug in the public API can't write anything, because
	// its connection isn't allowed to.
	writer, err := connect(ctx, "WRITER_DATABASE_URL", 3)
	if err != nil {
		return err
	}
	defer writer.Close()
	reader, err := connect(ctx, "READER_DATABASE_URL", 4)
	if err != nil {
		return err
	}
	defer reader.Close()

	// One mux per port. Sharing one would expose the webhook route on the API
	// hostname and the other way around.
	hooks := http.NewServeMux()
	hooks.Handle("POST /webhooks/github", &webhook.Handler{
		Secret:    []byte(secret),
		Sanitizer: activity.NewSanitizer(logins),
		Store:     store.Writer{Pool: writer},
		Log:       log,
	})
	public := http.NewServeMux()
	public.Handle("GET /v1/activity", &api.Handler{Store: store.Reader{Pool: reader}, Log: log})
	health := http.NewServeMux()
	health.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		// Both roles have to work, or half the service is down.
		if writer.Ping(r.Context()) != nil || reader.Ping(r.Context()) != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})

	servers := []*http.Server{
		// The webhook burst is higher because a push to several repos at once
		// arrives as a bunch of deliveries from the same address.
		server(webhookAddr, limit(rate.Limit(5), 60, hooks)),
		server(apiAddr, limit(rate.Limit(5), 30, public)),
		server(healthAddr, health),
	}
	// Buffered so the other goroutines can exit after the first one fails.
	failed := make(chan error, len(servers))
	for _, s := range servers {
		go func() { failed <- s.ListenAndServe() }()
	}
	log.Info("listening", "webhook", webhookAddr, "api", apiAddr)

	select {
	case err = <-failed:
	case <-ctx.Done():
	}
	// ctx may already be cancelled here, so the grace period needs a fresh one.
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, s := range servers {
		_ = s.Shutdown(shutdown)
	}
	return err
}

func connect(ctx context.Context, env string, conns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(os.Getenv(env))
	if err != nil { // The error can quote the URL, which has the password.
		return nil, fmt.Errorf("%s is not a valid connection string", env)
	}
	// Postgres is capped at 20 connections in the compose file, keep these small.
	cfg.MaxConns = conns
	return pgxpool.NewWithConfig(ctx, cfg)
}

func server(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr: addr,
		// GitHub gives up on a delivery after 10 seconds, so answer before that.
		Handler:           http.TimeoutHandler(h, 9*time.Second, "timeout"),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      25 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
}

// limit applies a token bucket per client. The ports are only reachable from
// the tunnel, so CF-Connecting-IP is set by Cloudflare and can be trusted.
// Per client, a flood from one address cannot starve GitHub's deliveries.
func limit(r rate.Limit, burst int, next http.Handler) http.Handler {
	const maxClients = 10000
	var mu sync.Mutex
	clients := map[string]*rate.Limiter{}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ip := req.Header.Get("CF-Connecting-IP")
		if ip == "" {
			// No header means the request didn't come through Cloudflare.
			ip, _, _ = net.SplitHostPort(req.RemoteAddr)
		}
		mu.Lock()
		l := clients[ip]
		if l == nil {
			if len(clients) >= maxClients {
				// Crude, but it bounds the memory. Worst case everyone gets a
				// fresh bucket.
				clear(clients)
			}
			l = rate.NewLimiter(r, burst)
			clients[ip] = l
		}
		mu.Unlock()
		// Limiter has its own lock, no need to hold ours.
		if !l.Allow() {
			w.Header().Set("Retry-After", "10")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, req)
	})
}

func healthcheck() int {
	c := http.Client{Timeout: 3 * time.Second}
	res, err := c.Get("http://" + healthAddr + "/healthz")
	if err != nil {
		return 1
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
