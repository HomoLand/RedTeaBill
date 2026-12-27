package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config holds runtime settings loaded from environment variables.
// Defaults are safe for Kubernetes restricted Pod Security Standards.
type Config struct {
	ListenAddr        string
	DataDir           string
	DBDriver          string
	DBDSN             string
	MasterKey         string
	BaseCurrency      string
	AdminUsername     string
	AdminPassword     string
	CookieSecure      string // auto | true | false
	MetricsAuthMode   string // none | bearer
	MetricsBearerToken string
	SSOMode           string // disabled | header | oidc
	SSOHeaderUser     string
	SSOHeaderEmail    string
	SSOTrustedProxies string
	SyncTickSeconds   int
	LogLevel          string
	DemoMode          bool
}

func Load() Config {
	dataDir := getEnv("DATA_DIR", defaultDataDir())
	driver := strings.ToLower(getEnv("DB_DRIVER", "sqlite"))
	defaultDSN := filepath.Join(dataDir, "redteabill.db")
	if driver == "postgres" || driver == "postgresql" {
		driver = "postgres"
		defaultDSN = ""
	} else {
		driver = "sqlite"
	}

	tick := 60
	if v := getEnv("SYNC_TICK_SECONDS", "60"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 5 {
			tick = n
		}
	}

	demoRaw := strings.ToLower(getEnv("DEMO_MODE", "false"))
	demoMode := demoRaw == "true" || demoRaw == "1" || demoRaw == "yes"

	return Config{
		ListenAddr:         getEnv("LISTEN_ADDR", ":8080"),
		DataDir:            dataDir,
		DBDriver:           driver,
		DBDSN:              getEnv("DB_DSN", defaultDSN),
		MasterKey:          os.Getenv("MASTER_KEY"),
		BaseCurrency:       strings.ToUpper(getEnv("BASE_CURRENCY", "CNY")),
		AdminUsername:      os.Getenv("ADMIN_USERNAME"),
		AdminPassword:      os.Getenv("ADMIN_PASSWORD"),
		CookieSecure:       strings.ToLower(getEnv("COOKIE_SECURE", "auto")),
		MetricsAuthMode:    strings.ToLower(getEnv("METRICS_AUTH_MODE", "none")),
		MetricsBearerToken: os.Getenv("METRICS_BEARER_TOKEN"),
		SSOMode:            strings.ToLower(getEnv("SSO_MODE", "disabled")),
		SSOHeaderUser:      getEnv("SSO_HEADER_USER", "Remote-User"),
		SSOHeaderEmail:     getEnv("SSO_HEADER_EMAIL", "Remote-Email"),
		SSOTrustedProxies:  getEnv("SSO_TRUSTED_PROXIES", "127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,fc00::/7"),
		SyncTickSeconds:    tick,
		LogLevel:           strings.ToLower(getEnv("LOG_LEVEL", "info")),
		DemoMode:           demoMode,
	}
}

func defaultDataDir() string {
	if info, err := os.Stat("/data"); err == nil && info.IsDir() {
		return "/data"
	}
	return "./data"
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
