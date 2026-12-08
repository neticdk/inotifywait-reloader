// Package config reads the configuration of the reloader from environment
// variables.
package config

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// The reload methods.
const (
	MethodHTTP   = "HTTP"
	MethodSIGHUP = "SIGHUP"
)

// Config is the configuration of the reloader.
type Config struct {
	// Method is MethodHTTP or MethodSIGHUP.
	Method string
	// WatchPaths are the files and directories to watch. They can hold
	// wildcards.
	WatchPaths []string
	// HTTP holds the settings of MethodHTTP.
	HTTP HTTP
	// ServicePattern matches the command lines of the processes that
	// MethodSIGHUP signals.
	ServicePattern *regexp.Regexp
}

// HTTP holds the settings of the reload request.
type HTTP struct {
	// URL is the reload endpoint.
	URL string
	// Method is GET or POST.
	Method string
	// Attempts is how many requests are sent before the reload fails.
	Attempts int
	// RetryDelay is the wait between attempts.
	RetryDelay time.Duration
	// Timeout limits each attempt.
	Timeout time.Duration
	// StatusCode is the status that marks the reload as successful.
	StatusCode int
}

// Load reads the configuration through getenv, which is os.Getenv outside
// tests.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		Method: strings.ToUpper(envOr(getenv, "RELOAD_METHOD", MethodHTTP)),
		WatchPaths: strings.FieldsFunc(getenv("WATCH_PATHS"), func(r rune) bool {
			return r == ',' || unicode.IsSpace(r)
		}),
	}
	if len(cfg.WatchPaths) == 0 {
		return cfg, errors.New("WATCH_PATHS must list at least one path")
	}

	switch cfg.Method {
	case MethodHTTP:
		var err error
		cfg.HTTP, err = loadHTTP(getenv)
		return cfg, err
	case MethodSIGHUP:
		name := getenv("SERVICE_NAME")
		if name == "" {
			return cfg, errors.New("SERVICE_NAME is required when RELOAD_METHOD is SIGHUP")
		}
		// SERVICE_NAME must match from the start of the command line.
		re, err := regexp.Compile("^(?:" + name + ")")
		if err != nil {
			return cfg, fmt.Errorf("SERVICE_NAME is not a valid regular expression: %w", err)
		}
		cfg.ServicePattern = re
		return cfg, nil
	default:
		return cfg, fmt.Errorf("RELOAD_METHOD %q is not HTTP or SIGHUP", cfg.Method)
	}
}

// hasScheme matches a URL that starts with a scheme. Like curl, a URL
// without one is taken as http, even when "://" appears later in it.
var hasScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)

func loadHTTP(getenv func(string) string) (HTTP, error) {
	h := HTTP{
		URL:    getenv("REQ_URL"),
		Method: strings.ToUpper(envOr(getenv, "REQ_METHOD", http.MethodGet)),
	}
	if h.URL == "" {
		return h, errors.New("REQ_URL is required when RELOAD_METHOD is HTTP")
	}
	if !hasScheme.MatchString(h.URL) {
		h.URL = "http://" + h.URL
	}
	// The error from url.Parse holds the URL, which can hold credentials,
	// so it is not passed on.
	u, err := url.Parse(h.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return h, errors.New("REQ_URL is not an http or https URL")
	}
	if h.Method != http.MethodGet && h.Method != http.MethodPost {
		return h, fmt.Errorf("REQ_METHOD %q is not GET or POST", h.Method)
	}

	var delay, timeout int
	if h.Attempts, err = envInt(getenv, "REQ_RETRY_COUNT", 5, 1, math.MaxInt); err != nil {
		return h, err
	}
	if delay, err = envInt(getenv, "REQ_RETRY_DELAY", 5, 0, maxSeconds); err != nil {
		return h, err
	}
	if timeout, err = envInt(getenv, "REQ_TIMEOUT", 10, 1, maxSeconds); err != nil {
		return h, err
	}
	if h.StatusCode, err = envInt(getenv, "REQ_STATUS_CODE", http.StatusOK, minStatus, maxStatus); err != nil {
		return h, err
	}
	h.RetryDelay = time.Duration(delay) * time.Second
	h.Timeout = time.Duration(timeout) * time.Second
	return h, nil
}

func envOr(getenv func(string) string, name, def string) string {
	if v := getenv(name); v != "" {
		return v
	}
	return def
}

// The ranges of the numeric settings. The limit on seconds also catches a
// value meant as milliseconds.
const (
	maxSeconds = 3600
	minStatus  = 100
	maxStatus  = 599
)

func envInt(getenv func(string) string, name string, def, minimum, maximum int) (int, error) {
	s := getenv(name)
	if s == "" {
		return def, nil
	}
	v, err := strconv.Atoi(s)
	if err != nil || v < minimum || v > maximum {
		return 0, fmt.Errorf("%s must be an integer from %d to %d, got %q", name, minimum, maximum, s)
	}
	return v, nil
}
