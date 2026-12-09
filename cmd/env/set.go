package env

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/launchdarkly/ldcli/cmd/cliflags"
	"github.com/launchdarkly/ldcli/internal/envvars"
	"github.com/launchdarkly/ldcli/internal/errors"
)

const kindFlag = "kind"

func newSetCmd(version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "set KEY --kind plain|sensitive|secret",
		Short: "Create or update a variable. The value comes from stdin",
		Long: `Create or update a variable in an environment.

The command reads the value from stdin. It never reads the value from an
argument, because arguments show in the shell history and in the process list.
If stdin is a terminal, the command asks for the value and does not show it.
If the value ends with one newline, the command removes that newline.

You cannot change the kind of a variable after you create it.`,
		Example: `  # Create a secret from a pipe
  printf 'postgres://demo-prod' | ldcli env set DATABASE_URL --kind secret --project demo --environment production

  # Type a value at the prompt
  ldcli env set API_KEY --kind sensitive --project demo --environment production`,
		Args: validateArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSet(cmd, args[0], version)
		},
	}
	cmd.Flags().String(kindFlag, "", "Kind of variable: plain, sensitive, or secret")
	_ = cmd.MarkFlagRequired(kindFlag)
	return cmd
}

func runSet(cmd *cobra.Command, key, version string) error {
	t, err := readTarget(cmd)
	if err != nil {
		return err
	}
	if err := envvars.ValidateKey(key); err != nil {
		return errors.NewError(err.Error())
	}
	kind, _ := cmd.Flags().GetString(kindFlag)
	if err := envvars.ValidateKind(kind); err != nil {
		return errors.NewError(err.Error())
	}

	value, err := readValue(cmd)
	if err != nil {
		return err
	}
	if err := envvars.ValidateValue(value); err != nil {
		return errors.NewError(err.Error())
	}

	client, err := newClient(version)
	if err != nil {
		return err
	}
	v, created, err := client.Put(cmd.Context(), t.project, t.environment, key, kind, value)
	if err != nil {
		return errors.NewError(err.Error())
	}

	if cliflags.GetOutputKind(cmd) != "json" {
		warnFieldsIgnored(cmd)
	}
	if cliflags.GetOutputKind(cmd) == "json" {
		return writeJSON(cmd, v)
	}
	action := "Updated"
	if created {
		action = "Created"
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s %s (%s) in %s. Version %d.\n", action, v.Key, v.Kind, t.environment, v.Version)
	return nil
}

// maxPromptBytes is the longest line that a Unix terminal can read in one
// line. The terminal can drop the bytes after this limit without an error.
const maxPromptBytes = 4095

// readHidden reads one line from the terminal and does not show it. If the
// user presses Ctrl+C, it shows the input again before ldcli exits.
func readHidden(fd int) ([]byte, error) {
	state, err := term.GetState(fd)
	if err != nil {
		return nil, err
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	defer func() {
		signal.Stop(signals)
		close(done)
	}()
	go func() {
		select {
		case <-signals:
			_ = term.Restore(fd, state)
			os.Exit(130)
		case <-done:
		}
	}()
	return term.ReadPassword(fd)
}

// readValue reads the value from stdin. If stdin is a terminal, it asks for
// the value and does not show what the user types.
func readValue(cmd *cobra.Command) (string, error) {
	in := cmd.InOrStdin()
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(cmd.ErrOrStderr(), "Value (input is hidden): ")
		b, err := readHidden(int(f.Fd()))
		fmt.Fprintln(cmd.ErrOrStderr())
		if err != nil {
			return "", errors.NewError("could not read the value from the terminal")
		}
		if runtime.GOOS != "windows" && len(b) >= maxPromptBytes {
			return "", errors.NewError("the value is too long for the prompt. Send the value on stdin with a pipe")
		}
		return string(b), nil
	}

	// Read 2 bytes more than the limit, so that a value of the maximum size can end with "\r\n".
	b, err := io.ReadAll(io.LimitReader(in, envvars.MaxValueBytes+3))
	if err != nil {
		return "", errors.NewError("could not read the value from stdin")
	}
	b = trimOneNewline(b)
	if len(b) > envvars.MaxValueBytes {
		return "", errors.NewError(fmt.Sprintf("the value is larger than %d KiB", envvars.MaxValueBytes/1024))
	}
	return string(b), nil
}

func trimOneNewline(b []byte) []byte {
	if bytes.HasSuffix(b, []byte("\r\n")) {
		return b[:len(b)-2]
	}
	return bytes.TrimSuffix(b, []byte("\n"))
}
