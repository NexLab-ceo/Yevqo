package agent

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// newStaticFileHandler resolves and validates the document root before serving it.
func newStaticFileHandler(root string) (http.Handler, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("static document root is required")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve static document root: %w", err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve static document root: %w", err)
	}
	info, err := os.Stat(resolvedRoot)
	if err != nil {
		return nil, fmt.Errorf("inspect static document root: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("static document root is not a directory")
	}
	return http.FileServer(http.Dir(resolvedRoot)), nil
}

// RunStaticServer serves a static site on the Agent's loopback interface.
func RunStaticServer(root string, port int) error {
	if port < 1024 || port > 65535 {
		return fmt.Errorf("static server port must be between 1024 and 65535")
	}
	handler, err := newStaticFileHandler(root)
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr:              net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		err := server.ListenAndServe()
		if err == http.ErrServerClosed {
			err = nil
		}
		serveErr <- err
	}()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
			return fmt.Errorf("stop static server: %w", err)
		}
		return <-serveErr
	}
}
