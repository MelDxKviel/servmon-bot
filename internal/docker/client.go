// Package docker is a tiny HTTP-over-unix-socket client for the Docker Engine API.
//
// It intentionally implements only the handful of endpoints servmon needs so we
// avoid pulling in the heavy github.com/docker/docker dependency tree.
package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Client talks to the Docker Engine API over a unix socket.
type Client struct {
	http       *http.Client
	apiVersion string
}

// New builds a Client for the given socket path and API version (e.g. "v1.43").
func New(socketPath, apiVersion string) *Client {
	return &Client{
		apiVersion: apiVersion,
		http: &http.Client{
			Timeout: 15 * time.Second,
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
				},
			},
		},
	}
}

func (c *Client) urlFor(path string) string {
	// The host part is ignored by the unix dialer but required for a valid URL.
	return "http://unix/" + c.apiVersion + path
}

func (c *Client) do(ctx context.Context, method, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.urlFor(path), nil)
	if err != nil {
		return nil, err
	}
	return c.http.Do(req)
}

// getJSON performs a GET and decodes the JSON body into v.
func (c *Client) getJSON(ctx context.Context, path string, v any) error {
	resp, err := c.do(ctx, http.MethodGet, path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return apiError(resp)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

func apiError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	var m struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &m) == nil && m.Message != "" {
		return fmt.Errorf("docker api %d: %s", resp.StatusCode, m.Message)
	}
	return fmt.Errorf("docker api %d: %s", resp.StatusCode, string(body))
}

// Ping checks that the Docker daemon is reachable.
func (c *Client) Ping(ctx context.Context) error {
	resp, err := c.do(ctx, http.MethodGet, "/_ping")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return apiError(resp)
	}
	return nil
}

// List returns containers. When all is false only running containers are returned.
func (c *Client) List(ctx context.Context, all bool) ([]Container, error) {
	path := "/containers/json"
	if all {
		path += "?all=1"
	}
	var out []Container
	if err := c.getJSON(ctx, path, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Inspect returns detailed state for a container by ID or name.
func (c *Client) Inspect(ctx context.Context, id string) (*InspectResult, error) {
	var r InspectResult
	if err := c.getJSON(ctx, "/containers/"+url.PathEscape(id)+"/json", &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// Stats returns a one-shot resource snapshot with CPU% computed from deltas.
func (c *Client) Stats(ctx context.Context, id string) (*Stats, error) {
	var raw statsJSON
	if err := c.getJSON(ctx, "/containers/"+url.PathEscape(id)+"/stats?stream=false", &raw); err != nil {
		return nil, err
	}

	s := &Stats{
		MemLimit:   raw.MemStats.Limit,
		CPUPercent: calcCPUPercent(raw),
	}

	// Docker reports cache in memory_stats.stats; subtract it for a truer figure.
	usage := raw.MemStats.Usage
	if cache, ok := raw.MemStats.Stats["inactive_file"]; ok && cache <= usage {
		usage -= cache
	} else if cache, ok := raw.MemStats.Stats["cache"]; ok && cache <= usage {
		usage -= cache
	}
	s.MemUsage = usage
	if raw.MemStats.Limit > 0 {
		s.MemPercent = float64(usage) / float64(raw.MemStats.Limit) * 100
	}

	for _, n := range raw.Networks {
		s.NetRx += n.RxBytes
		s.NetTx += n.TxBytes
	}
	return s, nil
}

// calcCPUPercent implements Docker's CPU percentage formula.
func calcCPUPercent(raw statsJSON) float64 {
	cpuDelta := float64(raw.CPUStats.CPUUsage.TotalUsage) - float64(raw.PreCPU.CPUUsage.TotalUsage)
	systemDelta := float64(raw.CPUStats.SystemUsage) - float64(raw.PreCPU.SystemUsage)
	if systemDelta <= 0 || cpuDelta < 0 {
		return 0
	}
	cpus := float64(raw.CPUStats.OnlineCPUs)
	if cpus == 0 {
		cpus = float64(len(raw.CPUStats.CPUUsage.PercpuUsage))
	}
	if cpus == 0 {
		cpus = 1
	}
	return (cpuDelta / systemDelta) * cpus * 100
}

func (c *Client) action(ctx context.Context, id, action string) error {
	resp, err := c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/"+action)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return apiError(resp)
	}
	io.Copy(io.Discard, resp.Body)
	return nil
}

// Start starts a container.
func (c *Client) Start(ctx context.Context, id string) error { return c.action(ctx, id, "start") }

// Stop stops a container.
func (c *Client) Stop(ctx context.Context, id string) error { return c.action(ctx, id, "stop") }

// Restart restarts a container.
func (c *Client) Restart(ctx context.Context, id string) error { return c.action(ctx, id, "restart") }

// Logs returns the last `tail` lines of a container's logs, demultiplexed.
func (c *Client) Logs(ctx context.Context, id string, tail int) (string, error) {
	path := fmt.Sprintf("/containers/%s/logs?stdout=1&stderr=1&tail=%s",
		url.PathEscape(id), strconv.Itoa(tail))
	resp, err := c.do(ctx, http.MethodGet, path)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", apiError(resp)
	}
	return demuxLogs(resp.Body)
}
