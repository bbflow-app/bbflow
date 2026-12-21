# bbflow development

This guide gives the procedures to build, check, and release bbflow, and to write a
pull request. See [AGENTS.md](../AGENTS.md) for the contributor rules. See
[SPEC.md](SPEC.md#architecture-and-build) for the architecture and
[COMMANDS.md](COMMANDS.md) for the `bbflow` commands.

## Build and run

Builds require Go 1.27.3+, Node.js 22+, and npm. The binary includes the web UI. It
does not need Go or Node.js to run.

```sh
npm --prefix web ci --ignore-scripts
make build
./bin/bbflow server start
./bin/bbflow ui
```

Run the `npm` command after you clone the repository and after each lockfile change.

| Command | Result |
| --- | --- |
| `make build` | The development binary `bin/bbflow`. It uses `~/.bbflow-dev`. It also builds the [demo tool](#demo-instance) `bin/bbflow-demo`. |
| `make release` | The production binary `bin/release/bbflow`. It uses `~/.bbflow`. |
| `make web-build` | The generated RPC code and the frontend in `internal/webui/dist/`. |
| `npm --prefix web run typecheck` | Generate the RPC code and check TypeScript without emitting JavaScript. |

`make build` and `make release` build the frontend before Go. Plain `go build` and
`go run` also use `~/.bbflow-dev`. In a fresh checkout, run `make web-build` before
direct `go build`, `go run`, `go test`, or `go vet` commands.

A running server keeps its code and embedded UI. After a change, do these steps:

1. Run `make build`.
2. Run `./bin/bbflow server restart`. Restart ends active sessions.
3. Wait for the open page to reload. The server keeps its port. If another program
   holds that port, use the newly printed URL or `bbflow ui`.

Use global `--dir` with a temporary directory for checks that must not touch your data.
See [instance directory](COMMANDS.md#instance-directory).

## Demo instance

A demo instance is an instance with simulated projects, tools, and sessions. Use it to
try a code change in the web UI without your own data. It keeps all its files in
`.bbflow-demo/` in the checkout, which Git ignores.

```sh
make build
./bin/bbflow-demo start
./bin/bbflow-demo seed
./bin/bbflow-demo clean
```

`start` and `restart` run the regular `server` commands without the variables of an
agent session. `seed` adds the data one time and prints the URL. `clean` stops the server and removes the folder. The
[demo-instance skill](../.agents/skills/demo-instance/SKILL.md) gives the full
procedure, the simulated data, and the limits. Agents load it as a project skill.
`bbflow-demo` is a developer tool in `cmd/bbflow-demo`. Releases do not include it.

## Checks

For the full local checks, [install the frontend dependencies](#build-and-run) and run
this command from the repository root on a clean checkout of the commit under review.

```sh
make local-checks
```

`make local-checks` runs `test`, `race`, `check`, and `skill-check` with up to four
parallel jobs. It then runs `web-check`, which regenerates files that the Go checks
read. If a target fails, Make continues with independent checks and returns a failure.

The command sets `GOFLAGS=-count=1` and `CI=true` for both steps.
`-count=1` makes Go run the tests even if another session cached a passing result.
`CI=true` makes the [screenshot test](#screenshots) fail if it lacks a required program.

| Command | Check |
| --- | --- |
| `make test` | Go tests with `CGO_ENABLED=0`. `TestDemo` builds both executables, then seeds and cleans real servers. `TestScreenshots` checks the [view records](#screenshots) of the screenshots. `go test -short` skips both tests. |
| `make check` | `go vet`, the [lint tools](#lint-tools), a check that `internal/server` and `internal/runtime` start each goroutine with `guard.Go`, and a syntax check of the shell scripts. |
| `make race` | Go tests with the race detector, without `TestScreenshots`. |
| `make web-check` | Compile the frontend and its TypeScript tests into the ignored `web/dist/`. Run those tests and the JavaScript fixtures. |
| `make skill-check` | Fixture checks of the project skill scripts. It needs `jq` and no network access. |

- `web/tsconfig.json` checks browser code without Node.js globals. `web/tsconfig.test.json`
  also includes `web/src/*.test.ts`. These tests use the Node.js test runner and can
  use `happy-dom` to render components.
- In web tests, compare DOM nodes inside `assert.ok`, as in
  `assert.ok(root.querySelector('.chat-meta') === null)`. If an equality assertion
  fails, Node.js can use excessive memory to format a DOM node.
- `make test`, `make check`, and `make race` build the frontend first.
- The [Checks workflow](../.github/workflows/checks.yml) runs the same targets on
  macOS after each push to `main`. GitHub runs no checks on pull requests. The
  "Protect main" ruleset requires a pull request but no status checks.
- The race detector needs CGO for tests. Deployment builds do not need CGO.
- `make race` does not instrument `github.com/ncruces/go-sqlite3-wasm`, the Go
  translation of SQLite. The race detector does not see the memory accesses inside that
  package. The package has no goroutines and no locks. This exception cuts the CPU time
  of the race tests by about a third.
- The `cmd/bbflow` tests run the server and the CLI in subprocesses. With the race
  detector, each subprocess writes its race reports to a file. A report fails the
  package.
- The `cmd/bbflow` tests set `GORACE` for these reports. The value also removes the
  one-second sleep at the exit of each subprocess. A `GORACE` value that you set
  replaces both options.
- A `cmd/bbflow` test that starts a server runs in parallel, unless it changes the
  process environment or a package variable. Each test has its own server in a
  temporary instance directory. The test helpers find that server by the name of the
  test.
- In a new `cmd/bbflow` test that starts a server, call `t.Parallel()` first. If the
  test changes the process environment or a package variable, do not call
  `t.Parallel()`. Go does not permit `t.Setenv` in a parallel test.
- The `cmd/bbflow` tests set `BBFLOW_DIR` to a path that cannot hold an instance. Thus
  a CLI command without `--dir` cannot reach an instance of the computer. Use
  `instanceCommand` to set `BBFLOW_DIR` for one command. Pass other environment
  variables to `startTestServer` or `commandWithEnv` to keep them local to the subprocess.
- A test server of `cmd/bbflow` stops after its test process is gone, as after an
  interrupt or a test timeout. Its temporary folder stays.
- A test server of `cmd/bbflow` shows `idle` after 3 seconds without application
  output. The fixtures of `internal/server` check the real delay with a simulated
  clock.
- Pseudo-terminal (PTY) tests launch interactive shells and synthetic commands. They
  need permission to create local processes and terminal devices.
- Runtime tests turn off the native macOS menu with the link-time variable
  `main.menuBar=off`, or in `TestMain`. A separate helper uses a pipe to test the
  lifecycle of the menu companion.
- See [validation](SPEC.md#validation) for the record of fixtures and manual checks.

### Connect RPC

Follow the [client protocol rules](../AGENTS.md#client-protocol). For every protocol
change, increase `Version` in `internal/protocol/protocol.go` and `VERSION` in
`web/src/protocol.ts` together. This includes adding an RPC or a field.
Record the change in [Protocol versions](PROTOCOL.md#protocol-versions) and update
the request examples.

Edit the [Protobuf files](PROTOCOL.md#source-files) and run
`npm --prefix web run generate` from the repository root. The web build, type check,
and tests also run this step. Buf uses local plugins from the Go module and the
web package. Generation needs no service account.

Keep the generated directories `internal/gen/` and `web/src/gen/` out of Git.
Keep existing field numbers stable. Reserve the numbers of deleted fields.

After Buf runs, [modelgen](../internal/modelgen/main.go) pairs each shared Go
model with its Protobuf message. Register each new root pair. The generator follows
nested models. It matches public fields by their JSON names and rejects missing,
extra, and incompatible fields. Keep the JSON names of stored models stable.

[The web generator](../internal/modelgen/web.go) derives request and reply types
from the service and emits calls to the generated client. List the fields that
callers may omit in `optionalInputs`. List the string choices that the UI checks
in `values`. The type check includes [invalid call examples](../web/src/protocol.typecheck.ts).

Run `make test check web-check` after a protocol change.

### Lint tools

`make check` runs three lint tools after `go vet`. Their versions are fixed in
`tools/go.mod`, a module of its own, so that `go.mod` has only the modules of bbflow.
The first run downloads and builds the tools. It needs network access.

| Tool | Check |
| --- | --- |
| staticcheck | Bugs, unused code, and deprecated calls. `staticcheck.conf` turns off the check of the first letter of an error text. |
| exhaustive | A `switch` on a type with named constants has a case for each constant, or a `default` case. |
| nilaway | A value that can be nil is not used before a nil check. It checks the packages of bbflow without the test files. |

- Give each new ID and each new state a named type with constants, as in
  `internal/history/types.go`. Convert to `string` only at a boundary, such as a file
  path or SQL text.

## Logo

The logo source is `web/src/bbflow.svg`. It draws a lowercase "b" beside a prompt chevron
on a 32-unit viewBox, with light and dark colors. The frontend build renders the 44-pixel
menu bar PNG and the 180-pixel home screen PNG from this source.

The README uses `<picture>` so GitHub and the bbflow preview can select a fixed-color
SVG for their theme. In Safari, a color query inside an SVG can follow the system
theme even when the page uses a different theme. A viewer can show the previous
image after a theme change until you reload the page.

Keep `docs/images/bbflow-light.svg` and `docs/images/bbflow-dark.svg` at 137 by 40
pixels. Both images combine the logo paths with original lettering drawn directly
with SVG path commands. The lettering uses no font.

Keep `id="bbflow"` on the heading for existing links and `alt="bbflow"` on the image
for screen readers. `web/logo.test.mjs` checks the heading, image dimensions, paths,
and colors.

`website/index.html` contains Home and Docs. Keep the favicon and screenshots in
`website/images/`. Update the website artwork when its sources change.

- Use `web/src/bbflow.svg` for `website/images/favicon.svg`.
- Use the paths from both wordmark files in `docs/images/` for the header and footer.

## Screenshots

For the website, capture the same Codex chat in dark mode on both screens. Use
the [demo instance](../.agents/skills/demo-instance/SKILL.md) with sample data.
Capture at twice the viewport resolution. Save the 1150 × 820 view as
`website/images/chat-desktop.webp` and the 390 × 814 view as
`website/images/chat-phone.webp`. Check both images for private information.

The README and `GUIDE.md` show screenshots of the web UI from `docs/images/`. They are
the only committed PNG files. `scripts/screenshots.mjs` captures them in the dark
appearance from a new demo instance in a temporary folder. It needs `bbflow`,
`bbflow-demo`, and Google Chrome in `/Applications`. By default, it uses the executables
in `bin/`. The option `--bin DIR` selects another folder. It calls no model and uses no
network.

| File | View |
| --- | --- |
| `session.png` | The session **Explain the period formula** of the demo project **Orbit API**, with the **Answer agent**. The script starts it from its draft, sends one message, and writes a second message that it does not send. |
| `draft.png` | The demo draft **Review the tide chart** with **Desk Agent** and an empty **Issue** field. |

The script sets the viewport, the device scale factor, and the steps of each view.

To capture the screenshots again, do these steps:

1. Run `make screenshots`.
2. Look at each new image. Make sure that it shows the change.
3. Commit the images.

Each image holds a view record in a PNG `iTXt` chunk with the keyword `bbflow view`.
Another chunk, with the keyword `bbflow chrome`, holds the version of Chrome that
captured the image. The record describes what the image shows:

- The elements, their text, and their accessibility and SVG attributes.
- The values of the controls.
- The styles that do not depend on the fonts, such as colors, padding, borders, and
  font sizes.

The record has no widths, heights, margins, or positions, because they depend on the
fonts of the computer. It also leaves out text for screen readers, the empty rows at the
end of the terminal, and the IDs of projects and sessions. The record has the values as
Chrome writes them, and the default styles of Chrome for form controls. Thus it depends
on the version of Chrome.

`TestScreenshots` in `cmd/bbflow-demo` runs `scripts/screenshots.mjs --check` with its
own build of both executables. The script captures the views again and compares their
records with the records in the committed images. It does not compare pixels. When a
record differs, the test fails and prints the difference. Then capture the screenshots
again.

- `make test` runs the test, in parallel with the other tests. `make race` skips it.
- The test builds `bbflow` with the frontend of the last `make web-build`. `make test`
  runs `make web-build` first.
- To run only this check, run `make web-build`, then
  `go test -run TestScreenshots ./cmd/bbflow-demo`.
- If Node or Google Chrome is missing, the test fails when `CI` is set to a nonempty
  value. Otherwise it skips.
- `go test` reuses a passed result until a file of the repository or of the built
  frontend changes. Other files that Git ignores do not count. A new version of Chrome
  or Node does not count either. `make web-build` writes the built frontend again, so
  `make test` always runs the test.

The check has these limits:

- A change of only a width, a height, a margin, or a position does not fail the check.
  After such a change, capture the screenshots again.
- A change of the demo seed or of the Answer agent can fail the check.
- When a step can no longer find its element, the script stops and names the step.
  Then update the step in `scripts/screenshots.mjs`.
- A new version of Chrome can fail the check with no change of the UI. For example, it
  can write a value with a different keyword.

The committed view records must match both local checks and the check on the macOS
runner. When a record differs without a UI change, follow these steps:

1. Compare the two Chrome versions in the failure report. The first captured the
   committed image. The second ran the check on the local Mac or the runner.
2. If Chrome changed how it writes a value, capture the screenshots again with the
   same major version as the failing check.
3. If that version is unavailable or the checks disagree, omit only the
   version-dependent value from `viewRecord` in `scripts/screenshots.mjs`.
   Capture the screenshots again and rerun the local checks.

The script stops Chrome and the demo instance, and removes its temporary folder, in
these cases:

- It ends or fails.
- It gets `SIGINT`, `SIGTERM`, or `SIGHUP`.
- It cannot write its output, or its parent process exits, as after a timeout of
  `go test`.

After `SIGKILL`, do these steps. Replace `NAME` with the name of the
`bbflow-screenshots-` folder in `$TMPDIR`.

1. Stop the demo server and its sessions:

   ```sh
   bin/bbflow --dir "$TMPDIR/NAME/demo" server stop
   ```

2. Stop Chrome:

   ```sh
   pkill -f 'NAME/chrome'
   ```

3. Remove the folder:

   ```sh
   rm -rf "$TMPDIR/NAME"
   ```

## Database migrations

When you change the schema or a durable data format, including stored JSON, do these
steps:

1. Add the next numbered SQL file under `internal/history/migrations/`, for example
   `009.sql`. Do not change a released migration file.
2. Increase `schemaVersion`.
3. Add a frozen schema for the previous format under `internal/history/testdata/`. Keep
   frozen schemas independent of migration code.
4. Test record preservation, skipped versions, rollback, repeated opens, and concurrent
   upgrades.
5. Update the format numbers in [SPEC.md](SPEC.md#database-upgrades). Update
   `cmd/bbflow/skill-search.md` when the tables change.

Scripts run inside the transaction of the migration runner. Do not include transaction
control, `VACUUM`, or version PRAGMAs. Fresh databases run the same chain from the
format 3 baseline.

Increase `history.ChatParserVersion` when a change can alter the saved result of a
chat turn. This includes changes to print mode or ACP parsing and to limits such as
`chatStepText`. The server then parses older turns again when it reads them. Changes
that only trim a page for display do not need a new version. If the rules for deriving
search rows change, increase `history.RowLogFormat` too.

The saved settings hold durable data of the CLI plugins. Follow these rules for them:

- When you make a manifest rule stricter, migrate the manifests in `external_plugins.manifest`.
  One saved manifest that fails the rules stops the plugin features of the instance.
- bbflow reads two versions of the manifest: the current `apiVersion` and the version
  before it. The reader of the earlier version is in `internal/plugin`, as `v2.go` is
  for version 2. bbflow converts a manifest of that version when it reads a file or the
  saved settings. Thus an installed plugin and its file stay valid for one more
  version, and the saved manifests need no SQL conversion for it.
- When you add a manifest `apiVersion`, do these steps in the same change. Keep any conversion of older saved data with the database migrations.
  1. Add the reader of the version that was current. Each command of a converted
     manifest must keep its text. Add a frozen copy of each built-in manifest of that
     version to `internal/plugin/builtin/testdata/`, and test that it converts to the
     built-in manifest.
  2. Remove the reader of the version before that one, with its tests, its frozen
     built-in manifests, and its section of [PLUGIN.md](PLUGIN.md).
  3. Add a migration that converts each saved manifest of the removed version in
     `external_plugins.manifest` to the version that was current. Without it, a database that
     still has such a manifest loses the plugin features of its instance.
- When you add a built-in plugin with sessions, add a migration that adds its tool to
  the `tools` table. The server adds no tool at a start.
- When you change the settings tables, also update `cmd/bbflow/skill-search.md`.
- When you add a manifest field, add a migration, even one that changes no data. An
  earlier bbflow that opens the database drops an unknown field when it saves the
  settings. The new format makes it reject the database.
- One exception has no migration: `session.inputs` in the saved manifests and `inputs`
  in the preparations, for [launch inputs](PLUGIN.md#launch-inputs). The maintainer
  decided this while the plugin system is new and has one user. See
  [Formats](SPEC.md#formats) for the effect on an earlier bbflow.

## Pull requests

Follow the [local check requirements](../AGENTS.md#implementation-and-validation).
Include the commit ID and your own check results in the PR description.

Write the title and description of a pull request (PR) for reviewers and future
maintainers who have not read the chat.

- Before you write, inspect the complete diff against the target branch. Read the
  related issues and documentation.
- Describe the final change across the whole branch, including later fixes.
- Give the PR a concrete title that names its purpose or resulting behavior.
- Use the format below. Adjust the structure and detail to the change. A small change
  can combine the first four sections into one short paragraph.
- Keep the agent additions in their own section, even in a short description. See
  [Implementation and validation](../AGENTS.md#implementation-and-validation).
- Omit raw conversation transcripts, private data, routine tool chatter, and resolved
  environment or authentication failures. Document an environment limitation only when
  it leaves validation incomplete or affects reproducibility.
- After a commit, an amendment, a rebase, or a scope change, review the full diff again.
  Update the title and body of the existing PR. Preserve accurate additions from human
  authors.
- Before you report completion, verify the published description. Confirm that the PR
  points to the expected pushed commit.

```markdown
<One or two sentences that describe the concrete change and its result.>

## Why
<The problem, its impact, and why this change is needed. Use a concrete failure or a
before/after example when it helps.>

## What changed
<The resulting behavior and scope for users or contributors. A list of edited files
alone is insufficient.>

## How
<The approach and the reasons for important choices: constraints, tradeoffs, and
decisions for future work.>

## Validation
<The checks and their results, with useful commands. Distinguish automated tests from
manual checks. Identify gaps and unverified behavior.>

## Agent additions
<Each addition that the user did not explicitly ask for, and its reason. Or "None".>
```

## Publish a release

A release has three parts: build and check the archive, publish it for a tag, and
check the installer. Publish with the Release workflow. Publish manually only when
hosted Actions is unavailable.

### Build and check the archive

Install the locked frontend dependencies. Then run the checks and create the archive.
Replace `X.Y.Z` with the release version:

```sh
npm --prefix web ci --ignore-scripts
make test
make check
make web-check
make skill-check
make release VERSION=X.Y.Z
sh scripts/smoke-release.sh "$PWD/bin/release/bbflow" X.Y.Z
make release-assets VERSION=X.Y.Z
```

- `make release` without `VERSION` reports `dev`.
- `make release-assets` requires a full version and builds macOS `arm64` with
  `CGO_ENABLED=0`.
- It writes one archive, `install.sh`, `release.json` and SHA-256 `checksums.txt` to
  `bin/releases/vX.Y.Z/`. The output directory must not already exist. Git ignores it.
- Keep `pluginApiVersions` in `scripts/package-release.sh` in sync with the manifest reader.
- The archive includes the executable, `LICENSE`, and `THIRD_PARTY_NOTICES.txt`.
- Use the patched Go version that `go.mod` requires.

The smoke check uses a temporary instance. Its server adds a menu bar icon until the
check stops it. It verifies the embedded UI and a read-only query. It stops the server
before it removes temporary files.

### Publish with the Release workflow

To publish with the Release workflow, do these steps:

1. Write the release notes in `docs/releases/X.Y.Z.md`. Link to a document of the
   repository at the tag of the release, for example
   `https://github.com/bbflow-app/bbflow/blob/vX.Y.Z/docs/SPEC.md#release-check`. Such a
   link shows the document of that release, also after later changes.
2. Commit the source.
3. Push an annotated `vX.Y.Z` tag at that commit.

The workflow runs the checks and a native smoke check on a `macos-latest` runner. Only
after they pass does it package and publish the release with those notes.
The workflow uses the GitHub token of the repository. It does not change repository
visibility.

### Publish manually

If hosted Actions is unavailable, publish manually:

1. Run the same checks locally.
2. Verify the intended remote tag.
3. Create a release for that tag in GitHub with the release notes of the version.
4. Attach all generated files from `bin/releases/vX.Y.Z/`.

Never replace published release assets or retag a published version. Publish a new
version for fixes.

### Publish the website

Open `website/index.html` to preview the site. The harbor follows the local clock.
Append `?debug_time=HH` to the URL to preview an hour from `00` to `23`.

In the repository settings, select **GitHub Actions** as the source under **Pages**.
In the `github-pages` environment, allow tags that match `v*` to deploy.

The Release workflow deploys `website/` from the release tag after it publishes
the release. For a manual release, the Website workflow runs when GitHub sends
the `release.published` event. Both paths require GitHub Actions. Pushes to
`main`, drafts, and pre-releases do not deploy the site.

If deployment fails after publication, rerun the failed job. Keep the published
release and its tag unchanged.

### Check the installer

The installer uses curl and built-in macOS tools, with optional GitHub API
authentication.

Installer fixtures run under `make test` with synthetic binaries and GitHub API
responses. For a live installation check, use the installer `--dir` option with a
temporary directory. Then run the smoke check against that installed executable. Do not
test against production history.
