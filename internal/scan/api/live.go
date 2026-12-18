package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/launchdarkly/ldcli/internal/apiutil"
	"github.com/launchdarkly/ldcli/internal/resources"
)

const (
	PageSize    = 100
	Concurrency = 6
	StuckAfter  = 30 * 24 * time.Hour
	NewFor      = 30 * 24 * time.Hour
)

const (
	StatusRemovable = "removable"
	StatusActive    = "active"
	StatusStuck     = "stuck"
	StatusPermanent = "permanent"
	StatusNew       = "new"
	StatusMissing   = "missing"
)

const (
	LifecycleLive                = "live"
	LifecycleReadyForCodeRemoval = "ready-for-code-removal"
	LifecycleReadyToArchive      = "ready-to-archive"
	LifecycleDeprecated          = "deprecated"
)

const (
	RemovalNeverOn = "never-on"
	RemovalFullyOn = "fully-on"
)

var ErrNoCriticalEnvironments = errors.New("the project has no critical environments")

type Client struct {
	BaseURI   string
	Token     string
	UserAgent string
	HTTP      *http.Client
	Now       func() time.Time
}

type Environment struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Critical bool   `json:"critical"`
}

type EnvironmentState struct {
	On     bool     `json:"on"`
	Serves []string `json:"serves"`
	// Fallthrough lists what the flag serves when no rule matches. It is empty if the flag is off.
	Fallthrough []string `json:"fallthrough,omitempty"`
	Off         string   `json:"off,omitempty"`
	Modified    string   `json:"modified,omitempty"`
}

type State struct {
	Found            bool                        `json:"found"`
	Name             string                      `json:"name,omitempty"`
	Description      string                      `json:"description,omitempty"`
	Maintainer       string                      `json:"maintainer,omitempty"`
	Created          string                      `json:"created,omitempty"`
	Temporary        bool                        `json:"temporary,omitempty"`
	Environments     map[string]EnvironmentState `json:"environments,omitempty"`
	ServesEverywhere *string                     `json:"servesEverywhere,omitempty"`
	Status           string                      `json:"status,omitempty"`
	Lifecycle        string                      `json:"lifecycle,omitempty"`
	Removal          string                      `json:"removal,omitempty"`
	Since            string                      `json:"since,omitempty"`
}

type variation struct {
	Value any `json:"value"`
}

type weightedVariation struct {
	Variation int `json:"variation"`
	Weight    int `json:"weight"`
}

type rollout struct {
	Variations []weightedVariation `json:"variations"`
}

type served struct {
	Variation *int     `json:"variation"`
	Rollout   *rollout `json:"rollout"`
}

type rule struct {
	served
	Disabled bool `json:"disabled"`
}

type target struct {
	Values    []string `json:"values"`
	Variation int      `json:"variation"`
}

type flagConfig struct {
	On             bool              `json:"on"`
	OffVariation   *int              `json:"offVariation"`
	Fallthrough    *served           `json:"fallthrough"`
	Rules          []rule            `json:"rules"`
	Targets        []target          `json:"targets"`
	ContextTargets []target          `json:"contextTargets"`
	Prerequisites  []json.RawMessage `json:"prerequisites"`
	LastModified   int64             `json:"lastModified"`
}

type named struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

type flag struct {
	Key            string                `json:"key"`
	Name           string                `json:"name"`
	Description    string                `json:"description"`
	CreationDate   int64                 `json:"creationDate"`
	Temporary      bool                  `json:"temporary"`
	Deprecated     bool                  `json:"deprecated"`
	Stale          *archiveChecks        `json:"stale"`
	Variations     []variation           `json:"variations"`
	Maintainer     *named                `json:"_maintainer"`
	MaintainerTeam *named                `json:"_maintainerTeam"`
	Environments   map[string]flagConfig `json:"environments"`
}

type archiveChecks struct {
	ReadyForCodeRemoval bool `json:"readyForCodeRemoval"`
	ReadyToArchive      bool `json:"readyToArchive"`
}

type flagList struct {
	Items []flag `json:"items"`
}

type environmentList struct {
	Items []Environment `json:"items"`
}

func (c Client) get(ctx context.Context, path string, query url.Values, out any) (*http.Response, error) {
	u := strings.TrimRight(c.BaseURI, "/") + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", c.Token)
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("LD-API-Version", resources.APIVersion)
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return res, err
	}
	if res.StatusCode != http.StatusOK {
		return res, fmt.Errorf("GET %s: %s: %s", path, res.Status, strings.TrimSpace(string(body)))
	}
	return res, json.Unmarshal(body, out)
}

func getWithRetry[T any](ctx context.Context, c Client, path string, query url.Values) (T, *http.Response, error) {
	var last *http.Response
	out, err := apiutil.Retry429s(func() (T, *http.Response, error) {
		var out T
		res, err := c.get(ctx, path, query, &out)
		last = res
		return out, res, err
	})
	return out, last, err
}

func (c Client) environments(ctx context.Context, project string) ([]Environment, error) {
	path := "/api/v2/projects/" + url.PathEscape(project) + "/environments"
	return apiutil.FetchPagesConcurrently(PageSize, 1, func(offset int64) ([]Environment, error) {
		query := url.Values{"limit": {fmt.Sprint(PageSize)}, "offset": {fmt.Sprint(offset)}}
		list, _, err := getWithRetry[environmentList](ctx, c, path, query)
		return list.Items, err
	})
}

func criticalKeys(envs []Environment) []string {
	var keys []string
	for _, e := range envs {
		if e.Critical {
			keys = append(keys, e.Key)
		}
	}
	sort.Strings(keys)
	return keys
}

func (c Client) Flags(ctx context.Context, project string, keys, envs []string) (map[string]State, error) {
	if len(envs) == 0 {
		all, err := c.environments(ctx, project)
		if err != nil {
			return nil, err
		}
		if envs = criticalKeys(all); len(envs) == 0 {
			return nil, fmt.Errorf("project %q: %w", project, ErrNoCriticalEnvironments)
		}
	}
	flags, err := c.allFlags(ctx, project, envs)
	if err != nil {
		return nil, err
	}
	byKey := map[string]flag{}
	for _, f := range flags {
		byKey[f.Key] = f
	}
	states := map[string]State{}
	for _, key := range keys {
		f, ok := byKey[key]
		if !ok {
			states[key] = State{Status: StatusMissing}
			continue
		}
		states[key] = newState(f, envs, c.now())
	}
	return states, nil
}

func envQuery(envs []string) url.Values {
	query := url.Values{}
	for _, e := range envs {
		query.Add("env", e)
	}
	return query
}

func (c Client) allFlags(ctx context.Context, project string, envs []string) ([]flag, error) {
	path := "/api/v2/flags/" + url.PathEscape(project)
	return apiutil.FetchPagesConcurrently(PageSize, Concurrency, func(offset int64) ([]flag, error) {
		query := envQuery(envs)
		query.Set("summary", "0")
		query.Set("expand", "archiveChecks")
		query.Set("limit", fmt.Sprint(PageSize))
		query.Set("offset", fmt.Sprint(offset))
		list, _, err := getWithRetry[flagList](ctx, c, path, query)
		return list.Items, err
	})
}

func (c Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func newState(f flag, envs []string, now time.Time) State {
	s := State{
		Found:       true,
		Name:        f.Name,
		Description: f.Description,
		Created:     date(f.CreationDate),
		Temporary:   f.Temporary,
		Lifecycle:   LifecycleLive,
	}
	switch {
	case f.Deprecated:
		s.Lifecycle = LifecycleDeprecated
	case f.Stale != nil && f.Stale.ReadyToArchive:
		s.Lifecycle = LifecycleReadyToArchive
	case f.Stale != nil && f.Stale.ReadyForCodeRemoval:
		s.Lifecycle = LifecycleReadyForCodeRemoval
	}
	switch {
	case f.Maintainer != nil:
		s.Maintainer = f.Maintainer.Email
	case f.MaintainerTeam != nil:
		s.Maintainer = "team " + f.MaintainerTeam.Name
	}
	if f.Environments == nil {
		return s
	}
	s.Environments = map[string]EnvironmentState{}
	var lastModified int64
	servesOff := true
	for _, env := range envs {
		cfg, ok := f.Environments[env]
		if !ok {
			continue
		}
		off := offValue(cfg, f.Variations)
		s.Environments[env] = EnvironmentState{On: cfg.On, Serves: serves(cfg, f.Variations), Fallthrough: fallthroughValues(cfg, f.Variations), Off: off, Modified: date(cfg.LastModified)}
		lastModified = max(lastModified, cfg.LastModified)
		if off == "" || !slices.Equal(s.Environments[env].Serves, []string{off}) {
			servesOff = false
		}
	}
	s.ServesEverywhere = servesEverywhere(s.Environments, envs)
	s.Since = date(lastModified)
	switch {
	case !f.Temporary:
		s.Status = StatusPermanent
	case f.CreationDate != 0 && now.Sub(time.UnixMilli(f.CreationDate)) < NewFor:
		s.Status = StatusNew
	case s.ServesEverywhere != nil:
		s.Status = StatusRemovable
		s.Removal = RemovalFullyOn
		if servesOff {
			s.Removal = RemovalNeverOn
		}
	case lastModified == 0:
	case now.Sub(time.UnixMilli(lastModified)) >= StuckAfter:
		s.Status = StatusStuck
	default:
		s.Status = StatusActive
	}
	return s
}

func servesEverywhere(states map[string]EnvironmentState, envs []string) *string {
	if len(envs) == 0 || len(states) != len(envs) {
		return nil
	}
	var value *string
	for _, env := range envs {
		serves := states[env].Serves
		if len(serves) != 1 || (value != nil && *value != serves[0]) {
			return nil
		}
		value = &serves[0]
	}
	return value
}

func offValue(cfg flagConfig, variations []variation) string {
	if cfg.OffVariation == nil || *cfg.OffVariation < 0 || *cfg.OffVariation >= len(variations) {
		return ""
	}
	raw, err := json.Marshal(variations[*cfg.OffVariation].Value)
	if err != nil {
		return ""
	}
	return string(raw)
}

func fallthroughValues(cfg flagConfig, variations []variation) []string {
	if !cfg.On || cfg.Fallthrough == nil {
		return nil
	}
	var indexes []int
	if cfg.Fallthrough.Variation != nil {
		indexes = append(indexes, *cfg.Fallthrough.Variation)
	}
	if cfg.Fallthrough.Rollout != nil {
		for _, wv := range cfg.Fallthrough.Rollout.Variations {
			if wv.Weight > 0 {
				indexes = append(indexes, wv.Variation)
			}
		}
	}
	var out []string
	for _, i := range indexes {
		if i < 0 || i >= len(variations) {
			continue
		}
		if raw, err := json.Marshal(variations[i].Value); err == nil && !slices.Contains(out, string(raw)) {
			out = append(out, string(raw))
		}
	}
	return out
}

func serves(cfg flagConfig, variations []variation) []string {
	indexes := map[int]bool{}
	add := func(s *served) {
		if s == nil {
			return
		}
		if s.Variation != nil {
			indexes[*s.Variation] = true
		}
		if s.Rollout != nil {
			for _, wv := range s.Rollout.Variations {
				if wv.Weight > 0 {
					indexes[wv.Variation] = true
				}
			}
		}
	}
	addOff := func() {
		if cfg.OffVariation != nil {
			indexes[*cfg.OffVariation] = true
		}
	}
	if !cfg.On {
		addOff()
	} else {
		add(cfg.Fallthrough)
		for i := range cfg.Rules {
			if !cfg.Rules[i].Disabled {
				add(&cfg.Rules[i].served)
			}
		}
		for _, t := range append(append([]target{}, cfg.Targets...), cfg.ContextTargets...) {
			if len(t.Values) > 0 {
				indexes[t.Variation] = true
			}
		}
		if len(cfg.Prerequisites) > 0 {
			addOff()
		}
	}
	values := map[string]bool{}
	for i := range indexes {
		if i < 0 || i >= len(variations) {
			continue
		}
		if raw, err := json.Marshal(variations[i].Value); err == nil {
			values[string(raw)] = true
		}
	}
	out := make([]string, 0, len(values))
	for v := range values {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func date(unixMillis int64) string {
	if unixMillis == 0 {
		return ""
	}
	return time.UnixMilli(unixMillis).UTC().Format(time.DateOnly)
}
