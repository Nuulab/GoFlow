package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// APIClient talks to a GoFlow server's REST API.
type APIClient struct {
	BaseURL string
	APIKey  string // sent as "Authorization: Bearer <key>" when set
	Client  *http.Client
}

// NewAPIClient builds a client from api.url, api.key and api.timeout
// (flags --url/--api-key, env GOFLOW_API_URL/GOFLOW_URL, GOFLOW_API_KEY).
func NewAPIClient() *APIClient {
	baseURL := strings.TrimRight(viper.GetString("api.url"), "/")
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	timeout := viper.GetDuration("api.timeout")
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &APIClient{
		BaseURL: baseURL,
		APIKey:  strings.TrimSpace(viper.GetString("api.key")),
		Client:  &http.Client{Timeout: timeout},
	}
}

// Do sends a request. body may be nil, json.RawMessage (sent as is) or any
// value to marshal. target may be nil, *json.RawMessage or any value to decode into.
func (c *APIClient) Do(method, path string, body, target any) error {
	var bodyReader io.Reader
	if body != nil {
		if raw, ok := body.(json.RawMessage); ok {
			bodyReader = bytes.NewReader(raw)
		} else {
			data, err := json.Marshal(body)
			if err != nil {
				return fmt.Errorf("failed to marshal request body: %w", err)
			}
			bodyReader = bytes.NewReader(data)
		}
	}

	req, err := http.NewRequest(method, c.BaseURL+path, bodyReader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	resp, err := c.Client.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach GoFlow at %s: %w", c.BaseURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return parseAPIError(resp)
	}
	if target == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if raw, ok := target.(*json.RawMessage); ok {
		data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		if err != nil {
			return err
		}
		*raw = data
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(target)
}

// Get sends GET path and decodes the response into target.
func (c *APIClient) Get(path string, target any) error {
	return c.Do(http.MethodGet, path, nil, target)
}

// Post sends POST path with body and ignores the response body.
func (c *APIClient) Post(path string, body any) error {
	return c.Do(http.MethodPost, path, body, nil)
}

// PostWithResponse sends POST path with body and decodes the response.
func (c *APIClient) PostWithResponse(path string, body, target any) error {
	return c.Do(http.MethodPost, path, body, target)
}

// Put sends PUT path with body and decodes the response.
func (c *APIClient) Put(path string, body, target any) error {
	return c.Do(http.MethodPut, path, body, target)
}

// Delete sends DELETE path and decodes the response.
func (c *APIClient) Delete(path string, target any) error {
	return c.Do(http.MethodDelete, path, nil, target)
}

// APIError is a non-2xx response from the server.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	hint := ""
	if e.Status == http.StatusUnauthorized {
		hint = " (set --api-key or GOFLOW_API_KEY)"
	}
	if e.Message == "" {
		return fmt.Sprintf("API error: %d %s%s", e.Status, http.StatusText(e.Status), hint)
	}
	return fmt.Sprintf("API error (%d): %s%s", e.Status, e.Message, hint)
}

func parseAPIError(resp *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var errResp struct {
		Error string `json:"error"`
	}
	msg := ""
	if err := json.Unmarshal(data, &errResp); err == nil && errResp.Error != "" {
		msg = errResp.Error
	} else if text := strings.TrimSpace(string(data)); text != "" && len(text) < 500 {
		msg = text
	}
	return &APIError{Status: resp.StatusCode, Message: msg}
}
