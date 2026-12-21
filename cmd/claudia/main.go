// Claudia is a control plane for a farm of coding agents running in containers.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/crypto/acme/autocert"

	"github.com/alexcolls/claudia/internal/docker"
	"github.com/alexcolls/claudia/internal/farm"
	"github.com/alexcolls/claudia/internal/server"
	"github.com/alexcolls/claudia/internal/store"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (err error) {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.dataDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, st.Close()) }()

	agents := &docker.Agents{Image: cfg.agentImage, Network: cfg.agentNetwork, Memory: cfg.agentMemory, CPUs: cfg.agentCPUs}
	f := farm.New(farm.Config{DataDir: cfg.dataDir, MCPURL: cfg.mcpURL, PublicURL: cfg.publicURL}, st, agents)
	srv, err := server.New(st, f)
	if err != nil {
		return err
	}
	if err := srv.SetPassword(cfg.password); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	recoverCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	err = f.Recover(recoverCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("startup cleanup: %w", err)
	}
	go f.RunQueue(ctx)
	return serve(ctx, cfg, srv)
}

// serve listens until ctx is done or a listener fails.
func serve(ctx context.Context, cfg config, srv *server.Server) error {
	// No write timeouts: feeds, terminals and approvals stay open on purpose.
	ui := &http.Server{Addr: cfg.addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	mcp := &http.Server{Addr: cfg.mcpAddr, Handler: srv.MCPHandler(), ReadHeaderTimeout: 10 * time.Second}

	errs := make(chan error, 3)
	go func() { errs <- mcp.ListenAndServe() }()
	if cfg.domain == "" {
		go func() { errs <- ui.ListenAndServe() }()
		log.Printf("serving plain HTTP on %s: keep it behind a tunnel or proxy", cfg.addr)
	} else {
		certs := &autocert.Manager{
			Prompt: autocert.AcceptTOS, HostPolicy: autocert.HostWhitelist(cfg.domain),
			Cache: autocert.DirCache(filepath.Join(cfg.dataDir, "certs")),
		}
		ui.Addr = ":443"
		ui.TLSConfig = &tls.Config{GetCertificate: certs.GetCertificate, MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1", "acme-tls/1"}}
		redirect := &http.Server{Addr: ":80", Handler: certs.HTTPHandler(nil), ReadHeaderTimeout: 10 * time.Second}
		go func() { errs <- redirect.ListenAndServe() }()
		go func() { errs <- ui.ListenAndServeTLS("", "") }()
		log.Printf("serving https://%s", cfg.domain)
	}

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	}
	log.Print("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Open feeds and terminals never finish by themselves, so running out of time is normal.
	_ = ui.Shutdown(ctx)
	_ = mcp.Shutdown(ctx)
	return nil
}
