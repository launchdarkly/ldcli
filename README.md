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

To run the CLI one time with no install, use npx:
```shell
npx @launchdarkly/ldcli --version
```

The npm package does not hold the binary. It downloads the binary for your platform from the GitHub release of the same version and makes sure that the SHA-256 checksum is correct. If npm runs with install scripts turned off, the first run of `ldcli` downloads the binary. Node.js 18 or later is necessary.

##### Upgrade from 3.16.0 or earlier

If you installed ldcli 3.16.0 or earlier with `npm install -g`, you must upgrade one time with `--force`:
```shell
npm install -g --force @launchdarkly/ldcli
```

Without `--force`, the upgrade fails with `EEXIST: file already exists`. The cause is the binary that the earlier version put in the npm bin folder. After this one upgrade, `npm install -g @launchdarkly/ldcli` works with no `--force`.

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

### Setup with no prompts

`ldcli setup --yes` runs the setup steps with no prompts and exits. Use it in a script, in CI, or from a coding agent. It does these steps in order:

1. Detect the language, the SDK, and the package manager of the project.
2. Choose the project and the environment.
3. Write the SDK key to `.env`, and add `.env` to `.gitignore`.
4. Install the SDK package and the library that reads `.env`.
5. Create the flag `my-new-flag`. If the flag exists, setup uses it.
6. Write the SDK initialization code into the entry file. The code reads the SDK key from `LAUNCHDARKLY_SDK_KEY`.

```sh-session
ldcli setup --yes
ldcli setup --yes --project my-project --environment production --package-manager pnpm
```

These flags are optional. Each flag sets one value that setup otherwise chooses:

| Flag | Default |
| --- | --- |
| `--project` | The only project in the account, or the project `default` |
| `--environment` | The only environment in the project, or the environment `test` |
| `--sdk-id` | The SDK that setup detects, for example `node-server` |
| `--package-manager` | The package manager that the project uses, for example `npm` or `pnpm` |
| `--path` | The current directory |

If the project does not show which package manager it uses, setup stops before it changes anything. The error lists the values for `--package-manager`. If the account has more than one project and no project `default`, setup stops and lists the values for `--project`.

Setup writes the SDK key to `.env` in the project directory as `LAUNCHDARKLY_SDK_KEY`. If `.env` exists, setup changes only that line, or adds it. If you set the environment variable `LAUNCHDARKLY_SDK_KEY`, setup uses its value. Else setup reads the key of the environment from LaunchDarkly. Setup adds `.env` to `.gitignore`. If `.gitignore` does not exist, setup creates it. The output never shows the key. It shows a masked form, for example `sdk-****1234`.

The code that setup writes never holds the SDK key. It loads `.env` and reads `LAUNCHDARKLY_SDK_KEY`. If the variable is not set, the app stops with an error that names it. A variable that is set in the environment wins over `.env`. To use another key, change only `.env`. This table shows how each language loads `.env`:

| SDK | How the code loads `.env` |
| --- | --- |
| Node.js | `process.loadEnvFile()`, in Node.js 20.12 and later. No new package. |
| Python | `load_dotenv()` from `python-dotenv` |
| Ruby | `require 'dotenv/load'` from the `dotenv` gem |
| Go | `godotenv.Load()` from `github.com/joho/godotenv` |
| .NET | `DotNetEnv.Env.NoClobber().Load()` from `DotNetEnv` |
| Java | `Dotenv.configure().ignoreIfMissing().load()` from `io.github.cdimascio:dotenv-java` |

Setup installs the library with the same command as the SDK. For Java, you add both packages by hand. Client-side and mobile SDKs do not use the SDK key. Their code holds the client-side ID or the mobile key, because a browser or a phone cannot read `.env`.

If an entry file has an SDK key in its code from an earlier ldcli version, setup does not change the file. The `next_steps` field tells you to change the code to read `LAUNCHDARKLY_SDK_KEY`.

When stdout is not a terminal, the output is JSON. The `next_steps` field lists the work that you must do by hand, for example a manual install for Java. If the SDK install fails, setup exits with status 1. You can run `setup --yes` again. It skips the steps that are complete.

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
