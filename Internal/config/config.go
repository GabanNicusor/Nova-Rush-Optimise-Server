package config

import (
	"time"

	"github.com/spf13/viper"
)

type Config struct {
	Env          string
	Addr         string
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	IdleTimeout  time.Duration
	LogLevel     string
	RateLimitReq int
	RateLimitDur time.Duration
	MetricsPath  string
	EnablePprof  bool
}

func Load() (*Config, error) {
	viper.SetDefault("ENV", "development")
	viper.SetDefault("ADDR", ":5555")
	viper.SetDefault("READ_TIMEOUT", "10s")
	viper.SetDefault("WRITE_TIMEOUT", "10s")
	viper.SetDefault("IDLE_TIMEOUT", "120s")
	viper.SetDefault("LOG_LEVEL", "info")
	viper.SetDefault("RATE_LIMIT_REQ", 100)
	viper.SetDefault("RATE_LIMIT_DUR", "1m")
	viper.SetDefault("METRICS_PATH", "/metrics")
	viper.AutomaticEnv()

	cfg := &Config{}
	cfg.Env = viper.GetString("ENV")
	cfg.Addr = viper.GetString("ADDR")
	cfg.LogLevel = viper.GetString("LOG_LEVEL")
	cfg.MetricsPath = viper.GetString("METRICS_PATH")

	cfg.ReadTimeout, _ = time.ParseDuration(viper.GetString("READ_TIMEOUT"))
	cfg.WriteTimeout, _ = time.ParseDuration(viper.GetString("WRITE_TIMEOUT"))
	cfg.IdleTimeout, _ = time.ParseDuration(viper.GetString("IDLE_TIMEOUT"))
	cfg.RateLimitReq = viper.GetInt("RATE_LIMIT_REQ")
	cfg.RateLimitDur, _ = time.ParseDuration(viper.GetString("RATE_LIMIT_DUR"))

	return cfg, nil
}
