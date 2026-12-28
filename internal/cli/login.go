package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/envelane/envelane/internal/api"
	"github.com/envelane/envelane/internal/config"
)

func authLogin(e *env) error {
	noBrowser := e.fs.Bool("no-browser", false, "")
	withToken := e.fs.Bool("with-token", false, "")
	host, _ := os.Hostname()
	name := e.fs.String("name", host, "")
	if _, err := e.parse(0, 0); err != nil {
		return err
	}
	settings, err := config.Resolve(e.apiKey, e.apiURL)
	if err != nil {
		return err
	}
	var approval deviceResponse
	switch {
	case settings.KeySource == "flag" || settings.KeySource == "env":
		// An explicit key takes precedence over a prompt.
	case *withToken:
		settings.APIKey, err = readToken(e)
	default:
		if !*noBrowser && !isTerminal(e.io.In) {
			return usagef("use --with-token to read a key from stdin or --no-browser to print a login URL")
		}
		// A previous login selects the API host only. Never send the saved key.
		approval, err = deviceLogin(e, settings.APIURL, deviceName(*name), *noBrowser)
		settings.APIKey = approval.APIKey
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return errors.New("login canceled")
		}
		return err
	}
	if approval.APIKey == "" {
		if err := verify(e, settings); err != nil {
			return err
		}
	}
	if err := config.Save(config.File{APIKey: settings.APIKey, APIURL: settings.APIURL}); err != nil {
		return err
	}
	path, _ := config.Path()
	result := map[string]string{"config": path, "api_url": settings.APIURL}
	target := settings.APIURL
	if approval.APIKey != "" {
		result["tenant_id"], result["tenant_name"], result["key_prefix"] = approval.TenantID, approval.TenantName, approval.KeyPrefix
		target = approval.TenantName + " (" + approval.KeyPrefix + ")"
	}
	return e.outputValue(result, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "Logged in to %s; key saved to %s\n", clean(target), path)
		return err
	})
}

func deviceName(name string) string {
	runes := []rune(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, name))
	return strings.TrimSpace(string(runes[:min(len(runes), 64)]))
}

type deviceChallenge struct {
	DeviceCode string `json:"device_code"`
	UserCode   string `json:"user_code"`
	URL        string `json:"verification_uri_complete"`
	ExpiresIn  int    `json:"expires_in"`
	Interval   int    `json:"interval"`
}

type deviceResponse struct {
	Status     string `json:"status"`
	Interval   int    `json:"interval"`
	APIKey     string `json:"api_key"`
	KeyPrefix  string `json:"key_prefix"`
	TenantID   string `json:"tenant_id"`
	TenantName string `json:"tenant_name"`
}

func deviceLogin(e *env, baseURL, name string, noBrowser bool) (deviceResponse, error) {
	client := api.Client{BaseURL: baseURL}
	raw, err := client.Do(e.ctx, http.MethodPost, "/v1/cli/device", nil, map[string]string{"client_name": name})
	if err != nil {
		return deviceResponse{}, err
	}
	challenge, err := decode[deviceChallenge](raw)
	if err != nil {
		return deviceResponse{}, err
	}
	link, err := url.Parse(challenge.URL)
	if err != nil || link.Hostname() == "" || link.User != nil || (link.Scheme != "https" && link.Scheme != "http") ||
		challenge.DeviceCode == "" || challenge.UserCode == "" || challenge.ExpiresIn <= 0 || challenge.Interval <= 0 {
		return deviceResponse{}, errors.New("invalid device authorization challenge")
	}
	ctx, cancel := context.WithTimeout(e.ctx, time.Duration(challenge.ExpiresIn)*time.Second)
	defer cancel()
	fmt.Fprintf(e.io.Err, "Code: %s\nURL: %s\n", clean(challenge.UserCode), clean(challenge.URL))
	if !noBrowser {
		openBrowser(challenge.URL)
	}
	interval := time.Duration(challenge.Interval) * time.Second
	delay := interval
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return deviceResponse{}, errors.New("login code expired, run envelane auth login again")
			}
			return deviceResponse{}, ctx.Err()
		case <-time.After(delay):
		}
		raw, err := client.Do(ctx, http.MethodPost, "/v1/cli/device/token", nil, map[string]string{"device_code": challenge.DeviceCode})
		if err != nil {
			var retry bool
			delay, retry = pollRetry(err, interval)
			if !retry {
				return deviceResponse{}, err
			}
			continue
		}
		result, err := decode[deviceResponse](raw)
		if err != nil {
			return deviceResponse{}, err
		}
		switch result.Status {
		case "authorization_pending":
			if result.Interval > 0 {
				interval = time.Duration(result.Interval) * time.Second
			}
			delay = interval
		case "approved":
			if result.KeyPrefix == "" || !strings.HasPrefix(result.APIKey, result.KeyPrefix+"_") || result.TenantID == "" || result.TenantName == "" {
				return deviceResponse{}, errors.New("incomplete device approval")
			}
			return result, nil
		default:
			return deviceResponse{}, errors.New("unexpected device authorization status")
		}
	}
}

// Only the poll is retried. The enclosing timeout bounds every wait and
// request, including a Retry-After that exceeds the remaining lifetime.
func pollRetry(err error, interval time.Duration) (time.Duration, bool) {
	var problem *api.Problem
	if errors.As(err, &problem) {
		if problem.Status == http.StatusTooManyRequests {
			return max(interval, problem.RetryAfter), true
		}
		return interval, problem.Status >= 500 && problem.Status < 600
	}
	var operation *net.OpError
	var network net.Error
	return interval, errors.As(err, &operation) || errors.As(err, &network) && network.Timeout() ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
}

func openBrowser(link string) {
	var opener string
	switch runtime.GOOS {
	case "darwin":
		opener = "open"
	case "linux":
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return
		}
		opener = "xdg-open"
	default:
		return
	}
	cmd := exec.Command(opener, link)
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}

func readTokenLine(e *env) (string, error) {
	// main cancels the context on SIGINT and SIGTERM. Restore the terminal
	// before exiting even when the blocking read has not returned.
	type line struct {
		text string
		err  error
	}
	done := make(chan line, 1)
	go func() {
		text, err := bufio.NewReader(e.io.In).ReadString('\n')
		done <- line{text, err}
	}()
	select {
	case <-e.ctx.Done():
		return "", e.ctx.Err()
	case input := <-done:
		if input.err != nil && !errors.Is(input.err, io.EOF) {
			return "", input.err
		}
		key := strings.TrimSpace(input.text)
		if key == "" {
			return "", usagef("no API key given")
		}
		return key, nil
	}
}
