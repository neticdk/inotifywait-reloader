package config

import (
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/neticdk/go-stdlib/assert"
	"github.com/neticdk/go-stdlib/require"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"WATCH_PATHS": " /a, /b ,, /c\t/d",
		"REQ_URL":     "http://localhost:9093/-/reload",
	}))
	require.NoError(t, err)
	assert.Equal(t, cfg.WatchPaths, []string{"/a", "/b", "/c", "/d"})
	assert.Equal(t, cfg.Method, MethodHTTP)
	assert.Equal(t, cfg.HTTP, HTTP{
		URL:        "http://localhost:9093/-/reload",
		Method:     http.MethodGet,
		Attempts:   5,
		RetryDelay: 5 * time.Second,
		Timeout:    10 * time.Second,
		StatusCode: http.StatusOK,
	})
}

func TestLoadURLWithoutScheme(t *testing.T) {
	cfg, err := Load(env(map[string]string{"WATCH_PATHS": "/a", "REQ_URL": "localhost:9093/-/reload"}))
	require.NoError(t, err)
	assert.Equal(t, cfg.HTTP.URL, "http://localhost:9093/-/reload")
}

func TestLoadErrorHidesURL(t *testing.T) {
	_, err := Load(env(map[string]string{"WATCH_PATHS": "/a", "REQ_URL": "http://u:s3cr%t@x/"})) // gitleaks:allow -- a fake credential that must not reach the error
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "s3cr")
}

func TestLoadSIGHUP(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"RELOAD_METHOD": "SIGHUP",
		"WATCH_PATHS":   "/etc/config",
		"SERVICE_NAME":  "/bin/prometheus",
	}))
	require.NoError(t, err)
	assert.True(t, cfg.ServicePattern.MatchString("/bin/prometheus --config.file=x"))
	assert.False(t, cfg.ServicePattern.MatchString("sh -c /bin/prometheus"), "the pattern must be anchored at the start")
}

func TestLoadErrors(t *testing.T) {
	base := map[string]string{"WATCH_PATHS": "/a", "REQ_URL": "http://x"}
	tests := map[string]map[string]string{
		"no paths":         {"WATCH_PATHS": " , "},
		"bad method":       {"RELOAD_METHOD": "EXEC"},
		"no url":           {"REQ_URL": ""},
		"ftp url":          {"REQ_URL": "ftp://x/"},
		"url without host": {"REQ_URL": "http://"},
		"bad http method":  {"REQ_METHOD": "DELETE"},
		"zero retries":     {"REQ_RETRY_COUNT": "0"},
		"negative delay":   {"REQ_RETRY_DELAY": "-1"},
		"zero timeout":     {"REQ_TIMEOUT": "0"},
		"text status":      {"REQ_STATUS_CODE": "ok"},
		"status above 599": {"REQ_STATUS_CODE": "600"},
		"huge timeout":     {"REQ_TIMEOUT": "10000000000"},
		"huge delay":       {"REQ_RETRY_DELAY": "3601"},
		"no service":       {"RELOAD_METHOD": "SIGHUP"},
		"bad service expr": {"RELOAD_METHOD": "SIGHUP", "SERVICE_NAME": "("},
	}
	for name, override := range tests {
		t.Run(name, func(t *testing.T) {
			m := maps.Clone(base)
			maps.Copy(m, override)
			_, err := Load(env(m))
			assert.Error(t, err)
		})
	}
}

func TestLoadURLWithoutSchemeButSchemeInQuery(t *testing.T) {
	cfg, err := Load(env(map[string]string{"WATCH_PATHS": "/a", "REQ_URL": "localhost:9093/reload?scope=https://example.com"}))
	require.NoError(t, err)
	assert.Equal(t, cfg.HTTP.URL, "http://localhost:9093/reload?scope=https://example.com")
}
