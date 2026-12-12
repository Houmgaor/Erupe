package setup

import (
	"context"
	"fmt"
	"net/http"

	"go.uber.org/zap"
)

// routes is the setup wizard's route table, shared with its tests.
func routes(ws *wizardServer) http.Handler {
	mux := http.NewServeMux()
	get := func(path string, h http.HandlerFunc) { mux.HandleFunc("GET "+path, h) }
	post := func(path string, h http.HandlerFunc) { mux.HandleFunc("POST "+path, h) }

	get("/{$}", ws.handleIndex)
	get("/api/setup/detect-ip", ws.handleDetectIP)
	get("/api/setup/client-modes", ws.handleClientModes)
	post("/api/setup/test-db", ws.handleTestDB)
	post("/api/setup/init-db", ws.handleInitDB)
	get("/api/setup/check-quests", ws.handleCheckQuests)
	post("/api/setup/sync-quests", ws.handleSyncQuests)
	get("/api/setup/presets", ws.handlePresets)
	post("/api/setup/finish", ws.handleFinish)
	return mux
}

// Run starts a temporary HTTP server serving the setup wizard.
// It blocks until the user completes setup and config.json is written.
func Run(logger *zap.Logger, port int) error {
	ws := &wizardServer{
		logger: logger,
		done:   make(chan struct{}),
	}

	srv := &http.Server{
		Addr:    fmt.Sprintf(":%d", port),
		Handler: routes(ws),
	}

	logger.Info("Setup wizard available",
		zap.String("url", fmt.Sprintf("http://localhost:%d", port)))
	logger.Warn("Open the URL above in your browser to configure Erupe")

	// Start the HTTP server in a goroutine.
	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	// Wait for either completion or server error.
	select {
	case <-ws.done:
		logger.Info("Setup complete, shutting down wizard")
		if err := srv.Shutdown(context.Background()); err != nil {
			logger.Warn("Error shutting down wizard server", zap.Error(err))
		}
		return nil
	case err := <-errCh:
		return fmt.Errorf("setup wizard server error: %w", err)
	}
}
