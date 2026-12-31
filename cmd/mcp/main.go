package main

import (
	"context"
	"crypto/subtle"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/je4/utils/v2/pkg/zLogger"
	"github.com/je4/zsync/v2/pkg/zotero/client"
	"github.com/mash/go-accesslog"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
)

type alogger struct {
	handle *os.File
}

func (l alogger) Log(record accesslog.LogRecord) {
	_, _ = fmt.Fprintf(l.handle, "%s [%s] \"%s %s %s\" %d %d\n",
		record.Host,
		time.Now().Format(time.RFC3339),
		record.Method,
		record.Uri,
		record.Protocol,
		record.Status,
		record.Size,
	)
}

func createLogger(logfile string, loglevel string) (zLogger.ZLogger, *os.File) {
	var out io.Writer = os.Stderr
	var lf *os.File
	if logfile != "" {
		var err error
		lf, err = os.OpenFile(logfile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			log.Printf("cannot open logfile %v: %v", logfile, err)
		} else {
			out = lf
		}
	}
	output := zerolog.ConsoleWriter{Out: out, TimeFormat: time.RFC3339}
	logger := zerolog.New(output).With().Timestamp().Logger().Level(zLogger.LogLevel(loglevel))
	return &logger, lf
}

func bearerAuthMiddleware(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	expected := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if subtle.ConstantTimeCompare(got, expected) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="zotero-mcp"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func newHTTPHandler(cfg Config, mcpServer *mcp.Server) http.Handler {
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return mcpServer
	}, &mcp.StreamableHTTPOptions{
		Stateless:                  cfg.Stateless,
		JSONResponse:               cfg.JSONResponse,
		DisableLocalhostProtection: cfg.DisableLocalhostProtection,
	})

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"status":   "ok",
			"service":  cfg.Service,
			"endpoint": cfg.Path,
			"readOnly": cfg.ReadOnly,
		}
		_ = json.MarshalWrite(w, resp)
	})

	protectedMCP := bearerAuthMiddleware(cfg.AuthToken, mcpHandler)
	mux.Handle(cfg.Path, protectedMCP)
	if cfg.Path != "/" {
		trimmed := strings.TrimSuffix(cfg.Path, "/")
		if trimmed != "" {
			mux.Handle(trimmed+"/", protectedMCP)
		}
	}
	return mux
}

func initZoteroClient(ctx context.Context, cfg Config, logger zLogger.ZLogger) (*client.Client, error) {
	if isDetectAPIKey(cfg.Apikey) {
		zotClient, err := client.NewClient(ctx, cfg.Endpoint, "", logger)
		if err != nil {
			return nil, fmt.Errorf("cannot create zotero client for local key detection: %w", err)
		}
		if logger != nil {
			logger.Info().Msgf("detecting local zotero API key via %s (please confirm the Zotero popup if shown)", cfg.Endpoint)
		}
		authCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		key, err := zotClient.AuthorizeLocal(authCtx, cfg.Service)
		if err != nil {
			return nil, fmt.Errorf("cannot detect local zotero API key: %w", err)
		}
		if key == "" {
			return nil, fmt.Errorf("local zotero authorization returned an empty API key")
		}
		if logger != nil {
			logger.Info().Msgf("detected local zotero API key via %s (serverId=%s)", cfg.Endpoint, zotClient.GetServerId())
		}
		return zotClient, nil
	}

	return client.NewClient(ctx, cfg.Endpoint, cfg.Apikey, logger)
}

func main() {
	defaultCfgPath := defaultConfigPath()
	cfgHelp := "path to optional TOML config file (default ~/.zoteromcp/zoteromcp.toml if present)"
	if defaultCfgPath != "" {
		cfgHelp = fmt.Sprintf("path to optional TOML config file (default %s if present)", defaultCfgPath)
	}
	cfgFile := flag.String("c", "", cfgHelp)
	stdio := flag.Bool("stdio", false, "run MCP server over stdio instead of Streamable HTTP(S)")
	listen := flag.String("listen", "", "listen address (overrides config, default 127.0.0.1:8080)")
	mcpPath := flag.String("path", "", "HTTP path for the MCP endpoint (overrides config, default /mcp)")
	endpoint := flag.String("endpoint", "", "Zotero API endpoint URL (overrides config, default https://api.zotero.org)")
	apiKey := flag.String("apikey", "", "Zotero API key, or \"detect\" for local Zotero authorization (overrides config and ZOTERO_API_KEY env)")
	defaultGroup := flag.Int64("group", 0, "optional default Zotero group ID (overrides config)")
	readOnly := flag.Bool("readonly", false, "force read-only mode (disable write and delete tools; read-only is already the default)")
	stateless := flag.Bool("stateless", false, "run Streamable HTTP transport in stateless mode")
	tlsEnabled := flag.Bool("tls", false, "enable HTTPS (requires -cert and -key or config values)")
	certChain := flag.String("cert", "", "path to TLS certificate chain file")
	privateKey := flag.String("key", "", "path to TLS private key file")
	authToken := flag.String("auth-token", "", "optional Bearer token required for MCP HTTP(S) requests (overrides config and MCP_AUTH_TOKEN env)")
	flag.Parse()

	cfg, usedCfgFile, err := resolveConfig(*cfgFile, defaultCfgPath)
	if err != nil {
		log.Fatalf("error loading config: %v", err)
	}

	if *stdio {
		cfg.Transport = "stdio"
	}
	if *listen != "" {
		cfg.Listen = *listen
	}
	if *mcpPath != "" {
		cfg.Path = *mcpPath
	}
	if *endpoint != "" {
		cfg.Endpoint = *endpoint
	}
	if *apiKey != "" {
		cfg.Apikey = *apiKey
	} else if cfg.Apikey == "" {
		cfg.Apikey = os.Getenv("ZOTERO_API_KEY")
		if cfg.Apikey == "" {
			cfg.Apikey = readDotEnvValue("ZOTERO_API_KEY", dotEnvCandidates(usedCfgFile)...)
		}
	}
	if *defaultGroup > 0 {
		cfg.DefaultGroupID = *defaultGroup
	}
	if *readOnly {
		cfg.ReadOnly = true
	}
	if *stateless {
		cfg.Stateless = true
	}
	if *tlsEnabled {
		cfg.TLS = true
	}
	if *certChain != "" {
		cfg.CertChain = *certChain
	}
	if *privateKey != "" {
		cfg.PrivateKey = *privateKey
	}
	if *authToken != "" {
		cfg.AuthToken = *authToken
	} else if cfg.AuthToken == "" {
		cfg.AuthToken = os.Getenv("MCP_AUTH_TOKEN")
	}

	if err := cfg.Validate(); err != nil {
		log.Fatalf("invalid configuration: %v", err)
	}

	logger, lf := createLogger(cfg.Logfile, cfg.Loglevel)
	if lf != nil {
		defer lf.Close()
	}
	if usedCfgFile != "" {
		logger.Info().Msgf("loaded config from %s", usedCfgFile)
	}

	zotClient, err := initZoteroClient(context.Background(), cfg, logger)
	if err != nil {
		logger.Fatal().Err(err).Msg("cannot create zotero client")
	}
	if zotClient.CurrentKey != nil && zotClient.CurrentKey.UserId != 0 {
		logger.Info().Msgf("authenticated as user %s (id=%d)", zotClient.CurrentKey.Username, zotClient.CurrentKey.UserId)
	} else if !isDetectAPIKey(cfg.Apikey) {
		logger.Info().Msgf("initialized zotero client against %s without user id (local API or unauthenticated)", cfg.Endpoint)
	}

	zotMCP := NewZoteroMCP(zotClient, cfg.DefaultGroupID, cfg.ReadOnly, logger)
	mcpServer := zotMCP.NewMCPServer("1.0.0")

	if cfg.Transport == "stdio" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		logger.Info().Msgf("Zotero MCP server (%s) running on stdio (readOnly=%v, defaultGroupID=%d)",
			cfg.Service, cfg.ReadOnly, cfg.DefaultGroupID)
		if err := mcpServer.Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
			logger.Fatal().Err(err).Msg("stdio MCP server failed")
		}
		return
	}

	handler := newHTTPHandler(cfg, mcpServer)

	var accessFile *os.File
	if cfg.AccessLog != "" {
		accessFile, err = os.OpenFile(cfg.AccessLog, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0644)
		if err != nil {
			logger.Fatal().Err(err).Msgf("cannot open access log %s", cfg.AccessLog)
		}
		defer accessFile.Close()
		handler = accesslog.NewLoggingHandler(handler, alogger{handle: accessFile})
	}

	server := &http.Server{
		Addr:              cfg.Listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		sigint := make(chan os.Signal, 1)
		signal.Notify(sigint, os.Interrupt, syscall.SIGTERM)
		<-sigint

		logger.Info().Msg("shutdown requested")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			logger.Error().Err(err).Msg("error shutting down server")
		}
	}()

	scheme := "http"
	if cfg.TLS {
		scheme = "https"
	}
	logger.Info().Msgf("Zotero MCP server (%s) listening on %s://%s%s (readOnly=%v, stateless=%v, defaultGroupID=%d)",
		cfg.Service, scheme, cfg.Listen, cfg.Path, cfg.ReadOnly, cfg.Stateless, cfg.DefaultGroupID)

	if cfg.TLS {
		err = server.ListenAndServeTLS(cfg.CertChain, cfg.PrivateKey)
	} else {
		err = server.ListenAndServe()
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Fatal().Err(err).Send()
	}
}
