package env_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/launchdarkly/ldcli/cmd"
	"github.com/launchdarkly/ldcli/internal/analytics"
	"github.com/launchdarkly/ldcli/internal/config"
	"github.com/launchdarkly/ldcli/internal/resources"
)

type result struct {
	stdout string
	stderr string
	err    error
}

// runEnv runs ldcli with the given stdin and arguments.
func runEnv(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	rootCmd, err := cmd.NewRootCommand(
		config.NewService(&resources.MockClient{}),
		analytics.NoopClientFn{}.Tracker(),
		cmd.APIClients{},
		"test",
		false,
		func() bool { return true },
		nil,
	)
	require.NoError(t, err)
	c := rootCmd.Cmd()
	var out, errOut bytes.Buffer
	c.SetIn(strings.NewReader(stdin))
	c.SetOut(&out)
	c.SetErr(&errOut)
	c.SetArgs(args)
	err = c.Execute()
	return result{stdout: out.String(), stderr: errOut.String(), err: err}
}

// targetArgs returns the flags that every env command needs.
func targetArgs(f *fakeServer, token, environment string) []string {
	return []string{
		"--base-uri", f.URL(),
		"--access-token", token,
		"--project", "demo",
		"--environment", environment,
	}
}
