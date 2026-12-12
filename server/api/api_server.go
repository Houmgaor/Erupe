package api

import (
	"context"
	cfg "erupe-ce/config"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"erupe-ce/server/channelserver"
	"erupe-ce/server/gamecontrol"
	"erupe-ce/server/patchtree"

	"github.com/jmoiron/sqlx"
	"go.uber.org/zap"
)

// Config holds the dependencies required to initialize an APIServer.
type Config struct {
	Logger      *zap.Logger
	DB          *sqlx.DB
	ErupeConfig *cfg.Config
}

// APIServer is Erupes Standard API interface
type APIServer struct {
	sync.Mutex
	logger         *zap.Logger
	db             *sqlx.DB
	erupeConfig    *cfg.Config
	userRepo       APIUserRepo
	charRepo       APICharacterRepo
	sessionRepo    APISessionRepo
	eventRepo      APIEventRepo
	adminRepo      APIAdminRepo
	apiKeyRepo     APIKeyRepo
	auditRepo      AuditRepo
	snapshotRepo   channelserver.SavedataSnapshotRepo
	httpServer     *http.Server
	startTime      time.Time
	isShuttingDown bool
	configMu       sync.Mutex // serialises config editor reads and writes

	// gameControl is wired after the channel servers start (see main.go).
	// It gives the operator API access to live, in-memory game state.
	gameControlMu sync.RWMutex
	gameControl   gamecontrol.Control

	// Per-account limits on the player-facing save export endpoints.
	exportLimiter     *rateLimiter
	tokenGrantLimiter *rateLimiter

	// touched records when each API key was last written to last_used_at, so a
	// polling key does not update the database on every request.
	touchMu sync.Mutex
	touched map[int]time.Time

	// metrics is built on first use (see ensureMetrics), so APIServer
	// literals in tests keep working.
	metricsOnce sync.Once
	metrics     *apiMetrics
}

// rateLimitWindow is the period the save export limits are counted over.
const rateLimitWindow = time.Hour

// ensureLimiters lazily builds the save export limiters from config. They are
// built on first use so tests that construct an APIServer literal still work.
func (s *APIServer) ensureLimiters() {
	s.Lock()
	defer s.Unlock()
	if s.exportLimiter == nil {
		s.exportLimiter = newRateLimiter(s.erupeConfig.SavedataExport.MaxExportsPerHr, rateLimitWindow)
	}
	if s.tokenGrantLimiter == nil {
		s.tokenGrantLimiter = newRateLimiter(s.erupeConfig.SavedataExport.MaxTokensPerHr, rateLimitWindow)
	}
}

// NewAPIServer creates a new Server type.
func NewAPIServer(config *Config) *APIServer {
	s := &APIServer{
		logger:      config.Logger,
		db:          config.DB,
		erupeConfig: config.ErupeConfig,
		httpServer:  &http.Server{},
	}
	if config.DB != nil {
		s.userRepo = NewAPIUserRepository(config.DB)
		s.charRepo = NewAPICharacterRepository(config.DB)
		s.sessionRepo = NewAPISessionRepository(config.DB)
		s.eventRepo = NewAPIEventRepository(config.DB)
		s.adminRepo = NewAPIAdminRepository(config.DB)
		s.apiKeyRepo = NewAPIKeyRepository(config.DB)
		s.auditRepo = NewAuditRepository(config.DB)
		s.snapshotRepo = channelserver.NewSavedataSnapshotRepository(config.DB)
	}
	return s
}

// Start starts the server in a new goroutine.
func (s *APIServer) Start() error {
	s.startTime = time.Now()

	// Set up the routes responsible for serving the launcher HTML, serverlist, unique name check, and JP auth.
	mux := http.NewServeMux()
	s.registerRoutes(mux)

	// Game-file tree for the original launcher and mhf-outpost, when the
	// operator chose to host it from Erupe rather than a web server.
	if s.erupeConfig.API.PatchTree.Enabled {
		s.mountPatchTree(mux)
	}

	// A panicking handler answers 500 instead of dropping the connection;
	// CORS and the access log sit on top, in that order, as before.
	handler := corsMiddleware(s.recoveryMiddleware(mux))
	s.httpServer.Handler = loggingMiddleware(os.Stdout)(handler)
	s.httpServer.Addr = fmt.Sprintf(":%d", s.erupeConfig.API.Port)

	serveError := make(chan error, 1)
	go func() {
		if err := s.httpServer.ListenAndServe(); err != nil {
			// Send error if any.
			serveError <- err
		}
	}()

	// Get the error from calling ListenAndServe, otherwise assume it's good after 250 milliseconds.
	select {
	case err := <-serveError:
		return err
	case <-time.After(250 * time.Millisecond):
		return nil
	}
}

// Shutdown exits the server gracefully.
func (s *APIServer) Shutdown() {
	s.logger.Debug("Shutting down")

	s.Lock()
	s.isShuttingDown = true
	s.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.httpServer.Shutdown(ctx); err != nil {
		// Just warn because we are shutting down the server anyway.
		s.logger.Warn("Got error on httpServer shutdown", zap.Error(err))
	}
}

// mountPatchTree registers the launcher-facing file routes and makes sure
// the manifest reflects the files on disk. Manifest generation reads every
// byte of the tree (about 5 GB for ZZ), so it runs in the background and only
// when a file is newer than the manifest; the manifest route answers 503
// until the first one exists.
func (s *APIServer) mountPatchTree(mux *http.ServeMux) {
	root := s.erupeConfig.API.PatchTree.Root
	r := subRouter{mux: mux}
	r.handle(http.MethodGet, "/mhf_file.php", patchtree.ManifestHandler(root))
	// A prefix route rather than the "GET /dat/" pattern: a file server owns
	// the path and answers its own 404, and the prefix also catches the
	// launcher's backslash-separated form ("/dat\…").
	r.mux.Handle("/"+patchtree.FilesDir+"/", patchtree.FilesHandler(root))

	stale, err := patchtree.Stale(root)
	if err != nil {
		s.logger.Warn("Patch tree: cannot read root; files will not be served",
			zap.String("root", root), zap.Error(err))
		return
	}
	s.logger.Info("Patch tree: serving game files",
		zap.String("root", root), zap.String("advertised", s.erupeConfig.API.PatchServer))
	if !stale {
		return
	}
	go func() {
		s.logger.Info("Patch tree: manifest missing or out of date, regenerating", zap.String("root", root))
		start := time.Now()
		n, err := patchtree.Generate(root)
		if err != nil {
			s.logger.Error("Patch tree: manifest generation failed", zap.Error(err))
			return
		}
		s.logger.Info("Patch tree: manifest regenerated",
			zap.Int("files", n), zap.Duration("took", time.Since(start).Round(time.Millisecond)))
	}()
}
