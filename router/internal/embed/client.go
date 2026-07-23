// Package embed is an OpenAI-compatible embeddings client. The backend is the
// UNO Q in the reference deployment, but this code assumes only an HTTP
// endpoint: any embeddings server (Ollama, llama.cpp, vLLM) is a config swap.
package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Client talks to a single embeddings endpoint.
type Client struct {
	endpoint string // base URL, no trailing slash
	model    string
	timeout  time.Duration
	http     *http.Client
}

// New builds a client. endpoint is a base URL such as http://host:8082.
func New(endpoint, model string, timeout time.Duration) *Client {
	return &Client{
		endpoint: endpoint,
		model:    model,
		timeout:  timeout,
		http:     &http.Client{},
	}
}

// Configured reports whether an endpoint was supplied. With no endpoint, tier 1
// is disabled and the daemon serves tier 0 plus default only.
func (c *Client) Configured() bool { return c.endpoint != "" }

type embedRequest struct {
	Model string `json:"model"`
	Input string `json:"input"`
}

type embedResponse struct {
	Data []struct {
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
}

// Embed returns the embedding vector for text. The client timeout bounds the
// call; the caller's ctx can cancel it sooner (for example the daemon deadline).
func (c *Client) Embed(ctx context.Context, text string) ([]float32, error) {
	if !c.Configured() {
		return nil, fmt.Errorf("embed: no endpoint configured")
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	body, err := json.Marshal(embedRequest{Model: c.model, Input: text})
	if err != nil {
		return nil, fmt.Errorf("embed: marshal: %w", err)
	}
	url := c.endpoint + "/v1/embeddings"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("embed: request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embed: do: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return nil, fmt.Errorf("embed: status %d: %s", resp.StatusCode, snippet)
	}

	var parsed embedResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("embed: decode: %w", err)
	}
	if len(parsed.Data) == 0 || len(parsed.Data[0].Embedding) == 0 {
		return nil, fmt.Errorf("embed: empty embedding in response")
	}
	return parsed.Data[0].Embedding, nil
}

// Probe performs a cheap liveness check against the backend. Used only by the
// background health loop, never on the request path. GET /v1/models is the most
// portable OpenAI-compatible liveness signal across backends.
func (c *Client) Probe(ctx context.Context) error {
	if !c.Configured() {
		return fmt.Errorf("embed: no endpoint configured")
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/v1/models", nil)
	if err != nil {
		return fmt.Errorf("embed probe: request: %w", err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("embed probe: do: %w", err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("embed probe: status %d", resp.StatusCode)
	}
	return nil
}
