package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"cosplay/internal/config"
	"cosplay/internal/server"
)

// Version is overridden at build time via -ldflags "-X main.Version=..."
var Version = "5.0.0"

// joinHostPort formats a listen or probe address. IPv6 hosts are bracketed;
// a value that already includes brackets is accepted either way.
func joinHostPort(host string, port int) string {
	host = strings.TrimSpace(host)
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func main() {
	var (
		host        string
		port        int
		noOpen      bool
		allowLAN    bool
		initConfig  bool
		healthCheck bool
		showVersion bool
	)

	flag.StringVar(&host, "host", "", "Bind host (default 127.0.0.1)")
	flag.IntVar(&port, "port", 0, "Bind port (default from runtime.json or 8082)")
	flag.BoolVar(&noOpen, "no-open", false, "Do not open the Admin Web UI in the default browser")
	flag.BoolVar(&allowLAN, "allow-lan", false, "Allow non-loopback Admin API access (off by default)")
	flag.BoolVar(&initConfig, "init-config", false, "Initialize/repair config files under ~/.cosplay and exit")
	flag.BoolVar(&healthCheck, "health-check", false, "Check if the local Cosplay gateway is healthy and exit")
	flag.BoolVar(&showVersion, "version", false, "Print version and exit")
	flag.Parse()

	if showVersion {
		fmt.Printf("cosplay %s (%s/%s)\n", Version, runtime.GOOS, runtime.GOARCH)
		return
	}

	cfg, err := config.NewManager()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cosplay: failed to initialize config: %v\n", err)
		os.Exit(1)
	}

	if initConfig {
		fmt.Printf("cosplay %s: config ready at %s\n", Version, cfg.Dir)
		return
	}

	rt := cfg.Runtime.Get()
	if host == "" {
		if allowLAN {
			host = "0.0.0.0"
		} else {
			host = "127.0.0.1"
		}
	}
	if port <= 0 {
		port = rt.ServerPort
	}

	if healthCheck {
		probeHost := host
		if probeHost == "0.0.0.0" || probeHost == "::" {
			probeHost = "127.0.0.1"
		}
		url := "http://" + joinHostPort(probeHost, port) + "/health"
		client := &http.Client{Timeout: 2 * time.Second}
		resp, err := client.Get(url)
		if err != nil || resp.StatusCode != http.StatusOK {
			if resp != nil {
				resp.Body.Close()
			}
			os.Exit(1)
		}
		resp.Body.Close()
		fmt.Println("ok")
		return
	}

	addr := joinHostPort(host, port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cosplay: cannot listen on %s: %v\n", addr, err)
		os.Exit(1)
	}

	displayHost := host
	if displayHost == "0.0.0.0" || displayHost == "::" {
		displayHost = "127.0.0.1"
	}
	uiURL := "http://" + joinHostPort(displayHost, port)

	fmt.Printf("Cosplay v%s — Local AI Proxy Gateway\n", Version)
	fmt.Printf("  Gateway & UI : %s\n", uiURL)
	fmt.Printf("  OpenAI API   : %s/v1\n", uiURL)
	fmt.Printf("  Anthropic API: %s\n", uiURL)
	fmt.Printf("  Config Dir   : %s\n", cfg.Dir)

	srv := &http.Server{
		Handler:           server.NewHandler(cfg, Version, displayHost, allowLAN),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	if !noOpen {
		go func() {
			time.Sleep(400 * time.Millisecond)
			openBrowser(uiURL)
		}()
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-errCh:
		if err != nil {
			fmt.Fprintf(os.Stderr, "cosplay: server error: %v\n", err)
			os.Exit(1)
		}
	case <-sigCh:
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
	}
}
