// Package api is the HTTP and Server-Sent Events client of the Envelane /v1
// REST API.
package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const requestTimeout = 30 * time.Second

// Client calls the API at BaseURL with an optional bearer key. Tenant, when not
// empty, names the sub-tenant a partner API key acts in.
type Client struct {
	BaseURL string
	APIKey  string
	Tenant  string
}

// Problem is an RFC 9457 problem document, or the bare status of an error
// response that carried none; Document tells the two apart.
type Problem struct {
	RetryAfter time.Duration       `json:"-"`
	Document   bool                `json:"-"`
	Type       string              `json:"type"`
	Title      string              `json:"title"`
	Status     int                 `json:"status"`
	Detail     string              `json:"detail"`
	Instance   string              `json:"instance"`
	Errors     map[string][]string `json:"errors"`
}

func (p *Problem) Error() string {
	message := fmt.Sprintf("%d %s", p.Status, p.Title)
	if p.Detail != "" {
		message += ": " + p.Detail
	}
	return message
}

// ErrRedirect is returned for a response that redirects. A request
// may carry an API key or a secret in the body, so none is sent on to
// wherever a redirect points.
var ErrRedirect = errors.New("the API answered with a redirect, which is not followed: check the API URL")

// httpClient never follows a redirect: Go would resend the body of a 307 or
// 308, and the Authorization header within the same host, to the new location.
var httpClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return ErrRedirect },
}

// Event is one Server-Sent Events frame.
type Event struct {
	Type string
	Data []byte
}

// Do sends a request and returns the response body. body, when not nil, is
// sent as JSON. An error response is returned as *Problem.
func (c *Client) Do(ctx context.Context, method, path string, query url.Values, body any) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := c.request(ctx, method, path, query, payload)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, application/problem+json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, problem(resp, raw)
	}
	return raw, nil
}

// Stream opens a Server-Sent Events stream and calls handle for every event
// until the server closes the stream, ctx is done or handle returns an error.
// Comment frames such as ": keepalive" are skipped.
func (c *Client) Stream(ctx context.Context, path string, query url.Values, handle func(Event) error) error {
	req, err := c.request(ctx, http.MethodGet, path, query, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")

	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		return problem(resp, raw)
	}

	var event Event
	var data [][]byte
	reader := bufio.NewReader(resp.Body)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if len(data) > 0 {
				event.Data = bytes.Join(data, []byte("\n"))
				if err := handle(event); err != nil {
					return err
				}
			}
			event, data = Event{}, nil
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			event.Type = strings.TrimPrefix(strings.TrimPrefix(line, "event:"), " ")
		case strings.HasPrefix(line, "data:"):
			data = append(data, []byte(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " ")))
		}
	}
}

func (c *Client) request(ctx context.Context, method, path string, query url.Values, body io.Reader) (*http.Request, error) {
	target := strings.TrimRight(c.BaseURL, "/") + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	req.Header.Set("User-Agent", "envelane-cli")
	if c.Tenant != "" {
		req.Header.Set("X-Envelane-Tenant", c.Tenant)
	}
	return req, nil
}

func problem(resp *http.Response, raw []byte) *Problem {
	p := &Problem{}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "application/problem+json") {
		p.Document = json.Unmarshal(raw, p) == nil
	}
	p.Status = resp.StatusCode
	if seconds, err := strconv.ParseUint(resp.Header.Get("Retry-After"), 10, 32); err == nil {
		p.RetryAfter = time.Duration(seconds) * time.Second
	}
	if p.Title == "" {
		p.Title = http.StatusText(resp.StatusCode)
	}
	return p
}
