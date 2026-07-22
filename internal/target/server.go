package target

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"servmon-bot/internal/executor"
	"servmon-bot/internal/service"
	"servmon-bot/internal/system"
)

// Handler returns the authenticated agent API.
func Handler(client Client, token string, log *slog.Logger) http.Handler {
	s := &agentServer{client: client, token: token, log: log}
	return http.HandlerFunc(s.serveHTTP)
}

type agentServer struct {
	client Client
	token  string
	log    *slog.Logger
}

func (s *agentServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	authorization := r.Header.Get("Authorization")
	provided := ""
	if strings.HasPrefix(authorization, "Bearer ") {
		provided = strings.TrimPrefix(authorization, "Bearer ")
	}
	if subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) != 1 || provided == "" {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeError(w, http.StatusUnauthorized, errors.New("unauthorized"))
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}

	var value any
	var err error
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/health":
		value = Health{ID: s.client.ID(), Name: s.client.Name(), Capabilities: s.client.Capabilities()}
	case r.Method == http.MethodGet && r.URL.Path == "/v1/snapshot":
		value, err = s.client.Snapshot(r.Context())
	case r.Method == http.MethodGet && r.URL.Path == "/v1/cpu/per-core":
		value, err = s.client.PerCorePercent(r.Context())
	case r.Method == http.MethodGet && r.URL.Path == "/v1/net":
		value, err = s.client.Net(r.Context())
	case r.Method == http.MethodGet && r.URL.Path == "/v1/top":
		limit := intQuery(r, "limit", 10, 1, 50)
		by := system.SortByCPU
		if r.URL.Query().Get("sort") == "mem" {
			by = system.SortByMem
		}
		value, err = s.client.TopProcesses(r.Context(), limit, by)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/temperatures":
		value, err = s.client.Temperatures(r.Context())
	case r.Method == http.MethodGet && r.URL.Path == "/v1/docker/containers":
		all, _ := strconv.ParseBool(r.URL.Query().Get("all"))
		value, err = s.client.Containers(r.Context(), all)
	case strings.HasPrefix(r.URL.Path, "/v1/docker/containers/"):
		value, err = s.handleContainer(r)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/exec":
		var body struct {
			Command string `json:"command"`
		}
		if decodeErr := decodeBody(r, &body); decodeErr != nil {
			err = decodeErr
		} else {
			var result *executor.Result
			result, err = s.client.Execute(r.Context(), body.Command)
			value = result
			if result != nil {
				s.log.Info("agent exec", "remote", r.RemoteAddr, "command", body.Command, "exit_code", result.ExitCode, "duration", result.Duration, "timed_out", result.TimedOut)
			} else {
				s.log.Warn("agent exec rejected", "remote", r.RemoteAddr, "command", body.Command, "err", err)
			}
		}
	case r.Method == http.MethodGet && r.URL.Path == "/v1/services":
		value, err = s.client.Services(r.Context())
	case strings.HasPrefix(r.URL.Path, "/v1/services/"):
		value, err = s.handleService(r)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/checks":
		value, err = s.client.RunChecks(r.Context())
	default:
		writeError(w, http.StatusNotFound, errors.New("endpoint not found"))
		return
	}
	if err != nil {
		status := http.StatusBadGateway
		switch {
		case errors.Is(err, executor.ErrDisabled), errors.Is(err, executor.ErrNotAllowed), errors.Is(err, service.ErrControlDisabled):
			status = http.StatusForbidden
		case errors.Is(err, service.ErrUnavailable):
			status = http.StatusNotImplemented
		case strings.Contains(err.Error(), "unsupported"), strings.Contains(err.Error(), "invalid"), strings.Contains(err.Error(), "empty"):
			status = http.StatusBadRequest
		}
		s.log.Warn("agent request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		writeError(w, status, err)
		return
	}
	if value == nil {
		value = map[string]bool{"ok": true}
	}
	if r.Method == http.MethodPost {
		s.log.Info("agent mutation", "path", r.URL.Path, "remote", r.RemoteAddr)
	}
	if err := json.NewEncoder(w).Encode(value); err != nil {
		s.log.Warn("agent response write failed", "err", err)
	}
}

func (s *agentServer) handleContainer(r *http.Request) (any, error) {
	parts, err := pathParts(strings.TrimPrefix(r.URL.Path, "/v1/docker/containers/"), 2)
	if err != nil {
		return nil, err
	}
	id, operation := parts[0], parts[1]
	if r.Method == http.MethodGet {
		switch operation {
		case "inspect":
			return s.client.InspectContainer(r.Context(), id)
		case "stats":
			return s.client.ContainerStats(r.Context(), id)
		case "logs":
			logs, err := s.client.ContainerLogs(r.Context(), id, intQuery(r, "tail", 50, 1, 5000))
			return struct {
				Logs string `json:"logs"`
			}{Logs: logs}, err
		}
	}
	if r.Method == http.MethodPost && (operation == "start" || operation == "stop" || operation == "restart") {
		return nil, s.client.ContainerAction(r.Context(), id, operation)
	}
	return nil, fmt.Errorf("unsupported container operation %q", operation)
}

func (s *agentServer) handleService(r *http.Request) (any, error) {
	parts, err := pathParts(strings.TrimPrefix(r.URL.Path, "/v1/services/"), 2)
	if err != nil {
		return nil, err
	}
	if r.Method != http.MethodPost {
		return nil, fmt.Errorf("unsupported service request")
	}
	return nil, s.client.ServiceAction(r.Context(), parts[0], parts[1])
}

func pathParts(path string, want int) ([]string, error) {
	raw := strings.Split(path, "/")
	if len(raw) != want {
		return nil, fmt.Errorf("invalid endpoint path")
	}
	for i := range raw {
		v, err := url.PathUnescape(raw[i])
		if err != nil || v == "" {
			return nil, fmt.Errorf("invalid endpoint path")
		}
		raw[i] = v
	}
	return raw, nil
}

func intQuery(r *http.Request, key string, fallback, min, max int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(key))
	if err != nil {
		return fallback
	}
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}

func decodeBody(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	return nil
}

func writeError(w http.ResponseWriter, status int, err error) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}
