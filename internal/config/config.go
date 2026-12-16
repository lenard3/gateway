package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"reflect"

	"github.com/goccy/go-yaml"
	"github.com/joho/godotenv"
)

const defaultEnvFile = ".env"
const defaultConfigFile = "config.yaml"
const defaultServerAddr = ":9000"
const defaultLogLevel = "info"
const defaultReadTimeout = "10s"
const defaultWriteTimeout = "10s"
const defaultShutdownTimeout = "15s"
const defaultRequestTimeout = "15s"
const defaultAccessTTL = "15m"
const defaultRefreshTTL = "24h"

const addrKey = "Addr"
const loglevelKey = "LogLevel"
const readtimeoutKey = "ReadTimeout"
const writetimeoutKey = "WriteTimeout"
const shutdownTimeoutKey = "ShutdownTimeout"
const requestTimeoutKey = "RequestTimeout"
const accessttlKey = "AccessTTL"
const refreshttlKey = "RefreshTTL"

type Config struct {
	ConfigFile  string
	DatabaseURL string
	RedisURL    string
	JWTSecret   string
	Server      Server `yaml:"server"`
	JWT         JWT    `yaml:"jwt"`
}

type Server struct {
	Addr            string `yaml:"addr"`
	LogLevel        string `yaml:"log_level"`
	ReadTimeout     string `yaml:"read_timeout"`
	WriteTimeout    string `yaml:"write_timeout"`
	ShutdownTimeout string `yaml:"shutdown_timeout"`
	RequestTimeout  string `yaml:"request_timeout"`
}

type JWT struct {
	AccessTTL  string `yaml:"access_ttl"`
	RefreshTTL string `yaml:"refresh_ttl"`
}

// Load tries to load all the env vars.
// Also reads config file for Server settings.
// Sets standard values for non set server variables
// Returns filled config, error
func Load() (*Config, error) {
	err := godotenv.Load(defaultEnvFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			slog.Warn("No .env file found. Trying to load vars from environment itself.")
		} else {
			return nil, fmt.Errorf("failed to load environment: %w", err)
		}
	}
	c := Config{}
	var ok bool

	c.ConfigFile, ok = os.LookupEnv("CONFIG_FILE")
	if !ok {
		c.ConfigFile = defaultConfigFile
	}

	c.DatabaseURL, ok = os.LookupEnv("DATABASE_URL")
	if !ok {
		return nil, fmt.Errorf("error reading `DATABASE_URL`")
	}

	c.RedisURL, ok = os.LookupEnv("REDIS_URL")
	if !ok {
		return nil, fmt.Errorf("error reading `REDIS_URL`")
	}

	c.JWTSecret, ok = os.LookupEnv("JWT_SECRET")
	if !ok {
		return nil, fmt.Errorf("error reading `JWT_SECRET`")
	}

	// reading server section of config.yaml file
	data, err := os.ReadFile(c.ConfigFile)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	errUn := yaml.Unmarshal(data, &c)
	if errUn != nil {
		return nil, fmt.Errorf("parse config: %w", errUn)
	}

	if err := loopDefaults(c.Server, c.setServerDefaults); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	if err := loopDefaults(c.JWT, c.setJWTDefaults); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	return &c, nil
}

// loopDefaults takes the config struct and pulls key and value name from struct.
// It unpacks the Config struct and passes each key and value to a handler func given as a param.
func loopDefaults[T Server | JWT](target T, fn func(name string, value string) error) error {
	// reflect correct struct into value to be iterated
	v := reflect.ValueOf(target)
	for i := 0; i < v.NumField(); i++ {
		field := v.Field(i)
		name := v.Type().Field(i).Name

		var value string
		// Check if field.Interface can be used without a panic
		// Casts Interface or Field itself to a string to use for iteration
		if field.CanInterface() {
			value = fmt.Sprintf("%v", field.Interface())
		} else {
			value = fmt.Sprintf("%v", field)
		}

		if err := fn(name, value); err != nil {
			return fmt.Errorf("parse config: %w", err)
		}
	}
	return nil
}

// setJWTDefaults takes JWT specific key|value and checks whether the value is set or sets default
// returns error on unknown key
func (c *Config) setJWTDefaults(key string, value string) error {
	switch key {
	case accessttlKey:
		if value == "" {
			c.JWT.AccessTTL = defaultAccessTTL
		}
	case refreshttlKey:
		if value == "" {
			c.JWT.RefreshTTL = defaultRefreshTTL
		}
	default:
		return fmt.Errorf("invalid key: %s", key)
	}
	return nil
}

// setServerDefaults takes Server struct key|value and checks existence or assigns the default value.
// returns error on unknown key
func (c *Config) setServerDefaults(key string, value string) error {
	switch key {
	case addrKey:
		if value == "" {
			c.Server.Addr = defaultServerAddr
		}
	case loglevelKey:
		if value == "" {
			c.Server.LogLevel = defaultLogLevel
		}
	case readtimeoutKey:
		if value == "" {
			c.Server.ReadTimeout = defaultReadTimeout
		}
	case writetimeoutKey:
		if value == "" {
			c.Server.WriteTimeout = defaultWriteTimeout
		}
	case shutdownTimeoutKey:
		if value == "" {
			c.Server.ShutdownTimeout = defaultShutdownTimeout
		}
	case requestTimeoutKey:
		if value == "" {
			c.Server.RequestTimeout = defaultRequestTimeout
		}
	default:
		return fmt.Errorf("invalid key: %s", key)
	}
	return nil
}
