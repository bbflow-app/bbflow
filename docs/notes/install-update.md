# Release installation

GitHub Releases provide versioned macOS archives, checksums, and `install.sh`. One
POSIX shell installer does the first installation and each `bbflow update`. The server
of a release build also checks for a newer release, and the web UI can start the
update. There is no automatic update.

## Installer

The installer supports macOS on Apple Silicon (`arm64`) only. It uses curl and macOS
plutil. An optional `GITHUB_TOKEN` authenticates the GitHub API requests. The installer
passes the token to curl through standard input, never in process arguments or a file.

- The installer resolves the latest full release once and downloads from that tag.
  `--version X.Y.Z` selects a release and can reinstall or downgrade. An install of the
  latest release keeps an equal or newer installed release.
- It installs into `~/.local/bin`. `BBFLOW_INSTALL_DIR` overrides this default, and
  `--dir` overrides both. Each override must be an absolute path.
- It verifies the SHA-256 checksum before it reads the archive. It checks the version
  of the new executable before an atomic rename in the same directory. A failure before
  the rename keeps the existing executable.
- It rejects a destination that is a symlink. It removes its temporary files on exit.
  It does not edit PATH, require sudo, change history, or restart a server.
- `--check` compares the versions. It changes no files and downloads no binaries.

### Limits

- There are no Linux or Windows packages, no Homebrew package, and no Apple Developer
  ID signing or notarization.

## Update

`bbflow update` installs the latest release over the invoked executable. When a server
of the selected instance runs, the command asks first, and then restarts that server.
The restart stops all live sessions. See [Update bbflow](../COMMANDS.md#update-bbflow) for
the question, the steps, and the output.

- The command runs the embedded installer. It never runs a remote installer script. It
  first runs the installer with `--check`. When the executable is current or newer, the
  command stops before it contacts the server.
- A live server holds the archive lock and passes identity verification for each
  protocol version from 88, the first with `GetServerInfo` (v0.0.61). The server does
  not report its release version, so the command does not compare it. When a server holds the lock but fails verification, the command
  fails and changes nothing.
- When a server is shutting down, the command waits up to 15 seconds. If the shutdown
  does not finish in that time, the command fails. Otherwise it continues as when no
  server runs.
- After the question, the command locks the directory of the executable with `flock`.
  Thus updates of one executable run one at a time, also for different instance
  directories. A second update waits. Under the lock, the command fails without a
  change when another command changed the executable.
- The command installs exactly the checked version while the server continues. Then it
  starts the new executable as the updater. The updater runs in a new session
  (`Setsid`) and ignores SIGHUP and SIGINT.
- The updater takes the lifecycle lock of the instance. It stops the server only when
  the verified instance ID matches the ID that the command recorded before the
  question. If another server runs, the updater does not stop it and reports an error.
  Then the updater waits for the release of the archive lock and starts the new version.
- The command requires a new verified server instance, not only the exit status of the
  updater. If the start fails, the new executable stays and no server runs.
- Hints and recovery commands name the selected instance with a quoted `--dir`. A hint
  without `--dir` could stop the sessions of the default instance.

### Interface between versions

The updater is a newer version than the command that starts it. The environment
variables `BBFLOW_UPDATE_CHILD` and `BBFLOW_UPDATE_INSTANCE`, and the locked directory
as file 3, are the interface between the two versions. Keep their names and meaning
stable.

- The lock lasts until both processes close file 3. Thus the updater holds it until it
  ends, also when the command ends early. An updater without file 3 fails.
- The updater marks file 3 close-on-exec at once. Thus the new server, its menu, and
  its sessions never inherit the lock.
- The updater environment has no `GITHUB_TOKEN`, because each session gets the
  environment of the new server.

## Release check

While the [Updates setting](settings.md#updates-setting) is on, the server of a release build on
macOS checks for a newer release. It checks at start and then once a day. **Check now**
in Settings checks at once, also while the setting is off. Development builds, other
platforms, and a renamed executable do not check. For a renamed executable,
`server.log` tells why.

- A check runs the embedded installer with `--check`, so it downloads no binaries. The
  result stays only in server memory.
- The next daily check runs 24 hours after the previous check, also after **Check now**.
  A settings save applies at once. When the setting turns on after a check is due, the
  check runs at once.
- A failed check keeps the offer of the last successful check. It writes its reason to
  `server.log`.
- A check that ends during an update applies only if the update fails.
- The server offers the newer of the latest release and the executable on disk, when
  that version is newer than the running version. Another instance can install a
  release into the same executable. When the executable on disk has the offered
  version, the offer only restarts the server.
- The installer of a check or a server update runs in its own process group. Server
  shutdown stops that group and its curl requests at once. The update command keeps the
  installer in the process group of its terminal, so Ctrl+C stops it.

A release publishes `release.json` with its `version` and the list of supported
`pluginApiVersions`. The installer reads this file for a newer release
and when the executable on disk already matches the published release.
If the executable is newer than the published release, its compatibility is unknown. bbflow
compares the APIs and warns about incompatible plugins. Missing or mismatched
metadata gives a warning when plugins are installed. Neither warning blocks the
bbflow update.

The same schedule and **Check now** run the [plugin checks](../PLUGIN.md#executable-plugins)
in parallel, including on development builds. A failed plugin check clears only
that plugin offer. A newer plugin that requires an unsupported API shows a warning
without an install action. When both offer updates, the card also compares the
API of the new plugin with the APIs of the offered bbflow release.
The server accepts only the confirmed plugin ID, version
and offer revision. A replacement or removal invalidates only that plugin's
offer and pending check, even when a replacement keeps its version.

A plugin update runs its executable and reads the new manifest. The server applies
the [plugin update rules](tools.md#plugin-install-update-and-removal) without a reset.
When validation fails, SQLite keeps the previous settings. The executable may
already have changed. The server cannot undo that change. A successful plugin
update refreshes all views without a server restart.

## Update from the web UI

The **Updates** card of Settings shows the release check state, which the
[status watch](../PROTOCOL.md#release-check-state) sends to every view. After the user
confirms an offer, the server installs the release and restarts itself. The restart
stops all live sessions. See [Update bbflow](../GUIDE.md#update-bbflow) for the steps.

### Updates card

The card shows the running version, the path of the instance directory, and the state
of the last check. It also shows the reasons of a failed check and of a failed update,
and the action of an offer that can start. Without a connection of the status watch,
the view does not know the state or the live sessions. Then the card waits, and an open
dialog closes.

### Dot on Settings

The **Settings** button of the sidebar shows a dot for an offer that can start, and a
red dot for a failed update. A click on it opens the **Updates** card. The page bar
shows an update in progress instead of the dot.

### Confirmation and server steps

The dialog names the live sessions that the restart stops. A confirmation applies only
to the revision of the offer that the dialog showed. Before the view sends
`update-start`, it saves its message draft and its project draft form. The offer can
change, or the status watch can lose its connection, during the start. If that start
fails, the dialog allows no other attempt. The user must open the update again with
current data.

The server then does these steps in the background:

1. Lock the directory of the executable, as the update command does. If another update
   holds the lock, fail at once.
2. Read the version of the executable on disk. Fail without a change when it is newer
   than the offered version, or when the offer only restarts and the executable has
   another version. Then check again at once, also while the setting is off.
3. When the executable has an earlier version, download, verify, and install the
   offered release while the server continues.
4. Start the updater with the [interface](#interface-between-versions) of the update
   command. The updater stops this server and starts the new version.

- A failure before step 4 leaves the server running. A failure before the rename also
  leaves the executable unchanged. The card shows the reason, and the user can try
  again.
- If the updater ends while the server still runs, the card shows that the restart
  failed and names `update.log`.
- A server that stops during the download stops the installer and does not start again.
  If it stops after the rename, the next server start uses the new executable.
- When the new server keeps the port, Connect tabs reconnect and reload. A tab with an
  edit that was not saved keeps the edit and asks the user to reload. See
  [Reconnection after a server restart](terminal.md#reconnection-after-a-server-restart).
