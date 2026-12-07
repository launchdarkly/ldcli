package envvars

import (
	"context"
	"net/http"
)

type listResponse struct {
	Items []Variable `json:"items"`
}

type putRequest struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// List returns the variables of an environment. Only plain variables have a value.
func (c *Client) List(ctx context.Context, projectKey, environmentKey string) ([]Variable, error) {
	var res listResponse
	if _, err := c.do(ctx, http.MethodGet, c.environmentPath(projectKey, environmentKey, "variables"), nil, &res); err != nil {
		return nil, err
	}
	for i := range res.Items {
		res.Items[i] = res.Items[i].WithoutProtectedValue()
	}
	return res.Items, nil
}

// Put creates or updates a variable. It returns true if LaunchDarkly created the variable.
func (c *Client) Put(ctx context.Context, projectKey, environmentKey, key, kind, value string) (Variable, bool, error) {
	var v Variable
	status, err := c.do(
		ctx,
		http.MethodPut,
		c.environmentPath(projectKey, environmentKey, "variables", key),
		putRequest{Kind: kind, Value: value},
		&v,
	)
	if err != nil {
		return Variable{}, false, err
	}
	return v.WithoutProtectedValue(), status == http.StatusCreated, nil
}

// WithoutProtectedValue returns the variable without its value, unless the kind is plain.
// The API does not return protected values, so this is a second check.
func (v Variable) WithoutProtectedValue() Variable {
	if v.Kind != KindPlain {
		v.Value = nil
	}
	return v
}

// RevealedVariable is the response of a reveal request.
type RevealedVariable struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Reveal returns the value of a sensitive variable. LaunchDarkly refuses the
// request for other kinds.
func (c *Client) Reveal(ctx context.Context, projectKey, environmentKey, key string) (RevealedVariable, error) {
	var v RevealedVariable
	if _, err := c.do(ctx, http.MethodPost, c.environmentPath(projectKey, environmentKey, "variables", key, "reveal"), nil, &v); err != nil {
		return RevealedVariable{}, err
	}
	return v, nil
}

// Resolve returns the values of all variables in an environment, by key.
// LaunchDarkly includes secret values, so a caller must not print them.
func (c *Client) Resolve(ctx context.Context, projectKey, environmentKey string) (map[string]string, error) {
	var res struct {
		Variables map[string]string `json:"variables"`
	}
	if _, err := c.do(ctx, http.MethodPost, c.environmentPath(projectKey, environmentKey, "resolved-variables"), nil, &res); err != nil {
		return nil, err
	}
	return res.Variables, nil
}
