package reload

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neticdk/go-stdlib/assert"
	"github.com/neticdk/go-stdlib/require"

	"github.com/neticdk/inotifywait-reloader/internal/config"
)

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestHTTPRetriesUntilExpectedStatus(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, r.Method, http.MethodPost)
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	reload := HTTP(discard(), config.HTTP{
		URL: srv.URL, Method: http.MethodPost, Attempts: 5, Timeout: time.Second, StatusCode: http.StatusNoContent,
	})
	require.NoError(t, reload(context.Background()))
	assert.Equal(t, calls.Load(), int32(3))
}

func TestHTTPGivesUp(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	defer srv.Close()

	reload := HTTP(discard(), config.HTTP{
		URL: srv.URL, Method: http.MethodGet, Attempts: 2, Timeout: time.Second, StatusCode: http.StatusOK,
	})
	require.Error(t, reload(context.Background()))
	assert.Equal(t, calls.Load(), int32(2))
}

func TestHTTPStopsOnCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	reload := HTTP(discard(), config.HTTP{
		URL: srv.URL, Method: http.MethodGet, Attempts: 5, RetryDelay: time.Hour, Timeout: time.Second, StatusCode: http.StatusOK,
	})
	require.Error(t, reload(ctx))
}

func TestHTTPDoesNotFollowRedirects(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Redirect(w, r, "/elsewhere", http.StatusSeeOther)
	}))
	defer srv.Close()

	reload := HTTP(discard(), config.HTTP{
		URL: srv.URL, Method: http.MethodPost, Attempts: 1, Timeout: time.Second, StatusCode: http.StatusSeeOther,
	})
	require.NoError(t, reload(context.Background()))
	assert.Equal(t, calls.Load(), int32(1))
}

func TestHTTPLogsNoCredentials(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	addr := srv.Listener.Addr().String()
	srv.Close()

	var logs bytes.Buffer
	reload := HTTP(slog.New(slog.NewTextHandler(&logs, nil)), config.HTTP{
		URL: "http://user:s3cret@" + addr + "/-/reload?token=t0ken", Method: http.MethodGet,
		Attempts: 1, Timeout: time.Second, StatusCode: http.StatusOK,
	})
	require.Error(t, reload(context.Background()))
	assert.NotContains(t, logs.String(), "s3cret")
	assert.NotContains(t, logs.String(), "t0ken")
}

func TestHTTPRedirectWithBadLocation(t *testing.T) {
	for name, loc := range map[string]string{
		"bad path escape": "/l%zz/login?token=l0cs3cret",
		"bad host":        "http://[::1/login?token=l0cs3cret",
	} {
		t.Run(name, func(t *testing.T) { redirectCase(t, loc) })
	}
}

func redirectCase(t *testing.T, loc string) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header()["Location"] = []string{loc}
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()

	var logs bytes.Buffer
	reload := HTTP(slog.New(slog.NewTextHandler(&logs, nil)), config.HTTP{
		URL: srv.URL, Method: http.MethodGet, Attempts: 1, Timeout: time.Second, StatusCode: http.StatusFound,
	})
	require.NoError(t, reload(context.Background()))
	assert.NotContains(t, logs.String(), "l0cs3cret")
}

func TestHTTPSendsBasicAuthFromURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "u" || pass != "p@ss" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()

	reload := HTTP(discard(), config.HTTP{
		URL: strings.Replace(srv.URL, "://", "://u:p%40ss@", 1), Method: http.MethodGet,
		Attempts: 1, Timeout: time.Second, StatusCode: http.StatusOK,
	})
	require.NoError(t, reload(context.Background()))
}

func TestHTTPTimesOutEachAttempt(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			<-r.Context().Done()
		}
	}))
	defer srv.Close()

	reload := HTTP(discard(), config.HTTP{
		URL: srv.URL, Method: http.MethodGet, Attempts: 2, Timeout: 200 * time.Millisecond, StatusCode: http.StatusOK,
	})
	require.NoError(t, reload(context.Background()))
	assert.Equal(t, calls.Load(), int32(2))
}
