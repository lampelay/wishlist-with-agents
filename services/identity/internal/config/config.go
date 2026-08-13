// Package config builds the runtime configuration from environment
// variables. The schema is validated at startup; the service refuses
// to boot when required values are missing. No os.Getenv is used
// outside this package.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the aggregated runtime configuration.
type Config struct {
	Service   string
	Version   string
	Env       string
	LogLevel  string

	// HTTP listener.
	HTTPListen      string
	ShutdownTimeout time.Duration

	// Postgres.
	Postgres PostgresConfig

	// Redis.
	Redis RedisConfig

	// Kafka / Redpanda.
	Kafka KafkaConfig

	// OTLP.
	OTLP OTLPConfig

	// Session.
	SessionTTL       time.Duration
	PasswordResetTTL time.Duration

	// Rate limit on login.
	LoginRateLimitMax    int
	LoginRateLimitWindow time.Duration

	// Identity service audience for self-validation (internal-jwt).
	InternalAudience string

	// JWKS issuer ("iss" claim).
	Issuer string
}

// PostgresConfig is the Postgres connection configuration.
type PostgresConfig struct {
	URL             string
	MaxConns        int
	MinConns        int
	MaxConnLifetime time.Duration
	MaxConnIdleTime time.Duration
}

// RedisConfig is the Redis connection configuration.
type RedisConfig struct {
	URL string
}

// KafkaConfig is the broker configuration.
type KafkaConfig struct {
	Brokers       []string
	Topic         string
	WriteTimeout  time.Duration
	ReadTimeout   time.Duration
	BatchSize     int
	BatchInterval time.Duration
}

// OTLPConfig is the OTLP exporter configuration.
type OTLPConfig struct {
	Endpoint string
	Insecure bool
	Ratio    float64
}

// Load reads the environment and returns a validated Config.
func Load() (*Config, error) {
	cfg := &Config{
		Service:             getEnv("SERVICE_NAME", "identity"),
		Version:             getEnv("SERVICE_VERSION", "dev"),
		Env:                 getEnv("APP_ENV", "local"),
		LogLevel:            getEnv("LOG_LEVEL", "info"),
		HTTPListen:          getEnv("HTTP_LISTEN", ":8080"),
		ShutdownTimeout:     getDuration("SHUTDOWN_TIMEOUT", 30*time.Second),
		SessionTTL:          getDuration("SESSION_TTL", 14*24*time.Hour),
		PasswordResetTTL:    getDuration("PASSWORD_RESET_TTL", 30*time.Minute),
		LoginRateLimitMax:   getInt("LOGIN_RATELIMIT_MAX", 5),
		LoginRateLimitWindow: getDuration("LOGIN_RATELIMIT_WINDOW", 15*time.Minute),
		InternalAudience:    getEnv("INTERNAL_AUDIENCE", "identity"),
		Issuer:              getEnv("JWT_ISSUER", "identity"),
	}
	pg, err := loadPostgres()
	if err != nil {
		return nil, err
	}
	cfg.Postgres = pg
	rd, err := loadRedis()
	if err != nil {
		return nil, err
	}
	cfg.Redis = rd
	kf, err := loadKafka()
	if err != nil {
		return nil, err
	}
	cfg.Kafka = kf
	cfg.OTLP = OTLPConfig{
		Endpoint: getEnv("OTLP_ENDPOINT", ""),
		Insecure: getBool("OTLP_INSECURE", true),
		Ratio:    getFloat("OTLP_SAMPLE_RATIO", 1.0),
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate runs cross-field checks on the loaded config.
func (c *Config) Validate() error {
	if c.HTTPListen == "" {
		return errors.New("HTTP_LISTEN is required")
	}
	if c.Postgres.URL == "" {
		return errors.New("DATABASE_URL is required")
	}
	if c.Redis.URL == "" {
		return errors.New("REDIS_URL is required")
	}
	if len(c.Kafka.Brokers) == 0 {
		return errors.New("KAFKA_BROKERS is required")
	}
	if c.SessionTTL <= 0 {
		return errors.New("SESSION_TTL must be positive")
	}
	if c.PasswordResetTTL <= 0 {
		return errors.New("PASSWORD_RESET_TTL must be positive")
	}
	if c.LoginRateLimitMax <= 0 {
		return errors.New("LOGIN_RATELIMIT_MAX must be positive")
	}
	if c.OTLP.Ratio < 0 || c.OTLP.Ratio > 1 {
		return errors.New("OTLP_SAMPLE_RATIO must be in [0,1]")
	}
	return nil
}

func loadPostgres() (PostgresConfig, error) {
	pg := PostgresConfig{
		URL:             getEnv("DATABASE_URL", ""),
		MaxConns:        getInt("POSTGRES_MAX_CONNS", 10),
		MinConns:        getInt("POSTGRES_MIN_CONNS", 1),
		MaxConnLifetime: getDuration("POSTGRES_MAX_CONN_LIFETIME", 30*time.Minute),
		MaxConnIdleTime: getDuration("POSTGRES_MAX_CONN_IDLE_TIME", 5*time.Minute),
	}
	if _, err := url.Parse(pg.URL); err != nil {
		return pg, fmt.Errorf("DATABASE_URL parse: %w", err)
	}
	return pg, nil
}

func loadRedis() (RedisConfig, error) {
	r := RedisConfig{URL: getEnv("REDIS_URL", "")}
	if _, err := url.Parse(r.URL); err != nil {
		return r, fmt.Errorf("REDIS_URL parse: %w", err)
	}
	return r, nil
}

func loadKafka() (KafkaConfig, error) {
	brokers := getEnv("KAFKA_BROKERS", "")
	if brokers == "" {
		return KafkaConfig{}, nil
	}
	parts := strings.Split(brokers, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return KafkaConfig{
		Brokers:       out,
		Topic:         getEnv("KAFKA_TOPIC", "identity.events.v1"),
		WriteTimeout:  getDuration("KAFKA_WRITE_TIMEOUT", 5*time.Second),
		ReadTimeout:   getDuration("KAFKA_READ_TIMEOUT", 5*time.Second),
		BatchSize:     getInt("KAFKA_BATCH_SIZE", 100),
		BatchInterval: getDuration("KAFKA_BATCH_INTERVAL", 1*time.Second),
	}, nil
}

func getEnv(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

func getInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func getFloat(key string, def float64) float64 {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			return n
		}
	}
	return def
}

func getBool(key string, def bool) bool {
	if v := os.Getenv(key); v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	return def
}

func getDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}
