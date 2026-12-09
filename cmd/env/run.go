package env

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"sort"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/launchdarkly/ldcli/internal/envvars"
	errs "github.com/launchdarkly/ldcli/internal/errors"
)

// ExitError tells the caller to exit with the exit code of the child command.
type ExitError struct {
	Code int
}

func (e *ExitError) Error() string {
	return fmt.Sprintf("the command exited with code %d", e.Code)
}

func newRunCmd(version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "run -- COMMAND [ARGS...]",
		Short: "Run a command with the variables of an environment",
		Long: `Run a command with the variables of an environment.

The command gets all variables, also secrets, in its environment. ldcli runs the
command directly, not in a shell. ldcli removes LD_ACCESS_TOKEN from the
environment of the command, and it writes no values to disk.

If the command exits with a code that is not 0, ldcli exits with the same code.

Your access token must have the resolveEnvironmentVariables permission for the
environment. In CI, use a service token that has only this permission.`,
		Example: `  ldcli env run --project demo --environment production -- ./deploy.sh
  ldcli env run --project demo --environment production -- npm test`,
		Args: validateArgs(cobra.MinimumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRun(cmd, args, version)
		},
	}
	// Flags after COMMAND belong to COMMAND.
	cmd.Flags().SetInterspersed(false)
	return cmd
}

func runRun(cmd *cobra.Command, args []string, version string) error {
	t, err := readTarget(cmd)
	if err != nil {
		return err
	}
	path, err := exec.LookPath(args[0])
	if err != nil {
		return errs.NewError(fmt.Sprintf("cannot find the command %q", args[0]))
	}
	client, err := newClient(version)
	if err != nil {
		return err
	}
	values, err := client.Resolve(cmd.Context(), t.project, t.environment)
	if err != nil {
		return errs.NewError(err.Error())
	}
	env, err := childEnv(os.Environ(), values)
	if err != nil {
		return err
	}

	child := exec.Command(path, args[1:]...)
	child.Args[0] = args[0]
	child.Env = env
	child.Stdin = cmd.InOrStdin()
	child.Stdout = cmd.OutOrStdout()
	child.Stderr = cmd.ErrOrStderr()

	return runChild(child)
}

// childEnv returns the environment of the child command. It removes
// LD_ACCESS_TOKEN and adds the resolved values. It refuses names that the
// server must not send, such as names that start with LD_.
func childEnv(parent []string, values map[string]string) ([]string, error) {
	keys := make([]string, 0, len(values))
	for key, value := range values {
		if err := envvars.ValidateKey(key); err != nil {
			return nil, errs.NewError(fmt.Sprintf("LaunchDarkly sent a variable that ldcli cannot use: %s", err))
		}
		if err := envvars.ValidateValue(value); err != nil {
			return nil, errs.NewError(fmt.Sprintf("LaunchDarkly sent a value for %s that ldcli cannot use: %s", key, err))
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)

	env := make([]string, 0, len(parent)+len(keys))
	for _, kv := range parent {
		name, _, _ := strings.Cut(kv, "=")
		if strings.EqualFold(name, "LD_ACCESS_TOKEN") {
			continue
		}
		if _, ok := values[name]; ok {
			continue
		}
		env = append(env, kv)
	}
	for _, key := range keys {
		env = append(env, key+"="+values[key])
	}
	return env, nil
}

// runChild runs the child command. It sends SIGINT and SIGTERM to the child,
// and it returns an ExitError if the child does not exit with code 0.
func runChild(child *exec.Cmd) error {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)

	if err := child.Start(); err != nil {
		return errs.NewError(fmt.Sprintf("cannot start the command: %s", err))
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case s := <-signals:
				_ = child.Process.Signal(s)
			case <-done:
				return
			}
		}
	}()

	err := child.Wait()
	if err == nil {
		return nil
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return errs.NewError(fmt.Sprintf("the command failed: %s", err))
	}
	code := exitErr.ExitCode()
	if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		code = 128 + int(status.Signal())
	}
	if code <= 0 {
		code = 1
	}
	return &ExitError{Code: code}
}
