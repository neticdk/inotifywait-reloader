// Package reload tells a service to reload its configuration, either with an
// HTTP request or with SIGHUP.
package reload

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/neticdk/inotifywait-reloader/internal/config"
)

// maxDrain is how much of a response body is read so that the connection
// can be reused.
const maxDrain = 64 << 10

// HTTP returns a function that sends the reload request until the service
// answers with the expected status code or the attempts run out.
func HTTP(logger *slog.Logger, cfg config.HTTP) func(context.Context) error {
	return func(ctx context.Context) error {
		for attempt := 1; attempt <= cfg.Attempts; attempt++ {
			status, err := send(ctx, cfg.Timeout, cfg.Method, cfg.URL)
			if err == nil && status == cfg.StatusCode {
				logger.InfoContext(ctx, "reload request succeeded", "attempt", attempt, "status", status)
				return nil
			}
			logger.WarnContext(ctx, "reload request failed", "attempt", attempt, "status", status, "error", err)
			if attempt == cfg.Attempts {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(cfg.RetryDelay):
			}
		}
		return fmt.Errorf("reload request failed after %d attempts", cfg.Attempts)
	}
}

// send uses the transport directly, so a redirect is not followed and its
// Location is not parsed: its status is compared with REQ_STATUS_CODE like
// any other. Unlike http.Client errors, transport errors do not name the URL,
// which can hold credentials.
func send(ctx context.Context, timeout time.Duration, method, target string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, target, http.NoBody)
	if err != nil {
		return 0, err
	}
	// http.Client would send the user information of the URL as basic auth.
	if u := req.URL.User; u != nil {
		password, _ := u.Password()
		req.SetBasicAuth(u.Username(), password)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrain))
	return resp.StatusCode, nil
}
