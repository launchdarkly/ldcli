[![NPM][npm-badge]][npm-link]
[![Docker][docker-badge]][docker-link]
[![GitHub release][ghrelease-badge]][ghrelease-link]

# LaunchDarkly CLI

The LaunchDarkly CLI helps you manage your feature flags from your terminal or your IDE.

With the CLI, you can:

- Create and evaluate your first feature flag with a guided `setup` command.
- Onboard your whole team by inviting new members.
- Interact with the [LaunchDarkly API](https://apidocs.launchdarkly.com/) using resource- and CRUD-based commands.

## Installation

The LaunchDarkly CLI is available for macOS, Windows, and Linux.

### macOS
The CLI is available on macOS via [Homebrew](https://brew.sh/):
```shell
brew tap launchdarkly/homebrew-tap
brew install ldcli
```

### Windows
A Windows executable of `ldcli` is available on the [releases page](https://github.com/launchdarkly/ldcli/releases).

### Linux
A Linux executable of `ldcli` is available on the [releases page](https://github.com/launchdarkly/ldcli/releases).

### Additional installations

You can also install the LaunchDarkly CLI using npm or Docker.

#### npm
Install with npm:
```shell
npm install -g @launchdarkly/ldcli
```

#### Docker
Pull from Docker:
```shell
docker pull launchdarkly/ldcli
```

## Usage

Installing the CLI provides access to the `ldcli` command.

```sh-session
ldcli [command]

# Run `--help` for detailed information about CLI commands
ldcli --help
```

## Configuration

The LaunchDarkly CLI allows you to save preferred settings, either as environment variables or within a config file. Use the `config` commands to save your settings.

Supported settings:

* `access-token` A LaunchDarkly access token with write-level access
* `analytics-opt-out` Opt out of analytics tracking (default false)
* `base-uri` LaunchDarkly base URI (default "https://app.launchdarkly.com")
- `environment`: Default environment key
- `flag`: Default feature flag key
- `output`: Output format: json or plaintext (default: plaintext in a terminal, json otherwise)
- `project`: Default project key

Available `config` commands:

- `config --set {key} {value}`
- `config --unset {key}`
- `config --list`

To save a setting as an environment variable, prepend the variable name with `LD`. For example:

```shell
export LD_ACCESS_TOKEN=api-00000000-0000-0000-0000-000000000000
```

To save a setting in the configuration file:

```shell
ldcli config --set access-token api-00000000-0000-0000-0000-000000000000
```

Running this command creates a configuration file located at `$XDG_CONFIG_HOME/ldcli/config.yml` with the access token. Subsequent commands read from this file, so you do not need to specify the access token each time.

### Output format defaults

When you do not pass `--output` or `--json`, the default format depends on whether standard output is a terminal: **plaintext** in an interactive terminal, **json** when stdout is not a TTY (for example when piped, in CI, or in agent environments).

To force the plaintext default even when stdout is not a TTY, set either **`FORCE_TTY`** or **`LD_FORCE_TTY`** to any non-empty value (similar to tools that use `NO_COLOR`). That only affects the default; explicit `--output`, `--json`, `LD_OUTPUT`, and the `output` setting in your config file still apply.

**`LD_OUTPUT`** is the same setting as `output` in the config file, exposed as an environment variable (see the `LD_` prefix above). It is not new with TTY detection; the test suite locks in that it overrides the non-TTY JSON default when set to `plaintext`.

Effective output is resolved in this order: **`--json`** (if set, wins over `--output` when both are present), then **`--output`**, then **`LD_OUTPUT`**, then the **`output`** value from your config file, then the TTY-based default above.

## Commands

LaunchDarkly CLI commands:

- `setup` guides you through creating your first flag, connecting an SDK, and evaluating your flag in your Test environment
- `dev-server` lets you start a local server and retrieve flag values from a LaunchDarkly source environment so you can test your code locally. For assistance starting with or running dev-server, refer to the [reference docs](https://launchdarkly.com/docs/guides/flags/ldcli-dev-server).

### Signup Commands

The `signup` command creates a new LaunchDarkly account. An agent can run it for you. You can sign up with your email address, or the agent can create a pending account with no email address.

To sign up with your email address, run these steps:

```sh-session
# Step 1: LaunchDarkly sends a six-digit code to the email address.
ldcli signup --email dev@example.com

# Step 2: Give the code. LaunchDarkly creates the account.
ldcli signup --email dev@example.com --code 123456
```

Step 2 writes an access token with the Owner role to the configuration file. The output shows a link to set a password for the web app. The token has full control of the account, so keep the configuration file private.

If you give a `--base-uri` that is not the default, step 2 also writes `base-uri` to the configuration file. Then later commands use the same LaunchDarkly instance. `ldcli login` does this too.

If stdin is a terminal, step 1 asks for the code and then does step 2.

If your email domain matches an existing account, step 2 creates nothing. It shows a link to join that account. To create a new account, run step 2 again with `--new-account`.

To create a pending account, run `signup` with no flags:

```sh-session
ldcli signup
```

A pending account has no email address and is on the Developer plan. The command writes its access token to the configuration file. It shows the account, the server-side SDK key of the `test` environment, a claim link, and an expiry date.

If stdin and stdout are terminals and the output is not JSON, `signup` then asks `Claim this account now? Email:`. If you enter your email address, it asks for the code from the email and claims the account, as `ldcli claim` does. To keep the account pending, press Enter. If the claim fails, the account stays pending, and its token stays in the configuration file. An agent or a CI job gets no prompt.

While the access token is the token of a pending account, other commands show `run ldcli claim to keep this account` on stderr. They show it only at a terminal and never for JSON output. The file `pending-account.yml` next to the configuration file records a SHA-256 fingerprint of the pending token, not the token.

LaunchDarkly deletes a pending account at the expiry date unless somebody claims it. By default, the expiry date is 3 days after creation. The server sets the time, and the CLI shows the time that the server sends. Then the SDK key stops working, and your app gets the default values in your code.

By default, the claim link expires after 1 hour, or at the expiry date of the account if that is sooner. A claim link gives the account to the person who opens it, so the CLI shows "(do not share this link)" next to each claim link. If the server sends the claim link expiry, `signup` shows it: "The claim link expires <time>. Run `ldcli claim --link` for a new one." To get a new claim link, run `ldcli claim --link`. The old claim link stops working. The reminder on stderr also shows the claim link expiry when the CLI knows it.

The access token of a pending account works only for the flags, environments, segments and SDK keys of the default project. `ldcli setup` uses these. Other requests, for example new tokens, members, webhooks, integrations and account settings, get HTTP 403 with the code `pending_account_restricted`. The command then shows the message of the server and a suggestion to run `ldcli claim`, and exits with a non-zero status. To use these features, claim the account.

A pending account also has volume limits, for example on the number of flags. If a request goes over a limit, the server sends HTTP 403 with the code `pending_account_quota_exceeded`. The command shows the message of the server and a suggestion to run `ldcli claim`. The JSON error also has the `limit` and `max` fields.

To see the state of the pending account, run `ldcli claim --status`. It shows `pending` with the account expiry and the claim link expiry, `claimed`, or `expired`. It shows `none` if the access token works but is not the token of a pending account, for example after `ldcli signup --email`. It exits with 0 for `pending`, `claimed` and `none`, and with 1 for `expired`. After a claim from the terminal, the access token is the token of the claimed account, and `--status` shows `claimed` with no next step. The `--json` flag gives the same data as JSON.

After somebody claims the account, LaunchDarkly rejects the pending token with HTTP 401 and the code `pending_account_claimed`. Each command then shows "This account was claimed. Run `ldcli login`." and exits with 1. The CLI removes `pending-account.yml` and does not show the reminder.

If a command fails because no access token is set, and stdin or stdout is not a terminal, the error has one more line: "Not logged in. Run `ldcli signup` to create a pending account an agent can use, or `ldcli login`." For JSON output, this line is the `suggestion` field.

To claim a pending account from the terminal, run these steps. The command uses the access token of the pending account.

```sh-session
# Step 1: LaunchDarkly sends a six-digit code to the email address.
ldcli claim --email dev@example.com

# Step 2: Give the code. You become the Owner, and the trial starts.
ldcli claim --email dev@example.com --code 123456
```

Step 1 makes a new claim link, and the claim link that `signup` showed stops working. If the server sends the new claim link, the command shows it and its expiry.

Step 2 replaces the access token in the configuration file with a new token. The SDK keys do not change. The command shows the keys of each environment, and tells which keys LaunchDarkly made while the account was pending. The agent that created the account can have these keys. If you did not run that agent, rotate them with `ldcli environments reset-sdk-key` and `ldcli environments reset-mobile-key`. The command shows these commands, and the number of access tokens, members and webhooks that the claim removed. The JSON output has the `credentials`, `rotateCommands` and `cleanup` fields. You can also claim the account in your browser with the claim link. Then run `ldcli login` to get a new access token. LaunchDarkly rejects the old token after the claim, so `ldcli login` replaces it.

If your email address already has a LaunchDarkly account, step 1 sends a sign-in email with no code and no claim link. Then run `ldcli claim --link` to get a claim link, open it, and sign in to claim the account.

If an access token is already set, `signup` stops and tells you to run `ldcli login`. If LaunchDarkly rejects the token in the configuration file (HTTP 401), `ldcli login` replaces it. For example, this occurs after the token expires. If the server does not support signup from the terminal, `signup` opens the signup page in your browser.

### Observability Commands

The `observability` commands (alias `o11y`) query logs, traces, aggregations, and attribute keys from LaunchDarkly observability. They take the LaunchDarkly project key and your access token. You do not need the observability project ID.

```sh-session
ldcli observability logs search --project default --query 'level=error' --start 15m
ldcli observability traces search --project default --query 'service_name=api' --sort-column duration
ldcli observability aggregate --project default --product-type logs --query 'level=error' --group-by service_name --bucket-count 1
ldcli observability keys --project default --product-type logs --key service_name
```

These commands print compact text by default, also when stdout is not a terminal. To get the full records as JSON, use `--json`. If `aggregate` shows a sample factor, the values are estimates. For exact counts, use a shorter time range.

### Resource Commands

Resource commands mirror the LaunchDarkly API and make requests for a given resource. To see a full list of resources supported by the CLI, enter `ldcli --help` into your terminal.

To see the commands available for a given resource:

```sh-session
ldcli <resource> --help
```

Here is an example command to create a flag:

```sh-session
ldcli flags create --access-token <access-token> --project default --data '{"name": "My Test Flag", "key": "my-test-flag"}'
```

## Documentation

Additional documentation is available at https://docs.launchdarkly.com/home/getting-started/ldcli.

## Contributing

We encourage pull requests and other contributions from the community. Check out our [contributing guidelines](CONTRIBUTING.md) for instructions on how to contribute to this project.

### Running a local build of the CLI
If you wish to test your changes locally, simply
1. Clone this repo to your local machine;
2. Run `make build` from the repo root;
3. Run commands as usual with `./ldcli`.

## Verifying build provenance with the SLSA framework

LaunchDarkly uses the [SLSA framework](https://slsa.dev/spec/v1.0/about) (Supply-chain Levels for Software Artifacts) to help developers make their supply chain more secure by ensuring the authenticity and build integrity of our published packages. To learn more, see the [provenance guide](./PROVENANCE.md).

## About LaunchDarkly

* LaunchDarkly is a continuous delivery platform that provides feature flags as a service and allows developers to iterate quickly and safely. We allow you to easily flag your features and manage them from the LaunchDarkly dashboard.  With LaunchDarkly, you can:
    * Roll out a new feature to a subset of your users (like a group of users who opt-in to a beta tester group), gathering feedback and bug reports from real-world use cases.
    * Gradually roll out a feature to an increasing percentage of users, and track the effect that the feature has on key metrics (for instance, how likely is a user to complete a purchase if they have feature A versus feature B?).
    * Turn off a feature that you realize is causing performance problems in production, without needing to re-deploy, or even restart the application with a changed configuration file.
    * Grant access to certain features based on user attributes, like payment plan (eg: users on the ‘gold’ plan get access to more features than users in the ‘silver’ plan). Disable parts of your application to facilitate maintenance, without taking everything offline.
* LaunchDarkly provides feature flag SDKs for a wide variety of languages and technologies. Read [our documentation](https://docs.launchdarkly.com/sdk) for a complete list.
* Explore LaunchDarkly
    * [launchdarkly.com](https://www.launchdarkly.com/ "LaunchDarkly Main Website") for more information
    * [docs.launchdarkly.com](https://docs.launchdarkly.com/  "LaunchDarkly Documentation") for our documentation and SDK reference guides
    * [apidocs.launchdarkly.com](https://apidocs.launchdarkly.com/  "LaunchDarkly API Documentation") for our API documentation
    * [blog.launchdarkly.com](https://blog.launchdarkly.com/  "LaunchDarkly Blog Documentation") for the latest product updates

[npm-badge]: https://img.shields.io/npm/v/@launchdarkly/ldcli.svg?style=flat-square
[npm-link]: https://www.npmjs.com/package/@launchdarkly/ldcli

[docker-badge]: https://img.shields.io/docker/v/launchdarkly/ldcli.svg?style=flat-square&label=Docker
[docker-link]: https://hub.docker.com/r/launchdarkly/ldcli

[ghrelease-badge]: https://img.shields.io/github/release/launchdarkly/ldcli.svg
[ghrelease-link]: https://github.com/launchdarkly/ldcli/releases/latest
