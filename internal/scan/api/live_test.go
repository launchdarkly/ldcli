package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/launchdarkly/ldcli/internal/resources"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	envs = []string{"production", "managed-federal-prod"}
	now  = time.UnixMilli(1780000000000).Add(StuckAfter + time.Hour)
)

func flagJSON(key string, prodOn, fedOn bool) map[string]any {
	envConfig := func(on bool, name string) map[string]any {
		return map[string]any{
			"on": on, "offVariation": 1, "fallthrough": map[string]any{"variation": 0},
			"lastModified": 1780000000000, "_environmentName": name,
		}
	}
	return map[string]any{
		"key": key, "name": "Name of " + key, "description": "why " + key,
		"creationDate": 1720000000000, "temporary": true,
		"variations":  []map[string]any{{"value": true}, {"value": false}},
		"_maintainer": map[string]any{"email": "owner@example.com"},
		"environments": map[string]any{
			"production":           envConfig(prodOn, "Production"),
			"managed-federal-prod": envConfig(fedOn, "Federal"),
		},
	}
}

type fakeAPI struct {
	mu       sync.Mutex
	requests []string
	flags    []map[string]any
	limited  bool
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.URL.Path+"?"+r.URL.RawQuery)
	limited := f.limited
	f.limited = false
	f.mu.Unlock()
	if limited {
		w.Header().Set("X-Ratelimit-Reset", "0")
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	if r.Header.Get("Authorization") != "api-token" || r.Header.Get("LD-API-Version") != resources.APIVersion {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case r.URL.Path == "/api/v2/projects/default/environments":
		write(map[string]any{"items": []map[string]any{
			{"key": "production", "critical": true}, {"key": "dev", "critical": false}, {"key": "managed-federal-prod", "critical": true},
		}})
	case r.URL.Path == "/api/v2/flags/default" && f.flags != nil:
		write(map[string]any{"items": f.flags})
	case r.URL.Path == "/api/v2/flags/default":
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		var items []map[string]any
		for i := offset; i < offset+PageSize && i < 2*PageSize+5; i++ {
			item := flagJSON(fmt.Sprintf("bulk-%03d", i), true, true)
			if r.URL.Query().Get("expand") == "archiveChecks" && i == 203 {
				item["stale"] = map[string]any{"readyToArchive": true}
			}
			items = append(items, item)
		}
		write(map[string]any{"items": items})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newClient(t *testing.T, api *fakeAPI) Client {
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	return Client{BaseURI: server.URL, Token: "api-token", UserAgent: "test", Now: func() time.Time { return now }}
}

func TestFlagsReadsTheCriticalEnvironments(t *testing.T) {
	api := &fakeAPI{flags: []map[string]any{flagJSON("enable-foo", true, false)}}
	_, err := newClient(t, api).Flags(context.Background(), "default", []string{"enable-foo"}, nil)
	require.NoError(t, err)
	assert.Contains(t, api.requests[len(api.requests)-1], "env=managed-federal-prod&env=production")
}

func TestFlags(t *testing.T) {
	bar := flagJSON("enable-bar", true, true)
	bar["stale"] = map[string]any{"readyForCodeRemoval": true}
	api := &fakeAPI{flags: []map[string]any{flagJSON("enable-foo", true, false), bar}, limited: true}
	c := newClient(t, api)
	states, err := c.Flags(context.Background(), "default", []string{"enable-foo", "enable-bar", "gone"}, envs)
	require.NoError(t, err)

	foo := states["enable-foo"]
	assert.True(t, foo.Found)
	assert.Equal(t, "why enable-foo", foo.Description)
	assert.Equal(t, "owner@example.com", foo.Maintainer)
	assert.Equal(t, "2024-07-03", foo.Created)
	assert.Equal(t, []string{"true"}, foo.Environments["production"].Serves)
	assert.Equal(t, []string{"false"}, foo.Environments["managed-federal-prod"].Serves)
	assert.Equal(t, "false", foo.Environments["production"].Off)
	assert.Nil(t, foo.ServesEverywhere, "production and Federal serve different values")

	require.NotNil(t, states["enable-bar"].ServesEverywhere)
	assert.Equal(t, "true", *states["enable-bar"].ServesEverywhere)
	assert.False(t, states["gone"].Found)
	assert.Equal(t, StatusMissing, states["gone"].Status)
	assert.Equal(t, LifecycleLive, foo.Lifecycle)
	assert.Equal(t, LifecycleReadyForCodeRemoval, states["enable-bar"].Lifecycle)
	assert.Contains(t, api.requests[len(api.requests)-1], "env=production&env=managed-federal-prod")
}

func TestFlagsReadsEachPage(t *testing.T) {
	api := &fakeAPI{}
	c := newClient(t, api)
	keys := []string{"not-in-project", "bulk-007", "bulk-203"}
	states, err := c.Flags(context.Background(), "default", keys, envs)
	require.NoError(t, err)
	assert.False(t, states["not-in-project"].Found)
	assert.True(t, states["bulk-203"].Found, "the third page holds bulk-203")
	assert.Equal(t, LifecycleReadyToArchive, states["bulk-203"].Lifecycle)
	for _, r := range api.requests {
		assert.Contains(t, r, "summary=0")
	}
	assert.LessOrEqual(t, len(api.requests), 1+Concurrency)
}

func TestStatus(t *testing.T) {
	recent := now.Add(-time.Hour).UnixMilli()
	cases := map[string]struct {
		prodOn, fedOn bool
		modified      int64
		want, removal string
	}{
		"on everywhere is removable and fully on":      {true, true, 1780000000000, StatusRemovable, RemovalFullyOn},
		"off everywhere is removable and never on":     {false, false, 1780000000000, StatusRemovable, RemovalNeverOn},
		"values differ with no recent change is stuck": {true, false, 1780000000000, StatusStuck, ""},
		"values differ with a recent change is active": {true, false, recent, StatusActive, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			raw, err := json.Marshal(flagJSON("k", tc.prodOn, tc.fedOn))
			require.NoError(t, err)
			var f flag
			require.NoError(t, json.Unmarshal(raw, &f))
			cfg := f.Environments["managed-federal-prod"]
			cfg.LastModified = tc.modified
			f.Environments["managed-federal-prod"] = cfg
			s := newState(f, envs, now)
			assert.Equal(t, tc.want, s.Status)
			assert.Equal(t, tc.removal, s.Removal)
			assert.Equal(t, date(tc.modified), s.Since)
		})
	}
}

func TestServes(t *testing.T) {
	variations := `[{"value":"a"},{"value":"b"},{"value":"c"}]`
	cases := map[string]struct {
		config string
		want   []string
	}{
		"off serves the off variation":        {`{"on":false,"offVariation":2,"fallthrough":{"variation":0}}`, []string{`"c"`}},
		"rollout skips zero weights":          {`{"on":true,"fallthrough":{"rollout":{"variations":[{"variation":0,"weight":100000},{"variation":1,"weight":0}]}}}`, []string{`"a"`}},
		"rules and targets add variations":    {`{"on":true,"fallthrough":{"variation":0},"rules":[{"variation":1,"clauses":[]}],"targets":[{"values":["u1"],"variation":2}]}`, []string{`"a"`, `"b"`, `"c"`}},
		"disabled rules do not serve":         {`{"on":true,"fallthrough":{"variation":0},"rules":[{"variation":1,"disabled":true,"clauses":[]}]}`, []string{`"a"`}},
		"prerequisites can serve off":         {`{"on":true,"offVariation":1,"fallthrough":{"variation":0},"prerequisites":[{"key":"p","variation":0}]}`, []string{`"a"`, `"b"`}},
		"no off variation serves no value":    {`{"on":false}`, []string{}},
		"targets with no values do not serve": {`{"on":true,"fallthrough":{"variation":0},"contextTargets":[{"values":[],"variation":1}]}`, []string{`"a"`}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var f flag
			require.NoError(t, json.Unmarshal([]byte(`{"key":"k","variations":`+variations+`,"environments":{"production":`+tc.config+`}}`), &f))
			assert.Equal(t, tc.want, newState(f, []string{"production"}, now).Environments["production"].Serves)
		})
	}
}

func TestFallthrough(t *testing.T) {
	variations := `[{"value":"a"},{"value":"b"},{"value":"c"}]`
	cases := map[string]struct {
		config string
		want   []string
	}{
		"variation":          {`{"on":true,"fallthrough":{"variation":1}}`, []string{`"b"`}},
		"rollout skips zero": {`{"on":true,"fallthrough":{"rollout":{"variations":[{"variation":0,"weight":50000},{"variation":2,"weight":50000},{"variation":1,"weight":0}]}}}`, []string{`"a"`, `"c"`}},
		"off flag has none":  {`{"on":false,"offVariation":2,"fallthrough":{"variation":0}}`, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var f flag
			require.NoError(t, json.Unmarshal([]byte(`{"key":"k","variations":`+variations+`,"environments":{"production":`+tc.config+`}}`), &f))
			assert.Equal(t, tc.want, newState(f, []string{"production"}, now).Environments["production"].Fallthrough)
		})
	}
}

func TestStatusLeavesOutPermanentAndNewFlags(t *testing.T) {
	cases := map[string]struct {
		temporary bool
		created   int64
		want      string
	}{
		"a permanent flag is permanent":            {false, 1720000000000, StatusPermanent},
		"a flag created this month is new":         {true, now.Add(-24 * time.Hour).UnixMilli(), StatusNew},
		"an old temporary flag gets a real status": {true, 1720000000000, StatusRemovable},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := flagJSON("k", true, true)
			f["temporary"] = tc.temporary
			f["creationDate"] = tc.created
			raw, err := json.Marshal(f)
			require.NoError(t, err)
			var parsed flag
			require.NoError(t, json.Unmarshal(raw, &parsed))
			s := newState(parsed, envs, now)
			assert.Equal(t, tc.want, s.Status)
			assert.Equal(t, tc.want == StatusRemovable, s.Removal != "")
		})
	}
}
