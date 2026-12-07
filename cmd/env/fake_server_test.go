package env_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const (
	adminToken   = "admin-token"
	resolveToken = "resolve-token"
)

type fakeVariable struct {
	kind    string
	value   string
	version int
}

// fakeServer follows the API contract for environment variables. It stores
// variables in memory, by "project/environment" and then by key.
type fakeServer struct {
	t      *testing.T
	server *httptest.Server

	mu        sync.Mutex
	variables map[string]map[string]*fakeVariable
	// errorBody, if set, is the body of every response with errorStatus.
	errorStatus int
	errorBody   string
}

func newFakeServer(t *testing.T) *fakeServer {
	f := &fakeServer{t: t, variables: map[string]map[string]*fakeVariable{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeServer) URL() string { return f.server.URL }

func (f *fakeServer) seed(project, environment, key, kind, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	env := f.env(project, environment)
	env[key] = &fakeVariable{kind: kind, value: value, version: 1}
}

func (f *fakeServer) get(project, environment, key string) *fakeVariable {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.env(project, environment)[key]
}

func (f *fakeServer) env(project, environment string) map[string]*fakeVariable {
	id := project + "/" + environment
	if f.variables[id] == nil {
		f.variables[id] = map[string]*fakeVariable{}
	}
	return f.variables[id]
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"code": code, "message": "fake error"})
}

func (f *fakeServer) variableJSON(key string, v *fakeVariable) map[string]any {
	out := map[string]any{
		"key":       key,
		"kind":      v.kind,
		"version":   v.version,
		"createdAt": 1733500000000,
		"updatedAt": 1733500000000,
	}
	if v.kind == "plain" {
		out["value"] = v.value
	}
	return out
}

func (f *fakeServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.errorStatus != 0 {
		w.WriteHeader(f.errorStatus)
		_, _ = io.WriteString(w, f.errorBody)
		return
	}

	token := r.Header.Get("Authorization")
	if token != adminToken && token != resolveToken {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	// /api/v2/projects/{p}/environments/{e}/...
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(parts) < 7 || parts[0] != "api" || parts[1] != "v2" || parts[2] != "projects" || parts[4] != "environments" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	env := f.env(parts[3], parts[5])
	rest := parts[6:]

	action := ""
	switch {
	case len(rest) == 1 && rest[0] == "variables" && r.Method == http.MethodGet:
		action = "list"
	case len(rest) == 2 && rest[0] == "variables" && r.Method == http.MethodPut:
		action = "put"
	case len(rest) == 3 && rest[0] == "variables" && rest[2] == "reveal" && r.Method == http.MethodPost:
		action = "reveal"
	case len(rest) == 1 && rest[0] == "resolved-variables" && r.Method == http.MethodPost:
		action = "resolve"
	default:
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if token == resolveToken && action != "resolve" {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}

	switch action {
	case "list":
		items := []map[string]any{}
		for key, v := range env {
			items = append(items, f.variableJSON(key, v))
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case "put":
		var body struct {
			Kind  string `json:"kind"`
			Value string `json:"value"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		key := rest[1]
		existing := env[key]
		if existing != nil && existing.kind != body.Kind {
			writeError(w, http.StatusConflict, "conflict")
			return
		}
		status := http.StatusOK
		if existing == nil {
			existing = &fakeVariable{}
			env[key] = existing
			status = http.StatusCreated
		}
		existing.kind = body.Kind
		existing.value = body.Value
		existing.version++
		writeJSON(w, status, f.variableJSON(key, existing))
	case "reveal":
		v := env[rest[1]]
		if v == nil {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		if v.kind != "sensitive" {
			writeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"key": rest[1], "value": v.value})
	case "resolve":
		values := map[string]string{}
		for key, v := range env {
			values[key] = v.value
		}
		writeJSON(w, http.StatusOK, map[string]any{"variables": values})
	}
}
