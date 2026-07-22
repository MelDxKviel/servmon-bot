package target

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"servmon-bot/internal/checks"
	"servmon-bot/internal/docker"
	"servmon-bot/internal/executor"
	"servmon-bot/internal/service"
	"servmon-bot/internal/system"
)

var targetIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,20}$`)

// RemoteConfig is one entry in HOSTS_FILE.
type RemoteConfig struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	URL                string `json:"url"`
	Token              string `json:"token"`
	CAFile             string `json:"ca_file,omitempty"`
	InsecureSkipVerify bool   `json:"insecure_skip_verify,omitempty"`
}

type hostsDocument struct {
	Hosts []RemoteConfig `json:"hosts"`
}

// LoadRemoteConfigs accepts either a JSON array or {"hosts": [...]}.
func LoadRemoteConfigs(path string) ([]RemoteConfig, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read hosts file: %w", err)
	}
	var configs []RemoteConfig
	if err := json.Unmarshal(b, &configs); err != nil {
		var doc hostsDocument
		if err2 := json.Unmarshal(b, &doc); err2 != nil {
			return nil, fmt.Errorf("decode hosts file: %w", err)
		}
		configs = doc.Hosts
	}
	if len(configs) == 0 {
		return nil, fmt.Errorf("hosts file contains no agents")
	}
	for i := range configs {
		configs[i].ID = strings.TrimSpace(configs[i].ID)
		if !targetIDPattern.MatchString(configs[i].ID) {
			return nil, fmt.Errorf("invalid host ID %q", configs[i].ID)
		}
		if len(configs[i].Token) < 16 {
			return nil, fmt.Errorf("token for host %q must contain at least 16 characters", configs[i].ID)
		}
		u, err := url.Parse(configs[i].URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("invalid URL for host %q", configs[i].ID)
		}
		if configs[i].Name == "" {
			configs[i].Name = configs[i].ID
		}
	}
	return configs, nil
}

// Remote is an authenticated HTTP client for a servmon agent.
type Remote struct {
	mu                       sync.RWMutex
	id, name, baseURL, token string
	http                     *http.Client
	timeout                  time.Duration
	caps                     Capabilities
}

// NewRemote builds a remote client with optional custom CA trust.
func NewRemote(cfg RemoteConfig, timeout time.Duration) (*Remote, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: cfg.InsecureSkipVerify} // #nosec G402 -- explicit per-host opt-in
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read CA for %s: %w", cfg.ID, err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("CA file for %s has no certificates", cfg.ID)
		}
		tlsConfig.RootCAs = pool
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &Remote{id: cfg.ID, name: cfg.Name, baseURL: strings.TrimRight(cfg.URL, "/"), token: cfg.Token,
		http: &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConfig}}, timeout: timeout}, nil
}

func (r *Remote) ID() string                 { return r.id }
func (r *Remote) Name() string               { r.mu.RLock(); defer r.mu.RUnlock(); return r.name }
func (r *Remote) Capabilities() Capabilities { r.mu.RLock(); defer r.mu.RUnlock(); return r.caps }

func (r *Remote) doJSON(ctx context.Context, method, path string, body, out any) error {
	requestTimeout := r.timeout
	if method == http.MethodPost && (path == "/v1/exec" || path == "/v1/checks") && requestTimeout < 3*time.Minute {
		requestTimeout = 3 * time.Minute
	}
	requestCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(requestCtx, method, r.baseURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := r.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		var apiErr struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &apiErr)
		if apiErr.Error == "" {
			apiErr.Error = strings.TrimSpace(string(b))
		}
		return fmt.Errorf("agent %s: HTTP %d: %s", r.id, resp.StatusCode, apiErr.Error)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
}

func (r *Remote) Ping(ctx context.Context) error {
	var h Health
	if err := r.doJSON(ctx, http.MethodGet, "/v1/health", nil, &h); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if h.Name != "" {
		r.name = h.Name
	}
	r.caps = h.Capabilities
	return nil
}
func (r *Remote) Snapshot(ctx context.Context) (*system.Snapshot, error) {
	var v system.Snapshot
	return &v, r.doJSON(ctx, http.MethodGet, "/v1/snapshot", nil, &v)
}
func (r *Remote) PerCorePercent(ctx context.Context) ([]float64, error) {
	var v []float64
	err := r.doJSON(ctx, http.MethodGet, "/v1/cpu/per-core", nil, &v)
	return v, err
}
func (r *Remote) Net(ctx context.Context) ([]system.NetInfo, error) {
	var v []system.NetInfo
	err := r.doJSON(ctx, http.MethodGet, "/v1/net", nil, &v)
	return v, err
}
func (r *Remote) TopProcesses(ctx context.Context, n int, by system.SortBy) ([]system.ProcInfo, error) {
	sortBy := "cpu"
	if by == system.SortByMem {
		sortBy = "mem"
	}
	var v []system.ProcInfo
	err := r.doJSON(ctx, http.MethodGet, "/v1/top?limit="+strconv.Itoa(n)+"&sort="+sortBy, nil, &v)
	return v, err
}
func (r *Remote) Temperatures(ctx context.Context) ([]system.TempInfo, error) {
	var v []system.TempInfo
	err := r.doJSON(ctx, http.MethodGet, "/v1/temperatures", nil, &v)
	return v, err
}
func (r *Remote) Containers(ctx context.Context, all bool) ([]docker.Container, error) {
	var v []docker.Container
	err := r.doJSON(ctx, http.MethodGet, "/v1/docker/containers?all="+strconv.FormatBool(all), nil, &v)
	return v, err
}
func (r *Remote) InspectContainer(ctx context.Context, id string) (*docker.InspectResult, error) {
	var v docker.InspectResult
	return &v, r.doJSON(ctx, http.MethodGet, "/v1/docker/containers/"+url.PathEscape(id)+"/inspect", nil, &v)
}
func (r *Remote) ContainerStats(ctx context.Context, id string) (*docker.Stats, error) {
	var v docker.Stats
	return &v, r.doJSON(ctx, http.MethodGet, "/v1/docker/containers/"+url.PathEscape(id)+"/stats", nil, &v)
}
func (r *Remote) ContainerLogs(ctx context.Context, id string, tail int) (string, error) {
	var v struct {
		Logs string `json:"logs"`
	}
	err := r.doJSON(ctx, http.MethodGet, "/v1/docker/containers/"+url.PathEscape(id)+"/logs?tail="+strconv.Itoa(tail), nil, &v)
	return v.Logs, err
}
func (r *Remote) ContainerAction(ctx context.Context, id, action string) error {
	return r.doJSON(ctx, http.MethodPost, "/v1/docker/containers/"+url.PathEscape(id)+"/"+url.PathEscape(action), nil, nil)
}
func (r *Remote) Execute(ctx context.Context, command string) (*executor.Result, error) {
	var v executor.Result
	return &v, r.doJSON(ctx, http.MethodPost, "/v1/exec", map[string]string{"command": command}, &v)
}
func (r *Remote) Services(ctx context.Context) ([]service.Unit, error) {
	var v []service.Unit
	err := r.doJSON(ctx, http.MethodGet, "/v1/services", nil, &v)
	return v, err
}
func (r *Remote) ServiceAction(ctx context.Context, unit, action string) error {
	return r.doJSON(ctx, http.MethodPost, "/v1/services/"+url.PathEscape(unit)+"/"+url.PathEscape(action), nil, nil)
}
func (r *Remote) RunChecks(ctx context.Context) (checks.Result, error) {
	var v checks.Result
	return v, r.doJSON(ctx, http.MethodPost, "/v1/checks", nil, &v)
}
