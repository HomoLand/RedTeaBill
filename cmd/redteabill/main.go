package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/HomoLand/RedTeaBill/internal/api"
	"github.com/HomoLand/RedTeaBill/internal/auth"
	"github.com/HomoLand/RedTeaBill/internal/buildinfo"
	"github.com/HomoLand/RedTeaBill/internal/collector"
	"github.com/HomoLand/RedTeaBill/internal/collector/ai"
	"github.com/HomoLand/RedTeaBill/internal/collector/aliyun"
	"github.com/HomoLand/RedTeaBill/internal/collector/aws"
	"github.com/HomoLand/RedTeaBill/internal/collector/azure"
	"github.com/HomoLand/RedTeaBill/internal/collector/cloud_extras"
	"github.com/HomoLand/RedTeaBill/internal/collector/cloudflare"
	"github.com/HomoLand/RedTeaBill/internal/collector/ctyun"
	"github.com/HomoLand/RedTeaBill/internal/collector/gcp"
	"github.com/HomoLand/RedTeaBill/internal/collector/huawei"
	"github.com/HomoLand/RedTeaBill/internal/collector/registrar"
	"github.com/HomoLand/RedTeaBill/internal/collector/tencent"
	"github.com/HomoLand/RedTeaBill/internal/collector/vpspanel"
	"github.com/HomoLand/RedTeaBill/internal/config"
	"github.com/HomoLand/RedTeaBill/internal/crypto"
	"github.com/HomoLand/RedTeaBill/internal/currency"
	"github.com/HomoLand/RedTeaBill/internal/db"
)

func parseLogLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func runHealthcheck(listenAddr string) int {
	port := "8080"
	if _, p, err := net.SplitHostPort(listenAddr); err == nil && p != "" {
		port = p
	} else if strings.HasPrefix(listenAddr, ":") && len(listenAddr) > 1 {
		port = listenAddr[1:]
	}
	cli := &http.Client{Timeout: 3 * time.Second}
	resp, err := cli.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return 1
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func main() {
	cfg := config.Load()
	bi := buildinfo.Current()
	for _, arg := range os.Args[1:] {
		if arg == "--healthcheck" {
			os.Exit(runHealthcheck(cfg.ListenAddr))
		}
		if arg == "--version" || arg == "-version" || arg == "-v" {
			fmt.Println(bi.String())
			os.Exit(0)
		}
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: parseLogLevel(cfg.LogLevel)}))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Ensure AES-256-GCM master key (env or auto-generated <DATA_DIR>/.master.key mode 0600)
	masterKey, err := crypto.LoadOrCreateMasterKey(cfg.MasterKey, cfg.DataDir)
	if err != nil {
		slog.Error("failed to initialize master key", "err", err)
		os.Exit(1)
	}
	cipher, err := crypto.NewCipher(masterKey)
	if err != nil {
		slog.Error("failed to initialize AES-256-GCM cipher", "err", err)
		os.Exit(1)
	}

	// Open SQLite (pure Go) or PostgreSQL
	store, err := db.Open(ctx, cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		slog.Error("failed to open database", "driver", cfg.DBDriver, "err", err)
		os.Exit(1)
	}
	defer func() { _ = store.Close() }()

	// FX currency service
	fx := currency.NewService(store)
	if err := fx.SeedAndLoad(ctx); err != nil {
		slog.Warn("failed to seed exchange rates", "err", err)
	}

	// Auth service & optional env admin bootstrap
	authSvc := auth.NewService(
		store,
		cipher,
		cfg.CookieSecure,
		auth.SSOConfig{
			Mode:           cfg.SSOMode,
			HeaderUser:     cfg.SSOHeaderUser,
			HeaderEmail:    cfg.SSOHeaderEmail,
			TrustedProxies: cfg.SSOTrustedProxies,
		},
		auth.MetricsAuthConfig{
			Mode:        cfg.MetricsAuthMode,
			BearerToken: cfg.MetricsBearerToken,
		},
	)
	if err := authSvc.BootstrapAdmin(ctx, cfg.AdminUsername, cfg.AdminPassword); err != nil {
		slog.Error("failed to bootstrap admin user", "err", err)
		os.Exit(1)
	}

	// Register modular collectors
	reg := collector.NewRegistry()
	rdapCol := registrar.NewRDAP()
	reg.Register(aws.New())
	reg.Register(gcp.New())
	reg.Register(aliyun.New())
	reg.Register(tencent.New())
	reg.Register(huawei.New())
	reg.Register(ctyun.New())
	reg.Register(azure.New())
	reg.Register(cloud_extras.NewDigitalOcean())
	reg.Register(cloud_extras.NewVultr())
	reg.Register(cloud_extras.NewLinode())
	reg.Register(cloud_extras.NewHetzner())
	reg.Register(cloudflare.New())
	reg.Register(vpspanel.NewVirtFusion())
	reg.Register(vpspanel.NewVirtualizor())
	reg.Register(registrar.NewSpaceship())
	reg.Register(registrar.NewDynadot())
	reg.Register(registrar.NewSav())
	reg.Register(rdapCol)
	reg.Register(ai.NewOpenAI())
	reg.Register(ai.NewOpenRouter())
	reg.Register(ai.NewDeepSeek())
	reg.Register(ai.NewSiliconFlow())
	reg.Register(ai.NewMoonshot())
	reg.Register(ai.NewCustomAI())

	srv := api.NewServer(store, cipher, fx, authSvc, reg, rdapCol, cfg.BaseCurrency)
	srv.DemoMode = cfg.DemoMode
	if cfg.DemoMode {
		if err := srv.SeedDemoData(ctx); err != nil {
			slog.Warn("failed to seed demo data", "err", err)
		}
	}
	schedDone := srv.StartScheduler(ctx, cfg.SyncTickSeconds)

	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.NewRouter(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		slog.Info("RedTeaBill server listening", "addr", cfg.ListenAddr, "db", cfg.DBDriver, "data_dir", cfg.DataDir, "version", bi.Version, "commit", bi.Commit)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server error", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down RedTeaBill server")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	select {
	case <-schedDone:
	case <-shutdownCtx.Done():
		slog.Warn("scheduler did not finish before shutdown deadline")
	}
	srv.WaitBackground()
}
